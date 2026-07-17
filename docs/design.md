# 星云训练营 Agent 基础框架 — 详细设计文档

## 框架对比分析（模块 03/04 要求）

| 维度 | LangGraph (Python) | LangGraph4j (Java) | Eino (Go) |
|------|-------------------|--------------------|-----------|
| 语言 | Python | Java | Go |
| 维护方 | LangChain (OSS) | bsorrentino (社区) | 字节跳动/CloudWeGo |
| 编排模型 | 状态图 (Pregel/Beam) | LangGraph Java 移植 | Graph/Chain/Workflow + ADK |
| ReAct 支持 | 内置 | 需自建 | `adk.ChatModelAgent` 内置 |
| 多 Agent | 原生支持 | 基本支持 | AgentTool / DeepAgent / Supervisor |
| 中断恢复 | interrupt/resume + Checkpoint | interrupt/resume + Checkpoint | `compose.Interrupt` + `CheckPointStore` |
| 强类型 | 无 (Python 动态) | 有 (Java 泛型) | 有 (Go 泛型) |
| 成熟度 | v1.2.9 生产级 | v1.8.20 未稳定 | v0.9.12 未到 1.0 |
| 适用场景 | 快速原型/数据科学 | 企业级 Java 栈 | 高并发/微服务/云原生 |

**选择 Eino 的理由**：Go 强类型+泛型编译期捕获错误；CloudWeGo 生态天然适合微服务；ADK 内置 ReAct/interrupt/AgentTool；goroutine 适合多用户并发。

---

## 项目目录结构

```
basic_agent/
├── CLAUDE.md
├── docs/design.md                 # 本文件
├── go.mod / go.sum
├── cmd/server/main.go             # 入口
├── internal/
│   ├── auth/                      # 模块 01：认证权限
│   │   ├── auth.go                #   AuthContext 定义、上下文传递
│   │   ├── session.go             #   SessionStore 接口 + InMemorySessionStore
│   │   ├── rbac.go                #   角色/权限模型
│   │   └── middleware.go          #   Gin 中间件 + ACL 拦截
│   ├── hitl/                      # 模块 02：人机协同
│   │   ├── checkpoint.go          #   CheckpointStore 接口 + InMemoryCheckpointStore
│   │   ├── interrupt.go           #   中断/恢复逻辑封装
│   │   └── handler.go             #   Web API
│   ├── agent/                     # 模块 03：多 Agent 与工具
│   │   ├── tool.go                #   ToolRegistry
│   │   ├── react.go               #   ReActAgent
│   │   ├── supervisor.go          #   SupervisorAgent
│   │   └── tools/                 #   内置工具 (weather/calculator/grep)
│   ├── ctxmgr/                    # 模块 04：上下文管理
│   │   ├── window.go              #   滑动窗口裁剪
│   │   ├── token_counter.go       #   TokenCounter 接口与实现
│   │   └── summarizer.go          #   LLM 摘要压缩
│   ├── memory/                    # 模块 05：记忆管理
│   │   ├── checkpoint_store.go    #   短期记忆接口
│   │   ├── memory_store.go        #   长期记忆接口
│   │   ├── inmemory_checkpoint.go #   内存版短期实现
│   │   └── inmemory_memory.go     #   内存版长期实现
│   ├── handler/                   # Web API 层
│   │   ├── chat.go / auth.go / hitl.go
│   └── config/config.go
├── web/                           # 前端 (React/Vue + TS)
│   └── src/pages/{Login,Chat,Approval,Admin}.tsx
```

---

## 模块 01：登录用户权限管理

### AuthContext — 身份上下文透传

```go
package auth

import "context"

type contextKey string
const authContextKey contextKey = "auth_context"

// AuthContext 沿调用链透传，对 LLM 隐藏，对工具与节点可见
type AuthContext struct {
    UserID    string
    UserName  string
    Role      string
    SessionID string
}

func WithAuthContext(ctx context.Context, ac *AuthContext) context.Context {
    return context.WithValue(ctx, authContextKey, ac)
}

func GetAuthContext(ctx context.Context) *AuthContext {
    ac, _ := ctx.Value(authContextKey).(*AuthContext)
    return ac
}
```

