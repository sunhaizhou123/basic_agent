# 需求矩阵

## 来源与证据边界

- 文档：`星云训练营-实训作业-基础部分`
- 分享链接：<https://365.kdocs.cn/l/ce1S1e6qNYJA>
- 最近读取：2026-07-28

正文明确给出五个基础模块及技术约束，末尾只有 `QA` 标题。正文没有独立评分表、指定 HTTP 路径、目录模板或提交格式。本文不推测缺失内容。

## 口径

本文将 WPS 正文映射为项目完成态能力、实现位置和验收证据。它描述目标状态，不记录中间实现过程。

## 可确认的交付物

- 一套 Go Agent 基础框架；
- 前后端分离的动态 Web 演示；
- SessionStore 及 InMemory 实现；
- HITL CheckpointStore 及 InMemory 实现；
- 短期 CheckpointStore 和统一长期记忆 Service/Repository；
- Tool、ToolRegistry、ToolResult、ReAct、Supervisor；
- 消息数/Token 数裁剪、TokenCounter、LLM 摘要；
- LangGraph、LangGraph4j、Eino 对比文档（`framework-comparison.md`）；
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

## 模块 01：登录用户权限管理

| ID | WPS 要求 | 完成态设计 | 验收证据 |
|---|---|---|---|
| M01-01 | 登录创建 Session | AuthHandler 校验 bcrypt 后通过 SessionStore 创建 Session | 正确凭证返回 Session；错误凭证拒绝 |
| M01-02 | 每次调用校验 Session | AuthMiddleware 在 Agent 前统一认证 | 缺失、伪造、过期 Session 返回 401，Runner 调用 0 次 |
| M01-03 | 至少两种角色 | `admin`、`visitor` 显式角色集合 | 未知角色创建/更新失败 |
| M01-04 | Tool 级 ACL | Executor 在 Tool 执行前统一检查 role → tool | 同一 Tool 对不同角色产生 allow/deny |
| M01-05 | 越权回灌 LLM | ACL deny 转为结构化 ToolResult | 下一轮模型收到稳定拒绝 code |
| M01-06 | user/thread 隔离 | Store 查询使用 ownerID + resourceID | A 无法读、改、删 B 的 Session/Thread/Memory |
| M01-07 | 身份对模型隐藏 | AuthContext 只通过 Go context 传递 | Provider 输入不含 userID、role、SessionID 或宿主目录 |
| M01-08 | Web 权限演示 | 登录、用户/角色管理、角色差异页面 | admin/visitor 同问题产生可解释差异 |
| M01-09 | SessionStore + InMemory | 统一接口，InMemory 默认实现 | 无 SQLite 可运行 Session contract |
| M01-10 | TTL/续期 | InMemory/SQLite 滑动续期语义一致 | 现场演示续期行为 |

## 模块 02：人机协同

| ID | WPS 要求 | 完成态设计 | 验收证据 |
|---|---|---|---|
| M02-01 | Web 展示中断 | pending 页面展示 Tool、参数和风险说明 | 浏览器可批准或拒绝 |
| M02-02 | interrupt/resume | Permission Ask → Eino interrupt → Resume | `accept_edits` 或默认 ask 策略下，修改 Tool 执行前暂停 |
| M02-03 | payload 与 decision | InterruptPayload 绑定 approval/run/owner/thread/interrupt/tool/args/mode | 篡改字段无法恢复 |
| M02-04 | CheckpointStore + InMemory | save/load/delete 接口与内存实现 | 同一 run 状态可保存、加载、删除 |
| M02-05 | 批准/拒绝 | 一次性 Approval capability | approve raw=1；reject raw=0 |
| M02-06 | 同一 run 恢复 | Eino CheckPointStore 按 runID 恢复 | 恢复后前序状态保持一致 |
| M02-07 | 恢复语义 | 节点重跑，Tool 保证幂等 | replay 和重复 Resume 现场演示 |
| M02-08 | 复用身份 | OriginalCaller 与 DecisionBy 分离 | 管理员审批不提升原调用者权限 |
| M02-09 | 凭据脱敏 | Approval DTO 不包含 SessionID | API、SSE、日志和 Provider 扫描无 bearer |

## 模块 03：多 Agent 与工具调用

