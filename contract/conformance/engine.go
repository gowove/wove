package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gowove/wove/contract"
)

// App describes an app for the engine under test to serve. The suite builds an
// App for each test; the engine turns it into an http.Handler.
type App struct {
	// Renderer is the suite's recording renderer. The engine must use it for
	// every page and error page.
	Renderer contract.Renderer
	// Pages are the app's pages, with their route patterns in Nuxt syntax
	// ("/countries/[code]", "/about/[...slug]").
	Pages []PageRoute
	// Layouts are the app's layouts by name.
	Layouts map[string]contract.Layout
	// Middleware is the app's named route middleware.
	Middleware map[string]contract.Middleware
	// Shared are the app's shared values.
	Shared []contract.SharedValue
	// Dev is true in development, where error messages show the error's text.
	Dev bool
	// Dependencies are the values the app provides for LoadWith loaders, each
	// keyed by its own type (decision 0054).
	Dependencies []any
	// APIRoutes are the app's API route declarations by their full pattern,
	// such as "/api/countries/[code]" (decision 0056).
	APIRoutes map[string]contract.APIRoute
}

// PageRoute is one page and its route pattern.
type PageRoute struct {
	Pattern string
	Page    contract.Page
}

// NewEngine builds an engine for app. It must return an error for an app the
// contract forbids, such as duplicate shared-value names.
type NewEngine func(app App) (http.Handler, error)

// recorder is the suite's renderer. It answers a page with the rendered page as
// JSON, and an error with its status and message.
type recorder struct {
	mu       sync.Mutex
	pages    int
	errors   int
	layouts  []string
	features contract.Features
}

func (r *recorder) Describe() contract.Description {
	layouts := r.layouts
	if layouts == nil {
		layouts = []string{contract.DefaultLayout, "wide"}
	}
	return contract.Description{Name: "conformance", Extension: ".test", Layouts: layouts, Features: r.features}
}

func (r *recorder) RenderPage(w http.ResponseWriter, _ *http.Request, page contract.RenderedPage) error {
	r.mu.Lock()
	r.pages++
	r.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Conformance", "page")
	if page.Status != 0 {
		w.WriteHeader(page.Status)
	}
	return json.NewEncoder(w).Encode(page)
}

func (r *recorder) RenderError(w http.ResponseWriter, _ *http.Request, status int, message string) error {
	r.mu.Lock()
	r.errors++
	r.mu.Unlock()
	w.Header().Set("X-Conformance", "error")
	w.WriteHeader(status)
	_, err := io.WriteString(w, message)
	return err
}

// rendered is a page as the recorder wrote it, decoded.
type rendered struct {
	Route    string
	View     string
	Layout   string
	Title    string
	Deferred []string
	Status   int
	Action   *contract.ActionResult
	Props    struct {
		Loaders map[string]struct {
			Data  any                   `json:"data"`
			Error *contract.ResultError `json:"error"`
		}
		Shared map[string]any
	}
}

type response struct {
	status   int
	kind     string // "page", "error" or "" (written by the engine)
	body     string
	location string
	page     rendered
	header   http.Header
}

type harness struct {
	t         *testing.T
	newEngine NewEngine
}

func (h harness) serve(app App, path string) response {
	h.t.Helper()
	if app.Renderer == nil {
		app.Renderer = &recorder{}
	}
	handler, err := h.newEngine(app)
	if err != nil {
		h.t.Fatalf("building the engine: %v", err)
	}
	return do(h.t, handler, path)
}

func do(t *testing.T, handler http.Handler, path string) response {
	t.Helper()
	return doWith(t, handler, path, nil)
}

func doWith(t *testing.T, handler http.Handler, path string, header http.Header) response {
	t.Helper()
	return send(t, handler, http.MethodGet, path, "", header)
}

// post sends a form to path, as a browser on the same site does.
func post(t *testing.T, handler http.Handler, path, form string) response {
	t.Helper()
	return send(t, handler, http.MethodPost, path, form, http.Header{
		"Content-Type":   {"application/x-www-form-urlencoded"},
		"Sec-Fetch-Site": {"same-origin"},
	})
}

func send(t *testing.T, handler http.Handler, method, path, body string, header http.Header) response {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	res := response{
		status:   rec.Code,
		kind:     rec.Header().Get("X-Conformance"),
		body:     rec.Body.String(),
		location: rec.Header().Get("Location"),
		header:   rec.Header(),
	}
	if res.kind == "page" {
		if err := json.Unmarshal(rec.Body.Bytes(), &res.page); err != nil {
			t.Fatalf("decoding the rendered page: %v", err)
		}
	}
	return res
}

func page(pattern string, p contract.Page) PageRoute { return PageRoute{Pattern: pattern, Page: p} }

func data(name string, value any) contract.Loader {
	return contract.Load[any]{Name: name, Func: func(context.Context, contract.Input) (any, error) {
		return value, nil
	}}
}

func failing(name string, err error, required bool) contract.Loader {
	return contract.Load[any]{Name: name, Required: required, Func: func(context.Context, contract.Input) (any, error) {
		return nil, err
	}}
}

// after returns a loader that waits d (or until cancelled), then returns err.
func after(name string, d time.Duration, err error, required bool) contract.Loader {
	return contract.Load[any]{Name: name, Required: required, Func: func(ctx context.Context, _ contract.Input) (any, error) {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return name, err
	}}
}

var errPlain = errors.New("the data source didn't answer")

