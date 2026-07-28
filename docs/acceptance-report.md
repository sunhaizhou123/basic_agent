# 验收报告

> 对照 WPS 作业文档逐项验收，2026-07-23

## 模块 01：登录用户权限管理

### 基础题目要求验收

| # | 要求 | 实现位置 | 验收方式 | 结果 |
|---|------|---------|---------|------|
| 1 | 登录入口，校验凭证后创建 Session 返回 sessionId | `handler/auth.go:Login` → `sessionStore.Create` → 返回 sessionId | `TestLogin_Success` | ✅ |
| 2 | 未携带或错误 sessionId 被拒绝 | `auth/middleware.go:AuthMiddleware` → 401 | `TestAuthMiddleware_NoSessionID`, `TestAuthMiddleware_InvalidSessionID` | ✅ |
| 3 | 每次调用校验 sessionId 合法性 | `AuthMiddleware` 对所有 `/api/v1/` 路由生效 | `TestAuthMiddleware_ValidSession` | ✅ |
| 4 | RBAC：至少两种角色，权限达工具级 | `auth/rbac.go:RolePermissions` — admin("*") vs visitor(白名单，无 delete_user) | `TestACLAllow_AdminDeleteUser`, `TestACLDeny_VisitorDeleteUser` | ✅ |
| 5 | 框架统一拦截：调用工具前集中校验 | `agent/registry.go:aclTool` — 最外层包装，工具内部零权限代码 | `TestACLTool_VisitorDenied`, `TestWrapperChain_ACLBeforeHITL` | ✅ |
| 6 | 越权拒绝将原因回灌给 LLM | `aclTool.InvokableRun` 返回 "当前用户无权调用" 字符串 | `TestWrapperChain_ACLBeforeHITL` — 验证返回字符串包含"无权" | ✅ |
| 7 | 多用户隔离：会话和记忆严格隔离 | `isOwner()` 精确匹配 + `ListPendingByUser` + `MemoryHandler` 隔离检查 | `TestMultiUserIsolation`, `TestMultiUserIsolation_LoginDifferentSessions` | ✅ |
| 8 | userId/thread_id 作为隔离键 | threadID 格式 `{userID}_{timestamp}`，所有数据按此隔离 | `TestIsOwner` — 精确分隔符匹配 | ✅ |
| 9 | 身份上下文沿调用链透传，对 LLM 隐藏 | `AuthContext` 通过 `context.WithValue` 透传，不进入 LLM 消息 | `TestAuthContextPropagation` | ✅ |
| 10 | Web 动态页面 | `web/` — 登录/注册/聊天/审批/记忆/用户管理 | 手动验证 | ✅ |
| 11 | SessionStore 接口必交付 | `auth/session.go:SessionStore` — InMemory + SQLite 双实现 | `TestSessionValidation_ValidSession` | ✅ |

### 技术约束验收

| # | 约束 | 验收 | 结果 |
|---|------|------|------|
| 1 | Web 动态页面承载权限演示 | 前端可 admin/visitor 分别登录，演示权限差异 | ✅ |
| 2 | 仅 Go 一种语言 | 全部 Go 实现（含前端纯 HTML/JS） | ✅ |
| 3 | 工具级 ACL 框架统一拦截 | `aclTool` 在包装层，非工具内部 | ✅ |
| 4 | 多用户隔离 | `isOwner` 精确匹配 + `ListPendingByUser` | ✅ |
| 5 | SessionStore 接口必交付 | `SessionStore` 接口 + `InMemorySessionStore` | ✅ |

---

## 模块 02：人机协同

### 基础题目要求验收

| # | 要求 | 实现位置 | 验收方式 | 结果 |
|---|------|---------|---------|------|
| 1 | Web 动态页面承载 HITL 交互 | `web/` — 中断展示与审批弹窗 | 手动验证 | ✅ |
| 2 | interrupt/resume 核心机制 | `hitl/interrupt.go:InterruptForApproval` → `compose.Interrupt` → `handler/hitl.go:Approve` → `Runner.ResumeWithParams` | 代码审查 — interrupt 通过 compose.Interrupt 实现，resume 通过 Runner.ResumeWithParams | ✅ |
| 3 | CheckpointStore 抽象接口 | `hitl/checkpoint.go:CheckpointStore` — save/load/delete + InMemory + SQLite | `TestInMemoryCheckpointStore` | ✅ |
| 4 | 批准/拒绝模式 | `handler/hitl.go:Approve/Reject` — 更新状态 + 恢复执行 | `TestApprovalFlow_Approve`, `TestApprovalFlow_Reject` | ✅ |
| 5 | 进程内恢复 | `Runner.ResumeWithParams` 同一 runID | 手动验证 | ✅ |

### 技术约束验收

| # | 约束 | 验收 | 结果 |
|---|------|------|------|
| 1 | Web 动态页面 | 前端 HITL 弹窗 | ✅ |
| 2 | 仅 Go 一种语言 | 全部 Go 实现 | ✅ |
| 3 | CheckpointStore 接口必交付 | `CheckpointStore` 接口 + `InMemoryCheckpointStore` | ✅ |
| 4 | 恢复语义明确 | `docs/architecture.md` 明确说明"节点重跑" | ✅ |
| 5 | 身份与会话复用模块1 | 审批接口验证用户身份 | ✅ |

---

## 模块 03：多 Agent 与工具调用

### 基础题目要求验收

