package storage

import "context"

// A backing change may outlive cancellation once saving its configuration
// starts. Bind reservations to the plan's actual end, while keeping
// request cancellation intact for the remote checks.
type preparationKey struct{}

func WithPreparation(ctx context.Context) (context.Context, func()) {
	var cleanup []func()
	return context.WithValue(ctx, preparationKey{}, &cleanup), func() {
		for _, f := range cleanup {
			f()
		}
	}
}

// OnPreparationEnd registers a cleanup during serial plan preparation.
// Direct callers without a plan must cancel their context if abandoning
// an endpoint change. The returned function disarms that cancellation.
func OnPreparationEnd(ctx context.Context, f func()) func() bool {
	if list, ok := ctx.Value(preparationKey{}).(*[]func()); ok {
		*list = append(*list, f)
		return func() bool { return true }
	}
	return context.AfterFunc(ctx, f)
}
