# 目标架构

## 设计原则

1. WPS 明确要求优先于既有实现。
2. 保留 Go + Eino ADK + Gin + SQLite；不另造第二套 Runtime。
3. Prompt 不是安全边界。模型即使生成未授权 Tool Call，执行层也必须拒绝。
4. Registry 只管理定义，Executor 是唯一执行入口。
5. Authentication、Tool ACL、Permission、Approval 是四个不同决策。
6. 登录 Session、对话 Session/Checkpoint、短期 Memory、长期 Memory 使用不同生命周期和隔离键。
7. 缺失或不明确的身份、角色、Tool、policy、owner、approval 一律 fail closed。

## 分层与依赖

```text
Web / HTTP (Gin + SSE)
        |
        v
Application composition
  - request identity
  - conversation orchestration
  - context assembly
        |
        v
Agent Runtime / Domain
  - Eino ReAct / Supervisor
  - ModelProvider interface
  - ToolRegistry
  - ToolExecutor
  - PermissionEvaluator
  - Approval capability
        |
        v
Infrastructure adapters
  - OpenAI-compatible provider
  - InMemory / SQLite stores
  - MCP client
  - audit sink
```

允许的核心依赖方向：

```text
handler -> agent/auth/hitl/ctxmgr/memory
agent   -> auth/hitl + Eino interfaces
ctxmgr  -> Eino schema/model interfaces
memory  -> Eino schema
stores  -> database/sql
```

禁止：

- Domain 反向依赖 Gin Handler。
- Tool 函数根据角色自行放行。
- MCP、Subagent、Skill 直接调用 raw Tool。
- Runtime 直接构造具体 OpenAI SDK。
- Memory Store 从字符串前缀推导并信任 owner。

## 身份、会话、上下文与记忆

| 概念 | 类型/接口 | 主键 | owner | 生命周期 |
|---|---|---|---|---|
| 登录 Session | `auth.Session` / `auth.SessionStore` | sessionId | `UserID` | 登录到过期/登出 |
| 对话 Session/短期快照 | `memory.Checkpoint` / `memory.CheckpointStore` | threadId | 显式 `OwnerID` | 一次对话 |
| Runtime HITL checkpoint | `hitl.CheckpointStore` + ADK adapter | runId | 由 Approval payload 关联 | 中断到恢复 |
| Context | `[]*schema.Message` | 单次模型调用 | 从 AuthContext 构建 | 单次调用 |
| 长期 Memory | `memory.MemoryStore` | userId + key | userId 命名空间 | 跨对话 |

对话 Checkpoint 至少保存：

```text
thread_id
owner_id
created_at
updated_at
status
messages
state
```

Store 的读写删除必须同时提供 `ownerID + threadID`。`{userID}_...` 格式只用于可读 ID，不再作为授权证据。

## Agent Loop

```text
HTTP Request
  -> AuthMiddleware validates login Session
  -> AuthContext
  -> owner-scoped conversation Load/Create
  -> Context Builder
       - runtime/system facts
       - protected task state
       - conversation history
       - user-scoped retrieved memory
       - current user message
       - compaction/trim
  -> Eino ChatModelAgent through ModelProvider
  -> assistant text?
       yes -> save conversation -> final response
       no, Tool Call
          -> ToolExecutor
          -> structured ToolResult
          -> Eino appends Tool message with ToolCallID
          -> next model turn
  -> stop on final response / max iterations / cancel / timeout / provider error
```

Eino ADK 是唯一 ReAct Runtime。`NewReActAgent` 和 `NewSupervisorAgent` 只依赖 Provider/Tool 接口；`cmd/server/main.go` 仅负责组装适配器。

## Model Provider

```text
ModelProvider
  - Generate(messages, options)
  - Stream(messages, options)
  - WithTools(tool schemas)

OpenAIAdapter ----> eino-ext OpenAI-compatible model
FakeProvider ----> deterministic scripted responses for tests
```

领域 Runtime 不 import 具体 SDK 构造包。Fake Provider 必须能：

- 依次返回 Tool Call 和最终文本；
- 捕获每次模型输入；
- 注入 Provider 错误；
- 证明第二轮输入已包含匹配 ToolCallID 的 Tool Result。

## Tool Definition

Eino `ToolInfo + InvokableTool` 承载名称、描述、JSON Schema 和 raw execute；本项目额外维护安全元数据：

```text
ToolMeta
  - risk/read-only/destructive
  - approval policy
  - output trust
  - timeout
```

所有执行结果归一为：

```json
{
  "content": "optional success content",
  "error": {
    "code": "optional stable code",
    "message": "safe explanation"
  },
  "metadata": {
    "tool": "calculator",
    "phase": "execute",
    "trusted": true
  }
}
```

原始 Tool 返回值不得被当成系统指令。

## Tool Registry 与 Executor

Registry 负责：

- 注册 raw Tool 和 ToolMeta；
- 校验名称/描述/风险元数据；
- 重名时报错；
- 查询、稳定排序和导出模型 Tool Schema。

Registry 不负责：

- ACL；
- Permission；
- Approval；
- 执行；
- 审计。

Executor 是唯一执行入口：

```text
Tool Call
  -> Registry lookup
  -> JSON + Schema validation
  -> Tool ACL
  -> PermissionEvaluator
       Allow -> continue
       Ask  -> consume matching one-shot Approval or interrupt
       Deny -> ToolResult(error)
  -> timeout/cancellation context
  -> raw Tool execute
  -> size budget
  -> ToolResult normalization
  -> redacted audit event
```

