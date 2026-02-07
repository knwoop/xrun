// Package xrun provides type-safe helpers for Go's callback-based APIs
// (e.g. Spanner transactions, distributed locks, retries).
//
// Many Go libraries use the "Execute Around" pattern:
//
//	func RunInTransaction(ctx context.Context, f func(ctx context.Context) error) error
//
// Extracting results from these callbacks requires declaring variables outside
// the closure, which is error-prone—especially when the callback may be retried,
// leading to stale values.
//
// xrun solves this with [Do], which wraps the callback to return a typed result,
// and [Compose], which chains multiple [Executor] layers together.
package xrun

import "context"

// Executor abstracts the "execute a function within some context" pattern.
// Spanner transactions, distributed locks, retry loops, and circuit breakers
// all match this signature.
type Executor func(ctx context.Context, f func(ctx context.Context) error) error

// Do executes f inside the given Executor and returns the result in a type-safe way.
//
// Because the result variable is scoped inside Do, retries naturally overwrite
// the previous value, eliminating stale-result bugs.
func Do[T any](ctx context.Context, exec Executor, f func(ctx context.Context) (T, error)) (T, error) {
	var result T
	err := exec(ctx, func(ctx context.Context) error {
		var ferr error
		result, ferr = f(ctx)
		return ferr
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return result, nil
}

// Compose chains multiple Executors into one.
// Executors are nested left-to-right: the first argument becomes the outermost layer.
//
//	Compose(withLock, withTransaction)(ctx, f)
//	// is equivalent to:
//	// withLock(ctx, func(ctx) { withTransaction(ctx, f) })
//
// If no executors are provided, the returned Executor simply calls f directly.
// If one executor is provided, it is returned as-is.
func Compose(executors ...Executor) Executor {
	switch len(executors) {
	case 0:
		return func(ctx context.Context, f func(ctx context.Context) error) error {
			return f(ctx)
		}
	case 1:
		return executors[0]
	default:
		return func(ctx context.Context, f func(ctx context.Context) error) error {
			return executors[0](ctx, func(ctx context.Context) error {
				return Compose(executors[1:]...)(ctx, f)
			})
		}
	}
}
