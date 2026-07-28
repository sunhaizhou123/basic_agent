# 需求矩阵

状态只使用：`未开始`、`进行中`、`已实现未验证`、`已验证`、`无法验证`。

证据分为两类：

- WPS：2026-07-26 本轮实际读取的作业正文。
- 附加约束：用户本次任务和 `CLAUDE.md` 明确要求，但不是 WPS 原文。

## 模块 01：登录用户权限管理

| 需求 ID | 文档原始要求 | 模块 | 必做/选做 | 验收条件 | 当前状态 |
|---|---|---|---|---|---|
| IDENTITY-001 | 登录校验凭证，创建 Session 并返回 sessionId | Identity | 必做 | 正确凭证返回 sessionId，错误凭证拒绝 | 已验证 |
| SESSION-001 | 每次 Agent 调用校验 sessionId | Authentication | 必做 | 缺失/伪造/不存在返回 401，Agent 未执行 | 已验证 |
| SESSION-OPT-001 | Session TTL/续期 | Authentication | 选做 | 过期 session 返回 401 | 已验证 |
| ROLE-001 | 至少两种角色并绑定用户 | Role | 必做 | admin/visitor 权限范围可说明、可演示 | 已验证 |
| ACL-001 | 权限粒度达到 Tool | Tool ACL | 必做 | 同一 Tool 对不同角色产生 allow/deny | 已验证 |
| ACL-002 | Tool 调用前由框架统一拦截 | Tool ACL | 必做 | Tool 内无角色硬编码，统一入口强制执行 | 已实现未验证 |
| ACL-003 | 越权原因回灌 LLM | Tool ACL | 必做 | deny 产生 Tool Result，模型可继续说明 | 已实现未验证 |
| ISOLATION-001 | Session/Memory 按 userId/thread_id 隔离 | Isolation | 必做 | 用户不能读取或覆盖他人对话/记忆 | 进行中 |
| IDENTITY-002 | 身份上下文透传，对 LLM 隐藏 | Identity | 必做 | Tool/节点可取 AuthContext，模型消息不含凭据 | 已验证 |
| WEB-IDENTITY-001 | Web 登录、用户/角色管理、权限差异演示 | Web | 必做 | 可现场切换角色并看到不同 Tool 结果 | 已实现未验证 |
| STORE-SESSION-001 | SessionStore 接口和内存默认实现 | Storage | 必做 | 无 SQLite 也能创建/查询/删除 Session | 已验证 |
| STORE-SESSION-OPT-001 | 持久化 SessionStore | Storage | 选做 | SQLite 适配器通过一致性测试 | 已实现未验证 |

## 模块 02：人机协同

| 需求 ID | 文档原始要求 | 模块 | 必做/选做 | 验收条件 | 当前状态 |
|---|---|---|---|---|---|
| WEB-HITL-001 | Web 展示中断与审批 | Web/HITL | 必做 | 页面显示操作与参数，可批准/拒绝 | 已实现未验证 |
| HITL-001 | 任意节点/Tool 调用处统一 interrupt/resume | HITL | 必做 | 危险 Tool 在执行前中断 | 已实现未验证 |
| HITL-002 | 中断携带 payload，恢复携带人的决定 | HITL | 必做 | payload 包含 run/tool/args/owner | 进行中 |
| STORE-HITL-001 | CheckpointStore save/load/delete + InMemory | HITL Storage | 必做 | 同一 run 保存、加载、删除字节状态 | 已验证 |
| HITL-003 | 批准实际执行，拒绝不执行 | Approval | 必做 | approve 执行一次；reject 执行次数为零 | 进行中 |
| HITL-004 | 同一 run ID 进程内恢复 | Runtime | 必做 | 中断后使用同一 checkpoint 继续 | 已实现未验证 |
| HITL-005 | 文档明确恢复语义和幂等要求 | Documentation | 必做 | 明确为 Eino 节点重跑 | 已验证 |
| HITL-006 | 复用模块 01 身份/会话 | HITL/Identity | 必做 | 原调用者身份恢复，审批者不造成提权 | 进行中 |

## 模块 03：多 Agent 与工具调用

| 需求 ID | 文档原始要求 | 模块 | 必做/选做 | 验收条件 | 当前状态 |
|---|---|---|---|---|---|
| TOOL-001 | Tool 含名称、描述、JSON Schema、执行逻辑 | Tool Definition | 必做 | 模型能获取稳定 Tool 描述和 schema | 已实现未验证 |
| TOOL-002 | 结构化 ToolResult(content/error/metadata) | Tool Result | 必做 | 成功、拒绝、校验失败、执行失败均统一序列化 | 进行中 |
| REGISTRY-001 | ToolRegistry 注册与查询 | Registry | 必做 | 重名失败、未知 Tool 拒绝、列表稳定 | 进行中 |
| REGISTRY-002 | Agent 从 Registry 获取工具集 | Registry | 必做 | 只有已注册 Tool 进入模型 | 已实现未验证 |
| TOOL-003 | 内置天气/计算器/grep 等示例 | Builtin Tool | 必做 | 至少一个只读、一个受限 Tool 可演示 | 已实现未验证 |
| REACT-001 | Reason → Act → Observe → Reason | Agent Runtime | 必做 | Tool Result 在下一次模型调用前回填 | 进行中 |
| REACT-002 | 无 Tool Call 时给出最终答案 | Agent Runtime | 必做 | Fake Provider 两轮后自然结束 | 进行中 |
| REACT-003 | MaxIterations 兜底 | Agent Runtime | 必做 | 超限返回明确错误，不死循环 | 已实现未验证 |
| SUPERVISOR-001 | supervisor 路由 2～3 个子 Agent | Multi Agent | 必做 | 对外单入口，内部最多 3 个专业 Agent | 进行中 |
| SUPERVISOR-002 | 每个子 Agent 内部使用 ReAct | Multi Agent | 必做 | 子 Agent 复用 `NewReActAgent` | 已实现未验证 |
| DOC-FRAMEWORK-001 | LangGraph/LangGraph4j/Eino 对比 | Documentation | 必做 | 文档比较编排、Tool、状态、HITL | 已验证 |

