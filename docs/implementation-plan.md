# 完成态实施计划

## 1. 需求与架构

交付：

- WPS 五模块需求分析；
- 需求矩阵；
- 目标架构；
- 三框架对比；
- 完成定义。

验收：

- 所有需求 ID 可追溯到设计和实现；
- 文档不引入 WPS 正文之外的评分或提交规则。

## 2. 身份与 owner

交付：

- User、Role、bcrypt；
- SessionStore InMemory/SQLite；
- AuthMiddleware；
- owner-scoped Thread/Checkpoint/Memory；
- Session 安全 Cookie；
- API/模型/日志脱敏。

验收：

- 非法 Session 401；
-未知角色 deny；
-跨用户读写删除拒绝；
-全链路无 bearer。

## 3. ToolRegistry 与 ToolExecutor

交付：

- ToolInfo、Schema、ToolMeta；
- 重名和完整性校验；
- Executor 固定流水线；
- ToolResult；
- timeout/cancel；
- output budget；
- AuditSink；
- ApprovalMode：`plan`、`accept_edits`、`auto`，并支持子 Agent 继承或独立配置。

验收：

- lookup/schema/path/ACL/permission/approval 每阶段短路；
- 路径沙箱预校验：超界路径在审批弹出前返回 `path_denied`，不消费审批；
- raw Tool 调用次数准确；
-所有 Tool 类型无旁路。

## 4. HITL

交付：

- InterruptPayload；
- ApprovalStore；
- CheckpointStore；
- interrupt/resume；
- approve/reject；
- replay/expiry/mismatch 防护；
- OriginalCaller 恢复；
- 安全 DTO；
- ApprovalMode 持久化并跨 interrupt/resume 恢复。

验收：

- approve=1；
- reject=0；
- replay=0；
-第二危险 Tool 再中断；
-审批者不提升调用者权限。

## 5. Provider 与 ReAct

交付：

- OpenAI-compatible Provider；
- Eino Adapter；
- scripted Fake；
- ReAct；
- MaxIterations；
- stream/error/cancel。

验收：

- ToolCall → ToolResult → next model → final；
- ToolCallID 匹配；
-超限稳定终止；
- 演示无需真实 API Key。

## 6. Supervisor

交付：

```text
explorer_agent
planner_agent
implementation_agent
reviewer_agent
research_agent
```

验收：

- 基础子 Agent 数量为 5；
- 每个子 Agent 使用 ReAct；
-child tools 是 parent allow set 子集；
-无递归；
-cancel/deadline/identity/approval 传播。

## 7. Context

交付：

- TokenCounter；
-消息数裁剪；
-Token 裁剪；
-Tool 配对；
-LLM 摘要；
-final token validation；
-untrusted data boundary。

验收：

-system 保留；
-Tool 组完整；
-final tokens 合规；
-长对话持续运行。

## 8. Memory

交付：

- CheckpointStore；
-长期记忆 Service/Repository；
-Checkpoint InMemory/SQLite 与长期记忆 SQLite Repository；
-owner/thread 和 tenant/user/scope namespace；
-跨会话偏好；
-并发控制。

验收：

-两后端 contract；
-State roundtrip；
-跨用户隔离；
-会话 A 写、B 读。

## 9. Web

交付：

-登录和用户角色；
-Chat/Thread；
-HITL；
-Memory；
-Task/Background；
-安全 Cookie/CORS/CSP/Markdown；
-thread/run SSE 隔离。

验收：

-五模块现场演示；
-并发流无串扰；
-切换 thread 无错投；
-DOM 无 bearer。

## 10. Tool 与外部安全

交付：

-默认 workspace；
-resolved path 校验；
-原子写入和批量一致性；
-Shell 按 ApprovalMode 执行且始终受 ACL 约束；
-WebFetch SSRF/redirect/size/cancel；
-MCP Executor Adapter；
-脱敏 Audit。

验收：

-traversal/symlink/junction 拒绝；
-私网/metadata 拒绝；
-超时和取消生效；
-外部内容不升权。

## 11. SQLite

交付：

- 启动时 `CREATE TABLE IF NOT EXISTS` 建表；
- `migrateApprovalsTable()` 兼容旧 approvals 主键；
- 使用 `schema_migrations` 管理版本化 Migration，并验证重复执行幂等；
-外键和索引；
-数据库生成 ID；
-Approval 条件更新；
-多表事务。

验收：

-启动建表可重复执行；
-approvals 兼容迁移后数据完整；
-owner/State roundtrip；
-服务重启后继续写入。

## 12. 最终验证

```powershell
gofmt -w <changed-go-files>
go build ./...
git diff --check
```

现场演示：

1. 权限差异；
2. HITL；
3. 5 子 Agent 路由；
4. 长对话；
5. 跨会话 Memory；
6. SQLite 恢复。

## 13. 完成定义

```text
WPS Requirements
  + Production Wiring
  + Positive Tests
  + Negative/Security Tests
  + Automated Commands
  + Live Demonstration
  = Accepted
```
