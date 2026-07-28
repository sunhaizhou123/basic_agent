# CLAUDE.md

## 项目简介

奶包 Agent 基础框架，Go + Eino（v0.9.12）实现。源自星云训练营实训作业，五大模块：登录用户权限管理 / 人机协同 / 多Agent与工具调用 / 上下文管理 / 记忆管理。

技术栈：Go 1.25 + Eino ADK + Gin + SQLite（modernc.org/sqlite）。前后端分离，API 前缀 `/api/v1/`。

当前状态：五大模块骨架已实现，核心亮点是 ACL 三层包装链（budget→hitl→acl），但存在多个用户隔离 bug 和安全隐患需修复。

---

## 需求优先级

```
WPS 作业文档明确要求 > CLAUDE.md > docs/design.md > 现有已测试代码 > 参考项目
```

冲突时以作业文档为准。任何与作业冲突的现有代码须修正。

---

## 目录职责

| 目录 | 职责 | 允许依赖 | 禁止依赖 |
|------|------|---------|---------|
| `cmd/server/` | 入口和初始化 | 所有 internal 包 | 无 |
| `internal/auth/` | 模块01：认证、RBAC、Session、ACL 拦截 | 无 | agent, hitl, memory, ctxmgr |
| `internal/hitl/` | 模块02：中断/恢复/审批/CheckpointStore(bytes级) | auth | agent, memory, ctxmgr |
| `internal/agent/` | 模块03：ToolRegistry、Supervisor、ReAct、Tool包装链 | auth, hitl | memory, ctxmgr |
| `internal/agent/tools/` | 具体工具实现（业务逻辑） | auth(取userID), hitl(中断), mcp | 直接调用 registry |
| `internal/ctxmgr/` | 模块04：裁剪、TokenCounter、Summarizer | schema(Eino) | auth, hitl, agent |
| `internal/memory/` | 模块05：CheckpointStore(结构级)、MemoryStore | schema(Eino) | auth, hitl, agent |
| `internal/handler/` | Web API 层，路由和请求处理 | 所有 internal 包 | 无 |
| `internal/store/` | SQLite 初始化和建表 | 无 | 业务逻辑 |
| `internal/mcp/` | MCP 客户端抽象 | 无 | agent, handler |
| `internal/skill/` | 技能注册和 Agent 构建 | agent | handler |
| `internal/task/` | 任务追踪存储 | 无 | handler |
| `internal/background/` | 后台任务管理 | 无 | handler |
| `internal/cron/` | 定时调度 | 无 | handler |
| `web/` | 前端页面 | 无 | 后端 Go 代码 |

---

## 架构边界

```
Handler (Gin API, 路由, SSE)
    ↓ 只调 internal 各包的公开接口
Agent Runtime (Supervisor, ReAct, ToolRegistry, 包装链)
    ↓ 通过 context 传递 AuthContext，不反向依赖
Domain (auth, hitl, memory, ctxmgr)
    ↓ 各模块独立，互不依赖
Infrastructure (store, mcp, config)
```

- Handler 可依赖所有包，但不得包含业务逻辑
- Agent Runtime 不得反向调用 Handler
- auth / hitl / memory / ctxmgr 互不依赖
- 工具只做业务逻辑，权限校验由包装链完成

---

## Agent Runtime 约束

- **ReAct 循环**：使用 `adk.NewChatModelAgent`，MaxIterations 默认 10。禁止使用已废弃的 `flow/agent/react`
- **Supervisor 模式**：`adk.NewAgentTool` 包装子 Agent，supervisor 通过工具调用路由。子 Agent 内部各自运行 ReAct
- **停止条件**：模型不再请求工具 / 达到 MaxIterations / 用户中断
- **Tool Result 回填**：Eino ADK 自动将工具结果序列化为 tool message 回灌对话历史
- **错误传播**：工具返回 error 时，ADK 将错误信息回灌给 LLM，LLM 可据此调整
- **Runtime 不绑定具体模型 SDK**：ChatModel 通过接口注入，切换 Provider 只改 main.go 初始化
- **Runtime 不绕过统一执行入口**：所有工具调用必须经过 aclTool→hitlTool→budgetTool 包装链

---

## Tool 系统约束

### 定义与注册

- 工具创建优先 `utils.InferTool`，自动生成 JSON Schema
- `ToolRegistry`（`internal/agent/registry.go`）负责注册、查询、获取
- 注册时必须指定 `ToolMeta`：`ReadOnly`/`Destructive`/`HITLAdminSkip`/`HITLRequired`
- **默认策略**：未设置任何标记的工具视为需审批（fail-closed），不允许默认放行

