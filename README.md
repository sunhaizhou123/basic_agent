# 奶包 Agent 基础框架

基于 Go、Eino ADK、Gin 和 SQLite 的多用户 Agent Web 框架，对应《星云训练营-实训作业-基础部分》的五个模块：

1. 登录用户权限管理；
2. Web 人机协同（HITL）；
3. Tool、ReAct 与 Supervisor 多 Agent；
4. 上下文窗口管理；
5. 短期与长期记忆。

本文描述项目完成后的目标能力和使用方式。

## 技术栈

- Go 1.25
- Eino / Eino ADK 0.9.12
- Gin
- SQLite（`modernc.org/sqlite`）
- bcrypt
- OpenAI-compatible Model Provider
- 原生 HTML、CSS、JavaScript
- SSE 流式响应

前端无需 Node.js 或额外构建工具。

## 快速开始

### 1. 配置

在 PowerShell 中：

```powershell
Copy-Item .env.example .env
```

配置示例：

```dotenv
OPENAI_API_KEY=replace-with-your-key
OPENAI_BASE_URL=
MODEL_NAME=gpt-4o-mini
MODEL_CONTEXT_WINDOW=200000
SERVER_PORT=8080
DB_PATH=./data/agent.db
CONTEXT_TRIM_MODE=hybrid
CONTEXT_SUMMARY_ENABLED=true
CONTEXT_TOKEN_COUNTER_MODE=auto
LOG_LEVEL=info
CORS_ALLOWED_ORIGINS=http://localhost:8080,http://127.0.0.1:8080
ALLOWED_DIR=D:/VSCodeProjects/basic_agent
```

密钥只保存在环境变量或 `.env` 中，不进入源码、日志、ToolResult 或模型消息。

### 2. 启动

从仓库根目录执行：

```powershell
go run ./cmd/server
```

浏览器访问 <http://localhost:8080>。

### 3. 演示

使用本地演示用户分别验证：

- admin 能使用管理类和受控危险 Tool；
- visitor 只能使用白名单 Tool；
- 无权限调用由统一 ACL 拒绝并回灌模型；
- `accept_edits` 或默认 ask 策略下，危险操作在 Web 页面中等待人工批准或拒绝。

生产环境不得保留固定演示密码。

## 完成态架构

```text
Config
  -> SQLite / InMemory Stores
  -> ModelProvider + Eino Adapter
  -> ToolRegistry
  -> ToolExecutor
  -> explorer_agent / planner_agent / implementation_agent / test_agent / reviewer_agent / research_agent
  -> Supervisor
  -> Eino Runner
  -> Gin / SSE / Web
```

基础运行链固定使用 3 个专业子 Agent，符合 WPS“2～3 个子 Agent”的要求。Skill 作为上下文规格存在，不自动扩大基础 Supervisor 的 Agent 数量或权限。

## 目录结构

```text
cmd/server/                 服务入口与生产依赖组装
internal/
  agent/                    Registry、Executor、ToolResult、ReAct、Supervisor
  agent/tools/              文件、Shell、Web、用户、会话和任务 Tool
  auth/                     User、bcrypt、Session、RBAC、认证中间件
  background/               后台任务管理
  config/                   环境变量与 .env 配置
  cron/                     Cron 存储和调度
  ctxmgr/                   消息/Token 裁剪、TokenCounter、LLM 摘要
  handler/                  Gin API、SSE、HITL 恢复、上下文组装
  hitl/                     Interrupt、Approval、Checkpoint
  mcp/                      MCP Client 与 Tool Adapter
  memory/                   短期 CheckpointStore、统一长期记忆 Service/Repository
  modelprovider/            Provider 接口、OpenAI Adapter、Fake Provider
  skill/                    Skill 规格
  store/                    SQLite Schema 初始化与 approvals 兼容迁移
  task/                     Task Store
web/                        原生 Web 页面和静态资源
docs/                       需求、架构、设计、计划与验收材料
```

## 五个模块

| 模块 | 完成态能力 |
|---|---|
| 身份与权限 | 登录、Session、RBAC、统一 Tool ACL、user/thread 隔离、Web 用户管理 |
| HITL | interrupt/resume、精确 Approval capability、批准/拒绝、CheckpointStore、Web 审批 |
| Tool 与多 Agent | ToolRegistry、ToolExecutor、ToolResult、ReAct、MaxIterations、3 个专业子 Agent |
| Context | 消息数/Token 裁剪、system 保留、Tool 配对、TokenCounter、LLM 摘要 |
| Memory | CheckpointStore 与统一长期记忆 Service/Repository、SQLite 持久化、跨会话偏好、严格隔离 |

## Tool 执行链

所有内置、MCP、Supervisor direct 和子 Agent Tool 统一经过：

```text
lookup
  -> JSON / Schema validation
  -> Tool ACL
  -> Permission
  -> Approval
  -> execute with timeout
  -> output budget
  -> ToolResult normalize
  -> redacted audit
```

