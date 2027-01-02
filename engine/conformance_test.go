package engine_test

import (
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/gowove/wove/contract/conformance"
	"github.com/gowove/wove/engine"
)

// newEngine builds an engine for the page contract's conformance suite.
func newEngine(app conformance.App) (http.Handler, error) {
	e := engine.New(engine.Options{
		Renderer: app.Renderer,
		Dev:      app.Dev,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	for name, l := range app.Layouts {
		e.Layout(name, l)
	}
	for name, m := range app.Middleware {
		e.RouteMiddleware(name, m)
	}
	for _, v := range app.Shared {
		e.Share(v)
	}
	for _, p := range app.Pages {
		e.Page(p.Pattern, p.Page)
	}
	for _, d := range app.Dependencies {
		e.ProvideValue(d)
	}
	for pattern, r := range app.APIRoutes {
		e.APIRoute(pattern, r)
	}
	return e.Build()
}

func TestPageContract(t *testing.T) {
	conformance.Engine(t, newEngine)
}
