package conformance

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gowove/wove/contract"
)

// RendererHarness tells the renderer suite how to use an adapter.
type RendererHarness struct {
	// New returns the adapter, set up with the suite's fixture views: see
	// PropsView, ErrorView and Layout.
	New func(t *testing.T) contract.Renderer
	// PropsView is a view that writes the page's props, so the suite can check
	// they arrive unchanged. Extract reads them back.
	PropsView string
	// Layout is a layout the adapter can render around PropsView.
	Layout string
	// ActionView is a view that writes the action's result where PropsView
	// writes the props, so Extract reads it back (decision 0024).
	ActionView string
	// Extract reads what PropsView wrote from a response body: the props as
	// JSON, the page's title as the adapter wrote it, and whether the layout
	// was rendered around the page.
	Extract func(body []byte) (props json.RawMessage, title string, layout bool, err error)
}

// Renderer runs the renderer contract's conformance suite against an adapter.
func Renderer(t *testing.T, h RendererHarness) {
	t.Run("DescribesItself", func(t *testing.T) { testDescribe(t, h) })
	t.Run("RendersPropsUnchanged", func(t *testing.T) { testRenderProps(t, h) })
	t.Run("RendersErrorValues", func(t *testing.T) { testRenderErrorValue(t, h) })
	t.Run("RendersLayout", func(t *testing.T) { testRenderLayout(t, h) })
	t.Run("RendersErrorPagesWithStatus", func(t *testing.T) { testRenderErrorPage(t, h) })
	t.Run("MountsDeclaredRoutes", func(t *testing.T) { testRoutes(t, h) })
	t.Run("EscapesTitleAndMessages", func(t *testing.T) { testEscaping(t, h) })
	t.Run("RendersActionResultWith422", func(t *testing.T) { testActionResult(t, h) })
}

func testActionResult(t *testing.T, h RendererHarness) {
	result := &contract.ActionResult{Name: "note", Errors: contract.FieldErrors{"text": "Write something"}, Values: map[string]string{"text": "", "stars": "3"}}
	rec := renderPage(t, h, contract.RenderedPage{Route: "/", View: h.ActionView, Props: sampleProps(), Status: http.StatusUnprocessableEntity, Action: result})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("status %d: a page rendered again after an action must have the status it's given, 422", rec.Code)
	}
	got, _, _, err := h.Extract(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("reading the action result back: %v\n%s", err, rec.Body.String())
	}
	want, _ := json.Marshal(result)
	if !jsonEqual(t, got, want) {
		t.Errorf("the action result changed on the way:\n got %s\nwant %s", got, want)
	}
}

