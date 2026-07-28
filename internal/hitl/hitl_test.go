package hitl

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func validApproval(runID, ownerID string) *InterruptPayload {
	return &InterruptPayload{
		ApprovalID: "approval-" + runID,
		RunID:      runID,
		OwnerID:    ownerID,
		UserID:     ownerID,
		OriginalCaller: CallerIdentity{
			UserID:    ownerID,
			UserName:  "original-" + ownerID,
			Role:      "developer",
			SessionID: "session-" + ownerID,
		},
		ThreadID:    "thread-" + ownerID,
		InterruptID: "interrupt-" + runID,
		ToolCallID:  "call-" + runID,
		Question:    "allow the operation?",
		ToolName:    "write",
		ToolArgs:    `{"path":"a.txt","content":"hello"}`,
		Status:      ApprovalStatusPending,
		CreatedAt:   time.Now().Unix(),
		ExpiresAt:   time.Now().Add(time.Minute).Unix(),
	}
}

func adminDecision(payload *InterruptPayload) ApprovalDecision {
	return ApprovalDecision{
		ApprovalID:      payload.EffectiveApprovalID(),
		ExpectedOwnerID: payload.EffectiveOwnerID(),
		Decider: CallerIdentity{
			UserID:   "admin-1",
			UserName: "approver",
			Role:     "admin",
		},
		Reason: "reviewed",
	}
}

func approvalUse(payload *InterruptPayload) ApprovalUse {
	return ApprovalUse{
		RunID:    payload.RunID,
		OwnerID:  payload.EffectiveOwnerID(),
		ToolName: payload.ToolName,
		ToolArgs: payload.ToolArgs,
	}
}

func TestCanonicalizeToolArgs(t *testing.T) {
	got, err := CanonicalizeToolArgs(` { "z": 1, "a": [true, 2] } `)
	if err != nil {
		t.Fatalf("canonicalize: %v", err)
	}
	if got != `{"a":[true,2],"z":1}` {
		t.Fatalf("unexpected canonical JSON: %s", got)
	}
	if _, err := CanonicalizeToolArgs(`{} {}`); err == nil {
		t.Fatal("multiple JSON values must be rejected")
	}
}

func TestNoCapabilityFailsClosed(t *testing.T) {
	if err := ConsumeApprovalCapability(context.Background(), ApprovalUse{
		RunID: "run", OwnerID: "owner", ToolName: "write", ToolArgs: `{}`,
	}); !errors.Is(err, ErrNoApprovalCapability) {
		t.Fatalf("expected ErrNoApprovalCapability, got %v", err)
	}
}

func TestApprovalCapabilityMatchesCanonicalArgsAndIsConsumedOnce(t *testing.T) {
	ctx := context.Background()
	store := NewApprovalStore(NewInMemoryCheckpointStore())
	payload := validApproval("run-once", "owner-1")
	if err := store.SavePayloadIndexed(ctx, payload); err != nil {
		t.Fatalf("save pending approval: %v", err)
	}

	capability, err := store.Approve(ctx, adminDecision(payload))
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if capability.OriginalCaller().Role != "developer" {
		t.Fatalf("original role changed: %+v", capability.OriginalCaller())
	}

	resumeCtx := WithApprovalCapability(ctx, capability)
	use := approvalUse(payload)
	use.ToolArgs = `{"content":"hello","path":"a.txt"}`
	if err := ConsumeApprovalCapability(resumeCtx, use); err != nil {
		t.Fatalf("consume exact capability: %v", err)
	}
	if err := ConsumeApprovalCapability(resumeCtx, use); !errors.Is(err, ErrApprovalConsumed) {
		t.Fatalf("replay must return ErrApprovalConsumed, got %v", err)
	}
	differentCall := use
	differentCall.ToolName = "bash"
	differentCall.ToolArgs = `{"command":"echo next"}`
	if err := ConsumeApprovalCapability(resumeCtx, differentCall); !errors.Is(err, ErrNoApprovalCapability) {
		t.Fatalf("different call must require a new approval, got %v", err)
	}

	stored, err := store.LoadPayloadIndexed(ctx, payload.EffectiveApprovalID())
	if err != nil {
		t.Fatalf("load consumed approval: %v", err)
	}
	if stored.Status != ApprovalStatusConsumed || stored.ConsumedAt == 0 {
		t.Fatalf("approval was not persistently consumed: %+v", stored)
	}
}

