# 当前实现审计

## 审计基线

- 目标：`D:\VSCodeProjects\basic_agent`
- 分支：`master`
- 初始工作树：大量既有 tracked 修改、删除和 untracked 文件；本轮不覆盖、不 reset、不 clean。
- 技术栈：Go 1.25.2、Eino/ADK 0.9.12、Gin、SQLite、原生 Web。
- 入口：`cmd/server/main.go`。
- 敏感文件：确认 `.env` 存在但未读取；源码扫描未输出任何密钥值。

本轮修改前真实基线：

```text
go build ./...          exit 0
go test ./... -count=1  exit 0
go vet ./...            exit 0
```

已有测试成功不等于关键行为已覆盖。初始代码约有 11 个测试文件、127 个 `Test*` 函数，但缺失跨用户 Send、真实 HITL resume/reject、Fake Provider ReAct、Provider error、统一 timeout/cancel 等测试。

## 模块审计

### 1. 项目技术栈与启动入口

- 相关文件：`go.mod`、`cmd/server/main.go`、`internal/config/config.go`
- 调用链：配置 → SQLite → OpenAI-compatible model → stores → ToolRegistry → subagents/supervisor → ADK Runner → Gin。
- 可保留：composition root、单一 ADK Runner、依赖注入方向。
- 问题：入口直接构造具体 OpenAI SDK；`.env` 覆盖系统环境变量；真实模型是启动硬依赖。
- 测试：只有编译证据，无无密钥启动测试。

### 2. Agent Runtime / Loop / Message

- 相关文件：`internal/agent/react.go`、`internal/agent/supervisor.go`、`internal/handler/chat.go`
- 关键函数：`NewReActAgent`、`NewSupervisorAgent`、`ChatHandler.Send`
- 当前链：Eino `ChatModelAgent` 自动执行 Model → Tool → Tool Result → Model；Handler 消费 ADK 事件并保存中间消息。
- 可保留：ADK ReAct、`MaxIterations=10`、单 Runner。
- 问题：没有 Fake Provider 的真实循环测试；Handler 混入 context build、SSE、持久化和错误整形；`apiUsage` 在 nil 时仍无条件解引用，可 panic。
- 缺失：统一 Provider adapter、Tool Result 回填断言、Provider error/MaxIterations/cancel 证据。

### 3. Model Provider

- 相关文件：`cmd/server/main.go:57-65`、`internal/ctxmgr/summarizer.go`
- 当前实现：依赖 Eino `model.BaseChatModel` 接口，但 SDK 构造仍在入口，项目没有自己的 Provider 包或 Fake。
- 结论：接口缝可保留；需增加 adapter/fake，而不是重写 Runtime。

### 4. Tool Definition / Registry / Executor

- 相关文件：`internal/agent/registry.go`、`internal/agent/result_budget.go`、`internal/agent/tools/`
- 当前类型：Eino `InvokableTool`、`ToolMeta`、`ToolRegistry`、`aclTool/hitlTool/budgetTool`
- 可保留：Eino ToolInfo/JSON Schema、外层 ACL 思路、结果大小预算。
- P0：
  - `Register` 传空 `ToolMeta`，未标风险时没有 HITL，违反 fail closed。
  - `RegisterWithMeta` 同名直接覆盖。
  - Registry 在注册时同时构造执行包装，Registry/Executor 职责混合。
  - 没有明确的执行前 Schema validator、PermissionEvaluator、统一结构化 ToolResult 和审计。
- 当前 `aclTool` deny 返回普通字符串，无法稳定区分 ACL/参数/执行错误。
- 对应：`TOOL-*`、`REGISTRY-*`、`ARCH-EXECUTOR-001`。

### 5. Identity / User / Role / Authentication

- 相关文件：`internal/auth/auth.go`、`rbac.go`、`session.go`、`middleware.go`、`sqlite_*`
- 可保留：`AuthContext` 经 context 透传、bcrypt、SessionStore/InMemory/SQLite、TTL 检查。
- 已有行为测试：登录、无/错 Session 401、密码哈希、未知角色 deny。
- 问题：
  - visitor 与 developer Tool 白名单几乎相同；
  - Create/Update Role 未验证角色白名单；
  - InMemory UserStore 返回共享指针，可被锁外修改；
  - 演示默认密码只适合开发。

