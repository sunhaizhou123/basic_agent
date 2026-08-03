package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"basic_agent/internal/auth"
	domain "basic_agent/internal/memory/domain"
	"basic_agent/internal/memory/processing"
	"basic_agent/internal/memory/repository"

	"github.com/gin-gonic/gin"
)

func (h *MemoryHandler) ListLongTermMemories(c *gin.Context) {
	if !h.memoryServiceAvailable(c) {
		return
	}
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	limit, _ := strconv.Atoi(c.Query("limit"))
	status := domain.MemoryStatus(c.Query("status"))
	if status == "" {
		status = domain.StatusActive
	} else if !domain.IsValidMemoryStatus(status) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid memory status"})
		return
	}
	memoryType := domain.MemoryType(c.Query("type"))
	if memoryType != "" && !domain.IsValidMemoryType(memoryType) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid memory type"})
		return
	}
	query := domain.MemoryListQuery{
		Scope: domain.Scope{
			TenantID: tenantID(ac), UserID: ac.UserID, Scope: domain.ScopeUser,
		},
		Status: status,
		Type:   memoryType,
		Limit:  limit,
	}
	memories, err := h.service.List(c.Request.Context(), query)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid memory query"})
		return
	}
	if memories == nil {
		memories = []domain.Memory{}
	}
	c.JSON(http.StatusOK, gin.H{"memories": memories})
}

func (h *MemoryHandler) ShowLongTermMemory(c *gin.Context) {
	if !h.memoryServiceAvailable(c) {
		return
	}
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	item, err := h.service.Get(c.Request.Context(), ownerScope(ac), c.Param("id"))
	switch {
	case errors.Is(err, repository.ErrMemoryNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load memory"})
	default:
		c.JSON(http.StatusOK, item)
	}
}

func (h *MemoryHandler) DeleteLongTermMemory(c *gin.Context) {
	if !h.memoryServiceAvailable(c) {
		return
	}
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	err := h.service.Delete(c.Request.Context(), ownerScope(ac), c.Param("id"))
	switch {
	case errors.Is(err, repository.ErrMemoryNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete memory"})
	default:
		c.JSON(http.StatusOK, gin.H{"status": domain.StatusDeleted})
	}
}

func (h *MemoryHandler) PatchLongTermMemory(c *gin.Context) {
	if !h.memoryServiceAvailable(c) {
		return
	}
	var request struct {
		Content     *string              `json:"content"`
		Summary     *string              `json:"summary"`
		Importance  *float64             `json:"importance"`
		Confidence  *float64             `json:"confidence"`
		Status      *domain.MemoryStatus `json:"status"`
		ExpiresAt   *time.Time           `json:"expires_at"`
		ClearExpiry bool                 `json:"clear_expiry"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid memory update"})
		return
	}
	update := domain.MemoryUpdate{
		Content: request.Content, Summary: request.Summary, Importance: request.Importance,
		Confidence: request.Confidence, Status: request.Status,
	}
	if request.ClearExpiry {
		// Use a non-nil **time.Time pointing to nil to signal "clear the expiry".
		// A nil ExpiresAt would mean "don't update", which is wrong here.
		var nilTime *time.Time
		update.ExpiresAt = &nilTime
	} else if request.ExpiresAt != nil {
		update.ExpiresAt = &request.ExpiresAt
	}
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	item, err := h.service.Update(c.Request.Context(), ownerScope(ac), c.Param("id"), update)
	switch {
	case errors.Is(err, repository.ErrMemoryNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
	case errors.Is(err, processing.ErrSensitiveMemory):
		c.JSON(http.StatusBadRequest, gin.H{"error": "sensitive information cannot be stored"})
	case err != nil:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid memory update"})
	default:
		c.JSON(http.StatusOK, item)
	}
}

func (h *MemoryHandler) ExtractLongTermMemory(c *gin.Context) {
	if !h.memoryServiceAvailable(c) {
		return
	}
	var request struct {
		SessionID string `json:"session_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "session_id is required"})
		return
	}
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	if !isOwner(request.SessionID, ac.UserID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "session is outside current user scope"})
		return
	}
	queued, err := h.service.EnqueueExtraction(c.Request.Context(), domain.Scope{
		TenantID: tenantID(ac), UserID: ac.UserID,
		SessionID: request.SessionID, Scope: domain.ScopeSession,
	}, false, true, "manual_request")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to enqueue extraction"})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"queued": queued})
}