// Engine runs the page contract's conformance suite against an engine.
func Engine(t *testing.T, newEngine NewEngine) {
	h := harness{t: t, newEngine: newEngine}
	tests := []struct {
		name string
		fn   func(t *testing.T, h harness)
	}{
		{"RendersPageWithLoaderData", testRendersPage},
		{"RoutesStaticBeforeDynamicBeforeCatchAll", testRouting},
		{"PassesParamsAndQuery", testParamsAndQuery},
		{"UnmatchedURLIs404", testUnmatched},
		{"LoadersRunInParallel", testParallel},
		{"OrdinaryErrorIsAValue", testErrorValue},
		{"ErrorMessagesArePublicInProduction", testPublicMessages},
		{"RequiredLoaderFailureIsErrorPage", testRequired},
		{"PanicIs500", testPanic},
		{"ExplicitStops", testExplicitStops},
		{"RankingOutermostLevelWins", testRankingLevel},
		{"RankingExplicitStopBeatsRequiredFailure", testRankingKind},
		{"RankingDeclaredOrder", testRankingOrder},
		{"RankingPanicBeatsEverything", testRankingPanic},
		{"RankingIsDeterministic", testRankingDeterministic},
		{"CancelsLoadersThatCannotChangeTheOutcome", testCancellation},
		{"LayoutsAndTheirLoaders", testLayouts},
		{"Title", testTitle},
		{"RouteMiddleware", testMiddleware},
		{"SharedValues", testShared},
		{"LoadersShareRequestsWithOnce", testOnce},
		{"LoadersReceiveDependencies", testDependencies},
		{"PartialReruns", testPartialReruns},
		{"APIRoutes", testAPIRoutes},
		{"Actions", testActions},
		{"DeferredLoaders", testDeferred},
		{"StartupChecks", testStartupChecks},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { tt.fn(t, harness{t: t, newEngine: h.newEngine}) })
	}
}

func testRendersPage(t *testing.T, h harness) {
	res := h.serve(App{Pages: []PageRoute{
		page("/countries", contract.Page{View: "countries", Loaders: []contract.Loader{data("countries", []any{"Sweden", "Norway"})}}),
	}}, "/countries")
	if res.status != 200 || res.kind != "page" {
		t.Fatalf("status %d, kind %q, body %q", res.status, res.kind, res.body)
	}
	if res.page.Route != "/countries" || res.page.View != "countries" {
		t.Errorf("route %q, view %q", res.page.Route, res.page.View)
	}
	got := res.page.Props.Loaders["countries"]
	if got.Error != nil || fmt.Sprint(got.Data) != "[Sweden Norway]" {
		t.Errorf("loader result %+v", got)
	}
}

func testRouting(t *testing.T, h harness) {
	app := App{Pages: []PageRoute{
		page("/countries/new", contract.Page{View: "new", NoLayout: true}),
		page("/countries/new/form", contract.Page{View: "form", NoLayout: true}),
		page("/countries/[code]", contract.Page{View: "[code]", NoLayout: true}),
		page("/countries/[code]/edit", contract.Page{View: "edit", NoLayout: true}),
		page("/countries/[...rest]", contract.Page{View: "[...rest]", NoLayout: true}),
		page("/about/[...slug]", contract.Page{View: "about", NoLayout: true}),
		page("/", contract.Page{View: "index", NoLayout: true}),
	}}
	handler, err := h.newEngine(withRecorder(app))
	if err != nil {
		t.Fatal(err)
	}
	for path, view := range map[string]string{
		"/":                     "index",
		"/countries/new":        "new",
		"/countries/new/form":   "form",
		"/countries/swe":        "[code]",
		"/countries/swe/cities": "[...rest]",
		// A dead-end static branch backtracks to the parameter: new/edit
		// isn't a route, but [code]/edit is.
		"/countries/new/edit": "edit",
		// A catch-all also matches its parent, as in Nuxt.
		"/about":              "about",
		"/about/data/sources": "about",
	} {
		if res := do(t, handler, path); res.page.View != view {
			t.Errorf("%s: view %q, want %q (status %d)", path, res.page.View, view, res.status)
		}
	}
}

func withRecorder(app App) App {
	if app.Renderer == nil {
		app.Renderer = &recorder{}
	}
	return app
}

func testParamsAndQuery(t *testing.T, h harness) {
	echo := contract.Load[map[string]any]{Name: "echo", Func: func(_ context.Context, in contract.Input) (map[string]any, error) {
		return map[string]any{"params": in.Params, "q": in.Query.Get("q")}, nil
	}}
	app := App{Pages: []PageRoute{
		page("/countries/[code]", contract.Page{View: "[code]", Loaders: []contract.Loader{echo}}),
		page("/about/[...slug]", contract.Page{View: "[...slug]", Loaders: []contract.Loader{echo}}),
	}}
	handler, err := h.newEngine(withRecorder(app))
	if err != nil {
		t.Fatal(err)
	}
	res := do(t, handler, "/countries/swe?q=hello")
	if got := fmt.Sprint(res.page.Props.Loaders["echo"].Data); got != "map[params:map[code:swe] q:hello]" {
		t.Errorf("dynamic: %s", got)
	}
	res = do(t, handler, "/about/data/sources")
	if got := fmt.Sprint(res.page.Props.Loaders["echo"].Data); got != "map[params:map[slug:data/sources] q:]" {
		t.Errorf("catch-all: %s", got)
	}
}

func testUnmatched(t *testing.T, h harness) {
	res := h.serve(App{Pages: []PageRoute{page("/", contract.Page{View: "index"})}}, "/no-such-page")
	if res.status != 404 || res.kind != "error" {
		t.Fatalf("status %d, kind %q: an unmatched URL must be a 404 rendered by the adapter", res.status, res.kind)
	}
}

func testParallel(t *testing.T, h harness) {
	// Each loader waits until the other has started. Run one after the other,
	// they'd time out.
	var started sync.WaitGroup
	started.Add(2)
	both := make(chan struct{})
	go func() { started.Wait(); close(both) }()
	wait := func(name string) contract.Loader {
		return contract.Load[string]{Name: name, Func: func(ctx context.Context, _ contract.Input) (string, error) {
			started.Done()
			select {
			case <-both:
				return "ran together", nil
			case <-time.After(2 * time.Second):
				return "", errors.New("the other loader never started")
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}}
	}
	app := App{
		Layouts: map[string]contract.Layout{"default": {View: "default", Loaders: []contract.Loader{wait("layout")}}},
		Pages:   []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{wait("page")}})},
	}
	res := h.serve(app, "/")
	for _, name := range []string{"layout", "page"} {
		if r := res.page.Props.Loaders[name]; r.Error != nil || r.Data != "ran together" {
			t.Errorf("%s: %+v: layout and page loaders must run in parallel", name, r)
		}
	}
}

func testErrorValue(t *testing.T, h harness) {
	res := h.serve(App{Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{
		data("country", "Sweden"),
		failing("neighbours", errPlain, false),
	}})}}, "/")
	if res.status != 200 || res.kind != "page" {
		t.Fatalf("status %d: an error that isn't required must not stop the page", res.status)
	}
	got := res.page.Props.Loaders["neighbours"]
	if got.Data != nil || got.Error == nil || got.Error.Status != 500 {
		t.Errorf("neighbours = %+v, want an error value with status 500", got)
	}
	if res.page.Props.Loaders["country"].Data != "Sweden" {
		t.Errorf("the other loader's data must still arrive")
	}
}

