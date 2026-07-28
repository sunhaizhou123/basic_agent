# 差距分析

## 基线与状态口径

本表对比 2026-07-26 实际读取的 WPS 五模块正文、`CLAUDE.md`/本次任务附加约束与业务修复开始前的代码审计。证据来源：

- `docs/requirements-analysis.md`
- `docs/requirements-matrix.md`
- `docs/current-state-audit.md`
- `docs/reference-projects.md`
- `docs/architecture.md`

本轮业务修改前真实基线：

```text
go build ./...                 -> exit 0
go test ./... -count=1         -> exit 0
go vet ./...                   -> exit 0
```

这三个 exit 0 只证明当时已有代码和已有测试通过，不证明缺失的负向路径、真实 ReAct/HITL 流程或现场 Web 演示通过。状态只使用：`未开始`、`进行中`、`已实现未验证`、`已验证`、`无法验证`。实施后必须依据新测试结果同步更新需求矩阵与验收报告。

## P0 差距

1. 对话 Checkpoint 不是 owner-scoped：`ChatHandler.Send` 可仅凭客户端 thread ID 加载/覆盖数据。
2. HITL approve/reject 共用布尔 bypass；reject 可能执行 raw Tool，批准可被重放或放行后续 Tool，审批者身份还可能替换原调用者身份。
3. Registry 与执行 wrapper 混合；空风险元数据默认放行、重名覆盖、无统一 Schema/Permission/Approval/Audit 流水线。
4. 缺少结构化 ToolResult 和 deterministic Fake Provider，无法证明 Tool Result 在下一模型轮次前正确回填。

P0 未完成前，不能声称五模块整体满足作业。

## 模块 01：登录用户权限管理

| 需求 ID | 文档要求 | 当前实现 | 问题 | 风险 | 修改方案 | 测试方式 | 状态 |
|---|---|---|---|---|---|---|---|
| IDENTITY-001 | 登录校验凭证并返回 sessionId | `internal/auth` + 登录 Handler 已有 bcrypt、Session 创建 | 必做链已存在，无本轮关键缺口 | 低 | 保留实现；避免在日志/响应泄露密码哈希 | 正确/错误凭证行为测试 | 已验证 |
| SESSION-001 | 每次 Agent 调用校验 sessionId | Gin Auth middleware 在进入 Chat 前校验 | 必做链已存在 | 低 | 保留统一 middleware，不允许 Handler 绕过 | 缺失、伪造、不存在 session 均 401 且 Runner 调用 0 次 | 已验证 |
| SESSION-OPT-001 | Session TTL/过期 | InMemory/SQLite Session 已有 TTL | 属选做；需继续保持两后端语义一致 | 低 | 保留 fail-closed 过期校验 | 时钟可控的过期/未过期测试 | 已验证 |
| ROLE-001 | 至少两种角色并绑定用户 | admin/developer/visitor 已存在 | visitor 与 developer 白名单几乎相同；角色更新缺白名单 | 中 | 定义有限角色集合并校验 Create/Update | 未知角色拒绝、角色切换边界测试 | 已验证 |
| ACL-001 | 权限粒度达到 Tool | `auth.ACLInterceptor` 有角色到 Tool 的 allow/deny | 基础 allow/deny 已有 | 中 | ACL 继续作为 Executor 固定阶段 | 同 Tool 对有权/无权角色行为测试 | 已验证 |
| ACL-002 | Tool 调用前统一拦截 | 当前靠 `aclTool` wrapper；注册与执行混合 | 不能证明内置/MCP/Subagent 全无旁路 | 高 | 所有 Tool adapter 只暴露 Executor 调用；raw Tool 不进入 Runtime | fake raw Tool 计数；ACL deny 时执行 0 次；旁路搜索 | 进行中 |
| ACL-003 | 越权原因回灌 LLM | deny 返回普通字符串 | 模型/调用方无法稳定区分 ACL deny 与业务文本 | 中 | 生成 `ToolResult.error{code:"acl_denied"}` 并保留 call ID | Fake Provider 第二轮看到拒绝 Tool Result 并解释 | 已实现未验证 |
| ISOLATION-001 | Session/Memory 按 userId/thread_id 隔离 | 长期 Memory 按 userID；对话 Store 只按 threadID | `ChatHandler.Send` 可跨用户读取/覆盖 Checkpoint | 严重 | Store API 强制 `ownerID + threadID`；SQLite `WHERE id=? AND user_id=?` | 用户 B 读取、追加、删除用户 A thread 均失败且数据不变 | 进行中 |
| IDENTITY-002 | 身份上下文透传、对模型隐藏 | `AuthContext` 通过 Go context 传给 Tool/节点 | 方向正确；需防止 Context Builder 序列化凭据 | 中 | Provider messages 只含最小身份事实，不含 sessionId/密码 | 捕获 Fake Provider 输入并扫描敏感字段 | 已验证 |
| WEB-IDENTITY-001 | Web 登录、用户/角色管理、权限差异演示 | `web/` 与 Gin API 已有页面骨架 | localStorage 明文密码；任意 Origin + credentials；Cookie/XSS 风险；未现场验证 | 高 | 删除密码持久化，限制 CORS，安全 Cookie，安全 DOM/Markdown 渲染 | HTTP 安全头/CORS 测试 + 浏览器现场演示 | 已实现未验证 |
| STORE-SESSION-001 | SessionStore 接口和内存默认实现 | 接口与 InMemory 实现存在 | 无关键缺口 | 低 | 保留接口，返回副本避免锁外修改 | CRUD、TTL、并发测试 | 已验证 |
| STORE-SESSION-OPT-001 | 持久化 SessionStore | SQLite adapter 已存在 | 与 InMemory 一致性尚未形成完整证据 | 中 | 共享 contract test 覆盖两后端 | 临时 SQLite 文件运行同一套 Store contract | 已实现未验证 |

