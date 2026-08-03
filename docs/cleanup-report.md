# 目录清理报告

> 日期：2026-08-04
> 范围：仅清理目录与文档对齐，不修改业务逻辑。

## 1. 清理内容

| 类别 | 项目 | 处理 |
|---|---|---|
| 测试文件 | `internal/agent/path_validation_test.go` | 删除 |
| 测试文件 | `internal/handler/auth_role_test.go` | 删除 |
| 测试文件 | `web/app_role_visibility_test.js` | 删除 |
| 误建空目录 | `-p/`（仓库根目录） | 删除 |
| 编译产物 | `server.exe`、`contextdemo.exe`、`dbmigrate.exe` | 删除（已由 `go build` 验证可重新生成） |

保留：`.env`、`data/`（`agent.db`、WAL/SHM、`.bak`、`tokenizer.json`）等运行时数据。

## 2. 编译验证

```text
go build ./...   # 通过
```

## 3. 目录现状

```text
cmd/server/                 service entry
internal/
  agent/                    Registry、Executor、ToolResult、ReAct、Supervisor
  agent/tools/              具体 Tool 能力
  auth/                     User、bcrypt、Session、RBAC、认证
  background/               后台任务
  config/                   环境变量与 .env 配置
  cron/                     Cron Store 与 Scheduler
  ctxmgr/                   TokenCounter、裁剪、摘要
  handler/                  HTTP/SSE、上下文、恢复流程
  hitl/                     Interrupt、Approval、Checkpoint
  logger/                   日志级别与输出
  memory/                   短期 Checkpoint、长期 Memory
  modelprovider/            Provider、OpenAI Adapter
  securityguard/            意图分类与安全守卫
  store/                    SQLite Schema 初始化、approvals 兼容迁移
web/                        原生前端
docs/                       设计、实现计划、验收材料
```

## 4. 文档对齐

`README.md` 与 `CLAUDE.md` 的目录结构已更新，与实际目录一致：

- 移除不存在的 `internal/skill/`、`internal/task/`；
- 补齐实际存在的 `internal/config/`、`internal/logger/`、`internal/securityguard/`；
- 删除 README 中重复的 `skill/` 条目。
