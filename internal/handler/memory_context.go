package handler

import (
	"context"

	domain "basic_agent/internal/memory/domain"
	memservice "basic_agent/internal/memory/service"
)

func snapshotManagedMemories(
	ctx context.Context,
	service *memservice.Service,
	scope domain.Scope,
) map[string]int {
	result := map[string]int{}
	if service == nil {
		return result
	}
	items, err := service.List(ctx, domain.MemoryListQuery{
		Scope: scope, Status: domain.StatusActive, Limit: 1000,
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