func TestCapabilityMismatchFailsClosedWithoutAuthorizingDifferentTool(t *testing.T) {
	ctx := context.Background()
	store := NewApprovalStore(NewInMemoryCheckpointStore())
	payload := validApproval("run-mismatch", "owner-1")
	if err := store.SavePayload(ctx, payload); err != nil {
		t.Fatal(err)
	}
	capability, err := store.Approve(ctx, adminDecision(payload))
	if err != nil {
		t.Fatal(err)
	}
	resumeCtx := WithApprovalCapability(ctx, capability)

	use := approvalUse(payload)
	use.ToolName = "bash"
	if err := ConsumeApprovalCapability(resumeCtx, use); !errors.Is(err, ErrApprovalMismatch) {
		t.Fatalf("different tool must be rejected, got %v", err)
	}
	use = approvalUse(payload)
	use.ToolArgs = `{"path":"other.txt","content":"hello"}`
	if err := ConsumeApprovalCapability(resumeCtx, use); !errors.Is(err, ErrApprovalMismatch) {
		t.Fatalf("different arguments must be rejected, got %v", err)
	}
}

func TestRejectProducesTerminalOutcomeWithoutCapability(t *testing.T) {
	ctx := context.Background()
	store := NewApprovalStore(NewInMemoryCheckpointStore())
	payload := validApproval("run-reject", "owner-1")
	if err := store.SavePayload(ctx, payload); err != nil {
		t.Fatal(err)
	}
	rejected, err := store.Reject(ctx, adminDecision(payload))
	if err != nil {
		t.Fatalf("reject: %v", err)
	}

	resumeCtx := WithApprovalRejection(ctx, rejected)
	if err := ConsumeApprovalCapability(resumeCtx, approvalUse(payload)); !errors.Is(err, ErrApprovalRejected) {
		t.Fatalf("expected ErrApprovalRejected, got %v", err)
	}
	differentCall := approvalUse(payload)
	differentCall.ToolName = "bash"
	differentCall.ToolArgs = `{"command":"echo next"}`
	if err := ConsumeApprovalCapability(resumeCtx, differentCall); !errors.Is(err, ErrNoApprovalCapability) {
		t.Fatalf("different call after rejection must require a new approval, got %v", err)
	}
	if _, err := store.Approve(ctx, adminDecision(payload)); !errors.Is(err, ErrApprovalRejected) {
		t.Fatalf("rejected approval cannot be replayed, got %v", err)
	}
}

func TestExpiredAndIncompleteApprovalsFailClosed(t *testing.T) {
	ctx := context.Background()
	store := NewApprovalStore(NewInMemoryCheckpointStore())
	expired := validApproval("run-expired", "owner-1")
	expired.ExpiresAt = time.Now().Add(-time.Second).Unix()
	if err := store.SavePayload(ctx, expired); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Approve(ctx, adminDecision(expired)); !errors.Is(err, ErrApprovalExpired) {
		t.Fatalf("expected ErrApprovalExpired, got %v", err)
	}

	incomplete := validApproval("run-incomplete", "owner-1")
	incomplete.ToolName = ""
	if err := store.SavePayload(ctx, incomplete); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Approve(ctx, adminDecision(incomplete)); !errors.Is(err, ErrInvalidApproval) {
		t.Fatalf("missing binding must fail closed, got %v", err)
	}
}

func TestExpiredIssuedCapabilityIsPersistentlyInvalidated(t *testing.T) {
	ctx := context.Background()
	store := NewApprovalStore(NewInMemoryCheckpointStore())
	payload := validApproval("run-issued-expiry", "owner-1")
	payload.ExpiresAt = time.Now().Add(time.Minute).Unix()
	if err := store.SavePayload(ctx, payload); err != nil {
		t.Fatal(err)
	}
	capability, err := store.Approve(ctx, adminDecision(payload))
	if err != nil {
		t.Fatal(err)
	}
	resumeCtx := WithApprovalCapability(ctx, capability)
	err = consumeApprovalCapabilityAt(
		resumeCtx,
		approvalUse(payload),
		time.Now().Add(2*time.Minute),
	)
	if !errors.Is(err, ErrApprovalExpired) {
		t.Fatalf("expected ErrApprovalExpired, got %v", err)
	}
	stored, err := store.LoadPayload(ctx, payload.EffectiveApprovalID())
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != ApprovalStatusExpired {
		t.Fatalf("expired capability remained %s", stored.Status)
	}
}

func TestApprovalDecisionChecksExpectedOwner(t *testing.T) {
	ctx := context.Background()
	store := NewApprovalStore(NewInMemoryCheckpointStore())
	payload := validApproval("run-owner", "owner-1")
	if err := store.SavePayload(ctx, payload); err != nil {
		t.Fatal(err)
	}
	decision := adminDecision(payload)
	decision.ExpectedOwnerID = "owner-2"
	if _, err := store.Approve(ctx, decision); !errors.Is(err, ErrApprovalMismatch) {
		t.Fatalf("owner race must fail closed, got %v", err)
	}
}