func testPublicMessages(t *testing.T, h harness) {
	loaders := []contract.Loader{
		failing("plain", errPlain, false),
		failing("status", contract.Errorf(503, "Try again later.", errPlain), false),
	}
	app := App{Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: loaders})}}
	prod := h.serve(app, "/")
	if m := prod.page.Props.Loaders["plain"].Error.Message; m != "Internal Server Error" {
		t.Errorf("production message %q: internal error text must stay on the server", m)
	}
	if e := prod.page.Props.Loaders["status"].Error; e.Status != 503 || e.Message != "Try again later." {
		t.Errorf("status error = %+v", e)
	}
	app.Dev = true
	dev := h.serve(app, "/")
	if m := dev.page.Props.Loaders["plain"].Error.Message; !strings.Contains(m, errPlain.Error()) {
		t.Errorf("development message %q should show the error's text", m)
	}
}

func testRequired(t *testing.T, h harness) {
	res := h.serve(App{Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{
		failing("country", errPlain, true),
	}})}}, "/")
	if res.status != 500 || res.kind != "error" {
		t.Fatalf("status %d, kind %q: a failed required loader must give an error page", res.status, res.kind)
	}
	if strings.Contains(res.body, errPlain.Error()) {
		t.Errorf("error page %q: internal error text must stay on the server in production (decision 0043)", res.body)
	}
	res = h.serve(App{Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{
		failing("country", contract.Errorf(503, "Unavailable.", errPlain), true),
	}})}}, "/")
	if res.status != 503 || res.body != "Unavailable." {
		t.Fatalf("status %d, body %q: the error page must carry the error's status and public message", res.status, res.body)
	}
}

func testPanic(t *testing.T, h harness) {
	boom := contract.Load[any]{Name: "boom", Func: func(context.Context, contract.Input) (any, error) { panic("secret bug detail") }}
	res := h.serve(App{Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{boom}})}}, "/")
	if res.status != 500 || res.kind != "error" {
		t.Fatalf("status %d, kind %q: a panic must give a 500 error page", res.status, res.kind)
	}
	if strings.Contains(res.body, "secret bug detail") || strings.Contains(res.body, "goroutine") {
		t.Errorf("error page %q: a panic's details must stay on the server in production", res.body)
	}
}

func testExplicitStops(t *testing.T, h harness) {
	notFound := h.serve(App{Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{
		failing("country", contract.ErrorPage(404, "No such country"), false),
	}})}}, "/")
	if notFound.status != 404 || notFound.kind != "error" || notFound.body != "No such country" {
		t.Errorf("error page: status %d, kind %q, body %q", notFound.status, notFound.kind, notFound.body)
	}
	redirect := h.serve(App{Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{
		failing("old", contract.Redirect("/new", 301), false),
	}})}}, "/")
	if redirect.status != 301 || redirect.location != "/new" || redirect.kind != "" {
		t.Errorf("redirect: status %d, location %q, kind %q: the engine writes redirects, never as pages",
			redirect.status, redirect.location, redirect.kind)
	}
}

// stopFrom returns the status that won, for ranking tests.
func stopFrom(res response) int { return res.status }

func testRankingLevel(t *testing.T, h harness) {
	// The page stops first, but the layout's stop must win.
	app := App{
		Layouts: map[string]contract.Layout{"default": {View: "default", Loaders: []contract.Loader{
			after("layout", 50*time.Millisecond, contract.ErrorPage(403, "Layout"), false),
		}}},
		Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{
			failing("page", contract.ErrorPage(404, "Page"), false),
		}})},
	}
	if s := stopFrom(h.serve(app, "/")); s != 403 {
		t.Fatalf("status %d: the outermost level (layout) must win, and the engine must wait for it", s)
	}
}

func testRankingKind(t *testing.T, h harness) {
	app := App{Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{
		failing("first", errPlain, true),
		after("second", 20*time.Millisecond, contract.ErrorPage(410, "Gone"), false),
	}})}}
	if s := stopFrom(h.serve(app, "/")); s != 410 {
		t.Fatalf("status %d: within a level, an explicit stop beats a required-loader failure", s)
	}
}

func testRankingOrder(t *testing.T, h harness) {
	app := App{Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{
		after("first", 30*time.Millisecond, contract.ErrorPage(401, "First"), false),
		failing("second", contract.ErrorPage(402, "Second"), false),
	}})}}
	if s := stopFrom(h.serve(app, "/")); s != 401 {
		t.Fatalf("status %d: within the same kind, the first loader in declared order wins", s)
	}
}

func testRankingPanic(t *testing.T, h harness) {
	boom := contract.Load[any]{Name: "boom", Func: func(context.Context, contract.Input) (any, error) {
		time.Sleep(10 * time.Millisecond)
		panic("bug")
	}}
	app := App{
		Layouts: map[string]contract.Layout{"default": {View: "default", Loaders: []contract.Loader{
			after("layout", 40*time.Millisecond, contract.ErrorPage(403, "Layout"), false),
		}}},
		Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{boom}})},
	}
	if s := stopFrom(h.serve(app, "/")); s != 500 {
		t.Fatalf("status %d: a panic ranks above every other stop", s)
	}
}

func testRankingDeterministic(t *testing.T, h harness) {
	jitter := func(name string, err error, required bool) contract.Loader {
		return contract.Load[any]{Name: name, Required: required, Func: func(ctx context.Context, _ contract.Input) (any, error) {
			select {
			case <-time.After(time.Duration(rand.IntN(3000)) * time.Microsecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return nil, err
		}}
	}
	app := App{
		Layouts: map[string]contract.Layout{"default": {View: "default", Loaders: []contract.Loader{
			jitter("layoutFail", errPlain, true),
			jitter("layoutOK", nil, false),
		}}},
		Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{
			jitter("pageStop", contract.ErrorPage(404, "Page"), false),
			jitter("pageRedirect", contract.Redirect("/x", 302), false),
		}})},
	}
	handler, err := h.newEngine(withRecorder(app))
	if err != nil {
		t.Fatal(err)
	}
	// The layout's required failure outranks the page's explicit stops.
	for i := 0; i < 50; i++ {
		if res := do(t, handler, "/"); res.status != 500 {
			t.Fatalf("run %d: status %d: the outcome must not depend on which loader finishes first", i, res.status)
		}
	}
}