| # | 要求 | 实现位置 | 验收方式 | 结果 |
|---|------|---------|---------|------|
| 1 | Tool 抽象 + ToolRegistry | `utils.InferTool` 自动生成 Schema + `ToolRegistry` 注册查询 | `TestToolRegistry_ListTools` | ✅ |
| 2 | ReAct 循环 + MaxIterations 兜底 | `agent/react.go:NewReActAgent` — `adk.NewChatModelAgent` + MaxIterations=10 | 代码审查 | ✅ |
| 3 | Supervisor 中心路由至子 Agent | `agent/supervisor.go:NewSupervisorAgent` — 6个子Agent | 代码审查 | ✅ |

### 技术约束验收

| # | 约束 | 验收 | 结果 |
|---|------|------|------|
| 1 | 仅 supervisor 模式 | 无其他协作模式 | ✅ |
| 2 | 子 Agent 内部统一 ReAct | 每个子 Agent 使用 `NewReActAgent` | ✅ |
| 3 | 三框架对比文档 | `docs/framework-comparison.md` — LangGraph/LangGraph4j/Eino | ✅ |

---

## 模块 04：上下文管理

### 基础题目要求验收

| # | 要求 | 实现位置 | 验收方式 | 结果 |
|---|------|---------|---------|------|
| 1 | 按消息数裁剪 | `ctxmgr/trim.go:TrimByMessageCount` | `TestTrimByMessageCount_SystemPreserved` | ✅ |
| 2 | 按 Token 数裁剪 + TokenCounter | `ctxmgr/window.go:TrimByTokenCount` + `EstimatingTokenCounter` | `TestTrimByTokenCount`, `TestEstimatingTokenCounter` | ✅ |
| 3 | 摘要压缩 | `ctxmgr/summarizer.go:Summarizer.CompressIfNeeded` — LLM 驱动 | 代码审查 | ✅ |
| 4 | 长对话演示 | 多轮对话自动裁剪 + 摘要 | 手动验证 | ✅ |

### 技术约束验收

| # | 约束 | 验收 | 结果 |
|---|------|------|------|
| 1 | 仅 Go 实现 | 全部 Go | ✅ |
| 2 | 使用 LLM 摘要 | `Summarizer.generateSummary` 调用 `chatModel.Generate` | ✅ |

---

## 模块 05：记忆管理

### 基础题目要求验收

| # | 要求 | 实现位置 | 验收方式 | 结果 |
|---|------|---------|---------|------|
| 1 | 短期记忆 save/load 按 thread_id 隔离 | `memory/checkpoint_store.go:CheckpointStore` | `TestInMemoryCheckpointStore_DifferentThreads` | ✅ |
| 2 | 长期记忆 put/get 按 userId 隔离 | `memory/memory_store.go:MemoryStore` | `TestInMemoryMemoryStore_UserIsolation` | ✅ |
| 3 | InMemory 双实现 | `InMemoryCheckpointStore` + `InMemoryMemoryStore` | 测试无需外部依赖 | ✅ |
| 4 | 跨会话偏好记忆 | `handler/chat.go` 自动注入偏好 + `MemoryStore` | `TestInMemoryMemoryStore_CrossSession` | ✅ |

### 技术约束验收

| # | 约束 | 验收 | 结果 |
|---|------|------|------|
| 1 | 仅 Go 实现 | 全部 Go | ✅ |
| 2 | 短期与长期分层 | `CheckpointStore` ≠ `MemoryStore`，不同包不同接口 | ✅ |
| 3 | 存储后端可替换 | 接口抽象 + InMemory/SQLite 双实现 | ✅ |
| 4 | userId 作为长期记忆命名空间 | 从 `AuthContext` 获取 | ✅ |

---

## 安全审计验收

| # | 检查项 | 验收 | 结果 |
|---|--------|------|------|
| 1 | Tool 越权拦截 | aclTool 最外层 | ✅ |
| 2 | Session 越权 | AuthMiddleware 校验 | ✅ |
| 3 | 多用户数据隔离 | handler 层 + isOwner | ✅ |
| 4 | 密码哈希 | bcrypt | ✅ |
| 5 | 无 API Key 硬编码 | .env + os.Getenv | ✅ |
| 6 | 路径穿越防护 | safe_path.go | ✅ |
| 7 | isOwner 精确匹配 | 分隔符匹配 | ✅ |
| 8 | 审批越权验证 | handler/hitl.go | ✅ |
| 9 | ListUsers 无密码泄露 | userPublicInfo 过滤 | ✅ |

---

## 构建与测试验收

| # | 检查项 | 验收 | 结果 |
|---|--------|------|------|
| 1 | `go build ./...` 通过 | 无编译错误 | ✅ |
| 2 | `go test ./...` 全部通过 | 10 个包有测试，全部 PASS | ✅ |
| 3 | 预置账号可登录 | admin/admin123 + visitor/visitor123 | ✅ |

---

## 现场演示验收清单

| # | 演示场景 | 预期行为 | 结果 |
|---|---------|---------|------|
| 1 | admin 登录 → 问"删除用户 test" | 触发 HITL 审批（admin 跳过），工具执行 | 待演示 |
| 2 | visitor 登录 → 问"删除用户 test" | ACL 拦截，回灌"无权调用" | 待演示 |
| 3 | visitor 调用写文件 → 审批弹窗 | 中断 → 批准 → 执行 | 待演示 |
| 4 | 长对话 → 上下文自动裁剪 | 不超窗口、不报错 | 待演示 |
| 5 | 保存偏好 → 新会话 → 自动读取 | 偏好影响回答 | 待演示 |
