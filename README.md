# 奶包 Agent 基础框架

基于 **Go + Eino (CloudWeGo)** 的 Agent 基础框架，涵盖五大核心模块：认证权限 / 人机协同 / 多Agent工具 / 上下文管理 / 记忆管理。

源自星云训练营实训作业。

## 架构概览

```
cmd/server/main.go          # 入口
internal/
├── auth/                    # 模块01：认证权限
│   ├── auth.go              #   AuthContext 上下文透传
│   ├── session.go           #   SessionStore 接口 + InMemory
│   ├── sqlite_session.go    #   SQLite 版 SessionStore
│   ├── rbac.go              #   RBAC 权限 + UserStore + InMemory
│   ├── sqlite_user.go       #   SQLite 版 UserStore
│   ├── middleware.go        #   ACLInterceptor 框架统一拦截 + Gin 中间件
│   └── errors.go            #   自定义错误类型
├── hitl/                    # 模块02：人机协同
│   ├── checkpoint.go        #   CheckpointStore 接口 + InMemory (字节级)
│   ├── sqlite_checkpoint.go #   SQLite 版
│   ├── approval.go          #   ApprovalStore 审批记录 + InMemory
│   ├── sqlite_approval.go   #   SQLite 版
│   └── interrupt.go         #   InterruptForApproval + 侧信道 + 旁路
├── agent/                   # 模块03：多Agent与工具
│   ├── react.go             #   ReAct Agent (adk.NewChatModelAgent)
│   ├── supervisor.go        #   Supervisor 中心路由
│   ├── registry.go          #   ToolRegistry + ACL/HITL/Budget 三层包装
│   ├── result_budget.go     #   Budget 工具结果截断
│   └── tools/               #   内置工具集
│       ├── weather.go       #     天气查询
│       ├── calculator.go    #     计算器
│       ├── delete_user.go   #     删除用户（危险演示）
│       ├── file_*.go        #     文件读写编辑搜索
│       ├── shell_bash.go    #     Shell 执行
│       ├── web_*.go         #     网页获取/搜索
│       ├── task_tracker.go  #     任务追踪
│       ├── cron_manager.go  #     定时任务
│       └── mcp_docs.go      #     钉钉/WPS 文档
├── ctxmgr/                  # 模块04：上下文管理
│   ├── trim.go              #   TrimByMessageCount + tool 配对保护
│   ├── window.go            #   TrimByTokenCount
│   ├── token_counter.go     #   TokenCounter 接口 + EstimatingTokenCounter
│   └── summarizer.go        #   Summarizer LLM 摘要压缩
├── memory/                  # 模块05：记忆管理
│   ├── checkpoint_store.go  #   短期记忆接口 (threadID 隔离)
│   ├── memory_store.go      #   长期记忆接口 (userID 隔离)
│   ├── inmemory_checkpoint.go
│   ├── inmemory_memory.go
│   ├── sqlite_checkpoint.go
│   └── sqlite_memory.go
├── handler/                 # Web API 层
│   ├── router.go            #   路由配置 + admin 中间件
│   ├── auth.go              #   登录/注册/登出/用户管理
│   ├── chat.go              #   SSE 流式聊天 + 上下文管理
│   ├── hitl.go              #   审批 API (approve/reject/status)
│   ├── memory.go            #   记忆 API
│   ├── task.go              #   任务 API
│   ├── tool.go              #   工具列表 API
│   ├── docparse.go          #   PDF/DOCX 解析
│   └── skill.go             #   技能列表 API
├── skill/                   # 技能系统
│   └── registry.go          #   技能注册中心 + AgentTool 构建
├── store/sqlite.go          # SQLite 数据库初始化
├── config/config.go         # 配置加载 (.env)
├── mcp/                     # MCP 客户端适配
├── cron/                    # 定时任务调度器
├── task/                    # 任务追踪存储
├── background/              # 后台任务管理
web/                         # 前端页面
├── index.html
├── style.css
└── app.js
```

## 五大模块

### 01 认证权限
- 登录获取 sessionId → 每次请求校验合法性 → RBAC 定工具权限 → **ACLInterceptor 框架统一拦截越权回灌** → 多用户隔离不串
- 两级角色：`admin`（全部工具，唯一预置账号 admin/admin123）/ `visitor`（只读工具 + 个人偏好记忆，所有注册账号默认为 visitor）
- **核心设计**：权限校验集中在 `aclTool` 包装层，工具内部零权限代码——新增工具无需手写校验
- SessionStore 接口 + InMemory/SQLite 双实现，支持 TTL 过期

