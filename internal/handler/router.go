package handler

import (
	"net/http"

	"basic_agent/internal/auth"

	"github.com/gin-gonic/gin"
)

// adminOnly 仅允许 admin 角色访问的中间件
func adminOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		ac, exists := c.Get("auth_context")
		if !exists {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
			c.Abort()
			return
		}
		authCtx := ac.(*auth.AuthContext)
		if authCtx.Role != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"error": "仅管理员可访问"})
			c.Abort()
			return
		}
		c.Next()
	}
}

// SetupRouter 配置所有 API 路由
func SetupRouter(
	r *gin.Engine,
	sessionStore auth.SessionStore,
	userStore auth.UserStore,
	chatHandler *ChatHandler,
	hitlHandler *HITLHandler,
	memoryHandler *MemoryHandler,
	toolHandler *ToolHandler,
	taskHandler *TaskHandler,
	bgHandler *BackgroundHandler,
	skillHandler *SkillHandler,
) {
	api := r.Group("/api/v1")

	// 公开路由（无需认证）
	authHandler := NewAuthHandler(sessionStore, userStore)
	authGroup := api.Group("/auth")
	{
		authGroup.POST("/login", authHandler.Login)
		authGroup.POST("/register", authHandler.Register)
	}

	// 需要认证的路由
	authorized := api.Group("")
	authorized.Use(auth.AuthMiddleware(sessionStore, userStore))
	{
		// 认证
		authorized.POST("/auth/logout", authHandler.Logout)
		authorized.GET("/auth/me", authHandler.Me)

		// 用户管理（仅 admin）
		admin := authorized.Group("")
		admin.Use(adminOnly())
		{
			admin.GET("/users", authHandler.ListUsers)
			admin.POST("/users", authHandler.CreateUser)
			admin.PUT("/users/:id/role", authHandler.UpdateRole)
		}

		// 聊天
		authorized.POST("/chat/send", chatHandler.Send)
		authorized.GET("/chat/history/:threadId", chatHandler.History)
		authorized.GET("/chat/threads", chatHandler.ListThreads)
		authorized.POST("/chat/threads", chatHandler.CreateThread)
		authorized.PUT("/chat/threads/:threadId", chatHandler.UpdateThread)
		authorized.DELETE("/chat/threads/:threadId", chatHandler.DeleteThread)
		authorized.GET("/chat/context/:threadId", chatHandler.ContextInfo)

		// 人机协同
		authorized.GET("/hitl/pending", hitlHandler.Pending)
		authorized.POST("/hitl/approve/:runId", hitlHandler.Approve)
		authorized.POST("/hitl/reject/:runId", hitlHandler.Reject)
		authorized.POST("/hitl/suggest/:runId", hitlHandler.Suggest)
		authorized.GET("/hitl/status/:runId", hitlHandler.Status)

		// 统一长期记忆
		authorized.GET("/memories", memoryHandler.ListLongTermMemories)
		authorized.POST("/memories", memoryHandler.CreateLongTermMemory)
		authorized.POST("/memories/preferences/parse", memoryHandler.ParsePreferences)
		authorized.GET("/memories/:id", memoryHandler.ShowLongTermMemory)
		authorized.DELETE("/memories/:id", memoryHandler.DeleteLongTermMemory)
		authorized.PATCH("/memories/:id", memoryHandler.PatchLongTermMemory)
		authorized.POST("/memories/extract", memoryHandler.ExtractLongTermMemory)
		authorized.POST("/memories/consolidate", memoryHandler.ConsolidateLongTermMemory)
		authorized.GET("/memory-settings", memoryHandler.GetMemorySettings)
		authorized.PATCH("/memory-settings", memoryHandler.PatchMemorySettings)
		authorized.GET("/memory-status", memoryHandler.MemoryStatus)
		admin.POST("/memories/cleanup", memoryHandler.CleanupLongTermMemory)

		// 工具
		authorized.GET("/tools", toolHandler.ListTools)

		// 任务追踪
		authorized.GET("/tasks", taskHandler.ListTasks)
		authorized.POST("/tasks", taskHandler.CreateTask)
		authorized.GET("/tasks/:id", taskHandler.GetTask)
		authorized.PUT("/tasks/:id", taskHandler.UpdateTask)
		authorized.DELETE("/tasks/:id", taskHandler.DeleteTask)

		// 后台任务
		authorized.GET("/background", bgHandler.ListBackgroundTasks)
		authorized.GET("/background/:id", bgHandler.GetBackgroundTask)
		authorized.POST("/background/:id/stop", bgHandler.StopBackgroundTask)

		// 技能
		authorized.GET("/skills", skillHandler.ListSkills)
	}
}
