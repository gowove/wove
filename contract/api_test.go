package contract

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
)

type apiIn struct{ Name string }

func TestAPIDeclarations(t *testing.T) {
	a := API[apiIn, string]{Method: http.MethodGet, Path: "[code]", Func: func(_ context.Context, in apiIn) (string, error) { return "hej " + in.Name, nil }}
	var r TypedAPIRoute = a
	if r.RouteMethod() != "GET" || r.RoutePath() != "[code]" {
		t.Fatal("method or path")
	}
	fill := func(in any) error { in.(*apiIn).Name = "Wove"; return nil }
	if out, err := r.Call(context.Background(), fill); err != nil || out != "hej Wove" {
		t.Errorf("Call = %v, %v", out, err)
	}
	bad := errors.New("bad input")
	if _, err := r.Call(context.Background(), func(any) error { return bad }); err != bad {
		t.Errorf("a decoding error is returned: %v", err)
	}

	w := APIWith[services, apiIn, string]{Method: http.MethodPost, Path: "", Func: func(_ context.Context, s services, in apiIn) (string, error) {
		return s.Greeting + " " + in.Name, nil
	}}
	r = w
	if r.RouteMethod() != "POST" || r.RoutePath() != "" || w.DependencyType() != reflect.TypeFor[services]() {
		t.Fatal("APIWith description")
	}
	ctx := WithDependencies(context.Background(), Dependencies{reflect.TypeFor[services](): services{Greeting: "Hi"}})
	if out, err := r.Call(ctx, fill); err != nil || out != "Hi Wove" {
		t.Errorf("APIWith Call = %v, %v", out, err)
	}
	if _, err := r.Call(context.Background(), fill); err == nil {
		t.Error("a missing dependency is an error")
	}
	if _, err := r.Call(ctx, func(any) error { return bad }); err != bad {
		t.Errorf("a decoding error is returned: %v", err)
	}

	h := Handler{Method: http.MethodGet, Path: "file", Handler: http.NotFoundHandler()}
	var plain APIRoute = h
	if plain.RouteMethod() != "GET" || plain.RoutePath() != "file" {
		t.Fatal("Handler description")
	}
}
