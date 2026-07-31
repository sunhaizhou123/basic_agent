package handler

import (
	"context"

	"basic_agent/internal/memory"
)

func snapshotManagedMemories(
	ctx context.Context,
	service *memory.Service,
	scope memory.Scope,
) map[string]int {
	result := map[string]int{}
	if service == nil {
		return result
	}
	items, err := service.List(ctx, memory.MemoryListQuery{
		Scope: scope, Status: memory.StatusActive, Limit: 1000,
	})
	if err != nil {
		return result
	}
	for _, item := range items {
		result[item.ID] = item.Version
	}
	return result
}

func memorySnapshotsEqual(left, right map[string]int) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}
