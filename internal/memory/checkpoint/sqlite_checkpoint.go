package checkpoint

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/cloudwego/eino/schema"
)

// SQLiteCheckpointStore SQLite 版短期记忆实现
// 将 Checkpoint JSON 序列化后存入 threads 表
type SQLiteCheckpointStore struct {
	db *sql.DB
}

// NewSQLiteCheckpointStore 创建 SQLite 版短期记忆存储
func NewSQLiteCheckpointStore(db *sql.DB) *SQLiteCheckpointStore {
	return &SQLiteCheckpointStore{db: db}
}

func (s *SQLiteCheckpointStore) Save(ctx context.Context, ownerID, threadID string, checkpoint *Checkpoint) error {
	now := time.Now().Unix()
	prepared, err := prepareCheckpoint(ownerID, threadID, checkpoint, now)
	if err != nil {
		return err
	}

	// Keep the database row's creation time when updating an existing scoped
	// checkpoint. The query is deliberately owner-scoped.
	var createdAt int64
	err = s.db.QueryRowContext(ctx,
		"SELECT created_at FROM threads WHERE id = ? AND user_id = ?",
		threadID,
		ownerID,
	).Scan(&createdAt)
	switch {
	case err == nil:
		prepared.CreatedAt = createdAt
	case err == sql.ErrNoRows:
		// A new row uses the caller-provided creation time (or now, populated
		// by prepareCheckpoint).
	default:
		return fmt.Errorf("load checkpoint creation time: %w", err)
	}

	checkpointJSON, err := json.Marshal(prepared)
	if err != nil {
		return fmt.Errorf("%w: encode checkpoint: %v", ErrInvalidCheckpoint, err)
	}

	// The conflict branch may update only a row owned by the same user. If the
	// globally unique thread ID belongs to somebody else, RowsAffected is zero
	// and the attempted overwrite is rejected.
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO threads (id, user_id, title, pinned, checkpoint_json, created_at, updated_at)
		VALUES (?, ?, '新对话', 0, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			checkpoint_json = excluded.checkpoint_json,
			updated_at = excluded.updated_at
		WHERE threads.user_id = excluded.user_id
	`, threadID, ownerID, string(checkpointJSON), prepared.CreatedAt, prepared.UpdatedAt)
	if err != nil {
		return fmt.Errorf("保存检查点失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("检查保存结果失败: %w", err)
	}
	if affected == 0 {
		return ErrCheckpointOwnerMismatch
	}
	return nil
}

func (s *SQLiteCheckpointStore) Load(ctx context.Context, ownerID, threadID string) (*Checkpoint, error) {
	if err := validateCheckpointScope(ownerID, threadID); err != nil {
		return nil, err
	}

	var cpJSON sql.NullString
	var createdAt int64
	var updatedAt int64
	err := s.db.QueryRowContext(ctx,
		"SELECT checkpoint_json, created_at, updated_at FROM threads WHERE id = ? AND user_id = ?",
		threadID,
		ownerID,
	).Scan(&cpJSON, &createdAt, &updatedAt)
	if err == sql.ErrNoRows {
		return newEmptyCheckpoint(ownerID, threadID), nil
	}
	if err != nil {
		return nil, fmt.Errorf("加载检查点失败: %w", err)
	}

	checkpoint := newEmptyCheckpoint(ownerID, threadID)
	if cpJSON.Valid && cpJSON.String != "" {
		decoded, err := DecodeStoredCheckpoint([]byte(cpJSON.String), ownerID, threadID)
		if err != nil {
			return nil, fmt.Errorf("加载检查点失败: %w", err)
		}
		checkpoint = decoded
	}

	// Scope and database timestamps are authoritative, not the JSON payload.
	checkpoint.OwnerID = ownerID
	checkpoint.ThreadID = threadID
	checkpoint.CreatedAt = createdAt
	checkpoint.UpdatedAt = updatedAt
	if checkpoint.Status == "" {
		checkpoint.Status = CheckpointStatusActive
	}
	normalizeCheckpointCollections(checkpoint)
	return checkpoint, nil
}

func (s *SQLiteCheckpointStore) Delete(ctx context.Context, ownerID, threadID string) error {
	if err := validateCheckpointScope(ownerID, threadID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx,
		"DELETE FROM threads WHERE id = ? AND user_id = ?",
		threadID,
		ownerID,
	)
	if err != nil {
		return fmt.Errorf("删除检查点失败: %w", err)
	}
	return nil
}

// DecodeStoredCheckpoint decodes a stored checkpoint from the given JSON data.
func DecodeStoredCheckpoint(data []byte, ownerID, threadID string) (*Checkpoint, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return newEmptyCheckpoint(ownerID, threadID), nil
	}

	// Rows written by the previous implementation contain only the message
	// array. Read that shape for migration compatibility; all future saves
	// write the complete Checkpoint object.
	if trimmed[0] == '[' {
		var messages []*schema.Message
		if err := json.Unmarshal(trimmed, &messages); err != nil {
			return nil, fmt.Errorf("decode legacy checkpoint JSON: %w", err)
		}
		checkpoint := newEmptyCheckpoint(ownerID, threadID)
		checkpoint.Messages = messages
		normalizeCheckpointCollections(checkpoint)
		return checkpoint, nil
	}

	var checkpoint *Checkpoint
	if err := json.Unmarshal(trimmed, &checkpoint); err != nil {
		return nil, fmt.Errorf("decode checkpoint JSON: %w", err)
	}
	if checkpoint == nil {
		return nil, fmt.Errorf("%w: checkpoint JSON is null", ErrInvalidCheckpoint)
	}
	if checkpoint.OwnerID != "" && checkpoint.OwnerID != ownerID {
		return nil, fmt.Errorf("%w: stored owner does not match database row", ErrInvalidCheckpoint)
	}
	if checkpoint.ThreadID != "" && checkpoint.ThreadID != threadID {
		return nil, fmt.Errorf("%w: stored thread does not match database row", ErrInvalidCheckpoint)
	}
	normalizeCheckpointCollections(checkpoint)
	return checkpoint, nil
}