func testCancellation(t *testing.T, h harness) {
	cancelled := make(chan struct{})
	slow := contract.Load[any]{Name: "slow", Func: func(ctx context.Context, _ contract.Input) (any, error) {
		select {
		case <-ctx.Done():
			close(cancelled)
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
			return nil, nil
		}
	}}
	app := App{Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{
		failing("stop", contract.ErrorPage(404, "Stop"), false),
		slow,
	}})}}
	start := time.Now()
	res := h.serve(app, "/")
	if res.status != 404 {
		t.Fatalf("status %d", res.status)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("the engine waited for a loader that can't change the outcome")
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("a loader that can't change the outcome must be cancelled")
	}
}

func testLayouts(t *testing.T, h harness) {
	// A layout's name is its view file's name, and its declaration is
	// optional (decisions 0022 and 0038): "wide" has a view but no declaration.
	app := App{
		Layouts: map[string]contract.Layout{
			"default": {View: "default", Loaders: []contract.Loader{data("regions", "six")}},
		},
		Pages: []PageRoute{
			page("/", contract.Page{View: "index", Loaders: []contract.Loader{data("home", "welcome")}}),
			page("/wide", contract.Page{View: "wide", Layout: "wide"}),
			page("/bare", contract.Page{View: "bare", NoLayout: true}),
		},
	}
	handler, err := h.newEngine(withRecorder(app))
	if err != nil {
		t.Fatal(err)
	}
	res := do(t, handler, "/")
	if res.page.Layout != "default" {
		t.Errorf("layout %q, want default", res.page.Layout)
	}
	if res.page.Props.Loaders["regions"].Data != "six" || res.page.Props.Loaders["home"].Data != "welcome" {
		t.Errorf("layout and page loaders must both reach the view: %+v", res.page.Props.Loaders)
	}
	if res := do(t, handler, "/wide"); res.page.Layout != "wide" {
		t.Errorf("chosen layout: %q, want wide, a layout file without a declaration", res.page.Layout)
	}
	res = do(t, handler, "/bare")
	if res.page.Layout != "" {
		t.Errorf("opted-out page has layout %q", res.page.Layout)
	}
	if _, ok := res.page.Props.Loaders["regions"]; ok {
		t.Error("a page without a layout must not run the layout's loaders")
	}
}

func testTitle(t *testing.T, h harness) {
	app := App{Pages: []PageRoute{
		page("/fixed", contract.Page{View: "fixed", Head: contract.Head{Title: "Fixed"}}),
		page("/computed", contract.Page{View: "computed",
			Loaders: []contract.Loader{data("name", "Sweden")},
			Head: contract.Head{Title: "ignored", TitleFunc: func(p contract.Props) string {
				name, _ := contract.Data[any](p, "name")
				return fmt.Sprint(name) + " – Countries"
			}},
		}),
	}}
	handler, err := h.newEngine(withRecorder(app))
	if err != nil {
		t.Fatal(err)
	}
	if res := do(t, handler, "/fixed"); res.page.Title != "Fixed" {
		t.Errorf("fixed title %q", res.page.Title)
	}
	if res := do(t, handler, "/computed"); res.page.Title != "Sweden – Countries" {
		t.Errorf("computed title %q", res.page.Title)
	}
}

type ctxKey string

func testMiddleware(t *testing.T, h harness) {
	var order []string
	var mu sync.Mutex
	note := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	var loaderRan atomic.Bool
	app := App{
		Middleware: map[string]contract.Middleware{
			"first": func(ctx context.Context, _ *http.Request) (context.Context, error) {
				note("first")
				return context.WithValue(ctx, ctxKey("user"), "ada"), nil
			},
			"second": func(ctx context.Context, _ *http.Request) (context.Context, error) {
				note("second")
				return ctx, nil
			},
			"auth": func(ctx context.Context, _ *http.Request) (context.Context, error) {
				return ctx, contract.Redirect("/login", 0)
			},
		},
		Pages: []PageRoute{
			page("/", contract.Page{View: "index", Middleware: []string{"first", "second"}, Loaders: []contract.Loader{
				contract.Load[any]{Name: "user", Func: func(ctx context.Context, _ contract.Input) (any, error) {
					note("loader")
					return ctx.Value(ctxKey("user")), nil
				}},
			}}),
			page("/private", contract.Page{View: "private", Middleware: []string{"auth"}, Loaders: []contract.Loader{
				contract.Load[any]{Name: "secret", Func: func(context.Context, contract.Input) (any, error) {
					loaderRan.Store(true)
					return "secret", nil
				}},
			}}),
		},
	}
	handler, err := h.newEngine(withRecorder(app))
	if err != nil {
		t.Fatal(err)
	}
	res := do(t, handler, "/")
	if got := strings.Join(order, ","); got != "first,second,loader" {
		t.Errorf("order %q: route middleware runs in its declared order, before the loaders", got)
	}
	if res.page.Props.Loaders["user"].Data != "ada" {
		t.Errorf("a value middleware puts on the context must reach the loaders")
	}
	res = do(t, handler, "/private")
	if res.status != 302 || res.location != "/login" {
		t.Errorf("status %d, location %q: middleware can redirect", res.status, res.location)
	}
	res = h.serve(App{
		Middleware: map[string]contract.Middleware{
			"broken": func(ctx context.Context, _ *http.Request) (context.Context, error) { return ctx, errPlain },
			"gone": func(ctx context.Context, _ *http.Request) (context.Context, error) {
				return ctx, contract.ErrorPage(http.StatusGone, "Gone for good")
			},
		},
		Pages: []PageRoute{
			page("/broken", contract.Page{View: "broken", Middleware: []string{"broken"}}),
			page("/gone", contract.Page{View: "gone", Middleware: []string{"gone"}}),
		},
	}, "/broken")
	if res.status != 500 || res.kind != "error" || strings.Contains(res.body, errPlain.Error()) {
		t.Errorf("failing middleware: status %d, body %q: a 500 error page without internal text", res.status, res.body)
	}
	if loaderRan.Load() {
		t.Error("loaders must not run after middleware stopped the request")
	}
}

