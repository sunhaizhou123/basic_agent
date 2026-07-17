package handler

import (
	"net/http"

	"basic_agent/internal/auth"
	"basic_agent/internal/hitl"

	"github.com/cloudwego/eino/adk"
	"github.com/gin-gonic/gin"
)

// HITLHandler 人机协同相关 API
type HITLHandler struct {
	approvalStore *hitl.ApprovalStore
	runner        *adk.Runner
	einoStore     adk.CheckPointStore
}

// NewHITLHandler 创建人机协同处理器
func NewHITLHandler(approvalStore *hitl.ApprovalStore, runner *adk.Runner, einoStore adk.CheckPointStore) *HITLHandler {
	return &HITLHandler{
		approvalStore: approvalStore,
		runner:        runner,
		einoStore:     einoStore,
	}
}

// Pending 待审批列表
func (h *HITLHandler) Pending(c *gin.Context) {
	list := h.approvalStore.ListPending(c.Request.Context())
	if list == nil {
		list = []*hitl.InterruptPayload{}
	}
	c.JSON(http.StatusOK, list)
}

type approveRequest struct {
	Reason string `json:"reason"`
}

// Approve 批准——更新状态并通过 Runner.Resume 恢复 Agent 执行
func (h *HITLHandler) Approve(c *gin.Context) {
	runID := c.Param("runId")
	payload, err := h.approvalStore.LoadPayloadIndexed(c.Request.Context(), runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if payload == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "审批请求不存在"})
		return
	}
	if payload.Status != "pending" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该请求已处理"})
		return
	}

	payload.Status = "approved"
	var req approveRequest
	_ = c.ShouldBindJSON(&req)
	payload.Reason = req.Reason

	if err := h.approvalStore.SavePayloadIndexed(c.Request.Context(), payload); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 通过 Runner.ResumeWithParams 恢复 Agent 执行
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	ctx := auth.WithAuthContext(c.Request.Context(), ac)
	if h.runner != nil && h.einoStore != nil {
		_, resumeErr := h.runner.ResumeWithParams(ctx, runID, &adk.ResumeParams{
			Targets: map[string]any{"approved": true},
		})
		if resumeErr != nil {
			c.JSON(http.StatusOK, gin.H{
				"message": "已批准，但恢复执行失败: " + resumeErr.Error(),
				"payload": payload,
			})
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{"message": "已批准并恢复执行", "payload": payload})
}

type rejectRequest struct {
	Reason string `json:"reason"`
}

// Reject 拒绝——更新状态，不恢复执行，拒绝原因将回灌给 LLM
func (h *HITLHandler) Reject(c *gin.Context) {
	runID := c.Param("runId")
	payload, err := h.approvalStore.LoadPayloadIndexed(c.Request.Context(), runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if payload == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "审批请求不存在"})
		return
	}
	if payload.Status != "pending" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该请求已处理"})
		return
	}

	payload.Status = "rejected"
	var req rejectRequest
	_ = c.ShouldBindJSON(&req)
	payload.Reason = req.Reason

	if err := h.approvalStore.SavePayloadIndexed(c.Request.Context(), payload); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "已拒绝", "payload": payload})
}

// Status 运行状态
func (h *HITLHandler) Status(c *gin.Context) {
	runID := c.Param("runId")
	payload, err := h.approvalStore.LoadPayloadIndexed(c.Request.Context(), runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if payload == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "运行不存在"})
		return
	}
	c.JSON(http.StatusOK, payload)
}