## 模块 02：人机协同

| 需求 ID | 文档要求 | 当前实现 | 问题 | 风险 | 修改方案 | 测试方式 | 状态 |
|---|---|---|---|---|---|---|---|
| WEB-HITL-001 | Web 展示中断 payload，可批准/拒绝 | SSE、审批 API、前端弹窗骨架存在 | 初始 payload 的 ToolName/ToolArgs 可为空；未完成现场链路 | 高 | UI 只展示服务端持久化的精确 PendingOperation | 浏览器/HTTP 集成测试分别批准与拒绝 | 已实现未验证 |
| HITL-001 | 任意节点/Tool 统一 interrupt/resume | `hitlTool` 使用 Eino interrupt/resume | 只用布尔 bypass，未绑定具体调用 | 严重 | Approval 作为 Executor 的 `ask` 分支；一次性 capability | 危险 Tool 首次调用中断，普通 Tool 不误中断 | 已实现未验证 |
| HITL-002 | payload 含操作参数，恢复含人的决定 | `InterruptPayload` 有骨架 | run/owner/original role/thread/tool/canonical args 不完整 | 严重 | 持久化完整 PendingOperation 与 decision/expiry | payload 字段、参数 canonicalization、篡改拒绝测试 | 进行中 |
| STORE-HITL-001 | save/load/delete + InMemory CheckpointStore | HITL CheckpointStore 两类基础操作已有测试 | 仅证明字节状态 CRUD，不证明 Approval 原子状态机 | 中 | 保留 Runtime checkpoint；Approval 另建条件更新语义 | Store contract + 并发状态转换测试 | 已验证 |
| HITL-003 | 批准执行，拒绝不执行 | `Approve` 与 `Reject` 都设置 bypass | reject 后节点重跑仍可能调用 raw Tool；approve 可多次消费 | 严重 | approve 精确消费一次；reject 生成 `approval_rejected`，raw 调用 0 次 | approve=1 次、reject=0 次、replay=0 次、第二危险 Tool 再中断 | 进行中 |
| HITL-004 | 同一 run ID 进程内恢复 | 使用 `Runner.ResumeWithParams` | 缺少真实 interrupt→resume E2E；checkpoint/approval 关联未证实 | 高 | 以 runID 关联 Runtime checkpoint 与 PendingOperation | 同 run 恢复且已完成前序节点不重复的集成测试 | 已实现未验证 |
| HITL-005 | 文档明确恢复语义与幂等 | `docs/architecture.md` 已说明 Eino 节点重跑 | 后续实现必须与文档一致 | 中 | 保持一次性 capability 和 raw Tool 至多一次 | 文档审查 + 幂等行为测试 | 已验证 |
| HITL-006 | 复用模块 01 身份/会话 | 审批 API 有身份校验 | Resume 使用管理员 AuthContext 时会把审批者权限带入原 run | 严重 | PendingOperation 保存原 caller；Resume 恢复原 caller 身份，审批者只产生 decision | 低权调用+管理员审批后仍按低权 ACL 执行 | 进行中 |