### 02 人机协同
- 危险工具调用前 `compose.Interrupt` 中断存状态 → Web 页面 yes/no 审批 → `Runner.ResumeWithParams` 进程内恢复续跑
- `DeleteUserTool` 为危险工具演示（HITLRequired：admin 也需审批）
- `WriteTool` / `BashTool` 为 Destructive+HITL 演示（仅 admin 可调用，visitor 无权访问）
- **恢复语义**：节点重跑——恢复时从中断的工具调用节点重新执行，已审批的跳过中断

### 03 多Agent与工具
- `adk.NewChatModelAgent` 实现 ReAct 循环（MaxIterations 默认 10 兜底，防止死循环）
- `adk.NewAgentTool` 实现 Supervisor 中心路由分派汇总
- 3 个静态子 Agent：math_agent / research_agent / workspace_agent
- 工具通过 `utils.InferTool` 注册，自动生成 JSON Schema
- **三层包装链**：rawTool → budgetTool（结果截断）→ hitlTool（人机协同）→ aclTool（RBAC 拦截）
- 三框架对比文档：[docs/framework-comparison.md](docs/framework-comparison.md)

### 04 上下文管理
- `TrimByMessageCount`：system 永留，tool_call/tool 配对不拆散
- `TrimByTokenCount` + `TokenCounter` 接口：按 token 裁剪，CJK/非CJK 分别估算
- `Summarizer`：超阈值（默认 80%）时 LLM 驱动摘要压缩
- 长对话自动裁剪，保证不超窗口不报错

### 05 记忆管理
- **两套独立抽象**：`CheckpointStore`（短期，threadID 隔离）≠ `MemoryStore`（长期，userID 隔离）
- InMemory + SQLite 双实现，接口抽象，业务代码无需改动即可切换
- 跨会话记忆：会话 A 写偏好，会话 B 自动读取注入 system prompt
- userId/threadId 均取自 `AuthContext`，从源头保障多用户隔离

## 快速开始

### 1. 配置

```bash
cp .env.example .env
# 编辑 .env 填入 API Key
```

`.env` 格式：

```bash
OPENAI_API_KEY=sk-xxx
OPENAI_BASE_URL=https://api.deepseek.com/v1
MODEL_NAME=deepseek-v4-flash
SERVER_PORT=8080
```

> 支持任何 OpenAI 兼容 API（DeepSeek、智谱 GLM、OpenAI 等）

### 2. 启动

```bash
go run cmd/server/main.go
```

### 3. 访问

浏览器打开 **http://localhost:8080**

### 4. 演示账号

| 账号 | 密码 | 角色 | 权限 |
|------|------|------|------|
| admin | admin123 | 管理员 | 全部工具（唯一预置，不可通过注册创建） |
| visitor | visitor123 | 访客 | 只读工具 + 个人偏好记忆（所有注册账号默认此角色） |

## 演示要点

1. **权限差异**：用 admin 问"删除用户test"可触发 HITL 审批；用 visitor 同样问题被 ACL 拦截并回灌原因给 LLM
2. **人机协同**：visitor 调用写入/命令等危险工具 → Agent 中断等待审批 → 审批页批准/拒绝 → 恢复执行
3. **多Agent路由**：文件操作 → file_agent，命令执行 → shell_agent，网络搜索 → web_agent，任务管理 → task_agent
4. **上下文裁剪**：长对话自动裁剪旧消息 + LLM 摘要压缩，不超窗口不报错
5. **跨会话记忆**：记忆页保存偏好 → 新建会话后自动读取并影响回答

## Tool 包装链

```
原始工具调用 (由 LLM 发起)
  → aclTool:     RBAC 检查 (权限不足直接拒绝，不触发 HITL)
  → hitlTool:    人机协同 (只读跳过 / admin 跳过 / 需审批 → InterruptForApproval)
  → budgetTool:  结果截断 (超过 30KB 的工具结果自动截断，UTF-8 安全)
  → 原始工具执行
```

**关键设计**：ACL 在 HITL 之前，确保权限不足时不触发不必要的审批提示。

## API 路由

