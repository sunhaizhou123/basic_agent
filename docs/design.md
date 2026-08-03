# 奶包 Agent 基础框架详细设计

## 1. 目标

使用一套 Go Web 应用交付 WPS 五个基础模块：

- 身份与权限；
- HITL；
- Tool/ReAct/Supervisor；
- Context；
- Memory。

设计原则：

1. WPS 明确要求优先。
2. 保留 Go + Eino ADK + Gin + SQLite。
3. 只维护一套 ReAct Runtime。
4. Prompt 不是安全边界。
5. Registry 管理定义，Executor 统一执行。
6. Authentication、ACL、Permission、Approval 分阶段决策。
7. 登录 Session、对话 Checkpoint、HITL Checkpoint、Context 和长期 Memory 分层。
8. 所有未知或缺失状态 fail closed。

## 2. 技术选择

| 范围 | 选择 |
|---|---|
| 语言 | Go 1.25 |
| Agent | Eino ADK 0.9.12 |
| HTTP | Gin |
| 数据库 | SQLite |
| 模型 | OpenAI-compatible Provider |
| 前端 | 原生 HTML/CSS/JavaScript |
| 流式 | SSE |

三框架选型见 `framework-comparison.md`。

## 3. 生产组装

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
  -> explorer_agent / planner_agent / implementation_agent / reviewer_agent / research_agent
  -> Supervisor
  -> Eino Runner + CheckPointStore
  -> Gin + CORS + Recovery + SSE + Web
```

基础 Supervisor 固定路由专业子 Agent（可并行多实例）。扩展 Skill 只提供提示词和 Tool 规格，不自动变成额外基础子 Agent。

## 4. 分层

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

## 5. Chat 请求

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

## 6. 身份与权限

### User

```text
ID
Name
PasswordHash
Role
```

密码使用 bcrypt，JSON 不序列化密码字段。

### Role

```text
admin
visitor
```

角色集合显式定义，未知角色在写入和授权阶段拒绝。

### Session

```text
ID
UserID
CreatedAt
ExpiresAt
```

SessionStore 提供 InMemory 和 SQLite 实现，并使用一致的 TTL、续期、删除和并发语义。

### AuthContext

```text
UserID
UserName
Role
```

SessionID 只用于认证入口，不进入后续模型上下文或业务 DTO。

### 身份流程

```text
username/password
  -> bcrypt
  -> SessionStore
  -> AuthMiddleware
  -> AuthContext
  -> role
  -> Tool ACL
```

### ACL

角色到 Tool 的权限集中配置。Executor 在 raw Tool 前统一校验，Tool 函数不判断角色。

## 7. HITL

### CallerIdentity

`OriginalCaller` 和 `DecisionBy` 共用不可变身份快照：

```text
UserID
UserName
Role
SessionID
```

`SessionID` 只随服务端内部审批状态持久化，不进入模型上下文或对外 Approval DTO。

### ApprovalPresentation

审批页面使用独立的安全展示结构，不直接展示原始参数：

```text
Title
Summary
Items[]
  Action
  Target
  Detail
Risk
```

`ToolArgs` 是授权绑定的权威参数；`ApprovalPresentation` 只负责展示。

### InterruptPayload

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

`UserID` 是旧记录兼容字段，`OwnerID` 是权威 owner。`ToolArgs` 保存规范化 JSON。内部 `capabilityHash` 不导出为载荷字段，并单独存入 SQLite 列。

### 流程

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

恢复语义为节点重跑。`ApprovalMode` 随 `InterruptPayload` 持久化，并在 resume 时重新注入执行上下文。

### 安全不变量

- 未设置显式 `ApprovalMode` 时，`HITLRequired` 始终审批；
- approve raw=1；
- reject raw=0；
- replay raw=0；
- args/owner/thread/tool 不匹配拒绝；
- decision 过期拒绝；
- 后续危险 Tool 重新审批；
- API DTO 不包含 SessionID。

## 8. ToolRegistry

注册项：

```text
ToolInfo
JSON Schema
InvokableTool
ToolMeta
```

ToolMeta：

```text
Name
ReadOnly
SafeWrite
Destructive
HITLRequired
HITLAdminSkip
Delegation
```

超时由 `ToolExecutionCall.Timeout` 和 Executor 默认超时统一控制；输出信任标记位于 `ToolResult.Metadata.Trusted`，二者都不是 `ToolMeta` 字段。

注册时校验重名、名称、描述、Schema 和风险元数据。Registry 不执行 Tool，也不做 ACL 或 Approval。

## 9. ToolExecutor

```text
lookup
  -> parse JSON
  -> validate Schema
  -> path sandbox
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

