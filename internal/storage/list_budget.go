package storage

import (
	"context"
	"errors"
	"strings"
)

// Only public, paginated listings have this budget. Background walkers
// must still exhaust the bucket. The same context crosses prefix seeks.
type listBudgetKey struct{}
type listBudget struct {
	pendingRoot       string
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
	// A hidden prefix root becomes a safe marker once the scan has
	// passed all its children. Until then retain the previous safe key.
	if b.pendingRoot != "" && key > b.pendingRoot && !strings.HasPrefix(key, b.pendingRoot) {
		b.key, b.version = b.pendingRoot, ""
		b.pendingRoot = ""
	}
	if cp, ok := CommonPrefix(key, b.prefix, b.delimiter); ok && cp == key {
		b.pendingRoot = key
	} else if key != "" {
		b.key, b.version = key, version
	}
	if b.remaining == 0 {
		return errPageLimit
	}
	b.remaining--
	return nil
}

// ListingGroupedKey reports keys within a delimiter group. Current-only
// listings can seek past their history without skipping the next key.
func ListingGroupedKey(ctx context.Context, key string) bool {
	b, _ := ctx.Value(listBudgetKey{}).(*listBudget)
	if b == nil {
		return false
	}
	_, ok := CommonPrefix(key, b.prefix, b.delimiter)
	return ok
}
