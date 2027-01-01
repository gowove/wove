package contract

import (
	"context"
	"fmt"
	"sync"
)

// Once runs fn once per key within a request, and gives every caller with the
// same key the same result: data, error or panic (decision 0052). Loaders that
// need the same data use it to share one call, for example a country's details
// for both a "country" and a "neighbours" loader.
//
// fn runs on the request's context, not the caller's, so cancelling one loader
// doesn't cancel the shared call for the others. Outside a request (when the
// engine hasn't set up a request scope), Once just calls fn.
//
// Every caller of one key must use the same type T.
func Once[T any](ctx context.Context, key string, fn func(ctx context.Context) (T, error)) (T, error) {
	scope, ok := ctx.Value(scopeKey{}).(*requestScope)
	if !ok {
		return fn(ctx)
	}
	scope.mu.Lock()
	c, found := scope.calls[key]
	if !found {
		c = &call{}
		scope.calls[key] = c
	}
	scope.mu.Unlock()

	c.once.Do(func() {
		defer func() {
			if v := recover(); v != nil {
				c.panicked, c.panicValue = true, v
			}
		}()
		c.value, c.err = fn(scope.ctx)
	})
	if c.panicked {
		panic(c.panicValue)
	}
	var zero T
	if c.err != nil {
		return zero, c.err
	}
	v, ok := c.value.(T)
	if !ok && c.value != nil {
		return zero, fmt.Errorf("contract.Once: key %q was used with type %T and %T", key, c.value, zero)
	}
	return v, nil
}

// WithRequestScope returns a context in which Once shares calls. Engines call it
// once per request, with the request's context; loaders then receive contexts
// derived from it.
func WithRequestScope(ctx context.Context) context.Context {
	return context.WithValue(ctx, scopeKey{}, &requestScope{ctx: ctx, calls: map[string]*call{}})
}

type scopeKey struct{}

type requestScope struct {
	ctx   context.Context
	mu    sync.Mutex
	calls map[string]*call
}

type call struct {
	once       sync.Once
	value      any
	err        error
	panicked   bool
	panicValue any
}