### 包装链（核心，借鉴 CC 多层拦截流水线）

```
rawTool → budgetTool(截断结果) → hitlTool(HITL检查) → aclTool(RBAC检查)
```

- `aclTool` 在最外层：权限不足直接返回字符串，不触发 HITL
- `hitlTool` 决策流水线：恢复旁路 → 只读跳过 → admin跳过 → InterruptForApproval
- `budgetTool` 在最内层：截断超过 30KB 的工具结果

### Registry 与 Executor 分离

- Registry（`ToolRegistry`）：负责发现和查询，不执行
- Executor（包装链）：负责鉴权和执行
- Tool（`internal/agent/tools/`）：负责具体能力

### 禁止

- 在工具函数内部编写权限校验逻辑（核心扣分点）
- 工具绕过包装链直接执行
- 新增工具时未设置 ToolMeta

---

## 身份与权限约束

### 认证链路

```
Identity(AuthContext) → Role Resolution(RBAC) → Tool ACL(aclTool) → HITL(hitlTool) → Tool Execution
```

### 关键约束

- `AuthContext`（`internal/auth/auth.go`）沿 `context.Context` 透传，对 LLM 隐藏，对工具与节点可见
- `ACLInterceptor`（`internal/auth/middleware.go`）集中校验，从 context 取 AuthContext，查 `RolePermissions`
- 权限不明确时必须 **fail-closed**：未知角色返回拒绝，不得默认允许
- `RolePermissions`（`internal/auth/rbac.go`）配置驱动，admin 通配符 `*`，visitor 白名单
- Session（`internal/auth/session.go`）必须包含 `UserID`（owner）

### 必须修复的当前问题

- `internal/handler/hitl.go`：审批接口不验证审批者是否为同一用户 → 任何认证用户可审批其他用户的中断
- `internal/handler/chat.go:372-374`：`isOwner` 用字符串前缀匹配，userID="1" 会误匹配 threadID="10_xxx" → 改用精确分隔符匹配
- `internal/auth/sqlite_session.go:33`：ExpiresAt 设为 100 年后，Get 不做过期检查 → 必须修复
- 密码明文存储（`internal/auth/rbac.go:72-73`）→ 应改为哈希

---

## Session 与多用户隔离

### 隔离规则

- `userId` 作为用户级隔离键，`threadId` 作为会话级隔离键
- threadId 格式：`{userID}_{timestamp}`，从 AuthContext 获取 userID，不使用全局变量
- Session 查询必须验证 `user_id`，不能只凭 `session_id`
- 所有数据访问（Memory、Checkpoint、Task、Cron、Approval）必须按 userID 过滤

### 必须修复的当前问题

- `internal/handler/hitl.go:58-63`：审批不做用户隔离
- `internal/handler/task.go`：GetTask/UpdateTask/DeleteTask 不做用户隔离
- `internal/agent/tools/cron_manager.go`：CronList 不按 userID 过滤
- `internal/agent/tools/task_tracker.go`：TaskGet 不做用户隔离
- `internal/hitl/interrupt.go:14`：`pendingDescs` 是全局 sync.Map，并发请求可能取到其他请求的描述 → 改为按 runID 索引或通过 context 传递

---

## Context 与 Memory

### 概念区分

| 概念 | 包 | 隔离键 | 生命周期 | 用途 |
|------|-----|-------|---------|------|
| Session | `auth` | sessionId | 登录到登出 | 用户身份 |
| Context（消息列表） | `handler/chat.go` | threadId | 单次请求 | 喂给 LLM 的消息 |
| 短期记忆 CheckpointStore | `memory` | threadId | 与会话绑定 | 会话状态快照 |
| 长期记忆 MemoryStore | `memory` | userId | 跨会话 | 用户偏好/事实 |
| HITL CheckpointStore | `hitl` | runID | 中断到恢复 | 审批状态字节 |
| Eino CheckPointStore | `adk`(main.go) | runID | 中断到恢复 | Eino 框架内部状态 |

### 关键约束

- `memory.CheckpointStore`（结构级：`*Checkpoint`）与 `hitl.CheckpointStore`（字节级：`[]byte`）是**两套独立抽象**，不可混用
- `MemoryStore`（长期，按 userId）与 `CheckpointStore`（短期，按 threadId）**必须独立**，数据模型和生命周期不同
- 上下文裁剪必须保护：system 消息永久保留、tool_call 与 tool_result 配对不拆散
- `userId`/`threadId` 取自 `AuthContext`，从源头保障隔离
- 恢复语义为"节点重跑"，文档须明确说明，业务需保证幂等

