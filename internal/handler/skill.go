package handler

import (
	"net/http"

	"basic_agent/internal/auth"
	"basic_agent/internal/skill"

	"github.com/gin-gonic/gin"
)

// SkillHandler 技能 API
type SkillHandler struct {
	registry *skill.Registry
}

// NewSkillHandler 创建技能 API 处理器
func NewSkillHandler(registry *skill.Registry) *SkillHandler {
	return &SkillHandler{registry: registry}
}

// ListSkills 列出所有可用技能
func (h *SkillHandler) ListSkills(c *gin.Context) {
	value, exists := c.Get("auth_context")
	ac, ok := value.(*auth.AuthContext)
	if !exists || !ok || ac == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": auth.ErrUnauthorized.Error()})
		return
	}

	skills := h.registry.List()
	type skillItem struct {
		Name         string   `json:"name"`
		AgentName    string   `json:"agent_name"`
		SlashCommand string   `json:"slash_command"`
		Description  string   `json:"description"`
		ToolNames    []string `json:"tool_names"`
		WhenToUse    string   `json:"when_to_use,omitempty"`
		Source       string   `json:"source,omitempty"`
		AllowedRoles []string `json:"allowed_roles"`
	}
	items := make([]skillItem, 0, len(skills))
	for _, s := range skills {
		agentName := skill.AgentToolName(s)
		if !auth.HasPermission(ac.Role, agentName) {
			continue
		}
		allowedRoles := make([]string, 0, 2)
		for _, role := range []string{auth.RoleAdmin, auth.RoleVisitor} {
			if auth.HasPermission(role, agentName) {
				allowedRoles = append(allowedRoles, role)
			}
		}
		items = append(items, skillItem{
			Name:         s.Name,
			AgentName:    agentName,
			SlashCommand: s.SlashCommand,
			Description:  s.Description,
			ToolNames:    s.ToolNames,
			WhenToUse:    s.WhenToUse,
			Source:       s.Source,
			AllowedRoles: allowedRoles,
		})
	}
	c.JSON(http.StatusOK, gin.H{"skills": items})
}
