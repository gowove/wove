package contract

import (
	"context"
	"net/http"
	"reflect"
)

// APIRoute is an API route declaration (decision 0056): a package-level value
// in a Go file under server/api/, which the code generator reads without
// running it. Its path is relative to its folder: in server/api/countries/,
// "" is /api/countries and "[code]" is /api/countries/[code].
type APIRoute interface {
	RouteMethod() string
	RoutePath() string
}

// TypedAPIRoute is an API route with a typed input and output. Engines call
// Call with a function that fills the input from the request; the output is
// sent as JSON.
type TypedAPIRoute interface {
	APIRoute
	Call(ctx context.Context, decode func(in any) error) (any, error)
}

// API declares a typed API route. Func receives the request context and the
// input, filled from the path parameters (fields tagged `path:"code"`), the
// query string (`query:"q"`) and, for methods with a body, the JSON body. It
// returns the output, sent as JSON, or an error, which carries its status.
//
//	var Country = contract.API[CountryIn, Details]{Method: http.MethodGet, Path: "[code]", Func: getCountry}
type API[In, Out any] struct {
	Method string
	Path   string
	Func   func(ctx context.Context, in In) (Out, error)
}

// RouteMethod implements APIRoute.
func (a API[In, Out]) RouteMethod() string { return a.Method }

// RoutePath implements APIRoute.
func (a API[In, Out]) RoutePath() string { return a.Path }

// Call implements TypedAPIRoute.
func (a API[In, Out]) Call(ctx context.Context, decode func(in any) error) (any, error) {
	var in In
	if err := decode(&in); err != nil {
		return nil, err
	}
	return a.Func(ctx, in)
}

// APIWith declares a typed API route whose function also receives a
// dependency of type D, provided at startup (decision 0054).
type APIWith[D, In, Out any] struct {
	Method string
	Path   string
	Func   func(ctx context.Context, deps D, in In) (Out, error)
}

// RouteMethod implements APIRoute.
func (a APIWith[D, In, Out]) RouteMethod() string { return a.Method }

// RoutePath implements APIRoute.
func (a APIWith[D, In, Out]) RoutePath() string { return a.Path }

// DependencyType implements NeedsDependency.
func (a APIWith[D, In, Out]) DependencyType() reflect.Type { return reflect.TypeFor[D]() }

// Call implements TypedAPIRoute.
func (a APIWith[D, In, Out]) Call(ctx context.Context, decode func(in any) error) (any, error) {
	var in In
	if err := decode(&in); err != nil {
		return nil, err
	}
	deps, err := Dependency[D](ctx)
	if err != nil {
		return nil, err
	}
	return a.Func(ctx, deps, in)
}

// Handler declares an API route served by a plain http.Handler, for files,
// streaming or anything unusual. It gets no generated types.
type Handler struct {
	Method  string
	Path    string
	Handler http.Handler
}

// RouteMethod implements APIRoute.
func (h Handler) RouteMethod() string { return h.Method }

// RoutePath implements APIRoute.
func (h Handler) RoutePath() string { return h.Path }