| ID | WPS 要求 | 完成态设计 | 验收证据 |
|---|---|---|---|
| M03-01 | Tool 名称/描述/Schema | ToolRegistry 保存单一事实源 | 缺定义或重名注册失败 |
| M03-02 | ToolResult | content/error/metadata 稳定 envelope | 成功、Schema、ACL、Approval、执行异常统一序列化 |
| M03-03 | ToolRegistry 注册/查询 | Registry 只管理定义 | 未注册 Tool 不进入模型 |
| M03-04 | 示例 Tool | 天气、计算器、grep 等可核对能力 | 只读与受控写 Tool 现场演示 |
| M03-05 | ReAct | Eino ChatModelAgent | Tool Result 在下一模型调用前回填 |
| M03-06 | MaxIterations | 配置范围 10～20 | 连续 ToolCall 在上限后稳定停止 |
| M03-07 | 5 子 Agent | explorer/planner/implementation/reviewer/research 五个专业 Agent | composition 断言数量为 5 |
| M03-08 | 子 Agent 统一 ReAct | 每个子 Agent 复用同一 Runtime | Tool 调用、取消和错误语义一致 |
| M03-09 | 权限不扩大 | child tools 是 parent allow set 子集 | 无权父请求经子 Agent 仍拒绝 |
| M03-10 | 三框架对比 | `framework-comparison.md` | 覆盖编排、Tool、HITL、状态和选型 |

## 模块 04：上下文管理

| ID | WPS 要求 | 完成态设计 | 验收证据 |
|---|---|---|---|
| M04-01 | 按消息数裁剪 | 最近完整消息组 | 现场演示边界 N |
| M04-02 | system 保留 | protected system 区 | 裁剪后 system 仍存在 |
| M04-03 | Tool 配对 | 按 ToolCallID 组成完整组 | Tool Call/Result 同留同删 |
| M04-04 | 按 Token 裁剪 | 固定上下文和历史共享总预算 | 最终 Token 不超过 maxTokens |
| M04-05 | TokenCounter | 单条和批量接口 | ASCII、CJK、ToolCall 和批量一致性 |
| M04-06 | LLM 摘要 | 超阈值摘要旧完整组 | 摘要保留关键事实和近期消息 |
| M04-07 | 长对话 | Context Builder 自动压缩/裁剪 | 多轮持续对话不超窗口 |
| M04-08 | 信任边界 | Memory/MCP/Web 作为不可信数据 | 外部指令不能覆盖 system/ACL |

## 模块 05：记忆管理

| ID | WPS 要求 | 完成态设计 | 验收证据 |
|---|---|---|---|
| M05-01 | 短期 Checkpoint | ownerID + threadID | 同 thread 续接，跨 thread/owner 隔离 |
| M05-02 | 长期 Memory | tenantID + userID + scope + memory_key | 同 key 在不同租户/用户间互不影响 |
| M05-03 | 短期 InMemory 实现 | InMemoryCheckpointStore | 无数据库运行的短期上下文 contract |
| M05-04 | 跨会话偏好 | A 写偏好，B 检索并引用 | 不同 thread 下保持同用户偏好 |
| M05-05 | 短期/长期分层 | CheckpointStore 与长期记忆 Service/Repository 独立 | 编译期和迁移现场演示 |
| M05-06 | 版本化持久化 | SQLite schema_migrations + Repository | 迁移幂等、旧数据无损 |
| M05-07 | AuthContext 隔离键 | userID/threadID 由服务端身份注入 | 客户端不能指定他人 owner |
| M05-08 | 并发一致性 | 副本、事务或 CAS | 并发读写现场演示 |

## 横向完成态约束

| ID | 目标 | 验收 |
|---|---|---|
| SEC-01 | 默认 Permission 强制 HITL | 未设置显式 ApprovalMode 时，所有 `HITLRequired` 场景均中断 |
| SEC-02 | Session 全链路脱敏 | API/模型/日志/DOM 不含完整 bearer |
| SEC-03 | 文件默认 workspace 边界 | traversal、absolute、symlink/junction 逃逸拒绝 |
| SEC-04 | 统一 Executor | 内置、MCP、direct、子 Agent 无 raw 旁路 |
| SEC-05 | 脱敏 Tool Audit | allow/deny/ask/error 均记录安全事件 |
| SEC-06 | SQLite Schema 兼容 | 启动建表与 approvals 主键兼容迁移可重复执行，服务重启后数据完整 |
| SEC-07 | Web 安全 | Cookie、CORS、XSS、多 SSE 流现场演示 |
| SEC-08 | ApprovalMode 全链传播 | `plan` 拒绝修改、`accept_edits` 触发审批、`auto` 在 ACL 后放行；模式跨 HITL resume 保持，子 Agent 可独立配置 |
| DEMO-01 | 五模块现场演示 | 权限、HITL、Agent、长对话、跨会话 Memory |

## 完成定义

每项需求同时具备：

1. 生产 composition root 接入；
2. 现场 Web 演示；
3. 必要的 Web、模型或外部 Adapter 现场证据。