### SessionStore 接口（必交付项）

```go
package auth

import "context"

// SessionStore 会话存储抽象接口
type SessionStore interface {
    Create(ctx context.Context, userID string) (*Session, error)
    Get(ctx context.Context, sessionID string) (*Session, error)
    Delete(ctx context.Context, sessionID string) error
}

type Session struct {
    ID        string
    UserID    string
    CreatedAt int64
    ExpiresAt int64
}

// InMemorySessionStore 内存版默认实现
type InMemorySessionStore struct { /* sync.Map */ }
```

### RBAC 模型

```go
package auth

// 至少两种角色：admin（全部工具）、visitor（部分工具）
var RolePermissions = map[string][]string{
    "admin":   {"*"},
    "visitor": {"get_weather", "calculator", "grep"},
}

func HasPermission(role, toolName string) bool { /* ... */ }
```

### 框架统一拦截（核心要求）

利用 Eino `compose.Graph` 在 ToolsNode 前插入 ACL Lambda 节点，或在工具执行回调中统一拦截：

```go
package auth

// ACLInterceptor 框架统一拦截——集中在校验逻辑，新增工具无需手写校验
func ACLInterceptor(ctx context.Context, toolName string) error {
    ac := GetAuthContext(ctx)
    if ac == nil {
        return ErrUnauthorized
    }
    if !HasPermission(ac.Role, toolName) {
        return &PermissionDeniedError{
            Tool: toolName,
            Role: ac.Role,
            Msg:  "您没有权限调用工具 " + toolName,
        }
    }
    return nil
}
```

### Web 演示

- 登录页：用户名/密码 → sessionId
- 管理页：用户/角色管理（admin 可用）
- 演示：admin vs visitor 问同一问题 → 权限不同，调用不同工具或越权被拒

---

## 模块 02：人机协同

### CheckpointStore 接口（必交付项）

```go
package hitl

import "context"

// CheckpointStore 状态持久化抽象接口
type CheckpointStore interface {
    Save(ctx context.Context, runID string, state []byte) error
    Load(ctx context.Context, runID string) ([]byte, error)
    Delete(ctx context.Context, runID string) error
}

// InMemoryCheckpointStore 内存版默认实现
type InMemoryCheckpointStore struct { /* sync.Map */ }
```

### interrupt/resume

基于 Eino 原生能力：

```go
// 中断：危险工具调用前
err := compose.Interrupt(ctx, map[string]any{
    "question":  "是否确认删除用户数据？",
    "tool_name": "delete_user",
    "tool_args": argsJSON,
    "run_id":    runID,
})

// 恢复：传入人的决策
iter, err := runner.ResumeWithParams(ctx, checkpointID, &adk.ResumeParams{
    Targets: map[string]any{"approved": true},
})
```

### 恢复语义

**节点重跑**（非从中断行继续）。Eino checkpoint 保存 graph 状态快照，resume 从节点入口重新执行更安全。业务工具需保证幂等。

### 批准/拒绝流程

1. Agent 调用危险工具前 → `compose.Interrupt` 挂起
2. Web 页面展示审批 payload（工具名、参数、风险描述）
3. 人点击批准 → 实际执行工具
4. 人点击拒绝 → 不执行，拒绝原因回灌 LLM，LLM 可选替代方案

---

## 模块 03：多 Agent 与工具调用

### Tool 抽象与 ToolRegistry

```go
package agent

import (
    "context"
    "github.com/cloudwego/eino/components/tool"
    "github.com/cloudwego/eino/schema"
)

type ToolResult struct {
    Content  string         `json:"content"`
    Error    string         `json:"error,omitempty"`
    Metadata map[string]any `json:"metadata,omitempty"`
}

type ToolRegistry struct {
    tools map[string]tool.InvokableTool
}

func NewToolRegistry() *ToolRegistry
func (r *ToolRegistry) Register(t tool.InvokableTool) error
func (r *ToolRegistry) Get(name string) (tool.InvokableTool, bool)
func (r *ToolRegistry) List() []*schema.ToolInfo
```

