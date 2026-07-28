# 三大 Agent 框架对比分析

> 模块 03 技术约束要求：设计说明文档须包含对 LangGraph、LangGraph4j、Eino 三种框架的对比分析。

## 概述

| 维度 | LangGraph (Python) | LangGraph4j (Java) | Eino (Go) |
|------|-------------------|---------------------|-----------|
| 语言 | Python | Java | Go |
| 维护方 | LangChain (OSS) | bsorrentino (社区) | 字节跳动 / CloudWeGo |
| 当前版本 | 1.2.9 | 1.8.20 | v0.9.12 |
| 成熟度 | 生产成熟（Uber/JP Morgan 在用） | 社区单人维护，API 可能变动 | 未到 1.0，API 可能变动 |
| 核心范式 | 状态图 (Pregel/Beam) | LangGraph 的 Java 移植 | 强类型组件抽象 + Graph/Chain/Workflow |
| 许可证 | MIT | Apache 2.0 | Apache 2.0 |

## 编排模型对比

### LangGraph — 状态图

- **核心抽象**：`StateGraph`，节点是函数，边是条件路由
- **状态管理**：通过 `State` 类型定义（TypedDict），每步读取和更新状态
- **循环支持**：原生的条件边（`add_conditional_edges`），天然支持 ReAct 循环
- **检查点**：内置 `MemorySaver` / `SqliteSaver`，支持 interrupt/resume
- **人机协同**：`interrupt()` / `Command(resume=...)` 原语，支持中断后恢复
- **子图**：子图作为节点嵌套，状态通过 key 映射传递

**优势**：生产成熟、社区活跃、文档完善、LangChain 生态集成
**劣势**：Python 性能瓶颈、状态图抽象较重、调试复杂

### LangGraph4j — 状态图（Java 移植）

- **核心抽象**：与 LangGraph 对齐的 `StateGraph` API
- **状态管理**：`AppState` 通过泛型或 Map 承载
- **循环支持**：条件路由 `addConditionalEdge()`
- **检查点**：`MemorySaver` / 持久化后端
- **人机协同**：原语级 `interrupt()` / `resume()`
- **与 LangChain4j 集成**：可复用 LangChain4j 的 ChatModel、Tool 等

**优势**：Java 企业生态、类型安全、与 Spring AI 集成
**劣势**：社区单人维护、未到稳定语义、API 仍可能变动、文档不如原版完善

### Eino — 组件抽象 + ADK 智能体

- **核心抽象**：`Graph` / `Chain` / `Workflow` 三种编排方式 + `ChatModelAgent`（ADK）
- **组件模型**：`Runnable` 接口，所有组件（ChatModel、Tool、Retriever）统一为 `Invoke` / `Stream`
- **ReAct 循环**：ADK 的 `ChatModelAgent` 自动驱动 Reason-Act-Observe 循环
- **Supervisor 模式**：`NewAgentTool` 将子 Agent 包装为工具，supervisor 通过工具调用路由
- **检查点**：`CheckPointStore` 接口（`adk.CheckPointStore`），GOB 序列化
- **人机协同**：`compose.Interrupt()` / `Runner.ResumeWithParams()` 实现中断/恢复

**优势**：强类型、高性能、字节跳动内部验证、Go 并发模型
**劣势**：未到 1.0、API 可能变动、社区较小、文档有限

## Agent Loop 对比

| 能力 | LangGraph | LangGraph4j | Eino |
|------|-----------|-------------|------|
| ReAct 循环 | 通过条件边自环实现 | 同 LangGraph | `ChatModelAgent` 内置 |
| MaxIterations | 手动在节点函数中检查 | 同 LangGraph | `MaxIterations` 配置 |
| 工具结果回填 | 节点函数自行管理 | 同 LangGraph | ADK 自动序列化为 tool message |
| 流式输出 | `astream_events` API | 异步流 | `StreamReader` 组件 |
| 停止条件 | 终止节点 / 条件边返回 END | 同 LangGraph | 模型不再请求工具 / MaxIterations |
| 循环驱动 | 开发者手动编排 | 同 LangGraph | ADK 自动驱动，开发者无需手动循环 |

**关键差异**：LangGraph 系列需要开发者手动编排循环（条件边自环），而 Eino ADK 的 `ChatModelAgent` 自动驱动 ReAct 循环，开发者只需定义 Agent 配置（模型、工具、最大迭代数），框架自动完成"模型调用→工具执行→结果回灌→下一轮"的循环。

## Tool 系统对比

| 能力 | LangGraph | LangGraph4j | Eino |
|------|-----------|-------------|------|
| 工具定义 | Python 函数 + `@tool` 装饰器 | Java 方法 + 注解 | `utils.InferTool` 自动推断 Schema |
| 工具注册 | 传入 `ToolNode` 或 BindTools | 类似 LangGraph | `ToolRegistry` 注册表 |
| 工具权限 | 无内置 ACL | 无内置 ACL | 无内置 ACL（需自研） |
| 工具元信息 | 名称+描述+参数 Schema | 类似 | `ToolMeta`（ReadOnly/Destructive/HITLRequired） |
| MCP 集成 | LangChain MCP Adapters | 无 | 通过 `internal/mcp` 适配 |