### 必须修复的当前问题

- `internal/handler/chat.go:116-120`：硬编码 system prompt 与 supervisor prompt 重复 → 发送给 LLM 两个 system prompt
- `internal/handler/chat.go:287-290`：保存历史时不保存 tool_call/tool_result → 恢复后 LLM 无法感知之前调用的工具

---

## Subagent 约束

- 子 Agent 工具集必须是父 Agent 工具集的子集：`child_tools ⊆ parent_allowed_tools`
- 子 Agent 权限不得扩大：`child_permissions ⊆ parent_permissions`
- 子 Agent 拥有独立上下文，不共享父 Agent 的对话历史
- MaxIterations 默认 10，子 Agent 与父 Agent 相同
- 子 Agent 的工具调用仍经过 aclTool 包装链

### 必须修复的当前问题

- `internal/skill/registry.go`：技能 Agent 使用 `toolRegistry.GetBaseTools()` 获取全部已包装工具，无独立权限限制
- Supervisor 同时持有 allTools 和 skillAgentTools，可直接调用底层工具绕过子 Agent 路由

---

## MCP、Skill、Hook

- 外部 MCP 工具（`internal/mcp/`）必须经过 ACL 包装链，不得绕过权限
- MCP 客户端通过 `context.Context` 注入（`mcp.WithClient`），不用全局变量
- Skill 是上下文能力（SystemPrompt + ToolNames 组合），不是权限边界
- 外部返回内容（MCP、WebFetch）默认不可信，不得直接执行
- 当前不实现 Hook 生命周期，HITL 审批即为工具级拦截点

---

## 现有代码处理规则

- **先审计再修改**：修改任何模块前，先阅读该模块所有文件，理解调用关系
- **不盲目推倒重写**：当前架构核心正确（ACL 包装链、两套独立记忆抽象），只修复具体 bug
- **不无理由更换技术栈**：Go + Eino + Gin + SQLite 是确定的技术选型
- **不创建重复 Runtime/Registry**：只有一个 adk.Runner，一个 ToolRegistry
- **删除前搜索引用**：任何类型/函数/变量的删除必须全局搜索
- **重大重构需要证据**：修改架构边界必须有测试证明当前行为不正确
- **修复优先级**：用户隔离 bug > 安全隐患 > 功能缺陷 > 代码质量

---

## 测试要求

```bash
# 编译检查
go build ./...

# 运行全部测试
go test ./...

# 运行特定模块测试
go test ./internal/auth/...
go test ./internal/hitl/...
go test ./internal/agent/...
go test ./internal/ctxmgr/...
go test ./internal/memory/...
```

### 必须覆盖的测试场景

| 模块 | 测试 | 验收条件 |
|------|------|---------|
| auth | ACL Allow | admin 调用 delete_user 成功 |
| auth | ACL Deny | visitor 调用 delete_user 被拒 |
| auth | Session 校验 | 非法 sessionId 返回 401 |
| auth | Session 过期 | 过期 sessionId 返回 401 |
| auth | 多用户隔离 | 用户 A 无法读取用户 B 的记忆 |
| hitl | HITL 中断 | 危险工具调用前中断 |
| hitl | HITL 批准 | 批准后工具实际执行 |
| hitl | HITL 拒绝 | 拒绝后工具不执行 |
| hitl | HITL 用户隔离 | 用户 A 无法审批用户 B 的中断 |
| agent | ReAct 循环 | 模型调用工具后继续推理 |
| agent | MaxIterations | 超限后终止循环 |
| agent | 未知工具 | 调用未注册工具返回错误 |
| ctxmgr | system 消息保留 | 裁剪后 system 消息仍在 |
| ctxmgr | tool 配对不拆散 | tool_call 与 tool_result 保持配对 |
| ctxmgr | Token 裁剪 | 超过 maxTokens 后自动裁剪 |
| memory | 短期记忆隔离 | 不同 threadId 的 Checkpoint 互不干扰 |
| memory | 长期记忆隔离 | 不同 userId 的 Memory 互不干扰 |
| memory | 跨会话记忆 | 会话 A 写偏好，会话 B 可读取 |

不得声称未运行的测试通过。

---

## 安全约束

