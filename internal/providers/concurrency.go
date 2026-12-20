package providers

import (
	"context"
	"sync"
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

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make([]R, len(inputs))
	var firstErr error
	var errOnce sync.Once
	semaphore := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i := range inputs {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			select {
			case semaphore <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-semaphore }()
			result, err := fn(ctx, &inputs[index])
			if err != nil {
				errOnce.Do(func() {
					firstErr = err
					cancel()
				})
				return
			}
			results[index] = result
		}(i)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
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