| 方法 | 路径 | 说明 | 认证 |
|------|------|------|------|
| POST | /api/v1/auth/login | 登录 | ❌ |
| POST | /api/v1/auth/register | 注册 | ❌ |
| POST | /api/v1/auth/logout | 登出 | ✅ |
| GET | /api/v1/auth/me | 当前用户 | ✅ |
| GET | /api/v1/users | 用户列表 | admin |
| POST | /api/v1/users | 创建用户 | admin |
| PUT | /api/v1/users/:id/role | 修改角色 | admin |
| POST | /api/v1/chat/send | SSE 流式聊天 | ✅ |
| GET | /api/v1/chat/history/:threadId | 聊天历史 | ✅ |
| GET | /api/v1/chat/threads | 线程列表 | ✅ |
| POST | /api/v1/chat/threads | 创建线程 | ✅ |
| GET | /api/v1/chat/context/:threadId | 上下文用量 | ✅ |
| GET | /api/v1/hitl/pending | 待审批列表 | ✅ |
| POST | /api/v1/hitl/approve/:runId | 批准 | ✅ |
| POST | /api/v1/hitl/reject/:runId | 拒绝 | ✅ |
| GET | /api/v1/hitl/status/:runId | 运行状态 | ✅ |
| GET | /api/v1/memory/:userId | 读取记忆 | ✅ |
| POST | /api/v1/memory/:userId | 写入记忆 | ✅ |
| GET | /api/v1/tools | 工具列表 | ✅ |
| GET | /api/v1/tasks | 任务列表 | ✅ |
| GET | /api/v1/skills | 技能列表 | ✅ |

## 测试

```bash
go test ./...
```

### 测试覆盖

| 包 | 测试文件 | 覆盖场景 |
|---|---------|---------|
| auth | auth_test.go | ACL 允许/拒绝、Session 校验/过期、多用户隔离、密码哈希、AuthContext 传播、RBAC 通配符 |
| agent | agent_test.go | ToolMeta 默认 fail-closed、ACL wrapper 集成、HITLRequired 语义、包装链顺序、子Agent权限不扩大、budget 截断、UTF-8 安全 |
| hitl | hitl_test.go | 中断/恢复、审批旁路、PendingDesc 按 runID、审批用户隔离、批准/拒绝流程 |
| ctxmgr | ctxmgr_test.go | System 消息保留、Tool 配对保护、Token 计数(CJK/ASCII/混合)、Token 裁剪 |
| memory | memory_test.go | CheckpointStore save/load/delete/隔离、MemoryStore put/get/list/delete/隔离、跨会话记忆、Upsert |
| handler | handler_test.go | isOwner 精确匹配 |
| handler | handler_integration_test.go | 登录成功/失败、注册成功/重复、认证中间件(无/非法/合法session)、ListUsers无密码泄露、多用户隔离 |

## 技术栈

- **语言**：Go 1.25
- **Agent 框架**：[Eino](https://github.com/cloudwego/eino) v0.9.12 (CloudWeGo/字节跳动)
- **Web 框架**：Gin
- **数据库**：SQLite (modernc.org/sqlite, 纯 Go 实现)
- **密码**：bcrypt (golang.org/x/crypto)
- **LLM**：任意 OpenAI 兼容 API (DeepSeek / 智谱 GLM / OpenAI)
- **前端**：原生 HTML + CSS + JS（无构建依赖）

## 文档

- [需求矩阵](docs/requirements-matrix.md) — WPS 作业文档需求对照
- [差距分析](docs/gap-analysis.md) — 需求 vs 实现差距追踪
- [架构设计](docs/architecture.md) — 架构图、调用链、恢复语义
- [当前状态审计](docs/current-state-audit.md) — 代码审计结果
- [三框架对比](docs/framework-comparison.md) — LangGraph / LangGraph4j / Eino 对比
- [验收报告](docs/acceptance-report.md) — 作业要求逐项验收

## 安全设计

### 安全原则

| 原则 | 实现 |
|------|------|
| **Fail Closed** | 未知角色、无 AuthContext、RolePermissions 缺失均拒绝，不得默认允许 |
| **纵深防御** | ACL 在 HITL 之前（权限不足不触发审批），多层级拦截 |
| **最小权限** | 子 Agent 工具集 ⊆ 父 Agent 工具集，Supervisor 不持有直接写权限 |
| **数据隔离** | 所有数据操作按 userId 验证，threadId 精确匹配（userID="1" 不误匹配 "10_xxx"） |
| **密码安全** | bcrypt 哈希存储，ListUsers 不返回密码字段 |
| **API Key** | 仅从环境变量或 .env 获取，不写入源码、测试、日志 |

### 不信任边界

- 外部 MCP 工具返回内容默认不可信
- Web Fetch / Web Search 返回内容默认不可信
- 审批请求验证调用者身份（拒绝伪造审批）
- 工具参数以 JSON Schema 校验（拒绝畸形输入）
