# WPS 基础作业需求分析

## 来源与证据边界

- 文档：`星云训练营-实训作业-基础部分`
- 分享链接：`https://365.kdocs.cn/l/ce1S1e6qNYJA`
- 本轮读取：2026-07-26 通过 WPS Drive 正文抽取成功
- 正文明确给出五个基础模块及技术约束；末尾只有 `QA` 标题，没有独立评分表、接口路径规范或提交格式说明。
- 本文只记录正文能够确认的要求。测试细目、安全加固和架构分层中超出正文的内容，来源标记为本次任务约束或 `CLAUDE.md`，不伪装成 WPS 原文。

## 总体目标

使用 Java、Python、Go 中的一种语言，自研一个可现场演示的通用 Agent 基础框架。项目需要把身份权限、危险操作审批、ReAct/多 Agent、上下文窗口和两层记忆串成一条可运行链路，而不是五个互不相连的示例。

本项目选择 Go，并继续使用既有 Eino ADK、Gin 和 SQLite 技术栈。

## 模块 01：登录用户权限管理

### 背景

身份与权限是所有后续模块的入口。每次 Agent 调用都必须携带调用者身份，审批人、记忆归属和会话范围均依赖该身份。

### 明确功能

1. 提供登录入口，校验凭证，创建 Session 并返回 `sessionId`。
2. 后续 Agent 请求必须携带 `sessionId`；缺失、伪造或存储中不存在时返回 401，且不得进入 Agent。
3. 定义用户、角色和权限集；至少有两种角色，权限粒度达到 Tool。
4. Tool 调用前由框架统一执行 ACL；不得在各 Tool 内散落角色判断。
5. 越权原因作为 Tool 结果回灌模型，使模型能够给出合理说明。
6. Session 和 Memory 按 `userId/thread_id` 隔离。
7. 身份上下文沿调用链传递，对模型隐藏，对 Tool/节点可见。
8. 提供前后端分离的动态 Web 页面，覆盖登录、用户/角色管理和权限差异演示。
9. 交付 `SessionStore` 接口和内存默认实现。

### 选做项

- Session TTL、过期与续期属于进阶档，不是基础必做；本项目保留 TTL 作为安全增强。
- 持久化 SessionStore 属于进阶档；本项目已有 SQLite 适配器，但内存实现仍必须可独立使用。

## 模块 02：人机协同

### 背景

危险、不可逆或高成本操作不能由模型自行决定。框架需提供可复用的暂停点、审批闸门和状态恢复机制。

### 明确功能

1. Web 页面展示中断 payload，并支持批准或拒绝。
2. 在任意节点或 Tool 调用处提供统一 `interrupt/resume` 入口。
3. 中断携带待执行操作及参数；恢复携带人的决定。
4. 交付含 `save/load/delete` 的 `CheckpointStore` 接口和内存默认实现。
5. 批准后实际执行；拒绝后不得执行原危险操作，应回退或切换路径。
6. 同一 run/session ID 在进程内恢复，不从头开始整段任务。
7. 文档必须明确恢复是“从中断行继续”还是“节点重跑”，并说明幂等要求。
8. 复用模块 01 的身份和 Session，不重复建设另一套身份系统。

### 验收语义

Eino `compose.Interrupt` 的实际语义是恢复时重跑中断节点。因此审批能力必须绑定到一次具体 Tool Call，批准只消费一次；拒绝应生成拒绝观察结果，绝不能用通用 bypass 继续执行。

## 模块 03：多 Agent 与工具调用

### 背景

单 Agent 必须形成 Reason → Act → Observe 循环；多个专业 Agent 通过 supervisor 中心路由协作。

### 明确功能