### 6. Tool ACL / Permission / Approval

- ACL：`auth.ACLInterceptor` 能对未知角色 fail closed。
- Permission：没有独立抽象，HITL 规则直接由布尔 ToolMeta 和角色分支决定。
- Approval P0：
  - `Approve` 和 `Reject` 都调用 `WithApprovalBypass`；
  - `hitlTool` 只检查布尔 bypass，不消费 `approved=false`；
  - Eino 恢复节点重跑时，reject 仍可能执行 raw Tool；
  - bypass 不绑定 tool/args、可放行同一恢复流程中的后续危险 Tool；
  - 管理员审批后用管理员 AuthContext Resume，会提升原调用者权限；
  - payload 的 `ToolName/ToolArgs` 初始为空；
  - load → mutate → save 不是原子状态转换。

### 7. Login Session 与 Conversation Session

- 登录 Session：`internal/auth/session.go`，包含 UserID/TTL，基础行为正确。
- Conversation/Checkpoint：`internal/memory/checkpoint_store.go`。
- P0：`ChatHandler.Send` 接受客户端 `thread_id` 后直接 `Load(threadID)`，没有 owner 校验。
- Store 接口只有 threadID；SQLite 从 thread ID 字符串推导 userID，无法形成存储级安全边界。
- `History/Context/Update/Delete` 主要依赖 `isOwner` 前缀格式；格式校验可保留，但不能继续作为授权证据。

### 8. Context Builder / Token / Compaction

- 相关文件：`internal/ctxmgr/window.go`、`trim.go`、`token_counter.go`、`summarizer.go`
- 可保留：TokenCounter 接口、CJK/ASCII 估算、ToolCallID 配对清理、LLM Summarizer。
- 问题：
  - Token 裁剪给普通消息完整 `maxTokens`，未扣除 system Token，最终可能超窗口；
  - 无效的负数限制可能切片 panic；
  - 固定 system 自身超限没有显式错误；
  - tool pairing 只按全局 ID 集合，不校验消息顺序；
  -摘要结果未持久化到对话快照；
  - Memory/外部文本以“必须遵守”的 system 内容注入，可能把持久化 Prompt Injection 升级为高优先级指令。

### 9. Short-term / Long-term Memory

- 短期：`memory.CheckpointStore`；长期：`memory.MemoryStore`，两套接口已正确分离。
- InMemory 和 SQLite 两类后端已存在，长期 Memory 按 userID 查询。
- P1：
  - Checkpoint 没有 OwnerID/CreatedAt/Status；
  - SQLite 只序列化 Messages，丢失 State；
  - JSON 损坏时静默清空；
  - InMemory Load 返回共享指针；
  - read-modify-write 偏好更新没有并发控制。

### 10. Subagent / Workflow / Skill

- 相关文件：`internal/agent/supervisor.go`、`cmd/server/main.go`、`internal/skill/`
- 当前：6 个域子 Agent + 约 20 个 Skill Agent，超过 WPS 要求的 2～3 个。
- 子 Agent 的具体 Tool 是已包装 Tool，ACL 思路可保留。
- P1：没有可执行的 `child_tools ⊆ parent_allowed_tools` 校验；空 ToolNames 的 Skill Agent 可拿全部 Tool；动态 Skill 可获得 supervisor 直接集合之外的写 Tool。
- 正向点：静态子 Agent 未持有 AgentTool 时可自然阻断递归。
- 建议：基础链收敛为 3 个静态子 Agent；Skill 只做上下文规格。

### 11. MCP / Hooks

- MCP：`internal/mcp/client.go` 和 `mcp_docs.go`；当前 MCP Tool 经 Registry 注册后可进入相同包装链。
- 问题：HTTP URL 校验使用 substring；查询参数未可靠编码；外部结果未标记 untrusted。
- Hooks：未实现通用 Hook 生命周期，符合 `CLAUDE.md` 当前范围。
- 约束：将来 Hook 只能缩权，不能绕过 Executor。

