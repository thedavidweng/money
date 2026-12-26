package providers

import (
	"context"
	"time"
)

func pollForNewItem[T any](ctx context.Context, interval time.Duration, existingIDs []string, list func(context.Context) ([]T, error), itemID func(*T) string, include func(*T) bool) (T, error) {
	var zero T
	seen := make(map[string]struct{}, len(existingIDs))
	for _, id := range existingIDs {
		seen[id] = struct{}{}
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		items, err := list(ctx)
		if err != nil {
			return zero, err
		}
		for i := range items {
			item := &items[i]
			if _, ok := seen[itemID(item)]; ok {
				continue
			}
			if include != nil && !include(item) {
				continue
			}
			return items[i], nil
		}
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-ticker.C:
		}
	}
}
