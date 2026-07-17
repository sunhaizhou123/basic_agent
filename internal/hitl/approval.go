package hitl

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// InterruptPayload 中断时的待决策载荷
type InterruptPayload struct {
	RunID     string `json:"run_id"`
	Question  string `json:"question"`
	ToolName  string `json:"tool_name"`
	ToolArgs  string `json:"tool_args"`
	Status    string `json:"status"` // pending / approved / rejected
	Reason    string `json:"reason,omitempty"`
	CreatedAt int64  `json:"created_at"`
}

// ApprovalStore 审批记录存储（业务层，基于 CheckpointStore 之上）
// 将 InterruptPayload 序列化为 JSON 后存入 CheckpointStore
type ApprovalStore struct {
	store CheckpointStore
}

// NewApprovalStore 创建审批记录存储
func NewApprovalStore(store CheckpointStore) *ApprovalStore {
	return &ApprovalStore{store: store}
}

// SavePayload 保存审批载荷
func (a *ApprovalStore) SavePayload(ctx context.Context, payload *InterruptPayload) error {
	if payload.CreatedAt == 0 {
		payload.CreatedAt = time.Now().Unix()
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return a.store.Save(ctx, payload.RunID, data)
}

// LoadPayload 加载审批载荷
func (a *ApprovalStore) LoadPayload(ctx context.Context, runID string) (*InterruptPayload, error) {
	data, err := a.store.Load(ctx, runID)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, nil
	}
	var payload InterruptPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	return &payload, nil
}

// inMemoryApprovalIndex 内存索引，用于 ListPending 查询
// CheckpointStore 是 KV 存储，不支持条件查询，因此需要额外索引
var approvalIndex sync.Map // key: runID, value: *InterruptPayload

// SavePayloadIndexed 保存审批载荷并更新索引
func (a *ApprovalStore) SavePayloadIndexed(ctx context.Context, payload *InterruptPayload) error {
	if err := a.SavePayload(ctx, payload); err != nil {
		return err
	}
	approvalIndex.Store(payload.RunID, payload)
	return nil
}

// LoadPayloadIndexed 加载审批载荷（优先从索引读取）
func (a *ApprovalStore) LoadPayloadIndexed(ctx context.Context, runID string) (*InterruptPayload, error) {
	if v, ok := approvalIndex.Load(runID); ok {
		return v.(*InterruptPayload), nil
	}
	return a.LoadPayload(ctx, runID)
}

// ListPending 列出所有待审批记录
func (a *ApprovalStore) ListPending(_ context.Context) []*InterruptPayload {
	var result []*InterruptPayload
	approvalIndex.Range(func(_, v any) bool {
		p := v.(*InterruptPayload)
		if p.Status == "pending" {
			result = append(result, p)
		}
		return true
	})
	return result
}
