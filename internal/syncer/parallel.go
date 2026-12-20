package syncer

import (
	"context"
	"sync"

	"github.com/thedavidweng/money/internal/store"
)

const maxParallelItems = 8

// syncItemsParallel runs syncOne for each linked item with at most
// min(maxParallelItems, len(items)) concurrent workers and returns per-item
// results in exact input order. A single item runs serially.
func syncItemsParallel(ctx context.Context, target store.Store, registry Registry, items []store.LinkedItem, startDate, endDate string) []ItemResult {
	results := make([]ItemResult, len(items))
	workers := len(items)
	if workers > maxParallelItems {
		workers = maxParallelItems
	}
	if workers <= 1 {
		for i := range items {
			results[i] = syncOne(ctx, target, registry, &items[i], startDate, endDate)
		}
		return results
	}

	semaphore := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i := range items {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			results[index] = syncOne(ctx, target, registry, &items[index], startDate, endDate)
		}(i)
	}
	wg.Wait()
	return results
}
