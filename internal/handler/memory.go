package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"basic_agent/internal/auth"
	"basic_agent/internal/memory"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/gin-gonic/gin"
)

// MemoryHandler 记忆管理相关 API
type MemoryHandler struct {
	memoryStore memory.MemoryStore
	chatModel   model.BaseChatModel
}

// NewMemoryHandler 创建记忆处理器
func NewMemoryHandler(memoryStore memory.MemoryStore, chatModel model.BaseChatModel) *MemoryHandler {
	return &MemoryHandler{memoryStore: memoryStore, chatModel: chatModel}
}

// GetMemory 读取长期记忆
func (h *MemoryHandler) GetMemory(c *gin.Context) {
	userID := c.Param("userId")
	ac := c.MustGet("auth_context").(*auth.AuthContext)

	// 隔离检查：只能读自己的记忆（admin 例外）
	if ac.Role != "admin" && ac.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权访问他人记忆"})
		return
	}

	memories, err := h.memoryStore.List(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, memories)
}

type putMemoryRequest struct {
	Key   string `json:"key" binding:"required"`
	Value string `json:"value" binding:"required"`
}

// PutMemory 写入长期记忆
func (h *MemoryHandler) PutMemory(c *gin.Context) {
	userID := c.Param("userId")
	ac := c.MustGet("auth_context").(*auth.AuthContext)

	// 隔离检查
	if ac.Role != "admin" && ac.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权修改他人记忆"})
		return
	}

	var req putMemoryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}

	if err := h.memoryStore.Put(c.Request.Context(), userID, req.Key, req.Value); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已保存"})
}

// --- 偏好相关 API ---

type parsePreferenceRequest struct {
	Text string `json:"text" binding:"required"`
}

// ParsePreferences 从自然语言中解析偏好并保存
// 使用 LLM 自动识别偏好内容，合并到 preferences JSON 中
func (h *MemoryHandler) ParsePreferences(c *gin.Context) {
	userID := c.Param("userId")
	ac := c.MustGet("auth_context").(*auth.AuthContext)

	// 隔离检查
	if ac.Role != "admin" && ac.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权修改他人偏好"})
		return
	}

	var req parsePreferenceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}

	// 调用 LLM 解析自然语言为结构化偏好
	parsed, err := h.parsePreferenceWithLLM(c.Request.Context(), req.Text)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("解析偏好失败: %v", err)})
		return
	}

	if len(parsed) == 0 {
		c.JSON(http.StatusOK, gin.H{"message": "未识别到偏好信息", "preferences": map[string]string{}})
		return
	}

	// 读取已有偏好并合并
	existing := map[string]string{}
	raw, _ := h.memoryStore.Get(c.Request.Context(), userID, "preferences")
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &existing)
	}
	for k, v := range parsed {
		existing[k] = v
	}

	// 写回
	merged, err := json.Marshal(existing)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "序列化偏好失败"})
		return
	}
	if err := h.memoryStore.Put(c.Request.Context(), userID, "preferences", string(merged)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":      fmt.Sprintf("已识别并记录 %d 条偏好", len(parsed)),
		"parsed":       parsed,
		"preferences":  existing,
	})
}

// parsePreferenceWithLLM 使用 LLM 从自然语言中提取偏好
func (h *MemoryHandler) parsePreferenceWithLLM(ctx context.Context, text string) (map[string]string, error) {
	if h.chatModel == nil {
		return nil, fmt.Errorf("LLM 模型未初始化")
	}

	prompt := fmt.Sprintf(`从以下用户输入中提取偏好，返回 JSON 对象（键为英文类别，值为用户表达的偏好）。
可用类别示例：preferred_language, preferred_style, preferred_framework, dietary_preference, communication_style, preferred_output_format, preferred_editor
如果用户输入中没有明确的偏好信息，返回空对象 {}。
只返回 JSON，不要其他文字。

用户输入：%s`, text)

	msgs := []*schema.Message{
		schema.SystemMessage("你是一个偏好提取助手。从用户输入中提取偏好，只返回 JSON 对象。"),
		schema.UserMessage(prompt),
	}

	result, err := h.chatModel.Generate(ctx, msgs)
	if err != nil {
		return nil, fmt.Errorf("LLM 调用失败: %w", err)
	}

	content := ""
	if result.Content != "" {
		content = result.Content
	}

	// 提取 JSON（LLM 可能返回 ```json ... ``` 包裹的内容）
	content = extractJSON(content)

	parsed := map[string]string{}
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return nil, fmt.Errorf("解析 LLM 返回的 JSON 失败: %w (content: %s)", err, content)
	}

	return parsed, nil
}

// extractJSON 从可能包含 markdown 代码块的文本中提取 JSON
func extractJSON(text string) string {
	text = strings.TrimSpace(text)

	// 尝试提取 ```json ... ``` 代码块
	re := regexp.MustCompile("(?s)```(?:json)?\\s*\\n?(.*?)\\n?```")
	matches := re.FindStringSubmatch(text)
	if len(matches) >= 2 {
		return strings.TrimSpace(matches[1])
	}

	// 尝试直接找到 { ... } 的 JSON 对象
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start >= 0 && end > start {
		return text[start : end+1]
	}

	return text
}

type putPreferencesRequest struct {
	Preferences map[string]string `json:"preferences" binding:"required"`
}

// PutPreferences 批量更新偏好（前端编辑后保存）
func (h *MemoryHandler) PutPreferences(c *gin.Context) {
	userID := c.Param("userId")
	ac := c.MustGet("auth_context").(*auth.AuthContext)

	// 隔离检查
	if ac.Role != "admin" && ac.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权修改他人偏好"})
		return
	}

	var req putPreferencesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}

	// 读取已有偏好并合并
	existing := map[string]string{}
	raw, _ := h.memoryStore.Get(c.Request.Context(), userID, "preferences")
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &existing)
	}
	for k, v := range req.Preferences {
		existing[k] = v
	}

	// 写回
	merged, err := json.Marshal(existing)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "序列化偏好失败"})
		return
	}
	if err := h.memoryStore.Put(c.Request.Context(), userID, "preferences", string(merged)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":     "偏好已更新",
		"preferences": existing,
	})
}

// DeletePreference 删除单个偏好类别
func (h *MemoryHandler) DeletePreference(c *gin.Context) {
	userID := c.Param("userId")
	category := c.Param("category")
	ac := c.MustGet("auth_context").(*auth.AuthContext)

	// 隔离检查
	if ac.Role != "admin" && ac.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权删除他人偏好"})
		return
	}

	// 读取已有偏好
	existing := map[string]string{}
	raw, _ := h.memoryStore.Get(c.Request.Context(), userID, "preferences")
	if raw == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "无偏好记录"})
		return
	}
	if err := json.Unmarshal([]byte(raw), &existing); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "解析偏好失败"})
		return
	}

	if _, ok := existing[category]; !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": fmt.Sprintf("偏好类别 %s 不存在", category)})
		return
	}

	delete(existing, category)

	// 写回
	if len(existing) == 0 {
		// 全部删完，删除整个 preferences 键
		if err := h.memoryStore.Delete(c.Request.Context(), userID, "preferences"); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "偏好已删除", "preferences": map[string]string{}})
		return
	}

	merged, err := json.Marshal(existing)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "序列化偏好失败"})
		return
	}
	if err := h.memoryStore.Put(c.Request.Context(), userID, "preferences", string(merged)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":     fmt.Sprintf("偏好 %s 已删除", category),
		"preferences": existing,
	})
}
