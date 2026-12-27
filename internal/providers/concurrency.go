package providers

import (
	"context"
	"sync"
	"sync/atomic"
)

// parallelMap runs fn for each input with at most workers concurrent calls and
// returns results in input order. The first error cancels remaining work and is
// returned; a nil or empty input returns nil. workers <= 1 runs serially.
func parallelMap[T, R any](ctx context.Context, workers int, inputs []T, fn func(context.Context, *T) (R, error)) ([]R, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	if workers < 1 {
		workers = 1
	}
	if workers > len(inputs) {
		workers = len(inputs)
	}
	if workers == 1 {
		results := make([]R, len(inputs))
		for i := range inputs {
			result, err := fn(ctx, &inputs[i])
			if err != nil {
				return nil, err
			}
			results[i] = result
		}
		return results, nil
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	state := &parallelMapState[T, R]{
		ctx:     ctx,
		cancel:  cancel,
		inputs:  inputs,
		fn:      fn,
		results: make([]R, len(inputs)),
		workers: workers,
	}
	state.wg.Add(workers)
	state.next.Store(int64(workers))
	for worker := 1; worker < workers; worker++ {
		go parallelMapWorker(state, worker)
	}
	parallelMapWorker(state, 0)
	state.wg.Wait()
	// The returned error is the lowest-index failure, so error selection is
	// deterministic and matches serial input-order semantics.
	for i := range state.errs {
		if state.errs[i] != nil {
			return nil, state.errs[i]
		}
	}
	if state.finished.Load() < int64(len(inputs)) {
		return nil, ctx.Err()
	}
	return state.results, nil
}

type parallelMapState[T, R any] struct {
	ctx      context.Context
	cancel   context.CancelFunc
	inputs   []T
	fn       func(context.Context, *T) (R, error)
	results  []R
	errs     []error
	finished atomic.Int64
	next     atomic.Int64
	once     sync.Once
	errOnce  sync.Once
	wg       sync.WaitGroup
	workers  int
}

func parallelMapWorker[T, R any](state *parallelMapState[T, R], worker int) {
	defer state.wg.Done()
	parallelMapRun(state, worker, false)
	if len(state.inputs) <= state.workers {
		return
	}
	for {
		index := int(state.next.Add(1) - 1)
		if index >= len(state.inputs) {
			return
		}
		parallelMapRun(state, index, true)
	}
}

func parallelMapRun[T, R any](state *parallelMapState[T, R], index int, respectCancellation bool) {
	// The first worker-sized wave is already assigned when a failure can cancel
	// the context; cancellation gates only queued indexes so concurrent failures
	// keep deterministic lowest-index error selection.
	if respectCancellation {
		select {
		case <-state.ctx.Done():
			return
		default:
		}
	}
	result, err := state.fn(state.ctx, &state.inputs[index])
	state.finished.Add(1)
	if err != nil {
		state.errOnce.Do(func() {
			state.errs = make([]error, len(state.inputs))
		})
		state.errs[index] = err
		state.once.Do(state.cancel)
		return
	}
	state.results[index] = result
}

// providerFanoutWorkers bounds concurrent upstream API fan-out within one provider item.
func providerFanoutWorkers(count int) int {
	const maxWorkers = 8
	if count < 1 {
		return 1
	}
	if count < 4 {
		return count
	}
	if count > maxWorkers {
		return maxWorkers
	}
	return count
}