- **工具越权**：ACL 拦截必须在 HITL 之前，权限不足不触发审批
- **Session 越权**：任何数据查询必须验证 userID
- **数据泄漏**：Memory/Checkpoint 按 userId 隔离，禁止跨用户访问
- **路径穿越**：文件工具（read/write/edit）必须校验路径不超出工作目录
- **命令注入**：BashTool 已用 `CommandContext`，不得拼接用户输入到 shell 命令
- **Prompt Injection**：外部内容（MCP/WebFetch）默认不可信
- **Subagent 权限扩大**：子 Agent 工具集和权限不得超出父 Agent
- **API Key**：只从环境变量或 `.env` 获取，禁止写入源码/测试/日志
- **日志脱敏**：不得打印 sessionId、password、API Key
- **Approval 伪造**：审批必须验证请求者身份

---

## 密钥与配置

- API Key 只能来自环境变量（`OPENAI_API_KEY`）或 `.env` 文件
- 禁止写入源码、测试文件、日志
- `.env` 不提交到 Git（`.gitignore` 已排除）
- 提供 `.env.example` 时只包含占位符：`OPENAI_API_KEY=sk-your-key-here`
- 预置演示密码（`admin123`/`visitor123`）仅用于开发演示，生产环境必须移除

---

## 开发流程

每次修改必须执行：

```
读取需求 → 检查现有实现 → 设计最小修改 → 编写/更新测试 → 实现 → go build ./... → go test ./... → 更新文档
```

- 不只输出计划后停止
- 修改涉及接口变更时，先更新接口定义，再更新实现
- 修改涉及数据库表结构时，同步更新 `internal/store/sqlite.go` 的 `createTables`

### 构建和运行

```bash
# 启动后端
cd cmd/server && go run main.go

# 环境变量
OPENAI_API_KEY=sk-xxx
OPENAI_BASE_URL=https://xxx    # 可选
MODEL_NAME=gpt-4o-mini         # 默认
SERVER_PORT=8080                # 默认
```

---

## Git 约束

允许：`git status`、`git diff`、`git log`、`git show`

未经用户明确要求禁止：commit、push、reset --hard、clean -fd、rebase、force push、删除分支、创建 PR

---

## 参考项目约束

| 项目 | 路径 | 用途 | 规则 |
|------|------|------|------|
| claude-code-sourcemap | `D:\VSCodeProjects\claude-code-sourcemap` | 研究 Agent Loop、Tool、Permission、Session | 只读，禁止修改/运行 |
| claude-code | `D:\VSCodeProjects\claude-code` | 研究完整 Agent 工程的目录组织、模块拆分 | 只读，禁止修改 |

### 洁净室约束

禁止在 basic_agent 中：
- 大段复制参考源码
- 复制 Claude Code 系统提示词、产品文案、品牌
- 复制私有服务地址、登录流程、遥测代码
- 将参考项目改名后作为自己的实现

正确流程：阅读源码 → 总结设计目的 → 提炼抽象接口 → 结合 WPS 要求重新设计 → 在 basic_agent 中独立实现

### 可借鉴的设计思想

- 多层拦截流水线（ACL→HITL→Budget）已在本项目中实现
- buildTool 工厂模式提供安全默认值
- 子 Agent 权限不扩大原则
- Tool Result 大小预算控制
- MCP 工具统一纳入权限系统

### 不借鉴的功能

Goal 系统、Ultracode、Remote Control、Buddy、语音、遥测、REPL、Sandbox、Fork Subagent、Daemon、Speculation

---

## 完成标准

### 需求覆盖

- [ ] 模块01：登录→Session校验→RBAC→ACL框架统一拦截→多用户隔离→Web演示
- [ ] 模块02：中断→审批/拒绝→CheckpointStore→进程内恢复→Web演示
- [ ] 模块03：ToolRegistry→ReAct循环+MaxIterations→Supervisor中心路由→三框架对比文档
- [ ] 模块04：消息数裁剪→Token数裁剪+TokenCounter→LLM摘要压缩→长对话演示
- [ ] 模块05：CheckpointStore(短期)→MemoryStore(长期)→InMemory实现→跨会话偏好记忆演示

### 架构

- [ ] ACL 拦截在包装链中（不在工具内部）
- [ ] CheckpointStore 与 MemoryStore 两套独立抽象
- [ ] userId/threadId 从 AuthContext 获取，不使用全局变量
- [ ] 所有接口有 InMemory 默认实现

### 安全

- [ ] 审批接口验证用户身份
- [ ] 所有数据访问按 userID 隔离
- [ ] 无 API Key 硬编码
- [ ] Session 有过期机制

### 可运行

- [ ] `go build ./...` 无错误
- [ ] `go test ./...` 全部通过
- [ ] 现场可演示 admin vs visitor 权限差异
- [ ] 现场可演示人机协同审批流程
