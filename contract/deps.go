package contract

import (
	"context"
	"fmt"
	"reflect"
)

// LoadWith declares a loader that needs a dependency of type D, such as the
// app's struct of services (decision 0054). The app provides a value of type D
// once at startup, and the engine passes it to Func on every request. Building
// fails if no value of type D is provided.
//
// Like Load, it's a plain value: the code generator reads D and T without
// running it.
type LoadWith[D, T any] struct {
	Name     string
	Func     func(ctx context.Context, deps D, in Input) (T, error)
	Required bool
	Deferred bool
}

// LoaderName implements Loader.
func (l LoadWith[D, T]) LoaderName() string { return l.Name }

// IsRequired implements Loader.
func (l LoadWith[D, T]) IsRequired() bool { return l.Required }

// IsDeferred implements Loader.
func (l LoadWith[D, T]) IsDeferred() bool { return l.Deferred }

// DependencyType implements NeedsDependency.
func (l LoadWith[D, T]) DependencyType() reflect.Type { return reflect.TypeFor[D]() }

// Run implements Loader. It takes the dependency from the context, where the
// engine put it with WithDependencies.
func (l LoadWith[D, T]) Run(ctx context.Context, in Input) (any, error) {
	deps, err := Dependency[D](ctx)
	if err != nil {
		return nil, err
	}
	return l.Func(ctx, deps, in)
}

// NeedsDependency is implemented by loaders that need a provided dependency, so
// engines can check at startup that it's provided.
type NeedsDependency interface {
	DependencyType() reflect.Type
}

// Dependencies holds the values an app provided, by type.
type Dependencies map[reflect.Type]any

// WithDependencies returns a context that carries the app's dependencies.
// Engines call it once per request.
func WithDependencies(ctx context.Context, deps Dependencies) context.Context {
	return context.WithValue(ctx, depsKey{}, deps)
}

type depsKey struct{}

// Dependency returns the provided value of type D from the context. It's an
// error if none was provided; engines check that at startup, so it only
// happens outside an engine.
func Dependency[D any](ctx context.Context) (D, error) {
	var zero D
	deps, _ := ctx.Value(depsKey{}).(Dependencies)
	v, ok := deps[reflect.TypeFor[D]()]
	if !ok {
		return zero, fmt.Errorf("contract: no dependency of type %v was provided", reflect.TypeFor[D]())
	}
	return v.(D), nil
}
