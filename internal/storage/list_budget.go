package storage

import (
	"context"
	"errors"
)

// Only public, paginated listings have this budget. Background walkers
// must still exhaust the bucket. The same context crosses prefix seeks.
type listBudgetKey struct{}
type listBudget struct {
	remaining    int
	key, version string
}

var errPageLimit = errors.New("storage: remote listing page limit reached without a resumable marker")

func beginListing(ctx context.Context, limit int) (context.Context, *listBudget) {
	b := &listBudget{remaining: min(64, 4+(limit-1)/8)}
	return context.WithValue(ctx, listBudgetKey{}, b), b
}

// BeforeListPage charges one remote page, including a seek or marker retry.
// The walk provides its last completed remote page position. An empty
// position after a delimiter seek retains the last known progress.
func BeforeListPage(ctx context.Context, key, version string) error {
	b, _ := ctx.Value(listBudgetKey{}).(*listBudget)
	if b == nil {
		return nil
	}
	if key != "" {
		b.key, b.version = key, version
	}
	if b.remaining == 0 {
		return errPageLimit
	}
	b.remaining--
	return nil
}
