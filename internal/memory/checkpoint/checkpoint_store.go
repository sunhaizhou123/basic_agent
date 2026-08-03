package checkpoint

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cloudwego/eino/schema"
)

const (
	// CheckpointStatusActive is the default state of a live conversation.
	CheckpointStatusActive = "active"
)

var (
	// ErrInvalidCheckpointScope indicates that an operation did not identify
	// both the checkpoint owner and the thread.
	ErrInvalidCheckpointScope = errors.New("checkpoint owner ID and thread ID are required")
	// ErrCheckpointOwnerMismatch indicates an attempted overwrite of a thread
	// that is already bound to a different owner.
	ErrCheckpointOwnerMismatch = errors.New("checkpoint belongs to another owner")
	// ErrInvalidCheckpoint indicates a nil or internally inconsistent snapshot.
	ErrInvalidCheckpoint = errors.New("invalid checkpoint")
)

// Checkpoint 短期记忆——会话内状态快照
type Checkpoint struct {
	OwnerID   string            `json:"owner_id"`
	ThreadID  string            `json:"thread_id"`
	Messages  []*schema.Message `json:"messages"`
	State     map[string]any    `json:"state"`
	CreatedAt int64             `json:"created_at"`
	UpdatedAt int64             `json:"updated_at"`
	Status    string            `json:"status"`
}

// CheckpointStore 短期记忆接口。
//
// ownerID 和 threadID 都是强制作用域；调用方不能仅凭客户端提供的
// threadID 访问检查点。
type CheckpointStore interface {
	Save(ctx context.Context, ownerID, threadID string, checkpoint *Checkpoint) error
	Load(ctx context.Context, ownerID, threadID string) (*Checkpoint, error)
	Delete(ctx context.Context, ownerID, threadID string) error
}

func validateCheckpointScope(ownerID, threadID string) error {
	if ownerID == "" || threadID == "" {
		return ErrInvalidCheckpointScope
	}
	return nil
}

func prepareCheckpoint(ownerID, threadID string, checkpoint *Checkpoint, now int64) (*Checkpoint, error) {
	if err := validateCheckpointScope(ownerID, threadID); err != nil {
		return nil, err
	}
	if checkpoint == nil {
		return nil, fmt.Errorf("%w: checkpoint is nil", ErrInvalidCheckpoint)
	}
	if checkpoint.OwnerID != "" && checkpoint.OwnerID != ownerID {
		return nil, fmt.Errorf("%w: owner ID does not match operation scope", ErrInvalidCheckpoint)
	}
	if checkpoint.ThreadID != "" && checkpoint.ThreadID != threadID {
		return nil, fmt.Errorf("%w: thread ID does not match operation scope", ErrInvalidCheckpoint)
	}

	cloned, err := cloneCheckpoint(checkpoint)
	if err != nil {
		return nil, err
	}
	cloned.OwnerID = ownerID
	cloned.ThreadID = threadID
	if cloned.CreatedAt == 0 {
		cloned.CreatedAt = now
	}
	cloned.UpdatedAt = now
	if cloned.Status == "" {
		cloned.Status = CheckpointStatusActive
	}
	normalizeCheckpointCollections(cloned)
	return cloned, nil
}

func cloneCheckpoint(checkpoint *Checkpoint) (*Checkpoint, error) {
	data, err := json.Marshal(checkpoint)
	if err != nil {
		return nil, fmt.Errorf("%w: encode checkpoint: %v", ErrInvalidCheckpoint, err)
	}

	var cloned Checkpoint
	if err := json.Unmarshal(data, &cloned); err != nil {
		return nil, fmt.Errorf("%w: decode checkpoint copy: %v", ErrInvalidCheckpoint, err)
	}
	normalizeCheckpointCollections(&cloned)
	return &cloned, nil
}

func newEmptyCheckpoint(ownerID, threadID string) *Checkpoint {
	return &Checkpoint{
		OwnerID:  ownerID,
		ThreadID: threadID,
		Messages: []*schema.Message{},
		State:    map[string]any{},
		Status:   CheckpointStatusActive,
	}
}

func normalizeCheckpointCollections(checkpoint *Checkpoint) {
	if checkpoint.Messages == nil {
		checkpoint.Messages = []*schema.Message{}
	}
	if checkpoint.State == nil {
		checkpoint.State = map[string]any{}
	}
}