func testShared(t *testing.T, h harness) {
	app := App{
		Middleware: map[string]contract.Middleware{
			"user": func(ctx context.Context, _ *http.Request) (context.Context, error) {
				return context.WithValue(ctx, ctxKey("user"), "ada"), nil
			},
		},
		Shared: []contract.SharedValue{
			contract.Share[string]{Name: "user", Func: func(ctx context.Context) string {
				v, _ := ctx.Value(ctxKey("user")).(string)
				return v
			}},
			contract.Share[int]{Name: "year", Func: func(context.Context) int { return 2027 }},
		},
		Pages: []PageRoute{page("/", contract.Page{View: "index", Middleware: []string{"user"}})},
	}
	res := h.serve(app, "/")
	if res.page.Props.Shared["user"] != "ada" || res.page.Props.Shared["year"] != float64(2027) {
		t.Errorf("shared values %+v: every shared value must reach the page, reading what middleware provided", res.page.Props.Shared)
	}
}

func testStartupChecks(t *testing.T, h harness) {
	index := func(p contract.Page) []PageRoute { return []PageRoute{page("/", p)} }
	cases := map[string]App{
		"duplicate shared-value names": {
			Shared: []contract.SharedValue{
				contract.Share[int]{Name: "user", Func: func(context.Context) int { return 1 }},
				contract.Share[int]{Name: "user", Func: func(context.Context) int { return 2 }},
			},
			Pages: index(contract.Page{View: "index"}),
		},
		"a page loader named like a layout loader": {
			Layouts: map[string]contract.Layout{"default": {View: "default", Loaders: []contract.Loader{data("regions", 1)}}},
			Pages:   index(contract.Page{View: "index", Loaders: []contract.Loader{data("regions", 2)}}),
		},
		"two loaders with one name": {
			Pages: index(contract.Page{View: "index", Loaders: []contract.Loader{data("a", 1), data("a", 2)}}),
		},
		"a required deferred loader": {
			Pages: index(contract.Page{View: "index", Loaders: []contract.Loader{
				contract.Load[int]{Name: "a", Required: true, Deferred: true},
			}}),
		},
		"unknown route middleware": {
			Pages: index(contract.Page{View: "index", Middleware: []string{"nope"}}),
		},
		"a missing layout": {
			Pages: index(contract.Page{View: "index", Layout: "missing"}),
		},
		"a layout the adapter can't render": {
			Renderer: &recorder{layouts: []string{}},
			Layouts:  map[string]contract.Layout{"default": {View: "default"}},
			Pages:    index(contract.Page{View: "index"}),
		},
		"a declared layout whose view doesn't exist": {
			Layouts: map[string]contract.Layout{"default": {View: "nosuchfile"}},
			Pages:   index(contract.Page{View: "index"}),
		},
		"two routes that clash": {
			Pages: []PageRoute{
				page("/x/[a]", contract.Page{View: "a", NoLayout: true}),
				page("/x/[b]", contract.Page{View: "b", NoLayout: true}),
			},
		},
		"two pages on one route": {
			Pages: []PageRoute{page("/a", contract.Page{View: "a", NoLayout: true}), page("/a", contract.Page{View: "b", NoLayout: true})},
		},
		"a page with both View and Path": {
			Pages: index(contract.Page{View: "index", Path: "index", NoLayout: true}),
		},
	}
	for name, app := range cases {
		t.Run(strings.ReplaceAll(name, " ", "_"), func(t *testing.T) {
			if _, err := h.newEngine(withRecorder(app)); err == nil {
				t.Errorf("the engine accepted %s; it must fail at startup with a clear error", name)
			}
		})
	}
}