使用 `utils.InferTool` 创建工具：

```go
type WeatherParams struct {
    City string `json:"city" jsonschema:"description=查询天气的城市"`
}

weatherTool, _ := utils.InferTool[WeatherParams, string](
    "get_weather", "查询指定城市的天气",
    func(ctx context.Context, p WeatherParams) (string, error) {
        return fmt.Sprintf("%s: 晴, 25°C", p.City), nil
    },
)
```

### ReActAgent

```go
func NewReActAgent(ctx context.Context, cfg *ReActAgentConfig) (*adk.Runner, error) {
    agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
        Name:          cfg.Name,
        Description:   cfg.Description,
        Instruction:   cfg.SystemPrompt,
        Model:         cfg.ChatModel,
        MaxIterations: cfg.MaxIterations, // 默认 10
        ToolsConfig: adk.ToolsConfig{
            ToolsNodeConfig: compose.ToolsNodeConfig{
                Tools: cfg.Tools,
            },
        },
    })
    return adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent}), nil
}
```

ReAct 循环：Reason → Act(ToolCall) → Observe(执行工具,结果回灌) → 循环，直到模型不再请求工具或达到 MaxIterations。

### Supervisor 多 Agent

```go
func NewSupervisorAgent(ctx context.Context, cfg *SupervisorConfig) (*adk.Runner, error) {
    // 子 Agent（各自内部运行 ReAct）
    mathAgent, _ := NewReActAgent(ctx, &ReActAgentConfig{
        Name: "math_agent", SystemPrompt: "你是数学专家", Tools: mathTools,
    })
    searchAgent, _ := NewReActAgent(ctx, &ReActAgentConfig{
        Name: "search_agent", SystemPrompt: "你是搜索专家", Tools: searchTools,
    })
    generalAgent, _ := NewReActAgent(ctx, &ReActAgentConfig{
        Name: "general_agent", SystemPrompt: "你是通用助手", Tools: generalTools,
    })

    // 子 Agent 包装为工具
    mathTool := adk.NewAgentTool(ctx, mathAgent)
    searchTool := adk.NewAgentTool(ctx, searchAgent)
    generalTool := adk.NewAgentTool(ctx, generalAgent)

    // Supervisor 中心路由
    supervisor, _ := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
        Name:        "supervisor",
        Instruction: "你是中心路由器，根据用户问题分派给合适的子 Agent",
        Model:       cfg.ChatModel,
        ToolsConfig: adk.ToolsConfig{
            ToolsNodeConfig: compose.ToolsNodeConfig{
                Tools: []tool.BaseTool{mathTool, searchTool, generalTool},
            },
        },
    })
    return adk.NewRunner(ctx, adk.RunnerConfig{Agent: supervisor}), nil
}
```

> Eino 官方标注 supervisor 为 "NOT RECOMMENDED"，但题目要求 supervisor 模式。此处用 AgentTool 包装实现 supervisor 语义，兼顾题目要求与 Eino 最佳实践。

---

## 模块 04：上下文管理

### 按消息数裁剪

```go
package ctxmgr

// TrimByMessageCount 保留最近 N 条，system 永久保留，tool_call 与 tool 结果配对不拆散
func TrimByMessageCount(messages []*schema.Message, maxCount int) []*schema.Message
```

### 按 Token 数裁剪 + TokenCounter

```go
package ctxmgr

// TokenCounter Token 计数接口
type TokenCounter interface {
    CountMessage(msg *schema.Message) (int, error)
    CountMessages(msgs []*schema.Message) (int, error)
}

// EstimatingTokenCounter 字符估算实现
type EstimatingTokenCounter struct { model string }

// TrimByTokenCount 保留最近 N 个 token
func TrimByTokenCount(messages []*schema.Message, maxTokens int, counter TokenCounter) ([]*schema.Message, error)
```

### 摘要压缩

```go
package ctxmgr

// Summarizer LLM 驱动摘要压缩
type Summarizer struct {
    chatModel model.BaseChatModel
    threshold float64 // 触发阈值，默认 0.8
}

// CompressIfNeeded 超阈值时将旧消息压缩为摘要
func (s *Summarizer) CompressIfNeeded(ctx context.Context, messages []*schema.Message, maxTokens int, counter TokenCounter) ([]*schema.Message, error)
```

