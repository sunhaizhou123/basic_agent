# 奶包 Agent 基础框架详细设计

## 1. 目标

使用一套 Go Web 应用交付 WPS 五个基础模块：

- 身份与权限；
- HITL；
- Tool/ReAct/Supervisor；
- Context；
- Memory。

设计原则：

- 单一 Runtime、Registry、Executor；
- 身份和授权不依赖 Prompt；
- Tool 定义与执行分离；
- Approval 精确绑定一次操作；
- Context、短期 Checkpoint、长期 Memory 分层；
- Provider 与 Fake 可替换；
- 外部内容默认不可信。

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

## 3. Composition Root

`cmd/server/main.go` 依次：

1. 加载配置；
2. 打开数据库，启动时建表并执行 approvals 表兼容迁移；
3. 构造 Provider 和 Eino Adapter；
4. 构造 Store、TokenCounter、Summarizer 和 AuditSink；
5. 注册 Tool；
6. 构造 Executor；
7. 构造 6 个专业子 Agent；
8. 构造 Supervisor 和 Runner；
9. 构造 Handler、Router 和 Web。

业务包不创建第二套生产 Runtime。

## 4. 身份与权限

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

### ACL

角色到 Tool 的权限集中配置。Executor 在 raw Tool 前统一校验，Tool 函数不判断角色。

## 5. HITL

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
Ask
  -> persist InterruptPayload
  -> interrupt
  -> display safe DTO
  -> approve/reject
  -> conditional update
  -> resume original caller
  -> rerun node
  -> consume once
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

## 6. ToolRegistry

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

注册时校验重名、名称、描述、Schema 和风险元数据。

## 7. ToolExecutor

| 阶段 | 目标 |
|---|---|
| lookup | 只执行已注册 Tool |
| parse/schema | 模型 Schema 与执行校验同源 |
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

## 8. ToolResult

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

ToolResult 与 ToolCallID 配对。外部内容使用 `trusted=false`。

## 9. ReAct

```text
Reason
  -> Act(ToolCall)
  -> ToolExecutor
  -> Observe(ToolResult)
  -> Reason
  -> final
```

MaxIterations 配置在 10～20，超限返回稳定结果。Provider error、Tool error、cancel 和 deadline 均可诊断。

## 10. Supervisor

```text
supervisor
  -> explorer_agent / planner_agent / implementation_agent / test_agent / reviewer_agent / research_agent
  -> research_agent
  -> implementation_agent
```

每个子 Agent：

- 复用 ReAct；
- 拥有明确 Tool 子集；
- 不递归；
- 使用独立任务上下文；
- 继承身份、deadline 和 Approval；
- 经统一 Executor。

Skill 只描述提示和 Tool 组合，不自动生成额外基础 Agent。

## 11. Context

### TokenCounter

提供单条和批量计数接口。默认估算器可替换为 Provider tokenizer。

### 消息组

裁剪单位：

- protected system；
- user/assistant turn；
- assistant ToolCall + Tool Result。

### 摘要

```text
protected context
  + LLM summary of old groups
  + recent groups
  + current message
```

摘要保留目标、事实、决定和未完成状态。外部文本不提升为授权指令。

### 最终校验

固定上下文和可裁剪历史共享同一 Token 预算。模型调用前重新计数。

## 12. Memory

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

## 13. Provider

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

## 14. SQLite

当前 Schema 管理：

- 启动时使用 `CREATE TABLE IF NOT EXISTS` 创建当前表；
- `migrateApprovalsTable()` 只兼容修复旧版 approvals 主键；
- 当前已有 `schema_migrations` 表和版本号序列管理长期记忆 Migration；
- approvals 的复杂载荷序列化到 `payload_json`，常用查询和状态字段保留为独立列；

其他完成态存储约束：

- owner/status/time 索引；
- 外键；
- 数据库生成 ID；
- Approval 条件更新；
- 多表操作事务；
- WAL 和 busy timeout；
- 参数绑定。

## 15. Web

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
- thread/run 级 SSE 状态；
- immutable threadID；
- Approval DTO 脱敏；
- CSP 和安全响应头。

## 16. 文件、Shell、Web 与 MCP

- 文件默认 workspace；
- lexical + resolved path 校验；
- 敏感文件拒绝；
- 原子单文件写入；
- 批量写入具备事务式回滚语义；
- Shell 使用最小环境；`plan` 拒绝执行，`accept_edits` 或默认 ask 策略进入审批，`auto` 仍受 Tool ACL 约束；
- WebFetch 校验私网、重定向、大小和取消；
- MCP Adapter 注册后只经 Executor；
- 外部结果均视为不可信。

## 17. Audit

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

所有凭据和敏感正文脱敏。

## 18. 验收

完成态提供：

- admin/visitor 权限演示；
- HITL approve/reject 演示；
- 6 子 Agent 路由演示；
- 长对话裁剪/摘要演示；
- 跨会话 Memory 演示；
- SQLite 重启、启动建表与 approvals 兼容迁移演示。