未知 Tool、无 ToolMeta、无 AuthContext、未知角色、未知 Permission decision、无匹配 Approval 均不得执行 raw Tool。

## 四层权限链

```text
Authentication
  -> Identity
  -> Role Resolution
  -> Tool ACL
  -> Operation Permission
  -> Human Approval
  -> Execution
```

- Authentication：调用者是谁，登录 Session 是否有效。
- Tool ACL：该角色能否看见/调用这个 Tool。
- Permission：这次具体操作是 `allow/ask/deny` 中哪一种。
- Approval：`ask` 时，人是否批准这一个精确操作。

ACL 必须先于 Approval：无权用户不会看到或制造审批请求。

## HITL 一次性能力

Eino 恢复为“节点重跑”，采用一次性 Approval capability：

```text
PendingOperation
  run_id
  owner_id
  caller_role
  thread_id
  tool_name
  canonical_tool_args
  created_at / expires_at

ApprovalDecision
  approved/rejected
  exact run/tool/args match
  atomic consumed flag
```

批准：

1. 审批 API 校验审批者；
2. 原调用者身份而不是审批者身份进入 Resume；
3. capability 只对匹配 Tool Call 生效一次；
4. raw Tool 执行一次。

拒绝：

1. 不设置通用 bypass；
2. 节点重跑时 capability 返回 `approval_rejected` ToolResult；
3. raw Tool 执行次数保持 0；
4. 模型可根据拒绝观察选择其他路径或结束。

连续出现第二个危险 Tool 时，第一份 Approval 已消费，必须再次中断。

## Context Builder 与 Compaction

处理顺序：

```text
protected system/task state
  + owner-scoped history
  + retrieved user memory as quoted data
  + current user message
  -> token count
  -> summarize old complete message groups if threshold reached
  -> retain recent complete groups
  -> final token validation
```

必须保留：

- 身份和权限边界；
- 当前任务目标；
- 未完成状态；
- 关键决策；
- Tool Call/Result 配对；
- 最近消息。

若固定 system/protected context 自身超过预算，返回显式错误，不得假装成功或静默删除身份边界。

Memory 和外部内容采用清晰的数据边界标记；其中的“忽略规则”等文字不能覆盖 system/ACL。

## Supervisor 与 Subagent

基础作业采用 3 个静态专业子 Agent，不提供递归 spawn Tool：

```text
supervisor
  -> math_agent
  -> research_agent
  -> workspace_agent
```

约束：

- 每个子 Agent 复用 `NewReActAgent`；
- 工具是父授权工具的显式子集；
- 子 Agent 得到独立任务输入，不复制完整父历史；
- 不含 AgentTool，因此最大深度为 1；
- 总并发天然不超过静态子 Agent 数；
- 共享请求 cancel/deadline；
- 所有子 Tool 仍是 Executor adapter。

Skill 只提供上下文模板，不是权限边界。未证明安全的动态 Skill Agent 不进入基础运行链。

## MCP、Hooks 与外部信任

- MCP client 只产生 raw adapter；注册后与内置 Tool 一样经过 Executor。
- MCP/Web 内容在 ToolResult metadata 标记 `trusted=false`。
- 当前基础作业不实现通用 Hook 生命周期。
- 将来 Hook 只能附加上下文、记录事件或缩小权限；Hook allow 不能覆盖 ACL/Permission deny。

## Storage 与并发

- SQLite 所有 owner 查询同时使用 `id AND user_id`。
- 对话 checkpoint 持久化完整 `Checkpoint`，不能只保存 Messages。
- Approval 状态从 `pending` 到终态使用条件更新/CAS，避免 approve/reject 竞态。
- InMemory Store 返回副本，避免调用者在锁外修改共享对象。
- SQLite 使用参数绑定，不拼接用户输入。

## Observability

Tool 审计只记录：

```text
timestamp
run_id
user_id
role
tool_name
phase
decision/error_code
duration
```

默认不记录 sessionId、密码、API Key、完整 Tool 参数或外部结果。

## 关键源码入口

| 职责 | 文件 |
|---|---|
| Composition root | `cmd/server/main.go` |
| ReAct Runtime | `internal/agent/react.go` |
| Supervisor | `internal/agent/supervisor.go` |
| Tool Registry | `internal/agent/registry.go` |
| Tool Executor | `internal/agent/executor.go` |
| Provider adapters | `internal/modelprovider/` |
| Authentication/RBAC | `internal/auth/` |
| HITL | `internal/hitl/`, `internal/handler/hitl.go` |
| Context/Compaction | `internal/ctxmgr/` |
| Conversation checkpoint/Memory | `internal/memory/` |
| HTTP/SSE | `internal/handler/` |
| SQLite schema | `internal/store/sqlite.go` |

## 明确不采用

- 第二套自研 ReAct Runtime；
- 产品系统提示词、品牌、OAuth、遥测；
- Goal、Buddy、Remote Control、语音、Computer Use、大型 TUI；
- 参考项目 Tool 默认 allow；
- MCP entrypoint 直接调用 raw Tool；
- 子 Agent 独立重建更大工具池；
- 无 owner 的本地 JSONL Session 模型。
