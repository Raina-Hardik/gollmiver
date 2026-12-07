package gollmiver

import "context"

type attemptBaseKey struct{}

// WithAttemptBase returns a context telling drivers that n HTTP attempts of
// this call were already made, so SendEvent.Attempt continues the count.
// Middleware that calls the provider again, like a retry loop, sets it
// before each try.
func WithAttemptBase(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, attemptBaseKey{}, n)
}

// AttemptBase returns the count set by WithAttemptBase, or 0.
func AttemptBase(ctx context.Context) int {
	n, _ := ctx.Value(attemptBaseKey{}).(int)
	return n
}
