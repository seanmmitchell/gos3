package storage

import (
	"context"
	"errors"
)

// Only public, paginated listings have this budget. Background walkers
// must still exhaust the bucket. The same context crosses prefix seeks.
type listBudgetKey struct{}
type listBudget struct {
	remaining         int
	prefix, delimiter string
	key, version      string
}

var errPageLimit = errors.New("storage: remote listing page limit reached without a resumable marker")

func beginListing(ctx context.Context, limit int, prefix, delimiter string) (context.Context, *listBudget) {
	b := &listBudget{remaining: 4 * min(16, limit), prefix: prefix, delimiter: delimiter}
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
	if key != "" && !ListingPrefixRoot(ctx, key) {
		b.key, b.version = key, version
	}
	if b.remaining == 0 {
		return errPageLimit
	}
	b.remaining--
	return nil
}

// ListingPrefixRoot reports keys that cannot serve as hidden progress.
// A client resuming at a common prefix skips all its visible children.
func ListingPrefixRoot(ctx context.Context, key string) bool {
	b, _ := ctx.Value(listBudgetKey{}).(*listBudget)
	if b == nil || b.delimiter == "" {
		return false
	}
	cp, ok := CommonPrefix(key, b.prefix, b.delimiter)
	return ok && cp == key
}
