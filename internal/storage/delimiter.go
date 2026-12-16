package storage

import "context"

// A seek is cheap on indexed backends. Remote walks already have a page
// in hand, so let them stream it instead. This state is scoped to one
// serial listing, including calls forwarded through the router.
type delimiterKey struct{}
type delimiterWalk struct {
	pages      int
	prefixPage int
}

func withDelimiterWalk(ctx context.Context, delimiter string) (context.Context, *delimiterWalk) {
	d := new(delimiterWalk)
	if delimiter != "" {
		ctx = context.WithValue(ctx, delimiterKey{}, d)
	}
	return ctx, d
}

// NextDelimiterPage lets a remote walk opt into streaming common prefixes.
// At a page boundary the listing can seek past a dense prefix, or use
// the next distinct result as lookahead for the 32-page soft limit.
func NextDelimiterPage(ctx context.Context) {
	if d, _ := ctx.Value(delimiterKey{}).(*delimiterWalk); d != nil {
		d.pages++
	}
}