## 模块 04：上下文管理

| 需求 ID | 文档原始要求 | 模块 | 必做/选做 | 验收条件 | 当前状态 |
|---|---|---|---|---|---|
| CTX-001 | 保留最近 N 条消息 | Context | 必做 | 超限时按完整消息组裁剪 | 已验证 |
| CTX-002 | system 消息永久保留 | Context | 必做 | 普通裁剪不删除 system；固定上下文超限显式报错 | 进行中 |
| CTX-003 | Tool Call/Tool Result 不拆散 | Context | 必做 | 配对按 ToolCallID 完整保留或完整删除 | 已验证 |
| CTX-004 | 按 Token 数保留最近 N Token | Context | 必做 | system 计入总预算，结果不超过 maxTokens | 进行中 |
| CTX-005 | TokenCounter 单条/多条估算 | Context | 必做 | ASCII/CJK/ToolCall 均有确定测试 | 已验证 |
| CTX-006 | 超阈值时使用 LLM 摘要旧消息 | Compaction | 必做 | Fake Provider 触发摘要并保留近期消息 | 进行中 |
| CTX-007 | 长对话自动控制窗口 | Demo | 必做 | 多轮输入不因本地上下文超限失败 | 已实现未验证 |

## 模块 05：记忆管理

| 需求 ID | 文档原始要求 | 模块 | 必做/选做 | 验收条件 | 当前状态 |
|---|---|---|---|---|---|
| MEMORY-001 | 短期 CheckpointStore 按 thread_id save/load | Short-term Memory | 必做 | 同一 owner/thread 可续接，跨 thread 隔离 | 进行中 |
| MEMORY-002 | 长期 MemoryStore 按 userId put/get | Long-term Memory | 必做 | 不同 userId 同 key 不串读 | 已验证 |
| MEMORY-003 | 两种 InMemory 默认实现 | Memory Storage | 必做 | 无数据库即可运行单元测试 | 已验证 |
| MEMORY-004 | 跨会话偏好最小演示 | Long-term Memory | 必做 | 会话 A 写偏好，会话 B 读取 | 已验证 |
| MEMORY-005 | 短期与长期两套独立抽象 | Memory Architecture | 必做 | 类型、接口、生命周期不混用 | 已验证 |
| MEMORY-006 | 后端可替换 | Memory Storage | 必做 | InMemory/SQLite 实现相同接口 | 已实现未验证 |
| MEMORY-007 | thread_id/userId 来源于 AuthContext | Isolation | 必做 | 客户端不能指定他人 owner | 进行中 |

## 本次任务和 CLAUDE.md 的附加约束

| 需求 ID | 明确要求 | 模块 | 验收条件 | 当前状态 |
|---|---|---|---|---|
| ARCH-PROVIDER-001 | 模型 SDK 通过统一 Provider 适配 | Model Provider | Runtime 不 import 具体 OpenAI SDK | 进行中 |
| TEST-PROVIDER-001 | 提供 Fake/Mock Provider | Testing | 核心 Agent Loop 不需要 API Key | 进行中 |
| ARCH-EXECUTOR-001 | Registry 与 Executor 分离 | Tool Executor | Registry 不执行；所有 Tool 类型走 Executor | 进行中 |
| SEC-FAIL-CLOSED-001 | 未知身份/角色/Tool/policy/decision 一律拒绝 | Security | 每种缺失状态均有 deny 测试 | 进行中 |
| SEC-SCHEMA-001 | Tool 参数执行前按 Schema 校验 | Tool Executor | malformed、缺字段、类型错均不执行 Tool | 进行中 |
| SEC-APPROVAL-001 | Approval 绑定 run/tool/args/owner 且只消费一次 | Approval | 不能伪造、重放或批准后放行下一 Tool | 进行中 |
| SEC-SESSION-OWNER-001 | 对话 Session/Checkpoint 存储级校验 owner | Session | 不能只凭 thread 字符串前缀授权 | 进行中 |
| SEC-SUBAGENT-001 | child tools/permissions 不扩大 | Subagent | 子 Agent 只获显式父工具子集，不能递归 spawn | 进行中 |
| SEC-MCP-001 | MCP Tool 经过统一 Executor | MCP | MCP 无直接 `call` 旁路 | 已实现未验证 |
| SEC-PATH-001 | 文件 Tool 阻止穿越和符号链接逃逸 | Tool Security | 默认限制工作目录，symlink 测试拒绝 | 进行中 |
| SEC-TIMEOUT-001 | Tool 支持 timeout/cancellation | Runtime | deadline/cancel 产生标准化结果并停止执行 | 进行中 |
| TEST-E2E-001 | 最小端到端 Agent 链路 | Testing | 身份→Session→Fake模型→Tool→回填→最终答案→保存 | 进行中 |
| DOC-ACCEPTANCE-001 | 验收报告只写真实命令与结果 | Documentation | 未运行项标记无法验证/未通过 | 进行中 |

## 本轮初始验证证据

在任何本轮业务修改之前执行：

```text
go build ./...                 -> exit 0
go test ./... -count=1         -> exit 0
go vet ./...                   -> exit 0
```

这些命令只验证当时已有代码和测试。它们不证明矩阵中标记为“进行中”或“已实现未验证”的行为正确。