## 模块 03：多 Agent 与工具调用

| 需求 ID | 文档要求 | 当前实现 | 问题 | 风险 | 修改方案 | 测试方式 | 状态 |
|---|---|---|---|---|---|---|---|
| TOOL-001 | Tool 含名称、描述、JSON Schema、执行逻辑 | Eino `ToolInfo/InferTool` + `ToolMeta` | 风险元数据可为空；模型 Schema 与执行前校验未形成同一事实源 | 高 | 注册时校验名称/描述/Schema/Meta，Meta 缺失报错 | 定义完整性、缺 Meta/Schema 注册失败测试 | 已实现未验证 |
| TOOL-002 | ToolResult 含 content/error/metadata | 当前 success/deny/error 多为普通字符串 | 调用方不能稳定判断阶段、错误码、可信度 | 高 | 统一 JSON envelope；所有退出路径 normalize | success/unknown/schema/ACL/permission/approval/execute error golden tests | 进行中 |
| REGISTRY-001 | Registry 注册与查询 | `internal/agent/registry.go` 已有 map | 重名静默覆盖；Registry 同时包装执行 | 高 | Registry 只保存 raw definition/meta；重名失败、列表稳定 | duplicate、unknown、sorted list 测试 | 进行中 |
| REGISTRY-002 | Agent 从 Registry 获取工具集 | 启动时从 Registry 获取 wrapped tools | 方向存在，但需在 Registry/Executor 分离后复验 | 中 | 给模型的每个 Tool 都是 Executor adapter | 捕获 Provider tools；未注册 Tool 不出现 | 已实现未验证 |
| TOOL-003 | 内置天气/计算器/grep 等示例 | 已有 calculator/weather/grep 等，另有危险 Tool | `delete_user` 等只返回成功文本；Path/Shell/WebFetch 安全不足 | 高 | 基础演示保留至少一个只读、一个受限 Tool；假动作明确标 demo 或替换 | 只读成功、受限需 ACL/Approval、raw 计数测试 | 已实现未验证 |
| REACT-001 | Reason→Act→Observe→Reason | Eino `ChatModelAgent` 可执行循环 | 没有 deterministic 两轮测试证明 Tool Result 回填 | 高 | 保留唯一 ADK Runtime，增加 Fake Provider | 第一轮 ToolCall；第二轮断言匹配 ToolCallID 的 Tool message | 进行中 |
| REACT-002 | 无 Tool Call 时返回最终答案 | 依赖 ADK 自然停止 | 只有代码路径推断，没有 Fake 行为证据 | 中 | Fake 第二轮返回 final text | 断言两次模型调用、最终文本和 Session 保存 | 进行中 |
| REACT-003 | MaxIterations 10～20，超限终止 | 当前配置 10 | 没有持续 ToolCall 的超限测试和稳定错误结果 | 高 | 统一 max-iteration error，保存可诊断状态 | Fake 每轮 ToolCall，断言有限次数后停止 | 已实现未验证 |
| SUPERVISOR-001 | supervisor 路由 2～3 个子 Agent | 6 个域子 Agent + 约 20 个 Skill Agent | 超出作业范围，动态工具集扩大权限与测试面 | 高 | 基础链收敛 math/research/workspace 3 个静态 Agent | 构造期断言数量=3、无递归 AgentTool | 进行中 |
| SUPERVISOR-002 | 子 Agent 内部仍用 ReAct | 静态子 Agent 复用 `NewReActAgent` | Tool 集不是可证明的父授权子集；动态 Skill 可能取全量 Tool | 高 | 构造时求父允许集合与子声明集合交集，超集直接失败 | `child_tools ⊆ parent_allowed_tools`、上下文隔离、cancel 测试 | 已实现未验证 |
| DOC-FRAMEWORK-001 | 对比 LangGraph/LangGraph4j/Eino | `docs/framework-comparison.md` 已有主体 | 版本/宣传性成熟度描述最终需复核来源 | 低 | 保留架构维度，避免无证据市场结论 | 文档审查 | 已验证 |

