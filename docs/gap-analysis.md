# 目标能力基线

## 1. 身份与权限

目标能力：

- bcrypt 登录；
- SessionStore InMemory/SQLite；
- TTL、续期、登出；
- admin/visitor；
- Executor 统一 Tool ACL；
- AuthContext 对模型隐藏；
- user/thread 存储级隔离；
- Web 登录、用户和角色演示；
- 全链路 Session 脱敏。

完成标准：

```text
非法 Session -> 401
未知角色 -> deny
visitor restricted Tool -> ToolResult ACL deny
cross-owner read/write/delete -> deny
Provider/API/log/DOM -> no bearer
```

## 2. HITL

目标能力：

- 任意 Tool/节点 interrupt；
- InterruptPayload；
- InMemory/SQLite CheckpointStore；
- Web approve/reject；
- 节点重跑；
- 一次性 Approval；
- OriginalCaller 恢复；
- replay/expiry/mismatch 防护；
- Approval DTO 脱敏；
- ApprovalMode 在 `plan`、`accept_edits`、`auto` 三种模式间提供确定语义，并跨 resume 保持。

完成标准：

```text
approve -> raw Tool exactly once
reject -> raw Tool zero
replay -> raw Tool zero
second dangerous Tool -> new interrupt
admin decision -> original caller permissions retained
```

## 3. Tool 与多 Agent

目标能力：

- ToolInfo、Schema、ToolMeta；
- ToolRegistry；
- ToolExecutor；
- ApprovalMode 请求级策略和子 Agent 独立模式；
- ToolResult；
- ReAct；
- MaxIterations；
- explorer/planner/implementation/test/reviewer/research 六个 Agent；
- child tool subset；
- Fake Provider；
- 三框架对比。

完成标准：

```text
model ToolCall
  -> Executor
  -> matching ToolResult
  -> next model turn
  -> final
```

生产 composition 只注册 3 个基础子 Agent。

## 4. Context

目标能力：

- 消息数裁剪；
- Token 裁剪；
- system 保留；
- Tool 配对；
- TokenCounter；
- LLM 摘要；
- untrusted data boundary；
- 长对话自动控制窗口。

完成标准：

- 最终输入不超 maxTokens；
- Tool Call/Result 同留同删；
- fixed context 超限显式返回；
- 摘要保留目标、事实和状态；
- 外部文本不能改变 ACL/Approval。

## 5. Memory

目标能力：

- owner-scoped CheckpointStore；
- tenant/user-scoped 长期记忆 Service/Repository；
- CheckpointStore 的 InMemory 实现；
- Checkpoint 与长期记忆的 SQLite Adapter；
- State 完整持久化；
- 后端可替换；
- 跨会话偏好；
- 并发一致性；
-恶意 Memory 不升权。

完成标准：

```text
thread A != thread B
user A != user B
conversation A writes preference
conversation B retrieves preference
permission boundary unchanged
```

## 6. Web

目标能力：

- 原生 Web；
- 安全 Cookie；
- CORS allowlist；
- CSP 和安全响应头；
- 安全 Markdown；
- thread/run 级 SSE；
- immutable threadID；
-完整五模块演示。

## 7. Storage

当前 Schema 管理：

- 启动时 `CREATE TABLE IF NOT EXISTS` 建表；
- approvals 表主键兼容迁移；
- 版本化升级通过 `schema_migrations` 记录并要求幂等；

其他目标能力：

- 外键和索引；
- owner 复合查询；
- 数据库生成 ID；
- Approval CAS；
-多表事务；
-InMemory/SQLite contract。

## 8. Tool 安全

目标能力：

- 默认 workspace；
- symlink/junction 防逃逸；
- 敏感文件拒绝；
- 原子写入；
- Shell 按 ApprovalMode 执行：`plan` 拒绝、`accept_edits` 或默认 ask 策略审批、`auto` 仍受 ACL；
- 最小进程环境；
- WebFetch SSRF/redirect/size/cancel；
- MCP 统一 Executor；
-脱敏 AuditSink。

## 9. 自动化

```powershell
gofmt -w <changed-go-files>
go build ./...
git diff --check
```

## 10. 现场演示

1. admin/visitor 权限差异；
2. 危险 Tool 批准；
3. 危险 Tool 拒绝；
4. 6 子 Agent 路由；
5. 长对话裁剪和摘要；
6. 会话 A/B 跨会话 Memory；
7. SQLite 重启恢复。

## 11. 目标完成顺序

```text
Identity/Owner
  -> Executor/Approval
  -> ReAct/Supervisor
  -> Context/Memory
  -> Web/Storage Security
  -> Live Demonstration
  -> Final Acceptance
```