**关键差异**：三大框架均不提供工具级 ACL，这是本项目的核心自研内容。LangGraph 通过 Python 装饰器定义工具最便捷，Eino 通过 `utils.InferTool` 利用泛型自动生成 JSON Schema，兼顾了类型安全和开发效率。

## 身份与权限对比

| 能力 | LangGraph | LangGraph4j | Eino |
|------|-----------|-------------|------|
| 用户认证 | 无内置 | 无内置 | 无内置 |
| RBAC | 无内置 | 无内置 | 无内置 |
| 工具 ACL | 无内置 | 无内置 | 无内置 |
| 多用户隔离 | 无内置 | 无内置 | 无内置 |
| 身份上下文 | 无内置 | 无内置 | 无内置 |

**结论**：三大框架均未提供身份与权限子系统，这是所有 Agent 框架的共同短板。本项目按作业要求自行实现了完整的认证→RBAC→ACL→多用户隔离链路。

## 状态与记忆对比

| 能力 | LangGraph | LangGraph4j | Eino |
|------|-----------|-------------|------|
| 短期状态 | `State` + `Checkpointer` | 同 LangGraph | `CheckPointStore` |
| 长期记忆 | `Store` API (cross-thread) | 无 | 需自研 `MemoryStore` |
| 中断恢复 | `interrupt()` / `Command(resume=)` | 同 LangGraph | `compose.Interrupt()` / `ResumeWithParams` |
| 上下文压缩 | 无内置 | 无 | 需自研 `ctxmgr` |

**关键差异**：LangGraph 的 `Store` API 提供了跨线程的长期记忆，而 Eino 没有内置此能力。本项目自行实现了 `MemoryStore`（按 userId 隔离的 KV 存储），并通过两套独立抽象（`CheckpointStore` 结构级 + `MemoryStore` KV 级）满足作业要求。

## 人机协同对比

| 能力 | LangGraph | LangGraph4j | Eino |
|------|-----------|-------------|------|
| 中断原语 | `interrupt()` | 同 LangGraph | `compose.Interrupt()` |
| 恢复机制 | `Command(resume=...)` | 同 LangGraph | `Runner.ResumeWithParams()` |
| 审批流程 | 需自研 | 需自研 | 需自研 |
| 状态持久化 | `Checkpointer` | 同 | `adk.CheckPointStore` |

**关键差异**：三大框架都提供了中断/恢复原语，但审批流程（谁有权审批、如何验证身份）需要自研。本项目实现了完整的审批流水线：ReadOnly 工具跳过 → Admin 跳过 → 其余需审批，并验证审批者身份。

## 上下文管理对比

| 能力 | LangGraph | LangGraph4j | Eino |
|------|-----------|-------------|------|
| 消息裁剪 | 无内置 | 无 | 需自研 `ctxmgr` |
| Token 计数 | tiktoken（Python） | 无 | 需自研 `TokenCounter` |
| 摘要压缩 | 无内置 | 无 | 需自研 `Summarizer` |
| Tool 配对保护 | 无内置 | 无 | 需自研 `ensureToolPairing` |

**关键差异**：上下文管理是所有框架的薄弱环节。LangGraph 可借助 Python 生态（tiktoken）做 Token 计数，但裁剪策略和摘要压缩仍需自研。本项目的 `ctxmgr` 包完整实现了消息数裁剪、Token 数裁剪、CJK/非CJK 分别估算、LLM 摘要压缩和 Tool 配对保护。

## 本项目选择 Eino 的理由

1. **语言选择**：作业要求从 Java/Python/Go 中选一门，本团队选择 Go
2. **强类型安全**：Go 的编译时检查 + Eino 的泛型组件抽象，减少运行时错误
3. **ADK 内置 ReAct**：`ChatModelAgent` 直接提供 ReAct 循环，无需手动实现条件边
4. **Supervisor 模式**：`NewAgentTool` 天然支持 supervisor 中心路由
5. **组件化设计**：`Runnable` 接口统一所有组件，便于组合和测试
6. **高性能并发**：Go 的 goroutine 模型适合 Agent 的并发工具调用
7. **字节跳动背书**：CloudWeGo 生态的企业级质量保障

## 本项目需要自研的能力

Eino 不提供的核心能力，本项目按作业要求自行实现：

| 能力 | 实现位置 | 说明 |
|------|---------|------|
| 工具级 ACL | `internal/agent/registry.go` (aclTool) | RBAC 角色权限 + 框架统一拦截 |
| 人机协同审批 | `internal/hitl/` + hitlTool | 中断-审批-恢复流水线 |
| 上下文管理 | `internal/ctxmgr/` | 消息裁剪 + Token 计数 + LLM 摘要 |
| 短期记忆 | `internal/memory/` (CheckpointStore) | 按 threadId 隔离 |
| 长期记忆 | `internal/memory/` (MemoryStore) | 按 userId 隔离 |
| 多用户隔离 | `internal/auth/` (AuthContext) | 身份上下文沿调用链透传 |
| 结果预算 | `internal/agent/` (budgetTool) | 工具结果截断 |
| Web 前端 | `web/` | 登录/聊天/审批/记忆演示 |
