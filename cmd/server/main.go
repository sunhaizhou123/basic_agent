package main

import (
	"context"
	"encoding/gob"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"basic_agent/internal/agent"
	builtintools "basic_agent/internal/agent/tools"
	"basic_agent/internal/auth"
	"basic_agent/internal/background"
	"basic_agent/internal/config"
	"basic_agent/internal/cron"
	"basic_agent/internal/ctxmgr"
	"basic_agent/internal/handler"
	"basic_agent/internal/hitl"
	"basic_agent/internal/logger"
	checkpoint "basic_agent/internal/memory/checkpoint"
	"basic_agent/internal/memory/processing"
	"basic_agent/internal/memory/repository"
	memservice "basic_agent/internal/memory/service"
	"basic_agent/internal/modelprovider"
	"basic_agent/internal/securityguard"
	"basic_agent/internal/store"

	"github.com/cloudwego/eino/adk"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

func init() {
	// 注册 gob 类型，解决 checkpoint 序列化 "type not registered for interface" 错误
	gob.Register(map[string]any{})
	gob.Register([]any{})
	gob.Register(float64(0))
	gob.Register(float32(0))
	gob.Register(bool(false))
	gob.Register(int(0))
	gob.Register(int64(0))
	gob.Register(uint(0))
	gob.Register(uint64(0))
	gob.Register([]map[string]any{})
	gob.Register(map[string]string{})

	// HITL 审批相关类型：Eino checkpoint 通过 gob 序列化 StatefulInterrupt payload，
	// 这些类型必须注册否则 "type not registered for interface" 错误。
	gob.Register(hitl.PendingApprovalRequest{})
	gob.Register(hitl.CallerIdentity{})
	gob.Register(hitl.ApprovalResumeData{})
}

func main() {
	cfg, err := config.LoadWithError()
	if err != nil {
		log.Fatalf("加载配置失败: %v", err)
	}
	ctx := context.Background()

	// 初始化日志级别（默认 info，可通过 LOG_LEVEL=debug 开启详细日志）
	logger.SetLevel(logger.ParseLevel(cfg.LogLevel))

	// 初始化 SQLite 数据库
	db, err := store.InitDB(cfg.DBPath)
	if err != nil {
		log.Fatalf("初始化数据库失败: %v", err)
	}
	defer db.Close()

	// 初始化 LLM 模型
	provider, err := modelprovider.NewOpenAIProvider(ctx, modelprovider.OpenAIConfig{
		APIKey:  cfg.OpenAIKey,
		BaseURL: cfg.OpenAIBaseURL,
		Model:   cfg.ModelName,
	})
	if err != nil {
		log.Fatalf("初始化模型 Provider 失败: %v", err)
	}
	rawChatModel, err := modelprovider.NewEinoChatModelAdapter(provider)
	if err != nil {
		log.Fatalf("初始化 Eino 模型适配器失败: %v", err)
	}
	intentGuard, err := securityguard.NewClassifier(provider, cfg.DBPath)
	if err != nil {
		log.Fatalf("初始化安全意图分类器失败: %v", err)
	}

	// 初始化存储层
	sessionStore := auth.NewSQLiteSessionStore(db, 3600)
	userStore := auth.NewSQLiteUserStore(db)
	memCheckpointStore := checkpoint.NewSQLiteCheckpointStore(db)
	approvalStore := hitl.NewSQLiteApprovalStore(db)
	tokenCounter, err := ctxmgr.NewTokenCounter(cfg.Context.TokenCounterMode, cfg.TokenizerPath)
	if err != nil {
		log.Fatalf("初始化 TokenCounter 失败: %v", err)
	}
	summarizer := ctxmgr.NewLLMSummarizer(rawChatModel, tokenCounter)
	contextManager, err := ctxmgr.NewContextManager(cfg.Context, tokenCounter, summarizer)
	if err != nil {
		log.Fatalf("初始化 ContextManager 失败: %v", err)
	}
	chatModel, err := ctxmgr.NewManagedChatModel(rawChatModel, contextManager, tokenCounter)
	if err != nil {
		log.Fatalf("初始化上下文模型中间层失败: %v", err)
	}

	// 初始化新增的存储和调度器
	longTermRepository := repository.NewSQLiteRepository(db)
	memorySanitizer := processing.NewMemorySanitizer(nil)
	memoryPolicy, err := processing.NewMemoryPolicy(cfg.Memory, memorySanitizer, tokenCounter)
	if err != nil {
		log.Fatalf("初始化长期记忆策略失败: %v", err)
	}
	extractionModel := cfg.Memory.Extraction.Model
	if extractionModel == "" {
		extractionModel = cfg.ModelName
	}
	memoryExtractor, err := processing.NewJSONMemoryExtractor(provider, extractionModel)
	if err != nil {
		log.Fatalf("初始化长期记忆提取器失败: %v", err)
	}
	memoryConsolidator := processing.NewDeterministicConsolidator(
		cfg.Memory, processing.NewMemoryConflictResolver(),
	)
	memoryRetriever := processing.NewHybridRetriever(longTermRepository, nil)
	memoryContextBuilder := processing.NewMemoryContextBuilder(tokenCounter, cfg.Memory.Limits)
	memoryMetrics := memservice.NewMetrics()
	longTermMemoryService, err := memservice.NewService(
		cfg.Memory,
		longTermRepository,
		memoryExtractor,
		memoryConsolidator,
		memoryRetriever,
		memoryContextBuilder,
		memoryPolicy,
		memorySanitizer,
		memoryMetrics,
	)
	if err != nil {
		log.Fatalf("初始化长期记忆服务失败: %v", err)
	}
	memoryScheduler, err := memservice.NewMemoryScheduler(
		cfg.Memory, longTermRepository, longTermMemoryService,
	)
	if err != nil {
		log.Fatalf("初始化长期记忆后台任务失败: %v", err)
	}
	memoryScheduler.Start(ctx)
	defer memoryScheduler.Stop()

	bgManager := background.NewManager(db)
	cronScheduler := cron.NewSQLiteScheduler(db)

	// 构建 ToolDeps，替代全局变量注入
	deps := &builtintools.ToolDeps{
		DB:              db,
		CronScheduler:   cronScheduler,
		SessionStore:    sessionStore,
		UserStore:       userStore,
		CheckpointStore: memCheckpointStore,
		MemoryService:   longTermMemoryService,
		BackgroundMgr:   bgManager,
	}

	// 初始化工具注册中心并注册所有工具
	toolRegistry := agent.NewToolRegistry()
	if err := toolRegistry.RegisterAllTools(deps); err != nil {
		log.Fatalf("注册工具失败: %v", err)
	}

	// 初始化工具权限覆盖存储（管理员可在前端权限管理页面配置）
	permissionOverrides := auth.NewSQLiteToolPermissionStore(db)
	if err := permissionOverrides.EnsureTable(); err != nil {
		log.Fatalf("初始化权限覆盖表失败: %v", err)
	}

	toolExecutor := agent.NewToolExecutor(
		toolRegistry,
		agent.WithPermissionEvaluator(agent.NewSecurityGuardPermissionEvaluator(intentGuard)),
		agent.WithPermissionOverrides(permissionOverrides),
		agent.WithPathValidator(builtintools.SafePath),
	)

	// ─────────────────────────────────────────────
	// 子 Agent 类型定义（按需创建实例，支持同一类型并行运行）
	// ─────────────────────────────────────────────
	allTools := toolExecutor.GetBaseTools()
	typeSpecs := agent.BuildSubAgentTypeSpecs(allTools)

	// Supervisor 直接工具仅包含不属于任何子 Agent 的专属工具，
	// 确保所有涉及子 Agent 职责范围的操作都通过委派完成。
	supervisorDirectTools := agent.FilterToolsByName(allTools,
		"ask_user_question",
		"delete_user", "list_users",
		"code_search",
		"admin_recall_memory", "admin_save_memory", "delete_memory",
		"list_sessions", "delete_session",
		"list_threads", "get_thread_history", "delete_thread",
	)

	supervisor, err := agent.NewSupervisorAgent(ctx, chatModel, toolExecutor, typeSpecs, 12, supervisorDirectTools...)
	if err != nil {
		log.Fatalf("创建 Supervisor Agent 失败: %v", err)
	}

	// 创建 Runner（含 CheckPointStore 支持 interrupt/resume）
	// 使用 SQLite 持久化，进程重启后 Eino 中断状态不丢失
	einoStore := hitl.NewEinoCheckPointStore(db)
	runner := adk.NewRunner(ctx, adk.RunnerConfig{
		Agent:           supervisor,
		EnableStreaming: true,
		CheckPointStore: einoStore,
	})

	// 构建子 Agent 模式映射表，供 SSE 事件向前端报告每子 Agent 模式

	// 设置 Gin 路由
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(handler.SafeRecovery(os.Stderr))
	r.Use(cors.New(cors.Config{
		AllowOrigins:     cfg.CORSAllowedOrigins,
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		AllowCredentials: true,
	}))

	// 静态文件（前端）
	r.Static("/web", "./web")
	r.GET("/", func(c *gin.Context) { c.File("./web/index.html") })

	// API 路由
	chatHandler := handler.NewChatHandler(runner, memCheckpointStore, approvalStore, tokenCounter, summarizer, db)
	chatHandler.SetContextManager(contextManager)
	chatHandler.SetSecurityGuard(intentGuard)
	chatHandler.SetLongTermMemoryService(longTermMemoryService)
	hitlHandler := handler.NewHITLHandler(approvalStore, runner, einoStore, chatHandler)
	memoryHandler := handler.NewMemoryHandler(longTermMemoryService, chatModel)
	toolHandler := handler.NewToolHandler(toolRegistry, permissionOverrides)
	bgHandler := handler.NewBackgroundHandler(bgManager)
	handler.SetupRouter(r, sessionStore, userStore, chatHandler, hitlHandler, memoryHandler, toolHandler, bgHandler)

	addr := fmt.Sprintf(":%s", cfg.ServerPort)
	r.SetTrustedProxies(nil)

	srv := &http.Server{
		Addr:    addr,
		Handler: r,
	}

	// 优雅关闭：捕获 SIGINT/SIGTERM，退出码 0
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-quit
		_ = srv.Shutdown(context.Background())
	}()

	logger.Infof("服务启动在 http://localhost%s", addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("服务启动失败: %v", err)
	}
}
