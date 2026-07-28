# 增量实施计划

状态只使用：`未开始`、`进行中`、`已实现未验证`、`已验证`、`无法验证`。

| 步骤 | 需求 ID | 修改文件 | 前置依赖 | 测试 | 验收标准 | 状态 |
|---|---|---|---|---|---|---|
| 1. 建立真实需求与审计基线 | 全部 | `docs/requirements-*.md`, `docs/current-state-audit.md` | WPS 正文、CLAUDE.md | `go build/test/vet` 基线 | 不再使用虚假“全通过”状态 | 已验证 |
| 2. 参考项目洁净室研究 | ARCH-* | `docs/reference-projects.md` | 两参考仓库只读 | 最终检查参考仓库 Git 状态 | 只有设计结论，无复制/写入 | 进行中 |
| 3. 对话 owner 存储级隔离 | ISOLATION-001, SEC-SESSION-OWNER-001, MEMORY-001/007 | `internal/memory/*checkpoint*`, `internal/handler/chat.go`, `internal/store/sqlite.go` | AuthContext | InMemory/SQLite owner tests；Handler cross-user test | A 无法 load/save/delete B 的 thread；State 完整持久化 | 未开始 |
| 4. 修复 HITL 一次性审批 | HITL-002/003/004/006, SEC-APPROVAL-001 | `internal/hitl/*`, `internal/handler/hitl.go`, `internal/agent/executor.go` | owner-scoped thread | approve/reject/replay/expiry/admin-approver tests | approve 一次；reject 零次；按原调用者身份恢复 | 未开始 |
| 5. Registry 与 Executor 分离 | TOOL-001/002, REGISTRY-001/002, ARCH-EXECUTOR-001 | `internal/agent/registry.go`, `internal/agent/executor.go`, `internal/agent/result_budget.go` | HITL decision context | duplicate/unknown/schema/ACL/policy/permission/result/audit tests | 所有注册 Tool 经固定流水线，默认 fail closed | 未开始 |
| 6. Provider Adapter 与 Fake | ARCH-PROVIDER-001, TEST-PROVIDER-001 | `internal/modelprovider/*`, `cmd/server/main.go` | Eino model interface | Fake sequence/provider error tests | Runtime 不 import OpenAI SDK；测试无 API Key | 未开始 |
| 7. Agent Loop 端到端测试 | REACT-001/002/003, TEST-E2E-001 | `internal/agent/runtime_test.go` | Executor + Fake Provider | Tool Call→Result→next model→final | 第二次模型输入含正确 ToolCallID；MaxIterations 停止 | 未开始 |
| 8. 收敛 supervisor/子 Agent | SUPERVISOR-001/002, SEC-SUBAGENT-001 | `cmd/server/main.go`, `internal/agent/supervisor.go`, `internal/skill/registry.go` | Executor adapters | tool subset/no recursion tests | 3 个子 Agent，深度 1，权限不扩大 | 未开始 |
| 9. Context/Compaction 修复 | CTX-001..007 | `internal/ctxmgr/*` | Fake Provider | system budget、pair、summary、invalid limits | 最终输入不超预算；固定上下文超限显式报错 | 未开始 |
| 10. Memory 完整性与并发 | MEMORY-001..007 | `internal/memory/*`, memory tools | owner store | copy/isolation/cross-session/concurrency | owner 隔离，InMemory/SQLite 行为一致 | 未开始 |
| 11. Tool 安全加固 | SEC-PATH-001, SEC-TIMEOUT-001 | `internal/agent/tools/safe_path.go`, file/web/shell tools | Executor | traversal/symlink/timeout/cancel/SSRF tests | 默认工作区边界；超时取消标准化；私网 URL 拒绝 | 未开始 |
| 12. 身份/API/前端加固 | ROLE-001, WEB-IDENTITY-001, WEB-HITL-001 | `internal/auth/*`, `internal/handler/*`, `web/*`, config | 核心链稳定 | role whitelist、cookie/CORS、password storage、XSS tests/manual | 角色 fail closed；前端不持久化密码；演示可用 | 未开始 |
| 13. MCP 与外部信任复核 | SEC-MCP-001 | `internal/mcp/*`, MCP Tool adapters | Executor | MCP ACL/metadata test | 无 raw call 旁路，输出标记 untrusted | 未开始 |
| 14. 全量验证与竞态检查 | 全部 | 全项目 | 以上步骤 | fmt/build/vet/test/race | 全命令真实通过或如实记录环境限制 | 未开始 |
| 15. README 与验收报告 | DOC-ACCEPTANCE-001 | `README.md`, `CLAUDE.md`, `docs/acceptance-report.md` | 最终验证结果 | 命令和报告交叉核对 | 每项需求有实现、测试、命令和真实状态 | 未开始 |

## 每步执行规则

```text
确认需求
  -> 阅读相关现有实现与调用点
  -> 先补失败测试
  -> 最小实现
  -> gofmt
  -> 模块测试
  -> go build ./...
  -> go test ./...
  -> 更新矩阵和计划状态
```

## 重大重构说明

### Tool Registry / Executor

- 重构原因：当前 Registry 在注册时构造 ACL/HITL/Budget 包装，既负责发现又负责执行；空 `ToolMeta` 绕过 HITL，重名静默覆盖。
- 涉及需求：`TOOL-002`、`REGISTRY-001`、`ARCH-EXECUTOR-001`、`SEC-FAIL-CLOSED-001`。
- 保留兼容：继续使用 Eino `InvokableTool` 和 ADK，不创建另一套 Runtime；通过 Executor adapter 向模型暴露同样的 ToolInfo。
- 验证：未知/重名/Schema/ACL/Permission/Approval/timeout/result/audit 测试。

### owner-scoped CheckpointStore

- 重构原因：`Load(threadID)` 无法在存储层证明 owner，`chat.Send` 可直接加载客户端提供的他人 thread。
- 涉及需求：`ISOLATION-001`、`MEMORY-001/007`、`SEC-SESSION-OWNER-001`。
- 保留兼容：仍使用 `memory.CheckpointStore` 和 threads 表；接口增加显式 owner，并兼容读取旧消息 JSON 后升级保存。
- 验证：跨用户 load/save/delete、SQLite 完整 State、Handler 403。

### HITL capability

- 重构原因：当前 approve/reject 都设置布尔 bypass；拒绝可能执行，批准可放行后续 Tool，管理员审批还会提升执行身份。
- 涉及需求：`HITL-003/006`、`SEC-APPROVAL-001`。
- 保留兼容：继续使用 Eino `compose.Interrupt` / `ResumeWithParams`；只替换恢复上下文的授权表达。
- 验证：批准一次、拒绝零次、重放拒绝、第二个危险 Tool 再中断、按原角色恢复。
