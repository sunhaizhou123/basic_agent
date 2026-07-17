# 星云训练营 Agent 基础框架

基于 **Go + Eino (CloudWeGo)** 的 Agent 基础框架，涵盖五大核心模块：认证权限 / 人机协同 / 多Agent工具 / 上下文管理 / 记忆管理。

## 架构概览

```
cmd/server/main.go          # 入口
internal/
├── auth/                    # 模块01：认证权限
│   ├── auth.go              #   AuthContext 上下文透传
│   ├── session.go           #   SessionStore 接口 + InMemory
│   ├── rbac.go              #   RBAC 权限 + UserStore
│   ├── middleware.go        #   ACLInterceptor 框架统一拦截 + Gin 中间件
│   └── errors.go            #   自定义错误类型
├── hitl/                    # 模块02：人机协同
│   ├── checkpoint.go        #   CheckpointStore 接口 + InMemory
│   ├── approval.go          #   ApprovalStore 审批记录
│   └── interrupt.go         #   InterruptForApproval 中断函数
├── agent/                   # 模块03：多Agent与工具
│   ├── react.go             #   ReAct Agent (adk.NewChatModelAgent)
│   ├── supervisor.go        #   Supervisor 中心路由 (adk.NewAgentTool)
│   ├── registry.go          #   ToolRegistry + ACL 包装层
│   └── tools/builtin.go     #   内置工具 (天气/计算器/grep/删除用户)
├── ctxmgr/                  # 模块04：上下文管理
│   ├── window.go            #   TrimByMessageCount + tool 配对保护
│   ├── trim.go              #   TrimByTokenCount
│   ├── token_counter.go     #   TokenCounter 接口 + EstimatingTokenCounter
│   └── summarizer.go        #   Summarizer LLM 摘要压缩
├── memory/                  # 模块05：记忆管理
│   ├── checkpoint_store.go  #   短期记忆接口 (threadID 隔离)
│   ├── memory_store.go      #   长期记忆接口 (userID 隔离)
│   ├── inmemory_checkpoint.go
│   └── inmemory_memory.go
├── handler/                 # Web API 层
│   ├── router.go            #   路由配置 + admin 中间件
│   ├── auth.go              #   登录/登出/用户管理
│   ├── chat.go              #   SSE 流式聊天
│   ├── hitl.go              #   审批 API
│   └── memory.go            #   记忆 API
├── config/config.go         # 配置加载 (.env)
web/                         # 前端页面
├── index.html
├── style.css
└── app.js
```

## 五大模块

### 01 认证权限
- 登录获取 sessionId → 每次请求校验合法性 → RBAC 定工具权限 → **ACLInterceptor 框架统一拦截越权回灌** → 多用户隔离不串
- 预置演示账号：`admin`（全部工具）/ `visitor`（仅部分工具）

### 02 人机协同
- 危险工具调用前 `compose.Interrupt` 中断存状态 → Web 页面 yes/no 审批 → `Runner.ResumeWithParams` 进程内恢复续跑
- `DeleteUserTool` 为危险工具演示

### 03 多Agent与工具
- `adk.NewChatModelAgent` 实现 ReAct 循环（MaxIterations 兜底）
- `adk.NewAgentTool` 实现 Supervisor 中心路由分派汇总
- 3 个子 Agent：math_agent / search_agent / general_agent
- 工具通过 `utils.InferTool` 注册，**ACL 校验集中在 `aclTool` 包装层，工具内部零权限代码**

### 04 上下文管理
- `TrimByMessageCount`：system 永留，tool_call/tool 配对不拆散
- `TrimByTokenCount` + `TokenCounter` 接口：按 token 裁剪
- `Summarizer`：超阈值时 LLM 驱动摘要压缩

### 05 记忆管理
- **两套独立抽象**：`CheckpointStore`（短期，threadID 隔离）≠ `MemoryStore`（长期，userID 隔离）
- 跨会话记忆：会话 A 写偏好，会话 B 自动读取注入 system prompt
- userId/threadId 均取自 `AuthContext`，不用全局变量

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
| admin | admin123 | 管理员 | 全部工具 |
| visitor | visitor123 | 访客 | 天气/计算器/grep |

## 演示要点

1. **权限差异**：用 admin 问"删除用户test"可触发；用 visitor 同样问题被 ACL 拦截回灌原因
2. **人机协同**：admin 问"删除用户test" → Agent 中断等待审批 → 审批页批准/拒绝 → 恢复执行
3. **多Agent路由**：数学题 → math_agent，天气查询 → search_agent，通用问题 → general_agent
4. **上下文裁剪**：长对话自动裁剪，不超窗口不报错
5. **跨会话记忆**：记忆页保存偏好 → 新建会话后自动读取

## API 路由

| 方法 | 路径 | 说明 | 认证 |
|------|------|------|------|
| POST | /api/v1/auth/login | 登录 | ❌ |
| POST | /api/v1/auth/logout | 登出 | ✅ |
| GET | /api/v1/auth/me | 当前用户 | ✅ |
| GET | /api/v1/users | 用户列表 | admin |
| POST | /api/v1/users | 创建用户 | admin |
| PUT | /api/v1/users/:id/role | 修改角色 | admin |
| POST | /api/v1/chat/send | SSE 流式聊天 | ✅ |
| GET | /api/v1/chat/history/:threadId | 聊天历史 | ✅ |
| GET | /api/v1/hitl/pending | 待审批列表 | ✅ |
| POST | /api/v1/hitl/approve/:runId | 批准 | ✅ |
| POST | /api/v1/hitl/reject/:runId | 拒绝 | ✅ |
| GET | /api/v1/hitl/status/:runId | 运行状态 | ✅ |
| GET | /api/v1/memory/:userId | 读取记忆 | ✅ |
| POST | /api/v1/memory/:userId | 写入记忆 | ✅ |

## 技术栈

- **语言**：Go 1.25
- **Agent 框架**：[Eino](https://github.com/cloudwego/eino) v0.9 (CloudWeGo/字节跳动)
- **Web 框架**：Gin
- **LLM**：DeepSeek / 任意 OpenAI 兼容 API
- **前端**：原生 HTML + CSS + JS（无构建依赖）
