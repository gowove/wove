package contract

import (
	"context"
	"net/http"
)

// Middleware is named route middleware, such as "auth". It runs before the
// page's loaders and can let the request continue, redirect it or stop it with
// an error page (return ErrorPage or Redirect), and put values on the context
// for loaders and shared values.
type Middleware func(ctx context.Context, r *http.Request) (context.Context, error)

// SharedValue is a named, typed value added to every page, such as the logged-in
// user (decision 0010). Declare shared values with Share.
type SharedValue interface {
	// SharedName returns the value's name, unique in the app.
	SharedName() string
	// Value computes the value from the request context, usually from what
	// middleware put there.
	Value(ctx context.Context) any
}

// Share declares a shared value of type T.
type Share[T any] struct {
	Name string
	Func func(ctx context.Context) T
}

// SharedName implements SharedValue.
func (s Share[T]) SharedName() string { return s.Name }

// Value implements SharedValue.
func (s Share[T]) Value(ctx context.Context) any { return s.Func(ctx) }
