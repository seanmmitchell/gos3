package storage

import "context"

// A seek is cheap on indexed backends. Remote walks already have a page
// in hand, so let them stream it instead. This state is scoped to one
// serial listing, including calls forwarded through the router.
type delimiterKey struct{}
type delimiterWalk struct {
	pages   int
	emitted bool
	stopped bool
}

func withDelimiterWalk(ctx context.Context, delimiter string) (context.Context, *delimiterWalk) {
	d := new(delimiterWalk)
	if delimiter != "" {
		ctx = context.WithValue(ctx, delimiterKey{}, d)
	}
	return ctx, d
}

// NextDelimiterPage lets a remote walk opt into streaming common prefixes.
// Once a result can be resumed, yield after at most eight remote pages.
// Walks outside a delimiter listing remain exhaustive.
func NextDelimiterPage(ctx context.Context) bool {
	d, _ := ctx.Value(delimiterKey{}).(*delimiterWalk)
	if d == nil {
		return true
	}
	if d.emitted && d.pages >= 8 {
		d.stopped = true
		return false
	}
	d.pages++
	return true
}
