package handler

import (
	"net/http"

	"basic_agent/internal/agent"
	"basic_agent/internal/auth"

	"github.com/gin-gonic/gin"
)

// ToolHandler 工具列表与权限管理 API
type ToolHandler struct {
	registry       *agent.ToolRegistry
	overrideStore  auth.ToolPermissionStore
}

// NewToolHandler 创建工具 API 处理器
func NewToolHandler(registry *agent.ToolRegistry, overrideStore auth.ToolPermissionStore) *ToolHandler {
	return &ToolHandler{registry: registry, overrideStore: overrideStore}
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
			if auth.EffectivePermission(c.Request.Context(), role, info.Name, h.registry, h.overrideStore) {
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

// GetPermissions returns all tools with effective permissions and any overrides.
func (h *ToolHandler) GetPermissions(c *gin.Context) {
	infos := h.registry.ListTools()
	metas := h.registry.ListToolsWithMeta()
	metaMap := make(map[string]agent.ToolMeta, len(metas))
	for _, m := range metas {
		metaMap[m.Name] = m
	}

	overrides := make(map[string]map[string]bool) // toolName -> role -> allowed
	if h.overrideStore != nil {
		for _, ov := range h.overrideStore.ListOverrides(c.Request.Context()) {
			if overrides[ov.ToolName] == nil {
				overrides[ov.ToolName] = make(map[string]bool)
			}
			overrides[ov.ToolName][ov.Role] = ov.Allowed
		}
	}

	type permItem struct {
		Name               string          `json:"name"`
		Description        string          `json:"description"`
		ReadOnly           bool            `json:"read_only"`
		SafeWrite          bool            `json:"safe_write"`
		Destructive        bool            `json:"destructive"`
		HITLRequired       bool            `json:"hitl_required"`
		HITLAdminSkip      bool            `json:"hitl_admin_skip"`
		Delegation         bool            `json:"delegation"`
		Permissions        map[string]bool `json:"permissions"`         // role -> allowed (effective, with overrides)
		DefaultPermissions map[string]bool `json:"default_permissions"` // role -> allowed (without overrides, for UI reset)
		Overrides          map[string]bool `json:"overrides"`           // role -> override value (only if overridden)
	}

	items := make([]permItem, 0, len(infos))
	for _, info := range infos {
		m := metaMap[info.Name]
		perms := make(map[string]bool)
		defaultPerms := make(map[string]bool)
		for _, role := range []string{auth.RoleAdmin, auth.RoleVisitor} {
			perms[role] = auth.EffectivePermission(c.Request.Context(), role, info.Name, h.registry, h.overrideStore)
			defaultPerms[role] = auth.DefaultPermission(role, info.Name, h.registry)
		}
		itemOverrides := make(map[string]bool)
		if toolOverrides, ok := overrides[info.Name]; ok {
			itemOverrides = toolOverrides
		}
		items = append(items, permItem{
			Name:               info.Name,
			Description:        info.Desc,
			ReadOnly:           m.ReadOnly,
			SafeWrite:          m.SafeWrite,
			Destructive:        m.Destructive,
			HITLRequired:       m.HITLRequired,
			HITLAdminSkip:      m.HITLAdminSkip,
			Delegation:         m.Delegation,
			Permissions:        perms,
			DefaultPermissions: defaultPerms,
			Overrides:          itemOverrides,
		})
	}

	c.JSON(http.StatusOK, gin.H{"tools": items})
}

// UpdatePermission updates a tool permission override. Admin only.
func (h *ToolHandler) UpdatePermission(c *gin.Context) {
	toolName := c.Param("toolName")
	role := c.Param("role")
	if toolName == "" || role == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tool name and role are required"})
		return
	}
	if !auth.IsValidRole(role) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid role"})
		return
	}

	var body struct {
		Allowed *bool `json:"allowed" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "allowed (bool) is required"})
		return
	}

	if h.overrideStore == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "permission override store not configured"})
		return
	}

	if err := h.overrideStore.SetOverride(c.Request.Context(), toolName, role, *body.Allowed); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "权限已更新"})
}

// DeletePermission removes a tool permission override, reverting to default. Admin only.
func (h *ToolHandler) DeletePermission(c *gin.Context) {
	toolName := c.Param("toolName")
	role := c.Param("role")
	if toolName == "" || role == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tool name and role are required"})
		return
	}

	if h.overrideStore == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "permission override store not configured"})
		return
	}

	if err := h.overrideStore.DeleteOverride(c.Request.Context(), toolName, role); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已恢复默认权限"})
}