func testEscaping(t *testing.T, h RendererHarness) {
	rec := renderPage(t, h, contract.RenderedPage{Route: "/", View: h.PropsView, Title: "<b>bold</b>", Props: sampleProps()})
	if strings.Contains(rec.Body.String(), "<b>bold</b>") {
		t.Errorf("the title and data must be escaped, not written as markup:\n%s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	if err := h.New(t).RenderError(rec, httptest.NewRequest(http.MethodGet, "/", nil), 404, "<script>alert(1)</script>"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rec.Body.String(), "<script>alert(1)</script>") {
		t.Errorf("an error message must be escaped:\n%s", rec.Body.String())
	}
}

func testDescribe(t *testing.T, h RendererHarness) {
	d := h.New(t).Describe()
	if h.Layout != "" && !slices.Contains(d.Layouts, h.Layout) {
		t.Errorf("layouts %v: the adapter must list the layout %q it can render", d.Layouts, h.Layout)
	}
	if d.Name == "" {
		t.Error("an adapter must have a name")
	}
	if (d.Extension == "") == !d.GoViews {
		t.Errorf("extension %q, GoViews %v: an adapter has a view extension or Go views, not both or neither", d.Extension, d.GoViews)
	}
	if d.Extension != "" && !strings.HasPrefix(d.Extension, ".") {
		t.Errorf("extension %q must start with a dot", d.Extension)
	}
	// Phase 1: the engine supports none of the optional features yet, and an
	// adapter declares a feature only once the engine supports it.
	if d.Features != (contract.Features{}) {
		t.Errorf("features %+v: no optional feature is supported by the engine in phase 1", d.Features)
	}
}

func sampleProps() contract.Props {
	return contract.Props{
		Loaders: map[string]contract.Result{
			"country":    {Data: map[string]any{"name": "Sweden", "area": float64(450295), "capital": []any{"Stockholm"}}},
			"neighbours": {Data: []any{"Finland", "Norway"}},
			// Data that would break out of a script or markup if not escaped.
			"tricky": {Data: "</script><b>bold</b> & \"quotes\""},
		},
		Shared: map[string]any{"user": "ada"},
	}
}

func renderPage(t *testing.T, h RendererHarness, page contract.RenderedPage) *httptest.ResponseRecorder {
	t.Helper()
	r := h.New(t)
	rec := httptest.NewRecorder()
	if err := r.RenderPage(rec, httptest.NewRequest(http.MethodGet, page.Route, nil), page); err != nil {
		t.Fatalf("RenderPage: %v", err)
	}
	return rec
}

func testRenderProps(t *testing.T, h RendererHarness) {
	props := sampleProps()
	before, _ := json.Marshal(props)
	rec := renderPage(t, h, contract.RenderedPage{Route: "/countries/swe", View: h.PropsView, Title: "Sweden – Countries", Props: props})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct == "" {
		t.Error("a page response must have a Content-Type")
	}
	got, title, _, err := h.Extract(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("reading the props back: %v\n%s", err, rec.Body.String())
	}
	if !jsonEqual(t, got, before) {
		t.Errorf("props changed on the way:\n got %s\nwant %s", got, before)
	}
	after, _ := json.Marshal(props)
	if string(after) != string(before) {
		t.Error("the adapter must not change the props")
	}
	if title != "Sweden – Countries" {
		t.Errorf("title %q, want the page's title", title)
	}
}

func testRenderErrorValue(t *testing.T, h RendererHarness) {
	props := contract.Props{
		Loaders: map[string]contract.Result{
			"neighbours": {Error: &contract.ResultError{Status: 503, Message: "Try again later."}},
		},
		Shared: map[string]any{},
	}
	rec := renderPage(t, h, contract.RenderedPage{Route: "/", View: h.PropsView, Props: props})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: a loader error that isn't required must still render the page", rec.Code)
	}
	got, _, _, err := h.Extract(rec.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(props)
	if !jsonEqual(t, got, want) {
		t.Errorf("error value changed:\n got %s\nwant %s", got, want)
	}
}

func testRenderLayout(t *testing.T, h RendererHarness) {
	rec := renderPage(t, h, contract.RenderedPage{Route: "/", View: h.PropsView, Layout: h.Layout, Props: sampleProps()})
	if _, _, layout, err := h.Extract(rec.Body.Bytes()); err != nil || !layout {
		t.Errorf("layout %v, err %v: the page must be rendered inside its layout", layout, err)
	}
	rec = renderPage(t, h, contract.RenderedPage{Route: "/", View: h.PropsView, Props: sampleProps()})
	if _, _, layout, err := h.Extract(rec.Body.Bytes()); err != nil || layout {
		t.Errorf("layout %v, err %v: a page without a layout must render without one", layout, err)
	}
}

func testRenderErrorPage(t *testing.T, h RendererHarness) {
	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		rec := httptest.NewRecorder()
		if err := h.New(t).RenderError(rec, httptest.NewRequest(http.MethodGet, "/", nil), status, http.StatusText(status)); err != nil {
			t.Fatalf("RenderError: %v", err)
		}
		if rec.Code != status {
			t.Errorf("error page status %d, want %d", rec.Code, status)
		}
		if !strings.Contains(rec.Body.String(), http.StatusText(status)) {
			t.Errorf("error page %d doesn't show its message %q:\n%s", status, http.StatusText(status), rec.Body.String())
		}
	}
}

func testRoutes(t *testing.T, h RendererHarness) {
	routes := h.New(t).Describe().Routes
	mux := http.NewServeMux()
	for _, route := range routes {
		if route.Handler == nil || route.Pattern == "" {
			t.Errorf("route %+v: a declared route needs a pattern and a handler", route)
			continue
		}
		mux.Handle(route.Pattern, route.Handler) // panics on an invalid pattern
	}
	for _, route := range routes {
		// Request the route's own path; it must answer without panicking.
		pattern := route.Pattern
		if _, path, ok := strings.Cut(pattern, " "); ok {
			pattern = path
		}
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, pattern, nil))
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("decoding %s: %v", a, err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("decoding %s: %v", b, err)
	}
	return reflect.DeepEqual(x, y)
}
