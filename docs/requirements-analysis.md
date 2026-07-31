# WPS 基础作业需求分析

## 来源与证据边界

- 文档：`星云训练营-实训作业-基础部分`
- 分享链接：<https://365.kdocs.cn/l/ce1S1e6qNYJA>
- 最近读取：2026-07-28
- 读取方式：WPS 当前用户校验 → 分享链接解析 → Markdown 正文抽取
- 读取结果：成功

正文明确给出五个基础模块及技术约束，末尾只有 `QA` 标题。正文没有独立评分表、指定 HTTP 路径、目录模板或提交格式。本文件不推测缺失内容。

## 总体目标

从 Java、Python、Go 中选择一种语言，自研一套可现场演示的通用 Agent 基础框架。五个模块必须组成一条完整运行链，而不是互不相连的示例。

本项目选择 Go，并使用 Eino ADK、Gin、SQLite 和原生 Web。

## 模块 01：登录用户权限管理

### 必做功能

1. 登录时校验凭证，创建 Session 并返回 `sessionId`。
2. 后续 Agent 调用携带 `sessionId`。
3. 缺失、伪造或存储中不存在的 Session 返回 401，请求不得进入 Agent。
4. 至少定义两种角色，权限粒度达到 Tool。
5. Tool 调用前由框架统一执行 ACL。
6. ACL 不得散落在 `delete_user` 等具体 Tool 内。
7. 越权原因作为 Tool 结果回灌 LLM。
8. Session 和 Memory 以 `userId/thread_id` 隔离。
9. 身份上下文沿调用链传递，对 LLM 隐藏，对 Tool 与节点可见。
10. 提供前后端分离的动态 Web 页面，演示登录、用户/角色管理和权限差异。
11. 交付 `SessionStore` 接口和 InMemory 默认实现。

### 选做

- Session TTL、过期和续期。
- 持久化 SessionStore。

目标完成态同时提供 Session TTL、续期和可替换的持久化 SessionStore。

## 模块 02：Web 人机协同

### 必做功能

1. Web 页面展示中断 payload，支持批准或拒绝。
2. 在节点或 Tool 调用处提供统一 interrupt/resume。
3. 中断携带待执行操作与参数，恢复携带人的决定。
4. 交付包含 `save/load/delete` 的 CheckpointStore 和 InMemory 默认实现。
5. 批准后执行危险操作。
6. 拒绝后不得执行原危险操作，应回退或切换路径。
7. 同一 run/session ID 在进程内恢复。
8. 文档说明恢复是“从中断行继续”还是“节点重跑”，并说明幂等要求。
9. 复用模块 01 的身份和 Session。

### 本项目恢复语义

Eino 的实际恢复语义是“中断节点重跑”。因此审批必须绑定一次精确 Tool Call，批准只能消费一次，拒绝必须形成拒绝观察结果而不能使用通用 bypass。

## 模块 03：多 Agent 与工具调用

### 必做功能

1. Tool 暴露名称、描述和 JSON Schema。
2. Tool 执行业务逻辑并返回包含 `content/error/metadata` 的结构化 `ToolResult`。
3. ToolRegistry 支持注册与查询。
4. Agent 启动时从 Registry 获取 Tool 集。
5. 提供天气、计算器、grep 等示例 Tool。
6. 所有 Tool Agent 复用 Reason → Act → Observe → Reason 的 ReAct 循环。
7. Tool Result 在下一次模型调用前回填对话历史。
8. 模型不再请求 Tool 时返回最终答案。
9. MaxIterations 建议为 10～20，超限必须终止并返回合理提示。
10. Supervisor 中心路由到 6 个专业子 Agent（可并行多实例）。
11. 每个子 Agent 内部仍使用 ReAct。
12. 设计文档比较 LangGraph、LangGraph4j 和 Eino。

基础运行链固定使用 6 个专业子 Agent（可并行多实例）；扩展能力不改变该验收拓扑。

## 模块 04：上下文管理

### 必做功能

1. 按消息数保留最近 N 条。
2. system 消息永久保留。
3. Tool Call 与对应 Tool Result 不得拆散。
4. 按 Token 数保留最近 N 个 Token。
5. TokenCounter 支持单条和多条消息估算。
6. 达到可配置阈值时，使用 LLM 摘要旧消息后再裁剪。
7. 长对话现场演示中自动控制窗口，不因超限报错。

“system 永久保留”不代表可以突破模型总窗口。固定上下文本身超限时应显式失败。

## 模块 05：记忆管理

### 必做功能

1. 短期 CheckpointStore 按 `thread_id` 保存和加载。
2. 同一 thread 可续接，不同 thread 互不干扰。
3. 长期记忆 Service/Repository 按 tenant、user、scope 和稳定 key 保存偏好、事实、习惯和历史。
4. 提供无外部依赖的 `InMemoryCheckpointStore`。
5. 长期记忆通过版本化 SQLite Repository 持久化，并提供旧数据迁移。
6. 会话 A 写入偏好后，新会话 B 能读取并影响回答。
7. CheckpointStore 与长期记忆 Service/Repository 是两套独立抽象。
8. 业务入口统一依赖长期记忆 Service，不直接读写数据表。
9. `thread_id` 和 `userId` 来自模块 01 的 AuthContext。

## 可确认的交付物

- 一套 Go Agent 基础框架；
- 前后端分离的动态 Web 演示；
- SessionStore 及 InMemory 实现；
- HITL CheckpointStore 及 InMemory 实现；
- 短期 CheckpointStore 和统一长期记忆 Service/Repository；
- Tool、ToolRegistry、ToolResult、ReAct、Supervisor；
- 消息数/Token 数裁剪、TokenCounter、LLM 摘要；
- LangGraph、LangGraph4j、Eino 对比文档；
- 五个模块的现场演示。

## 本项目附加安全边界

以下内容不是 WPS 原文逐字要求，但用于保证多用户 Web Agent 不把 Prompt 当授权边界：

```text
Registry lookup
  -> JSON/Schema
  -> Tool ACL
  -> Permission
  -> one-shot Approval
  -> execute/timeout
  -> ToolResult normalize
  -> redacted audit
```

- 外部模型、网页、MCP、文件和 Memory 内容均视为不可信数据。
- owner 校验进入 Store 查询条件。
- 审批绑定 run/owner/thread/tool/canonical args/expiry。
- 所有 Session、密码和 API Key 在 API、日志、模型消息中脱敏。

这些安全增强不能被写成 WPS 的额外评分项。