安全语义：

- 未知身份、角色、Tool、Schema 或决策一律拒绝；
- ACL 先于 Approval；
- 未设置显式 `ApprovalMode` 时，`HITLRequired` 进入审批；
- `ApprovalMode` 在 ACL 后生效：`plan` 只读、`accept_edits` 审批修改、`auto` 放行 Permission；
- ApprovalMode 跨 HITL resume 保持，子 Agent 可继承请求模式或独立配置；
- Approval 绑定一次精确的 run、owner、thread、tool 和 canonical args；
- ToolResult 保留 ToolCallID 并在下一轮模型调用前回填；
- 网页、MCP、文件和 Memory 内容默认不可信。

## 多 Agent

```text
supervisor
  -> explorer_agent / planner_agent / implementation_agent
  -> research_agent
  -> test_agent / reviewer_agent / research_agent
```

- 每个子 Agent 使用同一套 ReAct Runtime；
- 子 Agent Tool 是父级允许集合的显式子集；
- 子 Agent 不递归生成 Agent；
- 所有 Tool 调用继续经过 ToolExecutor；
- cancel、deadline、身份和 Approval 约束沿委派传播。

## HITL

Permission 返回 Ask 时的危险操作流程：

```text
Tool Call
  -> Executor decides Ask
  -> save pending operation
  -> interrupt
  -> Web approve/reject
  -> resume original caller
  -> interrupted node reruns
  -> consume exact decision once
```

恢复语义为“节点重跑”。批准后 Tool 至多执行一次；拒绝后 Tool 不执行；第二个危险操作重新审批。

## Context 与 Memory

Context 管理保证：

- system 消息保留；
- Tool Call/Result 完整配对；
- 最近完整消息组保留；
- 固定上下文和历史共同计入 Token 预算；
- 超过阈值时使用 LLM 摘要旧消息；
- 最终模型输入不超过配置窗口。

所有 Supervisor、子 Agent 和 ReAct 内部轮次都通过统一模型中间层处理；
`Checkpoint.Messages` 始终保存完整原历史，滚动摘要单独保存在
`Checkpoint.State`。可执行 `go run ./cmd/contextdemo` 运行无需 API Key 的
120 轮长对话演示。完整配置、算法和限制见
[上下文窗口子系统设计](docs/context-management.md)。

Memory 分层：

| 类型 | 隔离键 | 生命周期 |
|---|---|---|
| 登录 Session | SessionID + UserID | 登录到过期/登出 |
| 短期 Checkpoint | ownerID + threadID | 单次对话 |
| HITL Checkpoint | runID + operation binding | 中断到恢复 |
| 长期 Memory | tenant + user | 跨所有对话的用户偏好，按策略替代或删除 |

长期记忆只保存稳定的用户偏好，由独立的候选提取、敏感过滤、整合和检索阶段组成；
每次请求只注入一个受 Token 预算约束的 system 数据块，不写回普通消息历史。完整流程、配置、表结构
和管理 API 见[长期记忆子系统](docs/long-term-memory.md)。

## 主要 API

所有业务 API 使用 `/api/v1` 前缀。

| 范围 | API |
|---|---|
| 认证 | login、register、logout、me |
| 用户 | list、create、update role |
| Chat | send、history、thread CRUD、context |
| HITL | pending、approve、reject、status |
| Memory | list/show/patch/delete、extract、consolidate、settings、cleanup |
| Tool/Skill | list |
| Task/Background | CRUD、status、stop |

Chat 使用 SSE。审批和状态响应只返回脱敏业务字段，不返回 bearer Session。

## 安全设计

- Session 使用 HttpOnly、Secure、SameSite Cookie 或等价的短期安全传递机制；
- 所有 owner 查询同时校验资源 ID 和 userID；
- 文件 Tool 默认限制在 workspace；
- Shell 始终属于高权限；`plan` 拒绝、`accept_edits` 或默认 ask 策略审批、`auto` 仍受 ACL；
- WebFetch 对 DNS/IP、重定向、大小和取消做统一限制；
- SQLite 启动时建表，并对旧 approvals 表执行主键兼容迁移；当前没有版本追踪表；
- Tool 审计只记录脱敏事件；
- 多线程 SSE 渲染状态按 thread/run 隔离。

## 文档

- [WPS 需求分析](docs/requirements-analysis.md)
- [需求矩阵](docs/requirements-matrix.md)
- [目标架构](docs/architecture.md)
- [详细设计](docs/design.md)
- [上下文窗口子系统设计](docs/context-management.md)
- [长期记忆子系统](docs/long-term-memory.md)
- [完成态审计基准](docs/current-state-audit.md)
- [目标能力基线](docs/gap-analysis.md)
- [实施计划](docs/implementation-plan.md)
- [三框架对比](docs/framework-comparison.md)
- [参考项目研究](docs/reference-projects.md)
- [目标验收报告](docs/acceptance-report.md)