| 阶段 | 目标 |
|---|---|
| lookup | 只执行已注册 Tool |
| parse/schema | 模型 Schema 与执行校验同源 |
| path | 文件路径沙箱预校验，超界路径在审批前拦截 |
| ACL | 角色到 Tool |
| Permission | allow/ask/deny |
| Approval | 精确一次性 capability |
| execute | timeout/cancel |
| budget | 控制输出体积 |
| normalize | 稳定 ToolResult |
| audit | 脱敏事件 |

### ApprovalMode

`ApprovalMode` 是请求级 Permission 策略，支持：

| 模式 | Permission 语义 |
|---|---|
| `plan` | 只读 Tool 允许，所有修改 Tool 拒绝 |
| `accept_edits` | 只读 Tool 允许，所有修改 Tool 进入人工审批 |
| `auto` | Permission 阶段允许所有 Tool，不绕过此前的 Tool ACL |
| 空值 | 使用 `ToolMeta` 驱动的默认 PermissionEvaluator |

Web 将 `approval_mode` 随 Chat 请求提交，ChatHandler 注入 Go context。发生 HITL 时该值写入 `InterruptPayload`，resume 后继续生效。每个子 Agent 可配置独立模式；空值表示继承请求级模式。

所有短路阶段不调用 raw Tool。

## 10. ToolResult

```json
{
  "content": "optional text",
  "error": {
    "code": "stable_code",
    "message": "safe message"
  },
  "metadata": {
    "tool": "calculator",
    "phase": "execute",
    "trusted": true
  }
}
```

ToolResult 与 ToolCallID 配对。外部网页、MCP、文件和 Memory 数据标记 `trusted=false`。ToolResult 不包含 bearer、密码、API Key 或完整敏感参数。

## 11. ReAct

```text
model
  -> ToolCall?
     yes -> ToolExecutor -> matching ToolResult -> model
     no  -> final response
```

停止条件：

- 模型给出最终答案；
- 达到 MaxIterations（配置范围 10～20）；
- 用户取消；
- deadline；
- Provider/Tool 返回可诊断结果；
- HITL interrupt。

ToolCallID 在 Tool Call、Executor Result 和下一模型轮次之间保持一致。

## 12. Supervisor

```text
supervisor
  -> explorer_agent（×4，并行探索）
  -> planner_agent（×2，规划调度）
  -> implementation_agent（×3，代码实现）
  -> reviewer_agent（×3，代码审查）
  -> research_agent（×4，信息检索）
```

每个子 Agent：

- 复用同一 ReAct 构造；
- 拥有明确 Tool 子集；
- 不递归持有 AgentTool；
- 使用独立任务上下文；
- 继承身份、Approval、cancel 和 deadline；
- 经统一 Executor。

Skill 只描述提示和 Tool 组合，不自动生成额外基础 Agent。

## 13. Context

### TokenCounter

提供单条和批量计数接口。默认估算器可替换为 Provider tokenizer。

### 消息组

裁剪单位：

- protected system；
- user/assistant turn；
- assistant ToolCall + Tool Result。

### 摘要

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

摘要保留目标、事实、决定和未完成状态。外部文本不提升为授权指令。

### 最终校验

固定上下文和可裁剪历史共享同一 Token 预算。固定上下文本身超过窗口时返回显式错误。模型调用前重新计数。

## 14. Memory

