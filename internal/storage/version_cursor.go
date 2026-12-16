package storage

import (
	"context"
	"sync"
)

// WithVersionDeleteCursor scopes a single seek hint to a lifecycle pass.
// Routing layers can forward it unchanged. No metadata or authorization
// decisions are cached. Out-of-order requests may miss the hint.
func WithVersionDeleteCursor(ctx context.Context) context.Context {
	return context.WithValue(ctx, cursorKey{}, new(versionCursor))
}

type cursorKey struct{}
type versionCursor struct {
	mu                  sync.Mutex
	bucket, key, marker string
}

// VersionDeleteHint returns a possible starting position strictly before
// the newer versions needed by a conditional deletion. A backend using
// the hint must still read the full required window under the key lock.
func VersionDeleteHint(ctx context.Context, bucket, key string) string {
	c, _ := ctx.Value(cursorKey{}).(*versionCursor)
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bucket == bucket && c.key == key {
		return c.marker
	}
	return ""
}

// RememberVersionDeleteHint replaces the pass's single seek hint.
func RememberVersionDeleteHint(ctx context.Context, bucket, key, marker string) {
	c, _ := ctx.Value(cursorKey{}).(*versionCursor)
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bucket, c.key, c.marker = bucket, key, marker
}
