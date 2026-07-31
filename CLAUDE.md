# CLAUDE.md

## 项目与需求

本仓库使用 Go 1.25、Eino ADK 0.9.12、Gin、SQLite 和原生 Web 实现通用 Agent 基础框架。

需求优先级：

```text
WPS《星云训练营-实训作业-基础部分》
  > 用户当前明确要求
  > CLAUDE.md
  > docs 设计文档
  > 参考项目
```

WPS 五个模块：

1. 身份、Session、RBAC、Tool ACL、多用户隔离和 Web；
2. HITL interrupt/resume、CheckpointStore、批准/拒绝和 Web；
3. Tool/ToolRegistry/ToolResult、ReAct、MaxIterations、Supervisor 2～3 个子 Agent；
4. 消息数/Token 裁剪、system 保留、Tool 配对、TokenCounter、LLM 摘要；
5. 短期 CheckpointStore、统一长期记忆 Service/Repository、跨会话偏好和隔离。

## 完成态架构

```text
Config / Stores / Provider
  -> ToolRegistry
  -> ToolExecutor
  -> 6 专业子 Agent（可并行多实例）
  -> Supervisor
  -> Eino Runner
  -> Gin / SSE / Web
```

核心约束：

- 一套生产 Runner；
- 一个 ToolRegistry；
- 一个 ToolExecutor；
- 6 个专业子 Agent；
- Skill 不扩大基础 Agent 数量或权限；
- 所有 Tool 统一经过 Executor。

## 目录职责

| 目录 | 职责 |
|---|---|
| `cmd/server/` | composition root、Runner、Gin、静态资源 |
| `internal/agent/` | Registry、Executor、ToolResult、ReAct、Supervisor |
| `internal/agent/tools/` | 具体 Tool 能力 |
| `internal/auth/` | User、bcrypt、Session、RBAC、认证 |
| `internal/hitl/` | Interrupt、Approval、Checkpoint |
| `internal/ctxmgr/` | TokenCounter、裁剪、摘要 |
| `internal/memory/` | 短期 Checkpoint、长期 Memory |
| `internal/modelprovider/` | Provider、OpenAI Adapter、Fake |
| `internal/handler/` | HTTP/SSE、上下文、恢复流程 |
| `internal/store/` | SQLite Schema 初始化、approvals 兼容迁移 |
| `internal/mcp/` | MCP Client 与 Tool Adapter |
| `internal/skill/` | Skill 规格 |
| `internal/task/` | Task Store |
| `internal/cron/` | Cron Store 与 Scheduler |
| `internal/background/` | 后台任务 |
| `web/` | 原生前端 |

Domain 不反向依赖 Gin Handler；MCP、Skill 和子 Agent 不直接调用 raw Tool。

## 身份与授权

```text
Authentication
  -> AuthContext
  -> Role Resolution
  -> Tool ACL
  -> Operation Permission
  -> Human Approval
  -> Execution
```

必须遵守：

- 未知身份、Session、角色、Tool、Schema、Permission 或 Approval 一律拒绝；
- ACL 先于 Approval；
- Tool 内不编写角色 ACL；
- owner 查询同时包含资源 ID 和 userID；
- threadID 不是独立授权证据；
- 身份对 Tool/节点可见，对模型隐藏；
- SessionID、密码和 API Key 不进入模型消息、ToolResult、API JSON、日志或 DOM；
- Approval 绑定 run、owner、thread、tool、canonical args、expiry，并只消费一次；
- Resume 恢复原调用者身份，审批者只产生 decision。

## ToolRegistry 与 ToolExecutor

Registry 负责：

- ToolInfo；
- JSON Schema；
- raw Tool；
- ToolMeta；
- 重名和定义完整性校验；
- 稳定列表。

Executor 负责：

```text
lookup
  -> parse/schema
  -> ACL
  -> Permission
  -> Approval
  -> timeout/cancel
  -> raw Tool
  -> output budget
  -> ToolResult
  -> audit
```

约束：

- 未设置显式 `ApprovalMode` 时，`HITLRequired` 进入审批；
- `ApprovalMode` 在 ACL 之后生效：`plan` 拒绝修改、`accept_edits` 审批修改、`auto` 放行 Permission；
- ApprovalMode 随 HITL 状态恢复，子 Agent 可继承请求模式或使用独立模式；
- 所有失败路径 raw Tool 执行次数为 0；
- ToolResult 使用稳定 code、message、metadata；
- 外部结果标记 `trusted=false`；
- AuditSink 记录脱敏安全事件；
- 内置、MCP、direct 和子 Agent Tool 使用同一 Executor adapter。

## ReAct 与 Supervisor

