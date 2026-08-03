package checkpoint

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Compile-time interface satisfaction check.
var _ CheckpointStore = (*InMemoryCheckpointStore)(nil)

// InMemoryCheckpointStore 内存版短期记忆实现
type InMemoryCheckpointStore struct {
	data sync.Map // key: threadID, value: *Checkpoint; OwnerID is authoritative.
}

// NewInMemoryCheckpointStore 创建内存版短期记忆存储
func NewInMemoryCheckpointStore() *InMemoryCheckpointStore {
	return &InMemoryCheckpointStore{}
}

func (s *InMemoryCheckpointStore) Save(ctx context.Context, ownerID, threadID string, checkpoint *Checkpoint) error {
	prepared, err := prepareCheckpoint(ownerID, threadID, checkpoint, time.Now().Unix())
	if err != nil {
		return err
	}

	const maxSaveRetries = 100
	for attempt := 0; attempt < maxSaveRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, loaded := s.data.LoadOrStore(threadID, prepared)
		if !loaded {
			return nil
		}

		currentCheckpoint, ok := current.(*Checkpoint)
		if !ok {
			return fmt.Errorf("%w: unexpected in-memory value", ErrInvalidCheckpoint)
		}
		if currentCheckpoint.OwnerID != ownerID {
			return ErrCheckpointOwnerMismatch
		}

		// Preserve the original creation timestamp on updates.
		prepared.CreatedAt = currentCheckpoint.CreatedAt
		if s.data.CompareAndSwap(threadID, current, prepared) {
			return nil
		}
	}
	return fmt.Errorf("save checkpoint failed after %d retries", maxSaveRetries)
}

func (s *InMemoryCheckpointStore) Load(_ context.Context, ownerID, threadID string) (*Checkpoint, error) {
	if err := validateCheckpointScope(ownerID, threadID); err != nil {
		return nil, err
	}

	v, ok := s.data.Load(threadID)
	if !ok {
		return newEmptyCheckpoint(ownerID, threadID), nil
	}

	checkpoint, ok := v.(*Checkpoint)
	if !ok {
		return nil, fmt.Errorf("%w: unexpected in-memory value", ErrInvalidCheckpoint)
	}
	if checkpoint.OwnerID != ownerID {
		// Treat an inaccessible checkpoint like a missing one so callers do not
		// learn another owner's conversation metadata.
		return newEmptyCheckpoint(ownerID, threadID), nil
	}

	return cloneCheckpoint(checkpoint)
}

func (s *InMemoryCheckpointStore) Delete(ctx context.Context, ownerID, threadID string) error {
	if err := validateCheckpointScope(ownerID, threadID); err != nil {
		return err
	}

	// Bound the CAS loop so a persistent concurrent writer cannot make Delete
	// loop forever. 100 retries is far beyond any realistic contention.
	const maxDeleteRetries = 100
	for attempt := 0; attempt < maxDeleteRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, ok := s.data.Load(threadID)
		if !ok {
			return nil
		}
		checkpoint, ok := current.(*Checkpoint)
		if !ok {
			return fmt.Errorf("%w: unexpected in-memory value", ErrInvalidCheckpoint)
		}
		if checkpoint.OwnerID != ownerID {
			return nil
		}
		if s.data.CompareAndDelete(threadID, current) {
			return nil
		}
	}
	return fmt.Errorf("delete checkpoint failed after %d retries", maxDeleteRetries)
}