## 模块 04：上下文管理

| 需求 ID | 文档要求 | 当前实现 | 问题 | 风险 | 修改方案 | 测试方式 | 状态 |
|---|---|---|---|---|---|---|---|
| CTX-001 | 保留最近 N 条消息 | `ctxmgr.TrimByMessageCount` 已存在 | 基础行为已有测试 | 低 | 继续按完整消息组裁剪 | system + 多轮 + 边界 N 测试 | 已验证 |
| CTX-002 | system 永久保留 | 当前普通裁剪分离并保留 system | system 自身超预算未显式报错；负数限制可能 panic | 高 | 先校验配置；固定上下文超限返回稳定错误 | system 超限、0/负数、普通裁剪测试 | 进行中 |
| CTX-003 | Tool Call/Result 不拆散 | `ensureToolPairing` 按 ToolCallID 清理 | 已覆盖基础配对，但全局集合算法需增加乱序/重复 ID 测试 | 中 | 以有序完整 turn/group 为裁剪单位 | 多 Tool、乱序、孤立、重复 ID 测试 | 已验证 |
| CTX-004 | 按 Token 保留最近 N Token | `TrimByTokenCount` + TokenCounter 已有 | 普通消息拿到完整 maxTokens，未扣 system token，结果可能超预算 | 高 | 先计固定上下文，再把剩余预算给可裁剪组，最后复核总量 | system+history 总量不超过 max；固定区超限失败 | 进行中 |
| CTX-005 | TokenCounter 支持单条/多条 | 估算器覆盖 CJK/ASCII | 精度是估算而非 Provider 官方 token；需在 README 说明 | 低 | 保留确定性估算器，可选接 Provider counter | ASCII/CJK/ToolCall/批量一致性测试 | 已验证 |
| CTX-006 | 阈值触发 LLM 摘要 | `Summarizer` 与窗口阈值骨架存在 | 无 Fake 触发证据；摘要未持久化；外部文本可能以高优先级指令注入 | 高 | Fake 摘要；摘要作为不可信数据；保存 compaction boundary/state | 80% 阈值、近期组保留、Prompt Injection 文本不升权测试 | 进行中 |
| CTX-007 | 长对话自动控制窗口 | Handler 已接裁剪/摘要 | 未做长对话 E2E，且现有 token bug 可能仍超限 | 中 | 统一通过 Context Builder；最终 token validation | 多轮 deterministic 对话持续低于预算 | 已实现未验证 |

## 模块 05：记忆管理