func testOnce(t *testing.T, h harness) {
	var calls atomic.Int32
	country := func(ctx context.Context) (string, error) {
		calls.Add(1)
		time.Sleep(20 * time.Millisecond)
		return "Sweden", nil
	}
	shared := func(name string) contract.Loader {
		return contract.Load[string]{Name: name, Func: func(ctx context.Context, _ contract.Input) (string, error) {
			return contract.Once(ctx, "country:swe", country)
		}}
	}
	app := App{
		Layouts: map[string]contract.Layout{"default": {View: "default", Loaders: []contract.Loader{shared("layoutCountry")}}},
		Pages:   []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{shared("country"), shared("neighbours")}})},
	}
	handler, err := h.newEngine(withRecorder(app))
	if err != nil {
		t.Fatal(err)
	}
	res := do(t, handler, "/")
	for _, name := range []string{"layoutCountry", "country", "neighbours"} {
		if res.page.Props.Loaders[name].Data != "Sweden" {
			t.Errorf("%s: %+v", name, res.page.Props.Loaders[name])
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("the shared call ran %d times: loaders sharing a key call it once per request (decision 0052)", n)
	}
	do(t, handler, "/")
	if n := calls.Load(); n != 2 {
		t.Errorf("after two requests it ran %d times: sharing lasts one request", n)
	}

	// A loader that stops the page first must not cancel the shared call for
	// a loader still waiting on it.
	slowShared := func(ctx context.Context) (string, error) {
		select {
		case <-time.After(30 * time.Millisecond):
			return "done", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	app = App{Pages: []PageRoute{page("/", contract.Page{View: "index", Loaders: []contract.Loader{
		contract.Load[string]{Name: "first", Func: func(ctx context.Context, _ contract.Input) (string, error) {
			return contract.Once(ctx, "slow", slowShared)
		}},
		contract.Load[string]{Name: "second", Func: func(ctx context.Context, _ contract.Input) (string, error) {
			return contract.Once(ctx, "slow", slowShared)
		}},
	}})}}
	res = h.serve(app, "/")
	for _, name := range []string{"first", "second"} {
		if res.page.Props.Loaders[name].Data != "done" {
			t.Errorf("%s: %+v: the shared call runs on the request's context", name, res.page.Props.Loaders[name])
		}
	}

	// The shared call sees what route middleware put on the context.
	app = App{
		Middleware: map[string]contract.Middleware{"user": func(ctx context.Context, _ *http.Request) (context.Context, error) {
			return context.WithValue(ctx, ctxKey("user"), "ada"), nil
		}},
		Pages: []PageRoute{page("/", contract.Page{View: "index", Middleware: []string{"user"}, Loaders: []contract.Loader{
			contract.Load[any]{Name: "user", Func: func(ctx context.Context, _ contract.Input) (any, error) {
				return contract.Once(ctx, "user", func(ctx context.Context) (any, error) { return ctx.Value(ctxKey("user")), nil })
			}},
		}})},
	}
	if res := h.serve(app, "/"); res.page.Props.Loaders["user"].Data != "ada" {
		t.Errorf("shared call result %+v: it must see values route middleware provided", res.page.Props.Loaders["user"])
	}
}

// Services is a dependency for the suite's LoadWith tests.
type Services struct{ Greeting string }

func testDependencies(t *testing.T, h harness) {
	greet := contract.LoadWith[Services, string]{Name: "greeting", Func: func(_ context.Context, s Services, in contract.Input) (string, error) {
		return s.Greeting + ", " + in.Params["name"], nil
	}}
	app := App{
		Dependencies: []any{Services{Greeting: "Hej"}},
		Pages:        []PageRoute{page("/hello/[name]", contract.Page{View: "hello", Loaders: []contract.Loader{greet}})},
	}
	if res := h.serve(app, "/hello/Wove"); res.page.Props.Loaders["greeting"].Data != "Hej, Wove" {
		t.Errorf("result %+v: a LoadWith loader receives the provided value (decision 0054)", res.page.Props.Loaders["greeting"])
	}
	app.Dependencies = nil
	if _, err := h.newEngine(withRecorder(app)); err == nil {
		t.Error("a LoadWith loader whose dependency isn't provided must fail at startup")
	}
	app.Dependencies = []any{Services{}, Services{}}
	if _, err := h.newEngine(withRecorder(app)); err == nil {
		t.Error("providing one dependency type twice must fail at startup")
	}
}

// rerunBody is a partial rerun's answer, decoded.
type rerunBody struct {
	Loaders map[string]struct {
		Data  any                   `json:"data"`
		Error *contract.ResultError `json:"error"`
	} `json:"loaders"`
	Shared map[string]any `json:"shared"`
	Error  *struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeRerun(t *testing.T, res response) rerunBody {
	t.Helper()
	var b rerunBody
	if err := json.Unmarshal([]byte(res.body), &b); err != nil {
		t.Fatalf("a partial rerun answers JSON; got status %d, %q: %v", res.status, res.body, err)
	}
	return b
}

func rerunOf(names string) http.Header {
	return http.Header{http.CanonicalHeaderKey(contract.RerunHeader): {names}}
}

func testPartialReruns(t *testing.T, h harness) {
	var aRuns atomic.Int32
	app := App{
		Renderer: &recorder{features: contract.Features{PartialReruns: true}},
		Layouts:  map[string]contract.Layout{contract.DefaultLayout: {View: "default", Loaders: []contract.Loader{data("menu", "home")}}},
		Middleware: map[string]contract.Middleware{
			"gate": func(ctx context.Context, r *http.Request) (context.Context, error) {
				switch {
				case r.URL.Query().Has("deny"):
					return ctx, contract.ErrorPage(http.StatusForbidden, "No entry")
				case r.URL.Query().Has("login"):
					return ctx, contract.Redirect("/login", 0)
				}
				return ctx, nil
			},
		},
		Shared: []contract.SharedValue{contract.Share[string]{Name: "user", Func: func(context.Context) string { return "ada" }}},
		Pages: []PageRoute{
			page("/", contract.Page{View: "index", Middleware: []string{"gate"}, Loaders: []contract.Loader{
				contract.Load[string]{Name: "a", Func: func(context.Context, contract.Input) (string, error) { aRuns.Add(1); return "A", nil }},
				data("b", "B"),
			}}),
			page("/broken", contract.Page{View: "broken", Loaders: []contract.Loader{failing("x", errPlain, true)}}),
		},
	}
	handler, err := h.newEngine(app)
	if err != nil {
		t.Fatal(err)
	}
	if res := do(t, handler, "/"); !strings.Contains(res.header.Get("Vary"), contract.RerunHeader) {
		t.Errorf("Vary %q: a page that can be rerun must vary on %s, so caches keep the answers apart", res.header.Get("Vary"), contract.RerunHeader)
	}
	aRuns.Store(0)
	res := doWith(t, handler, "/", rerunOf("b, menu"))
	body := decodeRerun(t, res)
	if res.status != 200 || len(body.Loaders) != 2 || body.Loaders["b"].Data != "B" || body.Loaders["menu"].Data != "home" {
		t.Errorf("status %d, loaders %+v: a partial rerun answers only the named loaders, the layout's included", res.status, body.Loaders)
	}
	if aRuns.Load() != 0 {
		t.Error("a partial rerun must not run loaders it doesn't name")
	}
	if body.Shared["user"] != "ada" {
		t.Errorf("shared %v: shared values are sent again with every partial rerun", body.Shared)
	}
	if res.header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control %q: partial reruns aren't cached", res.header.Get("Cache-Control"))
	}
	for _, names := range []string{"nope", "b,nope", ""} {
		if res := doWith(t, handler, "/", rerunOf(names)); res.status != 400 {
			t.Errorf("%s: %q: status %d, want 400 for a name that isn't the page's or its layout's", contract.RerunHeader, names, res.status)
		}
	}
	res = doWith(t, handler, "/?deny", rerunOf("b"))
	if b := decodeRerun(t, res); res.status != 403 || b.Error == nil || b.Error.Message != "No entry" {
		t.Errorf("status %d, %q: a partial rerun goes through route middleware again, and gets its stops as JSON", res.status, res.body)
	}
	if res := doWith(t, handler, "/?login", rerunOf("b")); res.status != 302 || res.location != "/login" {
		t.Errorf("status %d, location %q: a redirect from a partial rerun is a redirect, which the browser follows", res.status, res.location)
	}
	res = doWith(t, handler, "/broken", rerunOf("x"))
	if b := decodeRerun(t, res); res.status != 500 || b.Error == nil || strings.Contains(res.body, errPlain.Error()) {
		t.Errorf("status %d, %q: a failed required loader in a rerun is a JSON error, without internal text", res.status, res.body)
	}

	// An adapter without partial reruns gets the whole page.
	app.Renderer = &recorder{}
	handler, err = h.newEngine(app)
	if err != nil {
		t.Fatal(err)
	}
	if res := doWith(t, handler, "/", rerunOf("b")); res.kind != "page" || len(res.page.Props.Loaders) != 3 {
		t.Errorf("kind %q, loaders %d: without partial reruns, the header is ignored and the whole page is loaded", res.kind, len(res.page.Props.Loaders))
	}
}

func testDeferred(t *testing.T, h harness) {
	var slowRuns atomic.Int32
	slow := contract.Load[string]{Name: "slow", Deferred: true, Func: func(context.Context, contract.Input) (string, error) {
		slowRuns.Add(1)
		return "later", nil
	}}
	app := App{
		Renderer: &recorder{features: contract.Features{DeferredLoaders: true, PartialReruns: true}},
		Pages: []PageRoute{
			page("/", contract.Page{View: "index", Loaders: []contract.Loader{data("fast", "now"), slow}}),
			page("/stop", contract.Page{View: "stop", Loaders: []contract.Loader{
				contract.Load[string]{Name: "d", Deferred: true, Func: func(context.Context, contract.Input) (string, error) {
					return "", contract.Redirect("/elsewhere", 0)
				}},
			}}),
		},
	}
	handler, err := h.newEngine(app)
	if err != nil {
		t.Fatal(err)
	}
	res := do(t, handler, "/")
	if _, has := res.page.Props.Loaders["slow"]; has || slowRuns.Load() != 0 {
		t.Error("a deferred loader is left out of the first response, for an adapter that supports them")
	}
	if len(res.page.Deferred) != 1 || res.page.Deferred[0] != "slow" {
		t.Errorf("Deferred %v: the adapter is told which loaders the browser fetches afterwards", res.page.Deferred)
	}
	if b := decodeRerun(t, doWith(t, handler, "/", rerunOf("slow"))); b.Loaders["slow"].Data != "later" {
		t.Errorf("loaders %+v: the browser fetches deferred loaders with a partial rerun", b.Loaders)
	}

	app.Renderer = &recorder{}
	handler, err = h.newEngine(app)
	if err != nil {
		t.Fatal(err)
	}
	if res := do(t, handler, "/"); res.page.Props.Loaders["slow"].Data != "later" || len(res.page.Deferred) != 0 {
		t.Errorf("loaders %+v: without deferred loaders, the adapter gets them run as normal loaders", res.page.Props.Loaders)
	}
	res = do(t, handler, "/stop")
	if res.status != 200 || res.page.Props.Loaders["d"].Error == nil {
		t.Errorf("status %d: a deferred loader can only return data or an error; its redirect counts as an error", res.status)
	}
}

type greetIn struct {
	Name  string `path:"name"`
	Shout bool   `query:"shout"`
}

type greetOut struct {
	Message string `json:"message"`
}

func testAPIRoutes(t *testing.T, h harness) {
	greet := func(_ context.Context, s Services, in greetIn) (greetOut, error) {
		if in.Name == "nobody" {
			return greetOut{}, contract.ErrorPage(http.StatusNotFound, "No such person")
		}
		m := s.Greeting + ", " + in.Name
		if in.Shout {
			m = strings.ToUpper(m)
		}
		return greetOut{Message: m}, nil
	}
	app := withRecorder(App{
		Dependencies: []any{Services{Greeting: "Hej"}},
		APIRoutes: map[string]contract.APIRoute{
			"/api/greet/[name]": contract.APIWith[Services, greetIn, greetOut]{Method: http.MethodGet, Func: greet},
			"/api/boom": contract.API[struct{}, int]{Method: http.MethodGet, Func: func(context.Context, struct{}) (int, error) {
				return 0, errPlain
			}},
			"/api/file": contract.Handler{Method: http.MethodGet, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				io.WriteString(w, "plain")
			})},
		},
	})
	handler, err := h.newEngine(app)
	if err != nil {
		t.Fatal(err)
	}
	var out greetOut
	res := do(t, handler, "/api/greet/Wove?shout=true")
	if err := json.Unmarshal([]byte(res.body), &out); err != nil || res.status != 200 || out.Message != "HEJ, WOVE" {
		t.Errorf("status %d, %q: a typed route gets its input from the path and query, and answers its output as JSON", res.status, res.body)
	}
	if res := do(t, handler, "/api/greet/nobody"); res.status != 404 || !strings.Contains(res.body, "No such person") {
		t.Errorf("status %d, %q: an error page from a route is a JSON error with its status", res.status, res.body)
	}
	if res := do(t, handler, "/api/greet/Wove?shout=maybe"); res.status != 400 {
		t.Errorf("status %d: input that can't be decoded is a 400", res.status)
	}
	if res := do(t, handler, "/api/boom"); res.status != 500 || strings.Contains(res.body, errPlain.Error()) {
		t.Errorf("status %d, %q: a failing route is a 500 without internal text", res.status, res.body)
	}
	if res := do(t, handler, "/api/file"); res.body != "plain" {
		t.Errorf("%q: a contract.Handler serves the request itself", res.body)
	}
	app.Dependencies = nil
	if _, err := h.newEngine(app); err == nil {
		t.Error("an APIWith route whose dependency isn't provided must fail at startup")
	}
	if _, err := h.newEngine(withRecorder(App{APIRoutes: map[string]contract.APIRoute{
		"/api/x": contract.Handler{Method: "", Handler: http.NotFoundHandler()},
	}})); err == nil {
		t.Error("an API route without a method must fail at startup")
	}
}

