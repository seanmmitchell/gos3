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
	if cp, ok := CommonPrefix(key, b.prefix, b.delimiter); ok {
		b.pendingRoot = cp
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

// LastGroupProbe reserves the final remote request to resolve a hidden
// delimiter group via the service's current-object listing. A marker
// inside that group could sort after its own eventual common prefix.
func LastGroupProbe(ctx context.Context, key string) (string, bool) {
	b, _ := ctx.Value(listBudgetKey{}).(*listBudget)
	if b == nil || b.remaining != 1 {
		return "", false
	}
	cp, ok := CommonPrefix(key, b.prefix, b.delimiter)
	if !ok {
		return "", false
	}
	b.remaining--
	return cp, true
}

// EndGroupProbe marks a fully classified group as safe to skip.
func EndGroupProbe(ctx context.Context, cp string) error {
	b := ctx.Value(listBudgetKey{}).(*listBudget)
	b.key, b.version, b.pendingRoot = cp, "", ""
	return errPageLimit
}
