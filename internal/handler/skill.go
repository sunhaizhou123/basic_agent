package handler

import (
	"net/http"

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
	skills := h.registry.List()
	type skillItem struct {
		Name         string   `json:"name"`
		SlashCommand string   `json:"slash_command"`
		Description  string   `json:"description"`
		ToolNames    []string `json:"tool_names"`
	}
	items := make([]skillItem, 0, len(skills))
	for _, s := range skills {
		items = append(items, skillItem{
			Name:         s.Name,
			SlashCommand: s.SlashCommand,
			Description:  s.Description,
			ToolNames:    s.ToolNames,
		})
	}
	c.JSON(http.StatusOK, gin.H{"skills": items})
}
