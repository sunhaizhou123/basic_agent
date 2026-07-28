package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"basic_agent/internal/auth"
	"basic_agent/internal/hitl"

	"github.com/gin-gonic/gin"
)

func handlerApproval(runID, ownerID string) *hitl.InterruptPayload {
	return &hitl.InterruptPayload{
		ApprovalID: "approval-" + runID,
		RunID:      runID,
		OwnerID:    ownerID,
		UserID:     ownerID,
		OriginalCaller: hitl.CallerIdentity{
			UserID:    ownerID,
			UserName:  "developer",
			Role:      "developer",
			SessionID: "original-session",
		},
		ThreadID:    "thread-" + ownerID,
		InterruptID: "interrupt-" + runID,
		ToolCallID:  "call-" + runID,
		Question:    "approve write?",
		ToolName:    "write",
		ToolArgs:    `{"path":"a.txt","content":"hello"}`,
		Status:      hitl.ApprovalStatusPending,
		CreatedAt:   time.Now().Unix(),
		ExpiresAt:   time.Now().Add(time.Minute).Unix(),
	}
}

func newHITLRequestContext(
	method string,
	runID string,
	body string,
	caller *auth.AuthContext,
) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, "/hitl/"+runID, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "runId", Value: runID}}
	if caller != nil {
		c.Set("auth_context", caller)
	}
	return c, recorder
}

func TestApprovalResumeContextRestoresOriginalCallerNotApprover(t *testing.T) {
	ctx := context.Background()
	store := hitl.NewApprovalStore(hitl.NewInMemoryCheckpointStore())
	payload := handlerApproval("run-original", "developer-1")
	if err := store.SavePayload(ctx, payload); err != nil {
		t.Fatal(err)
	}
	capability, err := store.Approve(ctx, hitl.ApprovalDecision{
		ApprovalID:      payload.EffectiveApprovalID(),
		ExpectedOwnerID: payload.EffectiveOwnerID(),
		Decider: hitl.CallerIdentity{
			UserID: "admin-1",
			Role:   "admin",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	resumeCtx, err := buildApprovalResumeContext(ctx, payload, capability, true)
	if err != nil {
		t.Fatal(err)
	}
	resumed := auth.GetAuthContext(resumeCtx)
	if resumed == nil {
		t.Fatal("resume context has no identity")
	}
	if resumed.UserID != "developer-1" || resumed.Role != "developer" {
		t.Fatalf("resume identity was escalated: %+v", resumed)
	}
	if hitl.GetRunID(resumeCtx) != payload.RunID {
		t.Fatalf("run ID missing from resume context")
	}
	if err := hitl.ConsumeApprovalCapability(resumeCtx, hitl.ApprovalUse{
		RunID:    payload.RunID,
		OwnerID:  payload.EffectiveOwnerID(),
		ToolName: payload.ToolName,
		ToolArgs: payload.ToolArgs,
	}); err != nil {
		t.Fatalf("bound capability not available to executor: %v", err)
	}
}

func TestAdminApproveDoesNotReplaceOriginalIdentityAndCannotReplay(t *testing.T) {
	store := hitl.NewApprovalStore(hitl.NewInMemoryCheckpointStore())
	payload := handlerApproval("run-handler-approve", "developer-1")
	if err := store.SavePayload(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	h := NewHITLHandler(store, nil, nil, nil, nil, nil)
	admin := &auth.AuthContext{UserID: "admin-1", UserName: "admin", Role: "admin", SessionID: "admin-session"}

	c, recorder := newHITLRequestContext(http.MethodPost, payload.EffectiveApprovalID(), `{"reason":"reviewed"}`, admin)
	h.Approve(c)
	if recorder.Code != http.StatusOK {
		t.Fatalf("approve status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	stored, err := store.LoadPayload(context.Background(), payload.EffectiveApprovalID())
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != hitl.ApprovalStatusApproved {
		t.Fatalf("approval status=%s", stored.Status)
	}
	if stored.OriginalCaller.UserID != "developer-1" || stored.OriginalCaller.Role != "developer" {
		t.Fatalf("original identity changed: %+v", stored.OriginalCaller)
	}
	if stored.DecisionBy.UserID != "admin-1" {
		t.Fatalf("approver was not audited: %+v", stored.DecisionBy)
	}

	replay, replayRecorder := newHITLRequestContext(http.MethodPost, payload.EffectiveApprovalID(), `{}`, admin)
	h.Approve(replay)
	if replayRecorder.Code != http.StatusConflict {
		t.Fatalf("approval replay status=%d body=%s", replayRecorder.Code, replayRecorder.Body.String())
	}
}

func TestRejectReturnsStructuredApprovalRejectedWithoutCapability(t *testing.T) {
	store := hitl.NewApprovalStore(hitl.NewInMemoryCheckpointStore())
	payload := handlerApproval("run-handler-reject", "developer-1")
	if err := store.SavePayload(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	h := NewHITLHandler(store, nil, nil, nil, nil, nil)
	owner := &auth.AuthContext{UserID: "developer-1", Role: "developer"}

	c, recorder := newHITLRequestContext(http.MethodPost, payload.EffectiveApprovalID(), `{"reason":"too risky"}`, owner)
	h.Reject(c)
	if recorder.Code != http.StatusOK {
		t.Fatalf("reject status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "approval_rejected") {
		t.Fatalf("missing structured rejection result: %s", recorder.Body.String())
	}
	stored, err := store.LoadPayload(context.Background(), payload.EffectiveApprovalID())
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != hitl.ApprovalStatusRejected {
		t.Fatalf("rejection status=%s", stored.Status)
	}

	resumeCtx, err := buildApprovalResumeContext(context.Background(), stored, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	err = hitl.ConsumeApprovalCapability(resumeCtx, hitl.ApprovalUse{
		RunID:    payload.RunID,
		OwnerID:  payload.EffectiveOwnerID(),
		ToolName: payload.ToolName,
		ToolArgs: payload.ToolArgs,
	})
	if !errors.Is(err, hitl.ErrApprovalRejected) {
		t.Fatalf("rejected resume must fail closed, got %v", err)
	}
}

func TestDifferentUserCannotDecideApproval(t *testing.T) {
	store := hitl.NewApprovalStore(hitl.NewInMemoryCheckpointStore())
	payload := handlerApproval("run-handler-isolation", "developer-1")
	if err := store.SavePayload(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	h := NewHITLHandler(store, nil, nil, nil, nil, nil)
	other := &auth.AuthContext{UserID: "developer-2", Role: "developer"}

	c, recorder := newHITLRequestContext(http.MethodPost, payload.EffectiveApprovalID(), `{}`, other)
	h.Approve(c)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("cross-user approve status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	stored, err := store.LoadPayload(context.Background(), payload.EffectiveApprovalID())
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != hitl.ApprovalStatusPending {
		t.Fatalf("forbidden request changed approval status to %s", stored.Status)
	}
}

func TestIncompleteLegacyApprovalCannotBeApproved(t *testing.T) {
	store := hitl.NewApprovalStore(hitl.NewInMemoryCheckpointStore())
	payload := handlerApproval("run-handler-incomplete", "developer-1")
	payload.OriginalCaller.Role = ""
	payload.ToolName = ""
	if err := store.SavePayload(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	h := NewHITLHandler(store, nil, nil, nil, nil, nil)
	owner := &auth.AuthContext{UserID: "developer-1", Role: "developer"}

	c, recorder := newHITLRequestContext(http.MethodPost, payload.EffectiveApprovalID(), `{}`, owner)
	h.Approve(c)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("incomplete approval status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