| 需求 ID | 文档要求 | 当前实现 | 问题 | 风险 | 修改方案 | 测试方式 | 状态 |
|---|---|---|---|---|---|---|---|
| MEMORY-001 | 短期 Checkpoint 按 thread_id save/load | InMemory/SQLite CheckpointStore 已有 | 没有显式 OwnerID；SQLite 只存 Messages、丢 State；损坏 JSON 静默清空 | 严重 | `Checkpoint{OwnerID,State,Status,timestamps}`；owner+thread Store API | 续接、跨 thread、跨 owner、State roundtrip、损坏数据测试 | 进行中 |
| MEMORY-002 | 长期 Memory 按 userId put/get | `MemoryStore` 已按 userID 命名空间 | read-modify-write 偏好更新无并发控制 | 中 | 保留隔离；需要时加 CAS/事务 | 同 key 跨用户隔离、并发更新测试 | 已验证 |
| MEMORY-003 | 两种无外部依赖的 InMemory 实现 | InMemoryCheckpointStore/MemoryStore 已存在 | Checkpoint Load 返回共享指针 | 中 | 深拷贝输入输出，避免锁外修改 | 修改返回对象不影响 Store 内部数据 | 已验证 |
| MEMORY-004 | 会话 A 写偏好，会话 B 读取 | Chat 链有跨会话偏好注入和已有测试 | 注入文本目前可能被包装成高优先级“必须遵守”指令 | 高 | 作为引用数据加入 Context，不允许覆盖 system/ACL | A 写 B 读 + 恶意偏好不改变权限测试 | 已验证 |
| MEMORY-005 | 短期/长期为两套独立抽象 | 两个接口、数据模型和包职责已分开 | 无结构性缺口 | 低 | 保持依赖边界，禁止互相复用 key 语义 | 编译时接口 + contract tests | 已验证 |
| MEMORY-006 | Store 后端可替换 | InMemory/SQLite 均存在 | Checkpoint 两后端语义不一致，State/损坏行为不同 | 高 | 共享 contract suite；业务只依赖接口 | 同一测试工厂跑两后端 | 已实现未验证 |
| MEMORY-007 | thread_id/userId 来自身份上下文 | userID 来自 AuthContext；threadID 可由客户端提供 | 只校验字符串前缀，不能作为 owner 授权 | 严重 | 允许客户端选 thread ID，但 owner 必须由 AuthContext 注入并在 Store 校验 | 伪造前缀、已存在他人 thread、随机 ID 测试 | 进行中 |

## 本次任务与 CLAUDE.md 的附加约束

| 需求 ID | 明确要求 | 当前实现 | 问题 | 风险 | 修改方案 | 测试方式 | 状态 |
|---|---|---|---|---|---|---|---|
| ARCH-PROVIDER-001 | Runtime 隔离具体模型 SDK | Eino 接口存在，但 `cmd/server/main.go` 直接构造 SDK | composition root 与 adapter 边界不清晰 | 中 | 新建 `internal/modelprovider`，入口只选/注入 adapter | 包依赖检查 + adapter 单测 | 进行中 |
| TEST-PROVIDER-001 | 提供 Fake/Mock Provider | 当前没有 | 核心行为测试依赖推断或真实 API | 高 | scripted Fake 捕获每轮消息并可注入错误 | ReAct、provider error、summary tests 无 API Key | 进行中 |
| ARCH-EXECUTOR-001 | Registry 与 Executor 分离 | Registry 在注册时套 wrapper | 可能产生多个顺序不一致入口 | 严重 | 单一 Executor 固定 lookup→schema→ACL→permission→approval→execute→normalize→audit | 每阶段短路与 raw 执行计数测试 | 进行中 |
| SEC-FAIL-CLOSED-001 | 缺身份/角色/Tool/policy/decision 一律拒绝 | 未知角色 ACL deny；空 Meta 默认非 HITL | fail closed 不完整 | 严重 | 缺失 ToolMeta/policy/decision 返回稳定 deny | 表驱动覆盖每种缺失状态 | 进行中 |
| SEC-SCHEMA-001 | 执行前按 JSON Schema 校验 | 主要依赖 Eino/InferTool 的运行期解析 | 没有 Executor 层统一证明 | 高 | Registry Schema 成为模型描述与执行校验的同一来源 | malformed JSON、缺字段、错类型均 raw=0 | 进行中 |
| SEC-APPROVAL-001 | Approval 绑定精确调用且只消费一次 | 通用 bool bypass | 可篡改、重放、串用 | 严重 | canonical args hash + owner/run/tool/thread + expiry + atomic consume | mismatch/replay/expiry/race 测试 | 进行中 |
| SEC-SESSION-OWNER-001 | 对话存储级 owner 校验 | Store 仅接 threadID | Handler 校验可被漏用/绕过 | 严重 | Store 方法签名强制 owner；SQLite 复合条件 | 所有 Load/Save/Delete 跨 owner 失败 | 进行中 |
| SEC-SUBAGENT-001 | 子 Agent 不扩大父权限 | 静态 Tool 已包装，但动态 Skill 可拿额外 Tool | 没有集合不变量 | 高 | 构造时强制 child set 为 parent allowed set 的显式子集 | 无权父 Agent 请求写 Tool 时子 Agent raw=0 | 进行中 |
| SEC-MCP-001 | MCP Tool 经过统一 Executor | 当前经 Registry wrapper 注册 | Executor 尚未分离，不能最终证明无 direct call | 高 | MCP 只提供 raw adapter，统一注册并执行 | fake MCP allow/deny/schema；搜索 direct `InvokableRun` 旁路 | 已实现未验证 |
| SEC-PATH-001 | 阻止路径穿越与 symlink/junction 逃逸 | `safe_path.go` 仅在 ALLOWED_DIR 设置时限根 | 默认可访问任意绝对路径，未解析实际路径 | 严重 | 默认 workspace root；解析 existing parent/target；拒绝逃逸 | `..`、绝对路径、symlink/junction、大小写/UNC 测试 | 进行中 |
| SEC-TIMEOUT-001 | Tool 支持 timeout/cancellation | Bash 有 `CommandContext`；其他 Tool 不统一，WebFetch 忽略 ctx | deadline/cancel 不能一致传播和归一 | 高 | Executor 创建 timeout context，Provider/Tool/子 Agent 共用 signal | 超时与主动取消均返回稳定 code，goroutine/raw 停止 | 进行中 |
| TEST-E2E-001 | 身份→Session→Fake模型→Tool→回填→保存 | 各局部组件存在 | 没有一条无真实 API 的完整链 | 高 | Fake Provider + fake read/restricted Tool + InMemory stores | 成功、ACL deny、Schema fail、HITL、跨用户隔离 | 进行中 |
| DOC-ACCEPTANCE-001 | 验收只写真实命令与结果 | 旧 gap/acceptance 曾过度声明 | 文档可误导为全部完成 | 高 | 以需求 ID 关联实现/测试/命令；未运行项不写通过 | 最终逐表复核命令输出和 Git diff | 进行中 |