func TestOnlyOneConcurrentApprovalCanWin(t *testing.T) {
	ctx := context.Background()
	store := NewApprovalStore(NewInMemoryCheckpointStore())
	payload := validApproval("run-race", "owner-1")
	if err := store.SavePayload(ctx, payload); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.Approve(ctx, adminDecision(payload))
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	successes := 0
	terminal := 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, ErrApprovalConsumed) {
			terminal++
		}
	}
	if successes != 1 || terminal != 1 {
		t.Fatalf("expected one winner and one terminal denial, got success=%d terminal=%d", successes, terminal)
	}
}

func TestDistinctApprovalsCanShareOneEinoRun(t *testing.T) {
	ctx := context.Background()
	store := NewApprovalStore(NewInMemoryCheckpointStore())
	first := validApproval("shared-eino-run", "owner-1")
	first.ApprovalID = "approval-first-in-run"
	second := validApproval("shared-eino-run", "owner-1")
	second.ApprovalID = "approval-second-in-run"
	second.InterruptID = "interrupt-second"
	second.ToolCallID = "call-second"
	second.ToolArgs = `{"path":"b.txt","content":"world"}`

	if err := store.SavePayload(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := store.SavePayload(ctx, second); err != nil {
		t.Fatalf("second approval in same run was rejected: %v", err)
	}
	if len(store.ListPendingByUser(ctx, "owner-1")) != 2 {
		t.Fatal("approvals sharing one run were not stored independently")
	}
	decision := adminDecision(first)
	if _, err := store.Reject(ctx, decision); err != nil {
		t.Fatal(err)
	}
	stillPending, err := store.LoadPayload(ctx, second.EffectiveApprovalID())
	if err != nil {
		t.Fatal(err)
	}
	if stillPending.Status != ApprovalStatusPending {
		t.Fatalf("deciding first approval changed second: %s", stillPending.Status)
	}
}

func TestPendingApprovalsAreOwnerScopedAndCloned(t *testing.T) {
	ctx := context.Background()
	store := NewApprovalStore(NewInMemoryCheckpointStore())
	first := validApproval("run-u1", "user-1")
	second := validApproval("run-u2", "user-2")
	if err := store.SavePayload(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := store.SavePayload(ctx, second); err != nil {
		t.Fatal(err)
	}

	list := store.ListPendingByUser(ctx, "user-1")
	if len(list) != 1 || list[0].EffectiveOwnerID() != "user-1" {
		t.Fatalf("unexpected owner-scoped list: %+v", list)
	}
	list[0].OwnerID = "tampered"
	reloaded, err := store.LoadPayload(ctx, first.EffectiveApprovalID())
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.EffectiveOwnerID() != "user-1" {
		t.Fatal("returned payload aliases internal store state")
	}
}

func TestPendingApprovalSideChannelIsRunScoped(t *testing.T) {
	request := PendingApprovalRequest{
		ApprovalID:  "approval-side-channel",
		Description: "write a file",
		ToolName:    "write",
		ToolArgs:    `{"b":2,"a":1}`,
		ToolCallID:  "call-1",
	}
	if err := SetPendingApproval("run-side-channel", request); err != nil {
		t.Fatal(err)
	}
	got, ok := TakePendingApprovalForToolCall("run-side-channel", "call-1")
	if !ok {
		t.Fatal("pending request missing")
	}
	if got.ToolArgs != `{"a":1,"b":2}` {
		t.Fatalf("arguments were not canonicalized: %s", got.ToolArgs)
	}
	if _, ok := TakePendingApprovalForToolCall("run-side-channel", "call-1"); ok {
		t.Fatal("pending request must be removed after take")
	}
}

func TestPendingApprovalSideChannelSeparatesParallelToolCalls(t *testing.T) {
	first := PendingApprovalRequest{
		ApprovalID: "approval-first",
		ToolName:   "write",
		ToolArgs:   `{"path":"a.txt"}`,
		ToolCallID: "call-1",
	}
	second := PendingApprovalRequest{
		ApprovalID: "approval-second",
		ToolName:   "bash",
		ToolArgs:   `{"command":"echo ok"}`,
		ToolCallID: "call-2",
	}
	if err := SetPendingApproval("same-run", first); err != nil {
		t.Fatal(err)
	}
	if err := SetPendingApproval("same-run", second); err != nil {
		t.Fatal(err)
	}
	gotFirst, ok := TakePendingApprovalForToolCall("same-run", "call-1")
	if !ok || gotFirst.ApprovalID != first.ApprovalID {
		t.Fatalf("first request was overwritten: %+v", gotFirst)
	}
	gotSecond, ok := TakePendingApprovalForToolCall("same-run", "call-2")
	if !ok || gotSecond.ApprovalID != second.ApprovalID {
		t.Fatalf("second request was overwritten: %+v", gotSecond)
	}
}

func TestApprovalRequestFromInterruptInfo(t *testing.T) {
	request := PendingApprovalRequest{
		ApprovalID: "approval-info",
		ToolName:   "write",
		ToolArgs:   `{"z":2,"a":1}`,
		ToolCallID: "call-info",
	}
	got, ok := ApprovalRequestFromInterruptInfo(map[string]any{
		"approval_id":  request.ApprovalID,
		"tool_name":    request.ToolName,
		"tool_args":    request.ToolArgs,
		"tool_call_id": request.ToolCallID,
	})
	if !ok {
		t.Fatal("could not reconstruct request from interrupt info")
	}
	if got.ToolArgs != `{"a":1,"z":2}` {
		t.Fatalf("interrupt arguments not canonical: %s", got.ToolArgs)
	}
}

func TestNewApprovalIDIsOpaqueAndUnique(t *testing.T) {
	first, err := NewApprovalID()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewApprovalID()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || !strings.HasPrefix(first, "approval_") {
		t.Fatalf("approval IDs are not unique opaque identifiers: %q %q", first, second)
	}
}

func TestInMemoryCheckpointStore(t *testing.T) {
	store := NewInMemoryCheckpointStore()
	ctx := context.Background()
	input := []byte("state")
	if err := store.Save(ctx, "run", input); err != nil {
		t.Fatal(err)
	}
	input[0] = 'X'
	got, err := store.Load(ctx, "run")
	if err != nil || string(got) != "state" {
		t.Fatalf("load checkpoint: %q, %v", got, err)
	}
	got[0] = 'Y'
	gotAgain, err := store.Load(ctx, "run")
	if err != nil || string(gotAgain) != "state" {
		t.Fatalf("checkpoint load aliases stored bytes: %q, %v", gotAgain, err)
	}
	if err := store.Delete(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	got, err = store.Load(ctx, "run")
	if err != nil || got != nil {
		t.Fatalf("deleted checkpoint returned %q, %v", got, err)
	}
}

func TestSQLiteStoreWithApprovalIDPrimaryKeyAndPersistsConsumption(t *testing.T) {
	dsn := fmt.Sprintf("file:hitl-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE approvals (
		approval_id     TEXT PRIMARY KEY,
		run_id          TEXT NOT NULL DEFAULT '',
		user_id         TEXT NOT NULL DEFAULT '',
		question        TEXT,
		tool_name       TEXT,
		tool_args       TEXT,
		status          TEXT NOT NULL DEFAULT 'pending',
		reason          TEXT,
		created_at      INTEGER NOT NULL,
		payload_json    TEXT NOT NULL DEFAULT '',
		capability_hash TEXT NOT NULL DEFAULT '',
		expires_at      INTEGER NOT NULL DEFAULT 0,
		updated_at      INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		t.Fatal(err)
	}

	store := NewSQLiteApprovalStore(db)
	ctx := context.Background()
	payload := validApproval("run-sqlite", "owner-sqlite")
	if err := store.SavePayload(ctx, payload); err != nil {
		t.Fatalf("save approval: %v", err)
	}
	capability, err := store.Approve(ctx, adminDecision(payload))
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if err := ConsumeApprovalCapability(WithApprovalCapability(ctx, capability), approvalUse(payload)); err != nil {
		t.Fatalf("consume SQLite capability: %v", err)
	}
	stored, err := store.LoadPayload(ctx, payload.EffectiveApprovalID())
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != ApprovalStatusConsumed {
		t.Fatalf("expected consumed status, got %s", stored.Status)
	}

	// Verify distinct approvals sharing one Eino RunID can coexist
	second := validApproval(payload.RunID, payload.OwnerID)
	second.ApprovalID = "approval-second-sqlite"
	second.InterruptID = "interrupt-second-sqlite"
	second.ToolCallID = "call-second-sqlite"
	if err := store.SavePayload(ctx, second); err != nil {
		t.Fatalf("second approval sharing SQLite run failed: %v", err)
	}
	secondStored, err := store.LoadPayload(ctx, second.EffectiveApprovalID())
	if err != nil {
		t.Fatal(err)
	}
	if secondStored.RunID != payload.RunID || secondStored.Status != ApprovalStatusPending {
		t.Fatalf("second SQLite approval corrupted: %+v", secondStored)
	}

	// Verify the first approval is still consumed (not overwritten by the second)
	firstStored, err := store.LoadPayload(ctx, payload.EffectiveApprovalID())
	if err != nil {
		t.Fatal(err)
	}
	if firstStored.Status != ApprovalStatusConsumed {
		t.Fatalf("first approval was corrupted by second insert: %s", firstStored.Status)
	}
}
