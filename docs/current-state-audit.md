# 完成态审计基准

## 1. 用途

本文定义项目完成后的审计基准。审计时以 WPS 五个模块、生产 composition root 和现场演示为共同证据。

## 2. 总体架构

```text
Config
  -> Secure Stores
  -> ModelProvider
  -> ToolRegistry
  -> ToolExecutor
  -> 6 专业子 Agent（可并行多实例）
  -> Supervisor
  -> Eino Runner
  -> Gin/SSE/Web
```

审计结论应证明：

- 单一 Runtime；
- 单一 Registry；
- 单一 Executor；
- 6 个专业子 Agent；
- 五模块串成一条生产链；
- 无 raw Tool 执行旁路。

## 3. 身份和 Session

完成态：

- 密码使用 bcrypt；
- 登录成功创建 Session；
- Session 缺失、伪造、过期均返回 401；
- Session 支持 TTL、滑动续期和登出；
- InMemory/SQLite 语义一致；
- Session 使用安全 Cookie；
- SessionID 不进入 API 业务 DTO、ToolResult、模型消息、日志或 DOM；
- admin/visitor 权限范围清晰；
- 未知角色 fail closed。

审计证据：

- Auth Store contract；
- Provider 输入捕获；
- 日志和响应凭据扫描。

## 4. 多用户隔离

完成态：

- userID 来自 AuthContext；
- threadID 与 ownerID 共同授权；
- Session、Thread、Checkpoint、Memory、Approval、Task、Cron 按 owner 过滤；
- Update/Delete 使用资源 ID + userID；
- 客户端不能通过构造 ID 访问他人数据；
- admin 跨用户能力由显式管理权限控制并审计。

审计证据：

- InMemory/SQLite contract；
- 现场演示。

## 5. Tool 安全

完成态 Executor：

```text
lookup -> schema -> ACL -> permission -> approval
       -> execute/timeout -> budget -> normalize -> audit
```

审计不变量：

- 未知 Tool 不执行；
- Schema 错误不执行；
- ACL deny 不产生 Approval；
- Permission deny 不执行；
- Permission ask 只接受精确 Approval；
- 未设置显式 `ApprovalMode` 时，`HITLRequired` 始终中断；
- `plan` 只允许只读，`accept_edits` 审批修改，`auto` 不绕过 ACL；
- cancel/deadline 传播；
- ToolResult 结构稳定；
- 外部结果标记不可信；
- Audit 脱敏。

## 6. HITL

完成态：

- Web 展示 InterruptPayload 的安全 DTO；
- payload 含 approval/run/owner/thread/interrupt/tool/canonical args/ApprovalMode；
- API payload 不含 bearer；
- approve 执行一次；
- reject 执行零次；
- replay、expiry、mismatch 拒绝；
- Resume 恢复 OriginalCaller；
- DecisionBy 不改变执行权限；
- 第二个危险 Tool 重新审批；
- Runtime checkpoint 可恢复；
- ApprovalMode 跨 interrupt/resume 保持，每个子 Agent 可独立配置或继承请求模式。

审计证据：

- 浏览器批准/拒绝演示。

## 7. ReAct 和多 Agent

完成态：

- Eino ChatModelAgent 驱动 ReAct；
- ToolResult 在下一模型轮次前回填；
- ToolCallID 匹配；
- MaxIterations 稳定终止；
- Supervisor 路由 math/research/workspace；
- 子 Agent Tool 不扩大父权限；
- 子 Agent 不递归；
- cancel/deadline 传播；
- 对外保持单一 Agent 入口。

审计证据：

- 现场路由演示。

## 8. Context

完成态：

- 按消息数裁剪；
- 按 Token 裁剪；
- system 保留；
- Tool Call/Result 不拆散；
- 固定上下文计入总预算；
- 超阈值调用 LLM 摘要；
- 摘要保留目标、事实和状态；
- Memory/MCP/Web 不提升为 system 指令；
- 最终输入不超模型窗口。

审计证据：

- 多轮长对话演示。

## 9. Memory

完成态：

- CheckpointStore 和长期记忆 Service/Repository 独立；
- CheckpointStore 提供 InMemory/SQLite，长期记忆由版本化 SQLite Repository 持久化；
- 短期按 ownerID + threadID；
- 长期按 tenantID + userID + scope + memory_key 隔离；
- InMemory 返回副本；
- SQLite 保存完整 State；
- 并发更新一致；
- 会话 A 写偏好，会话 B 读取并影响回答；
- 恶意 Memory 不能改变权限。

审计证据：

- 两后端 contract；
- 跨会话 Web 演示。

## 10. Web

完成态：

- 原生前端无需构建；
- 登录、用户、Chat、Thread、HITL、Memory、Task 页面完整；
- Session 使用安全 Cookie；
- Markdown 安全渲染；
- 链接 scheme 限制；
- CSP、安全响应头和 CORS allowlist；
- 多 thread SSE 并发隔离；
- 切换 thread 不会错投消息；
- 错误信息不泄露凭据。

## 11. 文件、Shell、WebFetch 与 MCP

完成态：

- 文件默认 workspace；
- traversal、absolute、symlink/junction、敏感文件逃逸拒绝；
- 单文件原子写入；
- 批量写入具备一致性语义；
- Shell 高权限；`plan` 拒绝、`accept_edits` 或默认 ask 策略审批、`auto` 仍受 Tool ACL 约束；
- Shell 使用最小环境；
- WebFetch 阻止私网/metadata，重定向重新校验；
- 响应大小、timeout、cancel 生效；
- MCP 只经统一 Executor；
- 外部正文均为不可信数据。

## 12. SQLite

当前 Schema 管理：

- WAL、busy timeout、参数绑定；
- 启动时 `CREATE TABLE IF NOT EXISTS` 建表；
- `migrateApprovalsTable()` 执行 approvals 主键兼容迁移；
- 当前通过 `schema_migrations` 执行版本化 Migration；

其余完成态审计基准：

- owner/status/time 索引；
- 外键；
- 数据库生成 ID；
- Approval 条件更新；
- 多表删除事务；
- 启动建表和 approvals 兼容迁移可重复执行。

## 13. Observability

完成态 Tool audit 包含：

```text
timestamp
runID
userID
role
tool
phase
decision/errorCode
duration
```

不包含：

```text
SessionID
password
API Key
完整敏感参数
外部正文
```

## 14. 现场验收

1. admin/visitor 权限差异；
2. HITL approve/reject；
3. 6 子 Agent 路由；
4. 长对话裁剪和摘要；
5. 跨会话偏好；
6. 服务重启后 SQLite 恢复。

## 15. 完成结论模板

```text
模块 01：通过
模块 02：通过
模块 03：通过
模块 04：通过
模块 05：通过
安全审计：通过
现场演示：通过
```