## 横向安全差距

| 范围 | 已确认问题 | 处置优先级 | 验收证据 |
|---|---|---|---|
| Path Tool | 默认根目录过宽，未处理 symlink/junction | P0/P1 | 逃逸测试执行 0 次 |
| Shell | 任意 shell 字符串，继承可能含 API Key 的环境 | P1 | 仅高权限 + 每次审批 + 清理环境 + timeout |
| WebFetch | 忽略 ctx，允许 loopback/private/link-local/metadata | P1 | DNS/IP 双重校验、重定向复验、cancel 测试 |
| MCP | URL substring 校验、查询参数编码和输出信任标记不足 | P1 | URL parser、`trusted=false`、统一 Executor |
| Web | 明文密码持久化、CORS+credentials、Cookie、Markdown/inline handler | P1 | 浏览器/HTTP/XSS 测试 |
| Logging | 上游错误/Tool 参数可能带凭据或 query secret | P1 | 脱敏 AuditSink；日志扫描无 secret |
| SQLite | 缺显式 migration，Approval/Thread 字段不足 | P1 | 新旧 schema migration + owner/State roundtrip |
| Concurrency | Approval load-mutate-save、Memory read-modify-write | P1 | CAS/事务竞态测试与 `go test -race` |

## 实施优先级

```text
P0-1 owner-scoped Conversation Checkpoint
P0-2 one-shot HITL Approval capability
P0-3 ToolRegistry/ToolExecutor/ToolResult
P0-4 ModelProvider Fake + two-turn ReAct E2E
P1-1 context total-token budget and compaction trust boundary
P1-2 supervisor reduced to three child agents with subset checks
P1-3 path, WebFetch, MCP and Web security
P1-4 timeout/cancellation, audit and concurrency
P2   README/CLAUDE/acceptance synchronization and live demo
```

## 当前无法验证

- 未使用真实 API Key 调用外部模型；这不应阻塞核心 Fake Provider 测试。
- 未启动浏览器完成登录、角色差异、HITL 和长对话现场演示。
- 未连接真实 MCP Server；只能先用 fake MCP adapter 验证统一 Executor。
- 两个参考仓库按只读约束没有构建或运行测试；参考结论仅为静态设计证据。
- 尚未执行最终 `go test -race ./...`。

在上述项目获得真实命令/现场证据前，对应验收状态必须保持“已实现未验证”或“无法验证”，不得写成“通过”。