type noteForm struct {
	Code  string `path:"code"`
	Text  string `form:"text" json:"text"`
	Stars int    `form:"stars" json:"stars"`
}

func testActions(t *testing.T, h harness) {
	var loads atomic.Int32
	counter := contract.Load[int32]{Name: "loads", Func: func(context.Context, contract.Input) (int32, error) {
		return loads.Add(1), nil
	}}
	note := contract.Act[noteForm]{Name: "note", Func: func(_ context.Context, in noteForm, page contract.Input) error {
		if in.Text == "" {
			return contract.Invalid(contract.FieldErrors{"text": "Write something"})
		}
		if in.Code != "swe" || page.Params["code"] != "swe" {
			return fmt.Errorf("the path parameter didn't arrive: %q", in.Code)
		}
		return nil
	}}
	stop := func(name string, err error) contract.Action {
		return contract.Act[struct{}]{Name: name, Func: func(context.Context, struct{}, contract.Input) error { return err }}
	}
	var middlewareRan atomic.Bool
	app := withRecorder(App{
		Dependencies: []any{Services{Greeting: "Hej"}},
		Middleware: map[string]contract.Middleware{"check": func(ctx context.Context, r *http.Request) (context.Context, error) {
			middlewareRan.Store(true)
			if r.Header.Get("X-Deny") != "" {
				return nil, contract.ErrorPage(http.StatusForbidden, "Denied")
			}
			return ctx, nil
		}},
		Pages: []PageRoute{
			page("/countries/[code]", contract.Page{View: "[code]", Middleware: []string{"check"}, Loaders: []contract.Loader{counter}, Actions: []contract.Action{
				note,
				stop("away", contract.Redirect("/elsewhere", http.StatusFound)),
				stop("missing", contract.ErrorPage(http.StatusNotFound, "No such note")),
				stop("broken", errPlain),
				contract.ActWith[Services, struct{}]{Name: "greet", Func: func(_ context.Context, s Services, _ struct{}, _ contract.Input) error {
					return contract.Redirect("/"+s.Greeting, 0)
				}},
				contract.Act[struct{}]{Name: "panics", Func: func(context.Context, struct{}, contract.Input) error { panic("boom") }},
			}}),
			page("/single", contract.Page{View: "single", Actions: []contract.Action{stop("", nil)}}),
			page("/plain", contract.Page{View: "plain"}),
		},
	})
	handler, err := h.newEngine(app)
	if err != nil {
		t.Fatal(err)
	}

	res := post(t, handler, "/countries/swe?action=note&tab=notes", "text=hi&stars=3")
	if res.status != http.StatusSeeOther || res.location != "/countries/swe?tab=notes" || loads.Load() != 0 || !middlewareRan.Load() {
		t.Errorf("status %d to %q, %d loads, middleware ran %v: a successful action redirects back with 303, without its name, after middleware and before any loader", res.status, res.location, loads.Load(), middlewareRan.Load())
	}
	if cc := res.header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control %q: action responses are never cached", cc)
	}
	res = post(t, handler, "/countries/swe?action=note", "text=&stars=3")
	if res.status != http.StatusUnprocessableEntity || res.kind != "page" || res.page.Action == nil ||
		res.page.Action.Name != "note" || res.page.Action.Errors["text"] != "Write something" || res.page.Action.Values["stars"] != "3" ||
		res.page.Props.Loaders["loads"].Data != float64(1) {
		t.Errorf("status %d, %+v: invalid input renders the page again with 422, its loaders run, and the view gets the action's result with the submitted values", res.status, res.page)
	}
	res = send(t, handler, http.MethodPost, "/countries/swe?action=note", `{"text":"hi","stars":4}`, http.Header{"Content-Type": {"application/json"}, "Sec-Fetch-Site": {"same-origin"}})
	if res.status != http.StatusSeeOther {
		t.Errorf("status %d, %q: a JSON form, as Inertia sends, works too", res.status, res.body)
	}
	for _, c := range []struct {
		name, path, form string
		status           int
		location         string
	}{
		{"a redirect becomes 303", "/countries/swe?action=away", "", http.StatusSeeOther, "/elsewhere"},
		{"an error page", "/countries/swe?action=missing", "", http.StatusNotFound, ""},
		{"an ordinary error is a 500", "/countries/swe?action=broken", "", http.StatusInternalServerError, ""},
		{"a dependency arrives", "/countries/swe?action=greet", "", http.StatusSeeOther, "/Hej"},
		{"a panic is a 500", "/countries/swe?action=panics", "", http.StatusInternalServerError, ""},
		{"an unknown action is a 400", "/countries/swe?action=nope", "", http.StatusBadRequest, ""},
		{"input that can't be decoded is a 400", "/countries/swe?action=note", "text=hi&stars=many", http.StatusBadRequest, ""},
		{"a page's only action needs no name", "/single", "", http.StatusSeeOther, "/single"},
	} {
		if res := post(t, handler, c.path, c.form); res.status != c.status || res.location != c.location {
			t.Errorf("%s: status %d to %q, want %d to %q", c.name, res.status, res.location, c.status, c.location)
		}
	}
	if res := post(t, handler, "/countries/swe?action=broken", ""); strings.Contains(res.body, errPlain.Error()) {
		t.Errorf("%q: a failing action's internal text stays hidden in production", res.body)
	}
	res = send(t, handler, http.MethodPost, "/countries/swe?action=note", "text=hi", http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "X-Deny": {"1"}, "Sec-Fetch-Site": {"same-origin"}})
	if res.status != http.StatusForbidden {
		t.Errorf("status %d: route middleware can stop an action", res.status)
	}
	res = send(t, handler, http.MethodPost, "/countries/swe?action=note", "text=hi", http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Sec-Fetch-Site": {"cross-site"}})
	if res.status != http.StatusForbidden {
		t.Errorf("status %d: cross-origin protection refuses a form from another site", res.status)
	}
	res = send(t, handler, http.MethodPost, "/countries/swe?action=note", "text=hi", http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Origin": {"https://evil.example"}})
	if res.status != http.StatusForbidden {
		t.Errorf("status %d: cross-origin protection checks Origin when Sec-Fetch-Site is missing", res.status)
	}
	if res := post(t, handler, "/plain", ""); res.status != http.StatusMethodNotAllowed || res.header.Get("Allow") != "GET, HEAD" {
		t.Errorf("status %d, Allow %q: a page without actions refuses POST", res.status, res.header.Get("Allow"))
	}

	for name, actions := range map[string][]contract.Action{
		"two actions with one name":       {stop("a", nil), stop("a", nil)},
		"an unnamed action among several": {stop("", nil), stop("b", nil)},
		"an action's missing dependency":  {contract.ActWith[int, struct{}]{Name: "x", Func: func(context.Context, int, struct{}, contract.Input) error { return nil }}},
	} {
		if _, err := h.newEngine(withRecorder(App{Pages: []PageRoute{page("/", contract.Page{View: "index", Actions: actions})}})); err == nil {
			t.Errorf("%s must fail at startup", name)
		}
	}
}
