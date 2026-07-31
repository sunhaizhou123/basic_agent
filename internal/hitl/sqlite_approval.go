package hitl

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"basic_agent/internal/logger"
	"time"
)

// SQLiteApprovalStore persists approval bindings and performs all decision and
// consumption transitions with guarded SQL updates.
type SQLiteApprovalStore struct {
	db *sql.DB
}

func NewSQLiteApprovalStore(db *sql.DB) *SQLiteApprovalStore {
	return &SQLiteApprovalStore{db: db}
}

func (a *SQLiteApprovalStore) SavePayload(ctx context.Context, payload *InterruptPayload) error {
	prepared := clonePayload(payload)
	if err := prepared.normalize(time.Now()); err != nil {
		return fmt.Errorf("normalize approval payload (owner=%s user=%s originalCaller=%s tool=%s args=%s): %w",
			prepared.EffectiveOwnerID(), prepared.UserID, prepared.OriginalCaller.UserID, prepared.ToolName, prepared.ToolArgs, err)
	}
	if prepared.Status != ApprovalStatusPending {
		return fmt.Errorf("%w: use Approve or Reject for decisions", ErrInvalidApproval)
	}
	raw, err := json.Marshal(prepared)
	if err != nil {
		return fmt.Errorf("marshal approval: %w", err)
	}
	result, err := a.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO approvals (
			approval_id, run_id, user_id, question, tool_name, tool_args, status, reason,
			created_at, payload_json, capability_hash, expires_at, updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?)
		
	`, prepared.EffectiveApprovalID(), prepared.RunID,
		prepared.EffectiveOwnerID(), prepared.Question, prepared.ToolName,
		prepared.ToolArgs, prepared.Status, prepared.Reason, prepared.CreatedAt, string(raw),
		prepared.ExpiresAt, time.Now().Unix())
	if err != nil {
		logger.Warnf("[SavePayload] exec error: approvalID=%s err=%v", prepared.EffectiveApprovalID(), err)
		return fmt.Errorf("save approval: %w", err)
	}
	affected, err := result.RowsAffected()
	if err == nil && affected == 0 {
		current, loadErr := a.LoadPayload(ctx, prepared.EffectiveApprovalID())
		if loadErr != nil {
			return loadErr
		}
		if current == nil {
			return ErrApprovalConflict
		}
		if current.Status == ApprovalStatusPending {
			return ErrApprovalConflict
		}
		return statusError(current.Status)
	}
	return nil
}

func (a *SQLiteApprovalStore) LoadPayload(ctx context.Context, approvalID string) (*InterruptPayload, error) {
	payload, err := scanApprovalRow(a.db.QueryRowContext(
		ctx,
		approvalSelectByApprovalID,
		approvalID,
	))
	if errors.Is(err, ErrApprovalNotFound) {
		return nil, nil
	}
	return payload, err
}

func (a *SQLiteApprovalStore) SavePayloadIndexed(ctx context.Context, payload *InterruptPayload) error {
	return a.SavePayload(ctx, payload)
}

func (a *SQLiteApprovalStore) LoadPayloadIndexed(ctx context.Context, approvalID string) (*InterruptPayload, error) {
	return a.LoadPayload(ctx, approvalID)
}

func (a *SQLiteApprovalStore) ListPending(ctx context.Context) []*InterruptPayload {
	rows, err := a.db.QueryContext(ctx, approvalSelectBase+`
		WHERE status = 'pending' AND (expires_at = 0 OR expires_at > ?)
		ORDER BY created_at DESC
	`, time.Now().Unix())
	if err != nil {
		return nil
	}
	defer rows.Close()
	return scanApprovalRows(rows)
}

func (a *SQLiteApprovalStore) ListPendingByUser(ctx context.Context, userID string) []*InterruptPayload {
	rows, err := a.db.QueryContext(ctx, approvalSelectBase+`
		WHERE status = 'pending' AND user_id = ? AND (expires_at = 0 OR expires_at > ?)
		ORDER BY created_at DESC
	`, userID, time.Now().Unix())
	if err != nil {
		return nil
	}
	defer rows.Close()
	return scanApprovalRows(rows)
}

func (a *SQLiteApprovalStore) Approve(ctx context.Context, decision ApprovalDecision) (*ApprovalCapability, error) {
	if err := decision.validate(); err != nil {
		return nil, err
	}
	now := decision.decisionTime()

	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin approval transaction: %w", err)
	}
	defer tx.Rollback()

	payload, err := scanApprovalRow(tx.QueryRowContext(
		ctx,
		approvalSelectByApprovalID,
		decision.approvalID(),
	))
	if err != nil {
		return nil, err
	}
	if err := validatePendingDecision(payload, now); err != nil {
		if errors.Is(err, ErrApprovalExpired) && payload != nil && payload.Status == ApprovalStatusPending {
			payload.Status = ApprovalStatusExpired
			if updateErr := updateDecisionPayload(ctx, tx, payload, ApprovalStatusPending); updateErr != nil {
				return nil, updateErr
			}
			if commitErr := tx.Commit(); commitErr != nil {
				return nil, commitErr
			}
		}
		return nil, err
	}
	if payload.EffectiveOwnerID() != decision.ExpectedOwnerID {
		return nil, ErrApprovalMismatch
	}

	token, tokenHash, err := newCapabilityToken()
	if err != nil {
		return nil, fmt.Errorf("generate approval capability: %w", err)
	}
	payload.Status = ApprovalStatusApproved
	payload.Reason = decision.Reason
	payload.DecisionBy = decision.Decider
	payload.DecisionAt = now.Unix()
	payload.capabilityHash = tokenHash
	if err := updateDecisionPayload(ctx, tx, payload, ApprovalStatusPending); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit approval: %w", err)
	}

	return newApprovalCapability(payload, token, a.consume), nil
}

func (a *SQLiteApprovalStore) Reject(ctx context.Context, decision ApprovalDecision) (*InterruptPayload, error) {
	if err := decision.validate(); err != nil {
		return nil, err
	}
	now := decision.decisionTime()

	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin rejection transaction: %w", err)
	}
	defer tx.Rollback()

	payload, err := scanApprovalRow(tx.QueryRowContext(
		ctx,
		approvalSelectByApprovalID,
		decision.approvalID(),
	))
	if err != nil {
		return nil, err
	}
	if err := validatePendingDecision(payload, now); err != nil {
		if errors.Is(err, ErrApprovalExpired) && payload != nil && payload.Status == ApprovalStatusPending {
			payload.Status = ApprovalStatusExpired
			if updateErr := updateDecisionPayload(ctx, tx, payload, ApprovalStatusPending); updateErr != nil {
				return nil, updateErr
			}
			if commitErr := tx.Commit(); commitErr != nil {
				return nil, commitErr
			}
		}
		return nil, err
	}
	if payload.EffectiveOwnerID() != decision.ExpectedOwnerID {
		return nil, ErrApprovalMismatch
	}
	payload.Status = ApprovalStatusRejected
	payload.Reason = decision.Reason
	payload.DecisionBy = decision.Decider
	payload.DecisionAt = now.Unix()
	payload.capabilityHash = ""
	if err := updateDecisionPayload(ctx, tx, payload, ApprovalStatusPending); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit rejection: %w", err)
	}
	return clonePayload(payload), nil
}

// Suggest transitions an approval to suggested (soft rejection with feedback).
func (a *SQLiteApprovalStore) Suggest(ctx context.Context, decision ApprovalDecision) (*InterruptPayload, error) {
	if err := decision.validate(); err != nil {
		return nil, err
	}
	now := decision.decisionTime()

	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin suggestion transaction: %w", err)
	}
	defer tx.Rollback()

	payload, err := scanApprovalRow(tx.QueryRowContext(
		ctx,
		approvalSelectByApprovalID,
		decision.approvalID(),
	))
	if err != nil {
		return nil, err
	}
	if err := validatePendingDecision(payload, now); err != nil {
		if errors.Is(err, ErrApprovalExpired) && payload != nil && payload.Status == ApprovalStatusPending {
			payload.Status = ApprovalStatusExpired
			if updateErr := updateDecisionPayload(ctx, tx, payload, ApprovalStatusPending); updateErr != nil {
				return nil, updateErr
			}
			if commitErr := tx.Commit(); commitErr != nil {
				return nil, commitErr
			}
		}
		return nil, err
	}
	if payload.EffectiveOwnerID() != decision.ExpectedOwnerID {
		return nil, ErrApprovalMismatch
	}
	payload.Status = ApprovalStatusSuggested
	payload.Reason = decision.Reason
	payload.DecisionBy = decision.Decider
	payload.DecisionAt = now.Unix()
	payload.capabilityHash = ""
	if err := updateDecisionPayload(ctx, tx, payload, ApprovalStatusPending); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit suggestion: %w", err)
	}
	return clonePayload(payload), nil
}

func (a *SQLiteApprovalStore) consume(ctx context.Context, token string, now time.Time) error {
	if token == "" {
		return ErrApprovalMismatch
	}
	tokenHash := hashCapabilityToken(token)

	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin capability transaction: %w", err)
	}
	defer tx.Rollback()

	payload, err := scanApprovalRow(tx.QueryRowContext(ctx, approvalSelectBase+" WHERE capability_hash = ?", tokenHash))
	if err != nil {
		if errors.Is(err, ErrApprovalNotFound) {
			return ErrApprovalMismatch
		}
		return err
	}
	if !capabilityHashMatches(token, payload.capabilityHash) {
		return ErrApprovalMismatch
	}
	if payload.Status != ApprovalStatusApproved {
		return statusError(payload.Status)
	}
	if payload.ExpiresAt <= now.Unix() {
		payload.Status = ApprovalStatusExpired
		payload.capabilityHash = ""
		if err := updateDecisionPayload(ctx, tx, payload, ApprovalStatusApproved); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return ErrApprovalExpired
	}
	payload.Status = ApprovalStatusConsumed
	payload.ConsumedAt = now.Unix()
	payload.capabilityHash = ""
	if err := updateDecisionPayload(ctx, tx, payload, ApprovalStatusApproved); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit capability consumption: %w", err)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

const approvalSelectBase = `
	SELECT approval_id, run_id, user_id, question, tool_name, tool_args, status, reason,
	       created_at, payload_json, capability_hash, expires_at
	FROM approvals
`

const approvalSelectByApprovalID = approvalSelectBase +
	" WHERE approval_id = ?"

func scanApprovalRow(row rowScanner) (*InterruptPayload, error) {
	var (
		approvalID, runID, status, payloadJSON, capabilityHash string
		userID, question, toolName, toolArgs, reason           sql.NullString
		createdAt, expiresAt                                   int64
	)
	err := row.Scan(
		&approvalID, &runID, &userID, &question, &toolName, &toolArgs, &status, &reason,
		&createdAt, &payloadJSON, &capabilityHash, &expiresAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrApprovalNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load approval: %w", err)
	}
	return decodeApprovalRow(
		approvalID, runID, userID, question, toolName, toolArgs, status, reason,
		createdAt, payloadJSON, capabilityHash, expiresAt,
	)
}

func scanApprovalRows(rows *sql.Rows) []*InterruptPayload {
	result := make([]*InterruptPayload, 0)
	for rows.Next() {
		payload, err := scanApprovalRow(rows)
		if err == nil {
			result = append(result, payload)
		}
	}
	return result
}

func decodeApprovalRow(
	approvalID, runID string,
	userID, question, toolName, toolArgs sql.NullString,
	status string,
	reason sql.NullString,
	createdAt int64,
	payloadJSON, capabilityHash string,
	expiresAt int64,
) (*InterruptPayload, error) {
	var payload InterruptPayload
	if payloadJSON != "" {
		if err := json.Unmarshal([]byte(payloadJSON), &payload); err != nil {
			return nil, fmt.Errorf("decode approval payload: %w", err)
		}
		if payload.ApprovalID != "" && payload.ApprovalID != approvalID {
			return nil, fmt.Errorf("%w: approval ID storage mismatch", ErrInvalidApproval)
		}
		if payload.Status != "" && payload.Status != status {
			return nil, fmt.Errorf("%w: approval status storage mismatch", ErrInvalidApproval)
		}
		if userID.Valid &&
			payload.EffectiveOwnerID() != "" &&
			payload.EffectiveOwnerID() != userID.String {
			return nil, fmt.Errorf("%w: approval owner storage mismatch", ErrInvalidApproval)
		}
		if expiresAt != 0 && payload.ExpiresAt != 0 && payload.ExpiresAt != expiresAt {
			return nil, fmt.Errorf("%w: approval expiry storage mismatch", ErrInvalidApproval)
		}
	} else {
		payload = InterruptPayload{
			ApprovalID: approvalID,
			RunID:      runID,
			OwnerID:    userID.String,
			UserID:     userID.String,
			Question:   question.String,
			ToolName:   toolName.String,
			ToolArgs:   toolArgs.String,
			Status:     status,
			Reason:     reason.String,
			CreatedAt:  createdAt,
			ExpiresAt:  expiresAt,
		}
	}
	payload.capabilityHash = capabilityHash
	if payload.ApprovalID == "" {
		payload.ApprovalID = approvalID
	}
	if payload.RunID == "" {
		payload.RunID = runID
	}
	if payload.Status == "" {
		payload.Status = status
	}
	if payload.ExpiresAt == 0 {
		payload.ExpiresAt = expiresAt
	}
	if err := payload.normalize(time.Now()); err != nil {
		return nil, err
	}
	return &payload, nil
}

func updateDecisionPayload(
	ctx context.Context,
	tx *sql.Tx,
	payload *InterruptPayload,
	expectedStatus string,
) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal approval decision: %w", err)
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE approvals
		SET user_id = ?, question = ?, tool_name = ?, tool_args = ?, status = ?,
		    reason = ?, payload_json = ?, capability_hash = ?, expires_at = ?, updated_at = ?
		WHERE approval_id = ? AND status = ?
	`, payload.EffectiveOwnerID(), payload.Question, payload.ToolName, payload.ToolArgs,
		payload.Status, payload.Reason, string(raw), payload.capabilityHash,
		payload.ExpiresAt, time.Now().Unix(), payload.EffectiveApprovalID(), expectedStatus)
	if err != nil {
		return fmt.Errorf("update approval decision: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check approval decision update: %w", err)
	}
	if affected != 1 {
		return ErrApprovalConflict
	}
	return nil
}