func (h *MemoryHandler) ConsolidateLongTermMemory(c *gin.Context) {
	if !h.memoryServiceAvailable(c) {
		return
	}
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	queued, err := h.service.EnqueueConsolidation(c.Request.Context(), domain.Scope{
		TenantID: tenantID(ac), UserID: ac.UserID, Scope: domain.ScopeUser,
	}, "manual_request")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to enqueue user memory consolidation"})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"queued": queued})
}

func (h *MemoryHandler) GetMemorySettings(c *gin.Context) {
	if !h.memoryServiceAvailable(c) {
		return
	}
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	settings, err := h.service.GetUserSettings(c.Request.Context(), tenantID(ac), ac.UserID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load memory settings"})
		return
	}
	response := gin.H{"global": settings}
	if sessionID := strings.TrimSpace(c.Query("session_id")); sessionID != "" {
		if !isOwner(sessionID, ac.UserID) {
			c.JSON(http.StatusForbidden, gin.H{"error": "session is outside current user scope"})
			return
		}
		policy, err := h.service.GetSessionPolicy(c.Request.Context(), domain.Scope{
			TenantID: tenantID(ac), UserID: ac.UserID, SessionID: sessionID,
			Scope: domain.ScopeSession,
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load session memory settings"})
			return
		}
		response["session"] = policy
	}
	c.JSON(http.StatusOK, response)
}

func (h *MemoryHandler) PatchMemorySettings(c *gin.Context) {
	if !h.memoryServiceAvailable(c) {
		return
	}
	var request struct {
		SessionID        string `json:"session_id"`
		ProjectID        string `json:"project_id"`
		AgentID          string `json:"agent_id"`
		Enabled          *bool  `json:"enabled"`
		UseMemories      *bool  `json:"use_memories"`
		GenerateMemories *bool  `json:"generate_memories"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid memory settings"})
		return
	}
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	if request.SessionID != "" {
		if !isOwner(request.SessionID, ac.UserID) {
			c.JSON(http.StatusForbidden, gin.H{"error": "session is outside current user scope"})
			return
		}
		current, err := h.service.GetSessionPolicy(c.Request.Context(), domain.Scope{
			TenantID: tenantID(ac), UserID: ac.UserID, SessionID: request.SessionID,
			Scope: domain.ScopeSession,
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load session memory settings"})
			return
		}
		if request.UseMemories != nil {
			current.UseMemories = *request.UseMemories
		}
		if request.GenerateMemories != nil {
			current.GenerateMemories = *request.GenerateMemories
		}
		err = h.service.UpdateSessionPolicy(c.Request.Context(), domain.Scope{
			TenantID: tenantID(ac), UserID: ac.UserID, ProjectID: request.ProjectID,
			AgentID: request.AgentID, SessionID: request.SessionID, Scope: domain.ScopeSession,
		}, current)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update session memory settings"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"session": current})
		return
	}

	settings, err := h.service.GetUserSettings(c.Request.Context(), tenantID(ac), ac.UserID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load memory settings"})
		return
	}
	if request.Enabled != nil {
		settings.Enabled = *request.Enabled
	}
	if request.UseMemories != nil {
		settings.UseMemories = *request.UseMemories
	}
	if request.GenerateMemories != nil {
		settings.GenerateMemories = *request.GenerateMemories
	}
	if err := h.service.UpdateUserSettings(c.Request.Context(), settings); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update memory settings"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"global": settings})
}

func (h *MemoryHandler) MemoryStatus(c *gin.Context) {
	if !h.memoryServiceAvailable(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"enabled": h.service.Config().Enabled,
		"metrics": h.service.Metrics(),
	})
}

func (h *MemoryHandler) CleanupLongTermMemory(c *gin.Context) {
	if !h.memoryServiceAvailable(c) {
		return
	}
	count, err := h.service.CleanupNow(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "memory cleanup failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"expired": count})
}

func (h *MemoryHandler) memoryServiceAvailable(c *gin.Context) bool {
	if h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "long-term memory is unavailable"})
		return false
	}
	return true
}

func ownerScope(ac *auth.AuthContext) domain.Scope {
	return domain.Scope{TenantID: tenantID(ac), UserID: ac.UserID}
}

func tenantID(ac *auth.AuthContext) string {
	if ac != nil && strings.TrimSpace(ac.TenantID) != "" {
		return ac.TenantID
	}
	return "default"
}
