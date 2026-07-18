package main

import (
	"context"
	"fmt"
	"log"
	"sync"

	"basic_agent/internal/agent"
	"basic_agent/internal/auth"
	"basic_agent/internal/config"
	"basic_agent/internal/ctxmgr"
	"basic_agent/internal/handler"
	"basic_agent/internal/hitl"
	"basic_agent/internal/memory"

	"github.com/cloudwego/eino/adk"
	einopenai "github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/components/tool"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

func main() {
	cfg := config.Load()
	ctx := context.Background()

	// 初始化 LLM 模型
	chatModel, err := einopenai.NewChatModel(ctx, &einopenai.ChatModelConfig{
		APIKey:  cfg.OpenAIKey,
		BaseURL: cfg.OpenAIBaseURL,
		Model:   cfg.ModelName,
	})
	if err != nil {
		log.Fatalf("初始化模型失败: %v", err)
	}

	// 初始化存储层
	sessionStore := auth.NewInMemorySessionStore(3600)
	userStore := auth.NewInMemoryUserStore()
	memoryStore := memory.NewInMemoryMemoryStore()
	memCheckpointStore := memory.NewInMemoryCheckpointStore()
	hitlCheckpointStore := hitl.NewInMemoryCheckpointStore()
	approvalStore := hitl.NewApprovalStore(hitlCheckpointStore)
	tokenCounter := ctxmgr.NewEstimatingTokenCounter()
	summarizer := ctxmgr.NewSummarizer(chatModel, 0.8)

	// 初始化工具注册中心并注册内置工具
	toolRegistry := agent.NewToolRegistry()
	if err := toolRegistry.RegisterBuiltinTools(); err != nil {
		log.Fatalf("注册工具失败: %v", err)
	}

	// 创建 Supervisor Agent（3 个子 Agent）
	allTools := toolRegistry.GetBaseTools()

	subs := []agent.SubAgentConfig{
		{
			Name:         "math_agent",
			Description:  "数学计算专家，处理数学表达式计算和数值问题",
			SystemPrompt: "你是数学计算专家。请精确计算用户给出的数学表达式，并返回清晰的计算过程和结果。",
			Tools:        filterToolsByName(allTools, "calculator"),
		},
		{
			Name:         "search_agent",
			Description:  "信息搜索专家，处理天气查询和文本搜索",
			SystemPrompt: "你是信息搜索专家。你可以查询天气和在文本中搜索模式。请准确返回搜索结果。",
			Tools:        filterToolsByName(allTools, "get_weather", "grep_file"),
		},
		{
			Name:         "general_agent",
			Description:  "通用助手，可以处理各类问题包括危险操作",
			SystemPrompt: "你是一个通用智能助手，可以调用多种工具来帮助用户。请根据用户需求选择合适的工具。",
			Tools:        allTools,
		},
	}

	supervisor, err := agent.NewSupervisorAgent(ctx, chatModel, subs, 10)
	if err != nil {
		log.Fatalf("创建 Supervisor Agent 失败: %v", err)
	}

	// 创建 Runner（含 CheckPointStore 支持 interrupt/resume）
	einoStore := newInMemoryCheckPointStore()
	runner := adk.NewRunner(ctx, adk.RunnerConfig{
		Agent:           supervisor,
		EnableStreaming:  true,
		CheckPointStore: einoStore,
	})

	// 设置 Gin 路由
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(cors.New(cors.Config{
		AllowOrigins:     []string{"*"},
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		AllowCredentials: true,
	}))

	// 静态文件（前端）
	r.Static("/web", "./web")
	r.GET("/", func(c *gin.Context) { c.File("./web/index.html") })

	// API 路由
	chatHandler := handler.NewChatHandler(runner, memoryStore, memCheckpointStore, approvalStore, tokenCounter, summarizer)
	hitlHandler := handler.NewHITLHandler(approvalStore, runner, einoStore)
	memoryHandler := handler.NewMemoryHandler(memoryStore)
	handler.SetupRouter(r, sessionStore, userStore, chatHandler, hitlHandler, memoryHandler)

	addr := fmt.Sprintf(":%s", cfg.ServerPort)
	r.SetTrustedProxies(nil)
	log.Printf("服务启动在 http://localhost%s", addr)
	if err := r.Run(addr); err != nil {
		log.Fatalf("服务启动失败: %v", err)
	}
}

// filterToolsByName 按工具名称过滤
func filterToolsByName(tools []tool.BaseTool, names ...string) []tool.BaseTool {
	nameSet := make(map[string]bool, len(names))
	for _, n := range names {
		nameSet[n] = true
	}
	var result []tool.BaseTool
	for _, t := range tools {
		info, err := t.Info(context.Background())
		if err != nil {
			continue
		}
		if nameSet[info.Name] {
			result = append(result, t)
		}
	}
	return result
}

// inMemoryCheckPointStore 实现 Eino 的 core.CheckPointStore 接口（Get/Set）
type inMemoryCheckPointStore struct {
	mu   sync.RWMutex
	data map[string][]byte
}

func newInMemoryCheckPointStore() adk.CheckPointStore {
	return &inMemoryCheckPointStore{data: make(map[string][]byte)}
}

func (s *inMemoryCheckPointStore) Get(_ context.Context, id string) ([]byte, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, ok := s.data[id]
	return data, ok, nil
}

func (s *inMemoryCheckPointStore) Set(_ context.Context, id string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[id] = data
	return nil
}
