# LangGraph、LangGraph4j 与 Eino 对比

WPS 模块 03 要求设计文档比较三种主流 Agent 框架。本比较以架构能力为主，不把容易变化的版本号、市场案例或宣传性成熟度当作验收事实。

## 总览

| 维度 | LangGraph | LangGraph4j | Eino |
|---|---|---|---|
| 主要语言 | Python | Java | Go |
| 核心抽象 | 状态图、节点、条件边 | Java 状态图 | Component、Graph/Chain/Workflow、ADK |
| ReAct | 预构建 Agent 或条件图 | 条件图/Agent 封装 | ADK ChatModelAgent |
| Tool | Python callable + Schema | Java Tool/注解 | Eino ToolInfo/InferTool |
| 中断恢复 | interrupt + checkpointer | interrupt/resume + saver | compose.Interrupt + CheckPointStore |
| 多 Agent | supervisor、handoff、subgraph | 状态图路由 | AgentTool、Supervisor |
| 流式 | event/message stream | Java reactive/stream API | StreamReader |
| 类型特征 | Python 动态类型，可配类型标注 | Java 泛型 | Go 静态类型与泛型 |
| 身份/RBAC/ACL | 需应用自行实现 | 需应用自行实现 | 需应用自行实现 |
| 长期 Memory | Store/应用扩展 | 应用扩展 | 应用自研 |

## LangGraph

### 编排

LangGraph 以状态图为核心：节点读取/更新共享状态，普通边和条件边决定下一节点。循环、分支和子图都显式出现在图上。

优点：

- 状态转换清晰；
- Python/LangChain 生态完整；
- checkpointer、interrupt 和流式能力成熟；
- 适合复杂、非线性的工作流。

代价：

- 状态模型和图结构需要额外设计；
- 复杂图的调试和状态迁移成本较高；
- Python 动态类型需要运行期校验补强。

### ReAct

可以使用预构建 Agent，也可以自己定义：

```text
model -> tool node -> model -> END
```

MaxIterations 通常通过 recursion/step limit 或状态计数表达。

## LangGraph4j

LangGraph4j 将状态图思想带到 Java：

- `StateGraph` 和条件路由；
- Java 泛型或 Map 状态；
- Checkpoint/Saver；
- 与 Java LLM 生态集成。

优点：

- 适合 Java/Spring 团队；
- 静态类型和企业工程工具较强；
- 可用图表达复杂业务状态。

代价：

- 社区和示例规模通常小于 Python 生态；
- Java 泛型、异步和状态序列化使样板代码增加；
- API 与生态仍需按项目实际版本核对。

## Eino

本项目使用 Eino 0.9.12。

Eino 同时提供：

- ChatModel、Tool、Retriever 等组件接口；
- Graph、Chain、Workflow；
- ADK ChatModelAgent；
- AgentTool；
- compose.Interrupt；
- CheckPointStore。

优点：

- 与本项目 Go 技术栈一致；
- Tool Schema 和泛型结合；
- ChatModelAgent 直接承担 ReAct 循环；
- Go context、goroutine 和编译期类型检查适合服务端。

代价：

- 0.x API 仍可能变化；
- 身份、RBAC、Tool ACL、长期 Memory、Web 审批都需项目自行实现；
- interrupt 的节点重跑语义要求业务幂等和精确 Approval capability。

## ReAct 对比

| 能力 | LangGraph | LangGraph4j | Eino |
|---|---|---|---|
| 循环表达 | 条件图或预构建 Agent | 条件图 | ChatModelAgent |
| Tool Result 回填 | Tool node/消息状态 | Tool node/消息状态 | ADK 自动组织 Tool message |
| MaxIterations | recursion/step limit | 状态计数/限制 | `MaxIterations` |
| 自定义状态 | 强 | 强 | Graph 强，ChatModelAgent 相对封装 |
| 本项目适配 | 需要改用 Python | 需要改用 Java | 直接符合现有 Go 代码 |

## Tool 与权限

三种框架都能描述 Tool 名称、参数和执行函数，但都不能替代本作业的多用户安全边界：

```text
login Session
  -> role
  -> Tool ACL
  -> operation permission
  -> human approval
  -> raw Tool
```

本项目在 Eino Tool 之外增加 `ToolMeta`、`ToolRegistry` 和 `ToolExecutor`。未知 Tool、Schema 错误、ACL deny、Approval reject 和执行错误都应形成可回填的结构化 ToolResult。

## HITL

| 能力 | LangGraph | LangGraph4j | Eino |
|---|---|---|---|
| 中断 | `interrupt` | 框架中断原语 | `compose.Interrupt` |
| 恢复 | resume command | resume/input | `Runner.ResumeWithParams` |
| Checkpoint | checkpointer | saver/checkpointer | `CheckPointStore` |
| 谁可审批 | 应用实现 | 应用实现 | 应用实现 |
| 防重放 | 应用实现 | 应用实现 | 应用实现 |

框架提供“暂停和恢复”，不自动解决 owner、审批角色、参数绑定、过期和一次性消费。

## Context 与 Memory

| 能力 | LangGraph | LangGraph4j | Eino |
|---|---|---|---|
| 会话状态 | Graph State | Graph State | Message/Graph State |
| 短期持久化 | Checkpointer | Saver | CheckPointStore |
| 长期事实 | Store/应用层 | 应用层 | 应用层 |
| Token 裁剪 | 应用/生态组件 | 应用层 | 应用层 |
| LLM 摘要 | 应用/预构建模式 | 应用层 | 应用层 |

本项目必须自行实现：

- 完整消息组裁剪；
- ToolCallID 配对；
- TokenCounter；
- LLM 摘要；
- owner-scoped CheckpointStore；
- tenant/user-scoped 长期记忆 Service/Repository。

## Supervisor

三种框架都可以表达中心路由：

```text
user -> supervisor -> specialist -> supervisor -> final
```

WPS 明确要求 2～3 个专业子 Agent。本项目扩展为 explorer、planner、implementation、test、reviewer、research 六个 Agent，支持并行多实例。

## 选择 Eino

本项目选择 Eino 的理由：

1. WPS 允许 Go；
2. 现有代码和团队工具链使用 Go；
3. ADK 提供 ReAct、AgentTool 和 interrupt；
4. Eino Tool/Model 接口便于 Provider 和 Fake 注入；
5. 不需要维护第二套自研 Agent Loop。

选择 Eino 不意味着直接获得：

- 登录、Session、RBAC；
- Tool ACL；
- Approval 安全；
- 多用户隔离；
- Context 窗口；
- 长期 Memory；
- Web 页面。

这些都是本项目需要交付和验证的自研部分。

## 结论

- Python 快速原型和复杂状态图：LangGraph 更自然。
- Java 企业栈：LangGraph4j 更贴近语言和部署环境。
- 当前 Go 项目：Eino 与现有实现最匹配。

框架选择只解决编排基础，不能替代 WPS 五模块的应用实现和安全验收。