- 使用 Eino ADK ChatModelAgent；
- Tool Result 保留 ToolCallID；
- Tool Result 在下一模型轮次前回填；
- MaxIterations 产生稳定终止结果；
- cancel/deadline 贯穿 Provider、Agent 和 Tool；
- Supervisor 路由 explorer/planner/implementation/test/reviewer/research 六个专业子 Agent；
- 子 Agent Tool 是父允许集合的显式子集；
- 子 Agent 不含递归 AgentTool；
- 子 Agent 使用独立任务上下文；
- 同类型子 Agent 可创建多个实例并行运行（如 explorer_agent_1/2/3）。

目标拓扑：

```text
supervisor
  -> explorer_agent（×3，并行探索）
  -> planner_agent（×1，规划调度）
  -> implementation_agent（×2，代码实现）
  -> test_agent（×2，测试验证）
  -> reviewer_agent（×2，代码审查）
  -> research_agent（×3，信息检索）
```

## HITL

Eino 恢复语义为“节点重跑”：

- approve：精确 capability 消费一次，raw Tool 执行一次；
- reject：返回拒绝 ToolResult，raw Tool 执行 0 次；
- replay、过期、参数或 owner 不匹配：拒绝；
- 第二个危险 Tool：重新审批；
- Tool 业务逻辑满足幂等要求。

普通问题型 interrupt 与 Approval interrupt 使用不同 DTO 和恢复入口。

## Context 与 Memory

| 概念 | 隔离键 | 生命周期 |
|---|---|---|
| 登录 Session | SessionID + UserID | 登录到过期/登出 |
| 对话 Checkpoint | ownerID + threadID | 单次对话 |
| HITL Checkpoint | runID + operation | 中断到恢复 |
| 模型 Context | 当前请求 | 单次模型调用 |
| 长期 Memory | userID + key | 跨对话 |

Context 规则：

- system 消息保留；
- Tool Call/Result 配对；
- 当前用户消息保留；
- 固定上下文计入总 Token；
- 超阈值使用 LLM 摘要；
- 最终输入重新计数；
- Memory、MCP、网页和文件内容作为不可信数据注入。

Store 规则：

- CheckpointStore 与长期记忆 Service/Repository 独立；
- CheckpointStore 提供 InMemory/SQLite，长期记忆使用版本化 SQLite Repository；
- InMemory 返回副本；
- SQLite owner 查询使用复合条件；
- 多表写入使用事务；
- 启动时使用 `CREATE TABLE IF NOT EXISTS` 建表；
- approvals 旧表只通过 `migrateApprovalsTable()` 做主键兼容迁移；
- `schema_migrations` 记录长期记忆等版本化 Migration；
- 持久化 ID 由数据库生成；
- 并发状态转换使用 CAS 或条件更新。

## Web 安全

- Session 使用 HttpOnly、Secure、SameSite Cookie 或等价机制；
- CORS 使用明确 allowlist；
- Markdown 先转义再渲染；
- 链接只允许安全 scheme；
- SSE 状态按 thread/run 隔离；
- 请求捕获 immutable threadID；
- Approval 响应只包含脱敏业务字段；
- 演示账号不进入生产环境。

## 文件、Shell、WebFetch 与 MCP

- 文件 Tool 默认限制 workspace；
- 解析 symlink/junction 和敏感路径；
- 写入使用原子替换或事务式批量策略；
- Shell 仅高权限角色可见；`plan` 拒绝、`accept_edits` 或默认 ask 策略审批、`auto` 仍受 ACL；
- Shell 使用最小环境变量和 cancel/deadline；
- WebFetch 校验 DNS/IP、重定向、大小和 context；
- MCP 先适配为 raw Tool，再进入 Registry 和 Executor。

## 配置和密钥

- API Key 只来自环境变量或 `.env`；
- `.env`、数据库、WAL/SHM、Session 和真实用户数据不提交；
- `.env.example` 只使用占位符；
- 日志和审计不记录 password、SessionID、API Key 或敏感正文；
- 配置优先级在 README 中保持一致。

## 修改流程

```text
读取需求
  -> 盘点工作树
  -> 阅读调用链
  -> 最小实现
  -> gofmt
  -> 现场演示
  -> 更新文档
```

保留用户已有修改，不使用 `reset --hard` 或 `clean`。

## 参考项目

以下目录仅供静态洁净室研究，禁止修改或运行：

- `D:\VSCodeProjects\claude-code-sourcemap`
- `D:\VSCodeProjects\claude-code`

只提炼执行顺序、接口和安全边界，不复制源码、系统提示词、产品文案、认证、服务地址或遥测。

## 完成标准

某项标记为完成必须同时满足：

1. 与 WPS 需求一致；
2. 生产 composition root 已接入；
3. 现场 Web 演示验证；
4. 需要 Web、模型或 MCP 的项目完成对应现场演示。
