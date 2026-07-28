package handler

import (
	"net/http"

	"basic_agent/internal/agent"
	"basic_agent/internal/auth"

	"github.com/gin-gonic/gin"
)

// ToolHandler 工具列表 API
type ToolHandler struct {
	registry *agent.ToolRegistry
}

// NewToolHandler 创建工具 API 处理器
func NewToolHandler(registry *agent.ToolRegistry) *ToolHandler {
	return &ToolHandler{registry: registry}
}

// ListTools 返回所有工具及其元信息
func (h *ToolHandler) ListTools(c *gin.Context) {
	infos := h.registry.ListTools()
	metas := h.registry.ListToolsWithMeta()

	// 构建 name->meta 索引
	metaMap := make(map[string]agent.ToolMeta, len(metas))
	for _, m := range metas {
		metaMap[m.Name] = m
	}

	type toolItem struct {
		Name          string   `json:"name"`
		Description   string   `json:"description"`
		ReadOnly      bool     `json:"read_only"`
		SafeWrite     bool     `json:"safe_write"`
		Destructive   bool     `json:"destructive"`
		HITLRequired  bool     `json:"hitl_required"`
		HITLAdminSkip bool     `json:"hitl_admin_skip"`
		Delegation    bool     `json:"delegation"`
		AllowedRoles  []string `json:"allowed_roles"`
	}

	items := make([]toolItem, 0, len(infos))
	for _, info := range infos {
		m := metaMap[info.Name]
		allowedRoles := make([]string, 0, 3)
		for _, role := range []string{auth.RoleAdmin, auth.RoleVisitor} {
			if auth.HasPermission(role, info.Name) {
				allowedRoles = append(allowedRoles, role)
			}
		}
		items = append(items, toolItem{
			Name:          info.Name,
			Description:   info.Desc,
			ReadOnly:      m.ReadOnly,
			SafeWrite:     m.SafeWrite,
			Destructive:   m.Destructive,
			HITLRequired:  m.HITLRequired,
			HITLAdminSkip: m.HITLAdminSkip,
			Delegation:    m.Delegation,
			AllowedRoles:  allowedRoles,
		})
	}

	c.JSON(http.StatusOK, gin.H{"tools": items})
}
