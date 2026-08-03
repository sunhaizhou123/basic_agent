package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"basic_agent/internal/auth"
	domain "basic_agent/internal/memory/domain"
	"basic_agent/internal/memory/processing"
	memservice "basic_agent/internal/memory/service"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/gin-gonic/gin"
)

type MemoryHandler struct {
	chatModel model.BaseChatModel
	service   *memservice.Service
}

func NewMemoryHandler(service *memservice.Service, chatModel model.BaseChatModel) *MemoryHandler {
	return &MemoryHandler{service: service, chatModel: chatModel}
}

type createMemoryRequest struct {
	Category string `json:"category" binding:"required"`
	Key      string `json:"key" binding:"required"`
	Content  string `json:"content" binding:"required"`
}

func (h *MemoryHandler) CreateLongTermMemory(c *gin.Context) {
	if !h.memoryServiceAvailable(c) {
		return
	}
	var request createMemoryRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "category, key and content are required"})
		return
	}
	key, memoryType, err := explicitMemoryKey(request.Category, request.Key)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	item, err := h.service.UpsertExplicit(
		c.Request.Context(), ownerScope(ac), key, memoryType, request.Content,
	)
	switch {
	case errorsIsSensitiveMemory(err):
		c.JSON(http.StatusBadRequest, gin.H{"error": "sensitive information cannot be stored"})
	case err != nil:
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to save memory"})
	default:
		c.JSON(http.StatusOK, item)
	}
}

type parsePreferenceRequest struct {
	Text string `json:"text" binding:"required"`
}

func (h *MemoryHandler) ParsePreferences(c *gin.Context) {
	if !h.memoryServiceAvailable(c) {
		return
	}
	var request parsePreferenceRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "text is required"})
		return
	}
	parsed, err := h.parsePreferenceWithLLM(c.Request.Context(), request.Text)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to parse preferences"})
		return
	}
	if len(parsed) == 0 {
		c.JSON(http.StatusOK, gin.H{
			"message": "未识别到偏好信息", "preferences": map[string]string{},
		})
		return
	}

	ac := c.MustGet("auth_context").(*auth.AuthContext)
	keys := make([]string, 0, len(parsed))
	for key := range parsed {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	saved := make([]domain.Memory, 0, len(keys))
	for _, key := range keys {
		item, err := h.service.UpsertExplicit(
			c.Request.Context(), ownerScope(ac), "preference:"+key,
			domain.TypeUserPreference, parsed[key],
		)
		if errorsIsSensitiveMemory(err) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "sensitive information cannot be stored"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save preferences"})
			return
		}
		saved = append(saved, *item)
	}
	c.JSON(http.StatusOK, gin.H{
		"message":     fmt.Sprintf("已识别并记录 %d 条偏好", len(saved)),
		"preferences": parsed,
		"memories":    saved,
	})
}

func (h *MemoryHandler) parsePreferenceWithLLM(
	ctx context.Context,
	text string,
) (map[string]string, error) {
	if h.chatModel == nil {
		return nil, fmt.Errorf("LLM 模型未初始化")
	}
	prompt := fmt.Sprintf(`从以下用户输入中提取稳定偏好，返回 JSON 对象。
键使用简短英文类别，例如 preferred_language、preferred_style、preferred_framework、
dietary_preference、communication_style、preferred_output_format、preferred_editor。
没有明确偏好时返回空对象 {}。只返回 JSON，不要附加解释。

用户输入：%s`, text)
	result, err := h.chatModel.Generate(ctx, []*schema.Message{
		schema.SystemMessage("你是偏好提取助手，只返回严格 JSON 对象。"),
		schema.UserMessage(prompt),
	})
	if err != nil {
		return nil, fmt.Errorf("LLM call failed: %w", err)
	}
	parsed := map[string]string{}
	if err := json.Unmarshal([]byte(extractJSON(result.Content)), &parsed); err != nil {
		return nil, fmt.Errorf("decode preference JSON: %w", err)
	}
	return parsed, nil
}

func explicitMemoryKey(
	category string,
	key string,
) (string, domain.MemoryType, error) {
	category = strings.ToLower(strings.TrimSpace(category))
	key = strings.TrimSpace(key)
	if key == "" {
		return "", "", fmt.Errorf("memory key is required")
	}
	switch category {
	case "preference":
		return "preference:" + key, domain.TypeUserPreference, nil
	case "habit":
		return "habit:" + key, domain.TypeUserPreference, nil
	case "fact":
		return "fact:" + key, domain.TypeVerifiedFact, nil
	case "history":
		return "history:" + key, domain.TypeVerifiedFact, nil
	default:
		return "", "", fmt.Errorf(
			"unsupported category %q; use preference, fact, habit or history", category,
		)
	}
}

func errorsIsSensitiveMemory(err error) bool {
	return errors.Is(err, processing.ErrSensitiveMemory)
}

func extractJSON(text string) string {
	text = strings.TrimSpace(text)
	re := regexp.MustCompile("(?s)```(?:json)?\\s*\\n?(.*?)\\n?```")
	if matches := re.FindStringSubmatch(text); len(matches) >= 2 {
		return strings.TrimSpace(matches[1])
	}
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start >= 0 && end > start {
		return text[start : end+1]
	}
	return text
}
