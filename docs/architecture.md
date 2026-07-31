# 目标架构

## 1. 设计原则

1. WPS 明确要求优先。
2. 保留 Go + Eino ADK + Gin + SQLite。
3. 只维护一套 ReAct Runtime。
4. Prompt 不是安全边界。
5. Registry 管理定义，Executor 统一执行。
6. Authentication、ACL、Permission、Approval 分阶段决策。
7. 登录 Session、对话 Checkpoint、HITL Checkpoint、Context 和长期 Memory 分层。
8. 所有未知或缺失状态 fail closed。

## 2. 生产组装

入口：`cmd/server/main.go`

```text
Config
  -> SQLite / InMemory Stores
  -> ModelProvider
  -> Eino ChatModel Adapter
  -> TokenCounter + Summarizer
  -> ToolRegistry
  -> ToolExecutor
  -> Skill Specifications
  -> explorer_agent / planner_agent / implementation_agent / test_agent / reviewer_agent / research_agent
  -> Supervisor
  -> Eino Runner + CheckPointStore
  -> Gin + CORS + Recovery + SSE + Web
```

基础 Supervisor 固定路由 6 个专业子 Agent（可并行多实例）。扩展 Skill 只提供提示词和 Tool 规格，不自动变成额外基础子 Agent。

## 3. 分层

```text
Browser
  -> Gin HTTP / SSE
  -> Application Handlers
  -> Agent / Auth / HITL / Context / Memory
  -> Provider / SQLite / MCP Adapters
```

| 层 | 职责 |
|---|---|
| Composition | 选择生产实现、组装 Runner 和 Router |
| HTTP | 认证后的 API、SSE、DTO、恢复入口 |
| Agent | Registry、Executor、ReAct、Supervisor |
| Identity | User、Session、RBAC、AuthContext |
| HITL | InterruptPayload、Decision、Checkpoint |
| Context | Token、裁剪、摘要、信任边界 |
| Memory | 短期和长期 Store |
| Infrastructure | Provider、SQLite、MCP、Audit |

Domain 不反向依赖 HTTP；外部 Adapter 不绕过 Executor。

## 4. Chat 请求

```text
POST /api/v1/chat/send
  -> AuthMiddleware validates Session
  -> UserStore resolves role
  -> owner-scoped thread Load/Create
  -> load history
  -> retrieve user memory as untrusted data
  -> build protected context
  -> summarize/trim
  -> inject ApprovalMode
  -> Supervisor
  -> ReAct subagent
  -> ToolExecutor
  -> SSE
  -> persist messages/checkpoint/status
```

AuthContext 通过 Go `context.Context` 传给 Handler、Agent、Executor 和 Tool，不序列化到模型消息。

## 5. ReAct

```text
model
  -> ToolCall?
     yes -> ToolExecutor -> matching ToolResult -> model
     no  -> final response
```

停止条件：

- 模型给出最终答案；
- 达到 MaxIterations；
- 用户取消；
- deadline；
- Provider/Tool 返回可诊断结果；
- HITL interrupt。

ToolCallID 在 Tool Call、Executor Result 和下一模型轮次之间保持一致。

## 6. Supervisor

```text
supervisor
  -> explorer_agent（×3）
  -> planner_agent（×1）
  -> implementation_agent（×2）
  -> test_agent（×2）
  -> reviewer_agent（×2）
  -> research_agent（×3）
       calculator
  -> research_agent
       weather / web / read-only document adapters
  -> implementation_agent
       file / task / controlled shell
```

约束：

- 每个子 Agent 复用同一 ReAct 构造；
- 子 Tool 集是父级授权集合的子集；
- 子 Agent 不递归持有 AgentTool；
- 子 Agent 使用独立任务上下文；
- 身份、Approval、cancel 和 deadline 传播；
- 所有子 Tool 仍由同一个 Executor 执行。

## 7. ToolRegistry

Registry 保存：

```text
ToolInfo
JSON Schema
raw InvokableTool
ToolMeta
```

职责：

- 注册和查询；
- 重名拒绝；
- 定义完整性校验；
- 稳定排序；
- 向模型导出 Tool Schema；
- 向 Executor 提供安全元数据。

Registry 不执行 Tool，也不做 ACL 或 Approval。

## 8. ToolExecutor

```text
lookup
  -> parse JSON
  -> validate Schema
  -> Tool ACL
  -> PermissionEvaluator
  -> one-shot Approval
  -> timeout/cancel context
  -> raw Tool
  -> output budget
  -> ToolResult normalization
  -> redacted audit
```

未设置显式 `ApprovalMode` 时的安全优先级：

```text
deny > HITLRequired/ask > explicit allow > default deny
```

请求级 `ApprovalMode` 在 Tool ACL 之后覆盖默认 PermissionEvaluator：

| 模式 | Permission 语义 |
|---|---|
| `plan` | 只读允许，修改拒绝 |
| `accept_edits` | 只读允许，修改进入审批 |
| `auto` | Permission 阶段全部允许，但不能绕过 Tool ACL |
| 空值 | 使用 `ToolMeta` 默认策略 |

ChatHandler 将 Web 的 `approval_mode` 注入 context；中断时模式写入 `InterruptPayload`，resume 时恢复。子 Agent 可以配置独立模式，空值表示继承请求级模式。