1. 统一 Tool 抽象必须暴露名称、描述、JSON Schema，并返回含 `content/error/metadata` 的结构化 `ToolResult`。
2. 实现支持注册、查询的 `ToolRegistry`；Agent 启动时从 Registry 获取 Tool 描述。
3. 提供若干内置示例 Tool，例如天气、计算器、grep。
4. 所有 Tool Agent 复用同一套 ReAct：模型请求 Tool → 执行 → Tool Result 回填 → 再次调用模型。
5. 模型不再请求 Tool 时返回最终答案。
6. `MaxIterations` 建议 10～20，超限必须终止并返回合理提示。
7. supervisor 中心路由到 2～3 个专业子 Agent；各子 Agent 内部仍运行 ReAct。
8. 设计文档比较 LangGraph、LangGraph4j、Eino。

### 本项目附加安全边界

WPS 正文没有定义独立 Permission Evaluator、Approval capability 或审计接口；这些是本次任务和 `CLAUDE.md` 的明确约束。实现采用：

```text
Registry Lookup
  -> Input Schema
  -> Tool ACL
  -> Permission
  -> Approval
  -> Execute
  -> ToolResult Normalize
  -> Audit
```

## 模块 04：上下文管理

### 明确功能

1. 按消息数保留最近 N 条。
2. system 消息永久保留。
3. Tool Call 和对应 Tool Result 不得拆散。
4. 按 Token 数保留最近 N 个 Token。
5. `TokenCounter` 支持单条和多条消息估算。
6. 达到可配置阈值（示例为窗口 80%）时，用 LLM 摘要旧消息后再裁剪。
7. 长对话现场演示中自动控制窗口，不因超限报错。

### 边界

- “永久保留 system”不能解释为允许 system 自身突破模型窗口；若固定上下文已超限，应显式报错。
- 外部 Tool/MCP/网页内容是数据，不得因摘要或 Memory 注入而升级成可信系统指令。

## 模块 05：记忆管理

### 明确功能

1. 短期 `CheckpointStore.save/load` 按 `thread_id` 隔离并可续接状态。
2. 长期 `MemoryStore.put/get` 按 `userId` 存储画像、偏好和事实。
3. 提供无外部依赖的 `InMemoryCheckpointStore` 与 `InMemoryMemoryStore`。
4. 会话 A 写入偏好后，会话 B 能读取并影响回答。
5. CheckpointStore 与 MemoryStore 是两套独立抽象，数据模型和生命周期不同。
6. 两种 Store 的后端可替换，业务代码不随内存/持久化实现改变。
7. `thread_id` 与 `userId` 来自模块 01 的身份上下文。

## 交付物

正文能够确认的交付物：

- Go 实现的一套独立 Agent 框架；
- 前后端分离的 Web 动态演示；
- SessionStore、HITL CheckpointStore、短期 CheckpointStore、长期 MemoryStore 接口及内存默认实现；
- Tool 抽象、ToolRegistry、ReAct、supervisor；
- 消息数/Token 数裁剪、TokenCounter、LLM 摘要；
- 三框架对比设计文档；
- 五模块现场演示能力。

本次任务另外要求 README、架构、矩阵、差距、计划、参考研究和验收报告，并要求自动化测试覆盖关键安全路径。

## 文档歧义与采用决策

| 歧义 | 采用决策 |
|---|---|
| 模块 01 的 Session 指登录 Session，而本次任务还要求对话 Session | 明确区分 `auth.Session` 与 owner-scoped conversation/checkpoint；两者均不得跨用户 |
| HITL “从中断点继续”未规定框架细节 | 按 Eino 节点重跑实现，一次性审批 capability 绑定 run/tool/args |
| ToolResult 未规定 JSON 字段的具体类型 | 使用稳定 JSON envelope：`content`、结构化 `error`、`metadata` |
| supervisor 要求 2～3 个子 Agent，但未规定领域 | 保留 3 个最小专业子 Agent；不注册递归 spawn Tool |
| 摘要需要 LLM，但核心测试不能依赖真实模型 | 生产注入真实 Provider，测试注入 Fake Provider |
| 未给评分标准 | 不虚构分值；验收只使用正文明确条目和真实测试结果 |
