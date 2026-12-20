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
			results[i] = syncOne(ctx, target, registry, &items[i], startDate, endDate, nil)
		}
		return results
	}

	semaphore := make(chan struct{}, workers)
	turns := make([]chan struct{}, len(items))
	for i := range turns {
		turns[i] = make(chan struct{})
	}
	var wg sync.WaitGroup
	for i := range items {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			gate := &securityWriteGate{done: turns[index]}
			if index > 0 {
				gate.wait = turns[index-1]
			}
			results[index] = syncOne(ctx, target, registry, &items[index], startDate, endDate, gate)
		}(i)
	}
	wg.Wait()
	return results
}

// securityWriteGate serializes writes to the shared securities table in input
// order across concurrent item syncs. Securities are keyed globally rather than
// per item, so concurrent last-writer-wins upserts would otherwise apply in
// completion order and identical syncs could persist different prices.
type securityWriteGate struct {
	wait <-chan struct{}
	done chan struct{}
}