流程：分离 system → 旧消息发 LLM 生成摘要 → 返回 [system, summary, recent_messages]。

### 与 Eino 集成

在 `ChatModel` 调用前插入 ContextWindow Lambda 节点，对业务透明。

---

## 模块 05：记忆管理

### 短期记忆 CheckpointStore（按 thread_id）

```go
package memory

// CheckpointStore 短期记忆——会话内状态快照，生命周期与会话绑定
type CheckpointStore interface {
    Save(ctx context.Context, threadID string, checkpoint *Checkpoint) error
    Load(ctx context.Context, threadID string) (*Checkpoint, error)
    Delete(ctx context.Context, threadID string) error
}

type Checkpoint struct {
    ThreadID  string
    Messages  []*schema.Message
    State     map[string]any
    UpdatedAt int64
}
```

### 长期记忆 MemoryStore（按 userId）

```go
package memory

// MemoryStore 长期记忆——跨会话持久化的事实条目，生命周期远超单次会话
type MemoryStore interface {
    Put(ctx context.Context, userID string, key string, value string) error
    Get(ctx context.Context, userID string, key string) (string, error)
    List(ctx context.Context, userID string) (map[string]string, error)
    Delete(ctx context.Context, userID string, key string) error
}
```

### 内存版实现

```go
// InMemoryCheckpointStore — sync.Map, key: threadID
// InMemoryMemoryStore — sync.Map, key: userID, value: map[string]string
```

### 跨会话演示

```
会话 A (thread_id=1):
  用户: "我喜欢用 Python"
  Agent → MemoryStore.Put(userId="user1", key="preferred_language", value="Python")

会话 B (thread_id=2, 同一 userId="user1"):
  用户: "帮我写个脚本"
  Agent → MemoryStore.Get(userId="user1", key="preferred_language") → "Python"
  Agent 默认使用 Python 生成脚本
```

---

## 模块间依赖

```
模块 01 (认证权限) ──→ 模块 02 (人机协同: 复用会话/身份)
       │                     │
       │                     ↓
       ├────────────→ 模块 03 (多Agent: ACL拦截 + HITL中断)
       │
       ├────────────→ 模块 04 (上下文: 对 auth 上下文透明)
       │
       └────────────→ 模块 05 (记忆: userId/threadId 隔离键来源)
```

---

## API 路由

```
POST   /api/v1/auth/login             # 登录 → sessionId
POST   /api/v1/auth/logout            # 登出
GET    /api/v1/auth/me                # 当前用户信息

GET    /api/v1/users                   # 用户列表 (admin)
POST   /api/v1/users                   # 创建用户 (admin)
PUT    /api/v1/users/:id/role          # 修改角色 (admin)

POST   /api/v1/chat/send              # 发送消息 (SSE 流式)
GET    /api/v1/chat/history/:threadId  # 聊天历史

GET    /api/v1/hitl/pending           # 待审批列表
POST   /api/v1/hitl/approve/:runId    # 批准
POST   /api/v1/hitl/reject/:runId     # 拒绝
GET    /api/v1/hitl/status/:runId     # 运行状态

GET    /api/v1/memory/:userId          # 读取长期记忆
POST   /api/v1/memory/:userId          # 写入长期记忆
```

---

## 运行

```bash
# 后端
cd cmd/server && go run main.go

# 前端
cd web && npm install && npm run dev
```

环境变量：
```bash
OPENAI_API_KEY=sk-xxx
OPENAI_BASE_URL=https://xxx    # 可选
SERVER_PORT=8080
```

## 测试要点

1. **权限**：admin 全部工具可用，visitor 越权被拒并回灌原因
2. **人机协同**：危险工具调用前中断，审批后恢复
3. **多 Agent**：不同问题路由到不同子 Agent
4. **上下文**：长对话自动裁剪，不超窗口不报错
5. **记忆**：会话 A 写偏好，会话 B 读取应用