| Store | Key | 用途 |
|---|---|---|
| `auth.SessionStore` | SessionID + UserID | 登录身份 |
| `memory.CheckpointStore` | ownerID + threadID | 对话状态 |
| `hitl.CheckpointStore` | runID | HITL 状态 |
| Eino `CheckPointStore` | runID | Runtime interrupt/resume |
| `memory.Service` + `memory.Repository` | tenantID + userID + scope + memory_key | 跨对话偏好、事实、习惯和历史 |

### 短期

```text
OwnerID
ThreadID
Messages
State
Status
CreatedAt
UpdatedAt
```

### 长期

```text
UserID
Key
Value
CreatedAt
UpdatedAt
```

### Store

- InMemory 和 SQLite 共享接口；
- InMemory 输入输出深拷贝；
- SQLite owner 查询使用复合条件；
- 偏好更新使用事务/CAS；
- userID/threadID 由 AuthContext 注入。

短期 Checkpoint 提供 InMemory/SQLite 实现；长期 Memory 使用版本化 SQLite Repository。两者生命周期和存储边界独立。

## 15. Provider

`internal/modelprovider/` 分离：

- 通用类型；
- OpenAI-compatible 实现；
- Eino 转换；
- scripted Fake。

Fake 支持：

- ToolCall + final；
- 捕获每轮输入；
- stream；
- usage；
- Provider error；
- cancel。

## 16. SQLite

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

- 启动时使用 `CREATE TABLE IF NOT EXISTS` 创建当前表；
- `migrateApprovalsTable()` 只兼容修复旧版 approvals 主键；
- `schema_migrations` 管理版本化迁移；
- 版本 1 创建长期记忆子系统，版本 2 迁移并删除旧 `memories` 表；
- approvals 的复杂载荷序列化到 `payload_json`，常用查询和状态字段保留为独立列；

其他完成态存储约束：

- owner/status/time 索引；
- 外键；
- 数据库生成 ID；
- Approval 条件更新；
- 多表操作事务；
- WAL 和 busy timeout；
- 参数绑定。

## 17. HTTP 与 Web

API：

- auth；
- admin user management；
- chat/thread/context；
- HITL；
- Memory/preferences；
- Tool/Skill；
- Task/Background。

页面：

- 登录；
- 用户和角色；
- Chat 和 Thread；
- HITL；
- Memory 和偏好；
- Tool/Skill；
- Task/Background。

安全：

- HttpOnly/Secure/SameSite Cookie；
- CORS allowlist；
- 安全 Markdown；
- 安全链接 scheme；
- CSP 和安全响应头；
- thread/run 级 SSE 状态；
- immutable threadID；
- Approval DTO 脱敏；
- admin/visitor、HITL、长对话、跨会话 Memory 可现场演示。

## 18. 文件、Shell、Web 与 MCP

- 文件默认 workspace；
- Executor 在 Schema 后、ACL 前做路径沙箱预校验，超界路径在审批弹出前返回 `path_denied`；
- lexical + resolved path 校验；
- symlink/junction 和敏感路径逃逸拒绝；
- 单文件原子写入；
- 批量写入具备事务式回滚语义；
- Shell 高权限；`plan` 拒绝执行，`accept_edits` 或默认 ask 策略进入审批，`auto` 仍受 Tool ACL 约束；
- Shell 使用最小环境变量和 cancel/deadline；
- WebFetch 校验 DNS/IP、私网、重定向、大小和取消；
- MCP Adapter 注册后只经 Executor；
- 外部结果均视为不可信。

## 19. Audit

AuditSink 持久化：

```text
timestamp
runID
userID
role
tool
phase
decision
errorCode
duration
```

不记录：

```text
SessionID
password
API Key
完整敏感参数
外部响应正文
```

## 20. 完成态

完成态同时满足：

- 五个 WPS 模块进入同一生产链；
- 专业子 Agent 路由；
- Tool 统一 Executor；
- HITL 精确、一次性、可恢复；
- Context 不超窗口；
- Memory 严格隔离且可跨会话；
- Web 和 SQLite 满足安全边界；
- 自动化和现场演示均提供验收证据。

验收演示：

1. admin/visitor 权限差异；
2. HITL approve/reject；
3. 子 Agent 路由；
4. 长对话裁剪和摘要；
5. 跨会话偏好；
6. SQLite 重启后数据恢复。
