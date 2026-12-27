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
	if len(items) <= 1 {
		for i := range items {
			results[i] = syncOne(ctx, target, registry, &items[i], startDate, endDate, nil, 0)
		}
		return results
	}

	order := newSecurityWriteOrder(len(items))
	var wg sync.WaitGroup
	if len(items) <= maxParallelItems {
		wg.Add(len(items) - 1)
		for i := 1; i < len(items); i++ {
			go syncItemWorker(ctx, target, registry, items, results, startDate, endDate, i, order, &wg)
		}
		results[0] = syncOne(ctx, target, registry, &items[0], startDate, endDate, order, 0)
		wg.Wait()
		return results
	}

	jobs := make(chan int, len(items))
	for i := range items {
		jobs <- i
	}
	close(jobs)
	wg.Add(maxParallelItems - 1)
	for range maxParallelItems - 1 {
		go syncItemWorkerPool(ctx, target, registry, items, results, startDate, endDate, jobs, order, &wg)
	}
	syncItemJobs(ctx, target, registry, items, results, startDate, endDate, jobs, order)
	wg.Wait()
	return results
}

func syncItemWorker(ctx context.Context, target store.Store, registry Registry, items []store.LinkedItem, results []ItemResult, startDate, endDate string, index int, order *securityWriteOrder, wg *sync.WaitGroup) {
	defer wg.Done()
	results[index] = syncOne(ctx, target, registry, &items[index], startDate, endDate, order, index)
}

func syncItemWorkerPool(ctx context.Context, target store.Store, registry Registry, items []store.LinkedItem, results []ItemResult, startDate, endDate string, jobs <-chan int, order *securityWriteOrder, wg *sync.WaitGroup) {
	defer wg.Done()
	syncItemJobs(ctx, target, registry, items, results, startDate, endDate, jobs, order)
}

func syncItemJobs(ctx context.Context, target store.Store, registry Registry, items []store.LinkedItem, results []ItemResult, startDate, endDate string, jobs <-chan int, order *securityWriteOrder) {
	for index := range jobs {
		results[index] = syncOne(ctx, target, registry, &items[index], startDate, endDate, order, index)
	}
}

// securityWriteOrder serializes writes to the shared securities table in input
// order across concurrent item syncs. Securities are keyed globally rather than
// per item, so concurrent last-writer-wins upserts would otherwise apply in
// completion order and identical syncs could persist different prices.
type securityWriteOrder struct {
	mu    sync.Mutex
	cond  sync.Cond
	runMu sync.Mutex
	done  []bool
}

func newSecurityWriteOrder(items int) *securityWriteOrder {
	order := &securityWriteOrder{done: make([]bool, items)}
	order.cond.L = &order.mu
	return order
}

func (o *securityWriteOrder) waitTurn(index int) {
	if index == 0 {
		return
	}
	o.mu.Lock()
	for !o.done[index-1] {
		o.cond.Wait()
	}
	o.mu.Unlock()
}

func (o *securityWriteOrder) finish(index int) {
	o.mu.Lock()
	o.done[index] = true
	o.cond.Broadcast()
	o.mu.Unlock()
}