### 12. Storage / Observability

- SQLite 使用参数绑定、WAL、foreign keys、busy timeout，可保留。
- 问题：表升级没有显式 migration；Approval/Thread 缺若干 owner/expiry/state 字段。
- Observability 只有普通日志；没有统一 Tool 审计。
- `ChatHandler` 记录原始 Agent error，需防止上游错误含密钥/URL query。

### 13. HTTP Handler / Web

- 相关文件：`internal/handler/*`、`web/*`
- 可保留：Gin 分层、认证中间件、SSE、登录/角色/审批界面骨架。
- P0/P1：
  - Send owner 绕过；
  - `apiUsage` nil panic；
  - CORS 在带凭据情况下接受任意 Origin；
  - Cookie 未配置 Secure/SameSite；
  - `web/app.js` 使用 localStorage 保存明文密码；
  - 自制 Markdown/inline handler 需要 XSS 复核。

### 14. 具体 Tool 安全

- Path：`safe_path.go` 仅在 `ALLOWED_DIR` 设置时限制根目录，默认可访问任意绝对路径；未解析 symlink/junction。
- Shell：有 `CommandContext` 和超时，但本质执行任意 shell 字符串，且继承含 API Key 的环境；必须只给高权限角色并始终审批。
- WebFetch：忽略传入 context，允许访问 loopback/private/link-local，存在 SSRF。
- MCP/Web：外部内容不能当可信指令。
- Demo Tool：`delete_user` 只返回“已删除”文本，没有真实动作，必须明确为演示或替换。

## 测试审计

已有覆盖：

- auth ACL allow/deny、Session TTL、bcrypt；
- Tool wrapper 基础、结果 budget；
- HITL Store 的基本 save/load；
- context 裁剪与配对；
- Memory/Task/Cron 的内存隔离；
- Handler 登录与若干工具函数。

缺失或不足：

- Fake Provider；
- 真实 ReAct 两轮；
- Tool Result 在下一模型调用前回填；
- Chat Send 跨用户读取/覆写；
- 真实 Approve/Reject + Resume；
- Approval replay/expiry/竞态；
- Registry 默认 meta、schema validation、Permission deny/ask；
- Provider error、Tool timeout/cancel；
- SQLite owner/State 完整性；
- symlink、SSRF、XSS；
- `go test -race ./...`。

## 最终分类

### 可以直接保留

- Go/Eino/Gin/SQLite 技术栈；
- 单一 ADK Runner 和 ReAct 构造；
- AuthContext、bcrypt、SessionStore 接口；
- CheckpointStore 与 MemoryStore 分离；
- Eino ToolInfo/InferTool、结果 budget；
- Gin/SSE/Web 演示骨架。

### 需要小幅修复

- 角色白名单、配置优先级、CORS/Cookie；
- `apiUsage` nil；
- token budget 和无效参数；
- URL 编码与外部内容信任标记。

### 需要重构

- owner-scoped Conversation Checkpoint；
- ToolRegistry / ToolExecutor；
- HITL 一次性 capability；
- Provider adapter/Fake；
- supervisor/Skill 权限集合。

### 需要替换

- 布尔 Approval bypass；
- 从 threadID 推导 owner；
- 空 ToolMeta 默认策略；
- localStorage 明文密码。

### 应该删除或退出基础运行链

- 递归/假 `agent` Tool；
- plan/worktree/大量品牌化 Skill Agent；
- 未达到真实语义却宣称成功的 demo Tool；
- 不符合 WPS 基础范围且扩大攻击面的直接 Shell/后台能力，除非明确高权限、审批和测试。

### 缺失待新增

- ToolExecutor、结构化 ToolResult、PermissionEvaluator、AuditSink；
- Model Provider adapter/Fake；
- owner/State 完整性测试；
- ReAct 最小端到端测试；
- requirements-analysis/reference-projects/implementation-plan 的真实版本。

### 无法确认

- 未使用真实 API Key 做外部模型交互；
- 未启动浏览器完成现场 Web 操作；
- 未执行真实 MCP Server；
- 参考仓库未构建或测试（按只读边界禁止）。