所有短路阶段保持 raw Tool 执行次数为 0。

## 9. ToolResult

```json
{
  "content": "optional result",
  "error": {
    "code": "stable_code",
    "message": "safe explanation"
  },
  "metadata": {
    "tool": "calculator",
    "phase": "execute",
    "trusted": true
  }
}
```

外部网页、MCP、文件和 Memory 数据标记 `trusted=false`。ToolResult 不包含 bearer、密码、API Key 或完整敏感参数。

## 10. 身份和权限

```text
username/password
  -> bcrypt
  -> SessionStore
  -> AuthMiddleware
  -> AuthContext
  -> role
  -> Tool ACL
```

角色：

- `admin`：管理和受控危险 Tool；
- `visitor`：只读、个人 Memory 和有限查询 Tool。

未知角色拒绝。用户和资源归属由服务端身份决定。

## 11. HITL

```text
Executor returns Ask
  -> save InterruptPayload
  -> compose.Interrupt
  -> save Eino checkpoint
  -> Web approve/reject
  -> conditional decision transition
  -> resume OriginalCaller
  -> interrupted node reruns
  -> consume exact decision once
```

InterruptPayload：

```text
ApprovalID
RunID
OwnerID
UserID
OriginalCaller
ThreadID
InterruptID
ToolCallID
Question
Presentation
ToolName
ToolArgs
Status
Reason
DecisionBy
CreatedAt
ExpiresAt
DecisionAt
ConsumedAt
ApprovalMode
```

`UserID` 只用于兼容旧记录，`OwnerID` 是权威 owner；`ToolArgs` 保存规范化 JSON。`Presentation` 是 Web 安全展示结构，授权仍以 `ToolArgs` 为准。API DTO 不包含 SessionID。approve、reject、replay、expiry、args mismatch 和 owner mismatch 均有确定语义。

## 12. Context

```text
protected system/task state
  + owner-scoped history
  + retrieved memory as quoted untrusted data
  + current user message
  -> token count
  -> summarize old complete groups
  -> retain recent complete groups
  -> final token validation
```

保护：

- system；
- 当前任务目标；
- Tool Call/Result 完整组；
- 当前用户消息；
- 关键状态和决策。

固定上下文本身超过窗口时返回显式错误。

## 13. Memory

| Store | Key | 用途 |
|---|---|---|
| `auth.SessionStore` | SessionID + UserID | 登录身份 |
| `memory.CheckpointStore` | ownerID + threadID | 对话状态 |
| `hitl.CheckpointStore` | runID | HITL 状态 |
| Eino `CheckPointStore` | runID | Runtime interrupt/resume |
| `memory.Service` + `memory.Repository` | tenantID + userID + scope + memory_key | 跨对话偏好、事实、习惯和历史 |

短期 Checkpoint 提供 InMemory/SQLite 实现；长期 Memory 使用版本化 SQLite Repository。两者生命周期和存储边界独立。

## 14. HTTP 与 Web

API：

- auth；
- admin user management；
- chat/thread/context；
- HITL；
- Memory/preferences；
- Tool/Skill；
- Task/Background。

Web：

- Session 使用安全 Cookie；
- CORS 使用明确 allowlist；
- Markdown 先转义；
- SSE 状态按 thread/run 隔离；
- Approval payload 脱敏；
- admin/visitor、HITL、长对话、跨会话 Memory 可现场演示。

## 15. SQLite

当前表：

- users
- sessions
- threads
- approvals
- tasks
- cron_jobs
- hitl_checkpoints
- schema_migrations
- long_term_memories
- memory_candidates
- memory_settings
- memory_sessions
- memory_jobs
- memory_audit_events

当前 Schema 管理：

- 启动时使用 `CREATE TABLE IF NOT EXISTS` 建表；
- `migrateApprovalsTable()` 执行 approvals 主键兼容迁移；
- `schema_migrations` 管理版本化迁移；
- 版本 1 创建长期记忆子系统，版本 2 迁移并删除旧 `memories` 表；
- approvals 的复杂载荷写入 `payload_json`，常用查询和状态字段单独存列。

其他完成态约束：

- WAL；
- 参数绑定；
- owner 复合查询；
- 外键和业务索引；
- 条件状态更新；
- 数据库生成持久化 ID；
- 多表操作使用事务。

## 16. 外部信任

- 文件 Tool 默认 workspace；
- symlink/junction 和敏感路径校验；
- Shell 高权限；`plan` 拒绝、`accept_edits` 或默认 ask 策略审批、`auto` 仍受 Tool ACL 约束；
- WebFetch 校验 DNS/IP、重定向、大小和 cancel；
- MCP 先转 raw Adapter，再经 Registry/Executor；
- 外部内容只作为引用数据。

## 17. Observability

Audit 记录：

```text
timestamp
runID
userID
role
tool
phase
decision/errorCode
duration
```

Audit 不记录：

```text
SessionID
password
API Key
完整敏感参数
外部响应正文
```

## 18. 完成态

完成态同时满足：

- 五个 WPS 模块进入同一生产链；
- 6 个专业子 Agent；
- Tool 统一 Executor；
- HITL 精确、一次性、可恢复；
- Context 不超窗口；
- Memory 严格隔离且可跨会话；
- Web 和 SQLite 满足安全边界；
- 自动化和现场演示均提供验收证据。
