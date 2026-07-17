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
) {
	api := r.Group("/api/v1")

	// 公开路由（无需认证）
	authHandler := NewAuthHandler(sessionStore, userStore)
	authGroup := api.Group("/auth")
	{
		authGroup.POST("/login", authHandler.Login)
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

		// 人机协同
		authorized.GET("/hitl/pending", hitlHandler.Pending)
		authorized.POST("/hitl/approve/:runId", hitlHandler.Approve)
		authorized.POST("/hitl/reject/:runId", hitlHandler.Reject)
		authorized.GET("/hitl/status/:runId", hitlHandler.Status)

		// 记忆
		authorized.GET("/memory/:userId", memoryHandler.GetMemory)
		authorized.POST("/memory/:userId", memoryHandler.PutMemory)
	}
}
