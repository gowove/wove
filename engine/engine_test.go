package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gowove/wove/contract"
	"github.com/gowove/wove/engine"
)

// fakeRenderer is a small adapter for the engine's own tests.
type fakeRenderer struct {
	desc      contract.Description
	failPage  bool
	lastPage  contract.RenderedPage
	redirects int
}

func (f *fakeRenderer) Describe() contract.Description { return f.desc }

func (f *fakeRenderer) RenderPage(w http.ResponseWriter, _ *http.Request, p contract.RenderedPage) error {
	f.lastPage = p
	if f.failPage {
		return errors.New("template broke")
	}
	_, err := io.WriteString(w, "page:"+p.View)
	return err
}

func (f *fakeRenderer) RenderError(w http.ResponseWriter, _ *http.Request, status int, message string) error {
	w.WriteHeader(status)
	_, err := io.WriteString(w, "error:"+message)
	return err
}

func (f *fakeRenderer) WriteRedirect(w http.ResponseWriter, _ *http.Request, location string, status int) error {
	f.redirects++
	w.Header().Set("X-Adapter-Redirect", location)
	w.WriteHeader(status)
	return nil
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newTestEngine(r *fakeRenderer, dev bool) *engine.Engine {
	if r.desc.Name == "" {
		r.desc = contract.Description{Name: "fake", Extension: ".fake", Layouts: []string{"default"}}
	}
	return engine.New(engine.Options{Renderer: r, Dev: dev, Logger: quiet()})
}

func serve(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, reader))
	return rec
}

func build(t *testing.T, e *engine.Engine) http.Handler {
	t.Helper()
	h, err := e.Build()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

type countryIn struct {
	Code  string `path:"code"`
	Limit int    `query:"limit"`
	Full  bool   `query:"full"`
	Other string
}

type countryOut struct {
	Code  string `json:"code"`
	Limit int    `json:"limit"`
	Full  bool   `json:"full"`
}

func TestAPIRoutes(t *testing.T) {
	e := newTestEngine(&fakeRenderer{}, false)
	engine.Get(e, "/api/countries/[code]", func(_ context.Context, in countryIn) (countryOut, error) {
		switch in.Code {
		case "xyz":
			return countryOut{}, contract.ErrorPage(404, "No such country")
		case "err":
			return countryOut{}, errors.New("database down")
		case "busy":
			return countryOut{}, contract.Errorf(503, "Busy.", errors.New("pool exhausted"))
		case "panic":
			panic("bug")
		}
		return countryOut{Code: in.Code, Limit: in.Limit, Full: in.Full}, nil
	})
	type note struct {
		Text string `json:"text"`
	}
	engine.Post(e, "/api/notes", func(_ context.Context, in note) (note, error) {
		return note{Text: strings.ToUpper(in.Text)}, nil
	})
	e.Handle(http.MethodGet, "/api/raw/[id]", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "raw:"+engine.Params(r)["id"])
	}))
	h := build(t, e)

	rec := serve(t, h, "GET", "/api/countries/swe?limit=3&full=true", "")
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"code":"swe","limit":3,"full":true}` {
		t.Errorf("GET: %d %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type %q", ct)
	}
	for path, want := range map[string]string{
		"/api/countries/xyz":        `{"error":{"message":"No such country","status":404}}`,
		"/api/countries/err":        `{"error":{"message":"Internal Server Error","status":500}}`,
		"/api/countries/busy":       `{"error":{"message":"Busy.","status":503}}`,
		"/api/countries/panic":      `{"error":{"message":"Internal Server Error","status":500}}`,
		"/api/countries/a?limit=x":  `{"error":{"message":"query parameter \"limit\": \"x\" isn't a whole number","status":400}}`,
		"/api/countries/a?full=foo": `{"error":{"message":"query parameter \"full\": \"foo\" isn't true or false","status":400}}`,
	} {
		if got := strings.TrimSpace(serve(t, h, "GET", path, "").Body.String()); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	if rec := serve(t, h, "POST", "/api/notes", `{"text":"hi"}`); strings.TrimSpace(rec.Body.String()) != `{"text":"HI"}` {
		t.Errorf("POST: %d %s", rec.Code, rec.Body)
	}
	if rec := serve(t, h, "POST", "/api/notes", `{bad`); rec.Code != 400 {
		t.Errorf("bad JSON: %d", rec.Code)
	}
	if rec := serve(t, h, "DELETE", "/api/notes", ""); rec.Code != 405 || rec.Header().Get("Allow") != "POST" {
		t.Errorf("wrong method: %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
	if rec := serve(t, h, "HEAD", "/api/raw/7", ""); rec.Code != 200 {
		t.Errorf("HEAD falls back to GET: %d", rec.Code)
	}
	if rec := serve(t, h, "GET", "/api/raw/7", ""); rec.Body.String() != "raw:7" {
		t.Errorf("plain handler: %s", rec.Body)
	}
}

func TestAPIShowsErrorTextInDev(t *testing.T) {
	e := newTestEngine(&fakeRenderer{}, true)
	engine.Get(e, "/api/x", func(context.Context, struct{}) (int, error) { return 0, errors.New("database down") })
	if got := serve(t, build(t, e), "GET", "/api/x", "").Body.String(); !strings.Contains(got, "database down") {
		t.Errorf("dev error: %s", got)
	}
}

func TestAPIUnsupportedFieldType(t *testing.T) {
	type in struct {
		IDs []string `query:"ids"`
	}
	e := newTestEngine(&fakeRenderer{}, false)
	engine.Get(e, "/api/x", func(context.Context, in) (int, error) { return 1, nil })
	if rec := serve(t, build(t, e), "GET", "/api/x?ids=1", ""); rec.Code != 400 {
		t.Errorf("status %d", rec.Code)
	}
}

func TestAPINonStructInput(t *testing.T) {
	e := newTestEngine(&fakeRenderer{}, false)
	engine.Post(e, "/api/n", func(_ context.Context, n int) (int, error) { return n * 2, nil })
	if got := strings.TrimSpace(serve(t, build(t, e), "POST", "/api/n", "21").Body.String()); got != "0" {
		// Non-struct input isn't decoded from the body in phase 1.
		t.Errorf("non-struct input: %s", got)
	}
}

func TestServerMiddlewareRunsOnEveryRequest(t *testing.T) {
	var order []string
	e := newTestEngine(&fakeRenderer{}, false)
	mark := func(name string) func(http.Handler) http.Handler {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, name)
				next.ServeHTTP(w, r)
			})
		}
	}
	e.Use(mark("first"))
	e.Use(mark("second"))
	e.Page("/", contract.Page{View: "index"})
	h := build(t, e)
	serve(t, h, "GET", "/", "")
	serve(t, h, "GET", "/missing", "")
	if got := strings.Join(order, ","); got != "first,second,first,second" {
		t.Errorf("order %q: server middleware runs on every request, unmatched ones too, in order", got)
	}
}

func TestPagesOnlyAnswerGetAndHead(t *testing.T) {
	e := newTestEngine(&fakeRenderer{}, false)
	e.Page("/", contract.Page{View: "index"})
	h := build(t, e)
	if rec := serve(t, h, "POST", "/", ""); rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST to a page: %d", rec.Code)
	}
	if rec := serve(t, h, "HEAD", "/", ""); rec.Code != 200 {
		t.Errorf("HEAD: %d", rec.Code)
	}
}

func TestAdapterRoutesAreMounted(t *testing.T) {
	r := &fakeRenderer{desc: contract.Description{Name: "fake", Extension: ".fake", Routes: []contract.Route{{
		Pattern: "GET /_assets/",
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "asset") }),
	}}}}
	e := newTestEngine(r, false)
	e.Page("/", contract.Page{View: "index"})
	h := build(t, e)
	if got := serve(t, h, "GET", "/_assets/app.js", "").Body.String(); got != "asset" {
		t.Errorf("asset route: %q", got)
	}
	if got := serve(t, h, "GET", "/", "").Body.String(); got != "page:index" {
		t.Errorf("page behind the adapter's routes: %q", got)
	}
}

func TestAdapterWritesRedirectsWhenItDeclaresIt(t *testing.T) {
	r := &fakeRenderer{desc: contract.Description{Name: "fake", Extension: ".fake",
		Features: contract.Features{WritesRedirects: true}}}
	e := newTestEngine(r, false)
	e.Page("/", contract.Page{View: "index", Loaders: []contract.Loader{
		contract.Load[any]{Name: "x", Func: func(context.Context, contract.Input) (any, error) {
			return nil, contract.Redirect("/next", http.StatusSeeOther)
		}},
	}})
	rec := serve(t, build(t, e), "GET", "/", "")
	if rec.Code != 303 || rec.Header().Get("X-Adapter-Redirect") != "/next" || r.redirects != 1 {
		t.Errorf("status %d, header %q, redirects %d", rec.Code, rec.Header().Get("X-Adapter-Redirect"), r.redirects)
	}
}

func TestFailedRenderGetsAnErrorPage(t *testing.T) {
	r := &fakeRenderer{failPage: true}
	e := newTestEngine(r, false)
	e.Page("/", contract.Page{View: "index"})
	if rec := serve(t, build(t, e), "GET", "/", ""); rec.Code != 500 || rec.Body.String() != "error:Internal Server Error" {
		t.Errorf("status %d, body %q", rec.Code, rec.Body)
	}
}

func TestPanicsInMiddlewareAndSharedValues(t *testing.T) {
	for name, configure := range map[string]func(e *engine.Engine){
		"middleware": func(e *engine.Engine) {
			e.RouteMiddleware("boom", func(context.Context, *http.Request) (context.Context, error) { panic("bug") })
			e.Page("/", contract.Page{View: "index", Middleware: []string{"boom"}})
		},
		"shared value": func(e *engine.Engine) {
			e.Share(contract.Share[int]{Name: "boom", Func: func(context.Context) int { panic("bug") }})
			e.Page("/", contract.Page{View: "index"})
		},
	} {
		for _, dev := range []bool{false, true} {
			e := newTestEngine(&fakeRenderer{}, dev)
			configure(e)
			rec := serve(t, build(t, e), "GET", "/", "")
			if rec.Code != 500 {
				t.Errorf("%s (dev %v): status %d", name, dev, rec.Code)
			}
			if dev != strings.Contains(rec.Body.String(), "panic: bug") {
				t.Errorf("%s (dev %v): body %q: the panic shows only in development", name, dev, rec.Body)
			}
		}
	}
}

func TestMiddlewareErrors(t *testing.T) {
	e := newTestEngine(&fakeRenderer{}, false)
	e.RouteMiddleware("fail", func(context.Context, *http.Request) (context.Context, error) {
		return nil, contract.Errorf(http.StatusForbidden, "Not allowed.", errors.New("role missing"))
	})
	e.RouteMiddleware("nilctx", func(context.Context, *http.Request) (context.Context, error) { return nil, nil })
	e.Page("/fail", contract.Page{View: "fail", Middleware: []string{"fail"}})
	e.Page("/nilctx", contract.Page{View: "nilctx", Middleware: []string{"nilctx"}})
	h := build(t, e)
	if rec := serve(t, h, "GET", "/fail", ""); rec.Code != 403 || rec.Body.String() != "error:Not allowed." {
		t.Errorf("middleware error: %d %q", rec.Code, rec.Body)
	}
	if rec := serve(t, h, "GET", "/nilctx", ""); rec.Code != 200 {
		t.Errorf("middleware returning a nil context: %d", rec.Code)
	}
}

func TestBuildErrors(t *testing.T) {
	if _, err := engine.New(engine.Options{}).Build(); err == nil {
		t.Error("an engine without a renderer must not build")
	}
	goViews := &fakeRenderer{desc: contract.Description{Name: "live", GoViews: true}}
	cases := map[string]func(e *engine.Engine){
		"an invalid pattern":      func(e *engine.Engine) { e.Page("countries", contract.Page{View: "x"}) },
		"a page without a view":   func(e *engine.Engine) { e.Page("/", contract.Page{}) },
		"an unnamed shared value": func(e *engine.Engine) { e.Share(contract.Share[int]{}) },
		"an unnamed loader": func(e *engine.Engine) {
			e.Page("/", contract.Page{View: "x", Loaders: []contract.Loader{contract.Load[int]{}}})
		},
		"a layout loader unnamed": func(e *engine.Engine) {
			e.Layout("default", contract.Layout{View: "d", Loaders: []contract.Loader{contract.Load[int]{}}})
			e.Page("/", contract.Page{View: "x"})
		},
		"two API handlers": func(e *engine.Engine) {
			e.Handle("GET", "/api", http.NotFoundHandler())
			e.Handle("GET", "/api", http.NotFoundHandler())
		},
		"an API on a page's route": func(e *engine.Engine) {
			e.Page("/x", contract.Page{View: "x"})
			e.Handle("GET", "/x", http.NotFoundHandler())
		},
	}
	for name, configure := range cases {
		e := newTestEngine(&fakeRenderer{}, false)
		configure(e)
		if _, err := e.Build(); err == nil {
			t.Errorf("built an engine with %s", name)
		}
	}
	e := engine.New(engine.Options{Renderer: goViews, Logger: quiet()})
	e.Page("/", contract.Page{View: "index"})
	if _, err := e.Build(); err == nil {
		t.Error("a Go-views adapter needs Path, not View")
	}
	e = engine.New(engine.Options{Renderer: goViews, Logger: quiet()})
	e.Page("/", contract.Page{Path: "index"})
	h, err := e.Build()
	if err != nil {
		t.Fatal(err)
	}
	if got := serve(t, h, "GET", "/", "").Body.String(); got != "page:index" {
		t.Errorf("a Go-views page renders its Path: %q", got)
	}
	e = newTestEngine(&fakeRenderer{}, false)
	e.Page("/", contract.Page{Path: "index"})
	if _, err := e.Build(); err == nil {
		t.Error("a view-file adapter needs View, not Path")
	}
}

func TestLayouts(t *testing.T) {
	// An app without layouts: pages render without one.
	r := &fakeRenderer{desc: contract.Description{Name: "fake", Extension: ".fake"}}
	e := newTestEngine(r, false)
	e.Page("/", contract.Page{View: "index"})
	serve(t, build(t, e), "GET", "/", "")
	if r.lastPage.Layout != "" {
		t.Errorf("layout %q: an app without layouts renders pages without one", r.lastPage.Layout)
	}

	// A layout file without a declaration is used (decision 0022).
	r = &fakeRenderer{}
	e = newTestEngine(r, false)
	e.Page("/", contract.Page{View: "index"})
	serve(t, build(t, e), "GET", "/", "")
	if r.lastPage.Layout != "default" {
		t.Errorf("layout %q: the default layout file is used without a declaration", r.lastPage.Layout)
	}

	// A page naming a layout that doesn't exist is a build error, even the default.
	e = newTestEngine(&fakeRenderer{desc: contract.Description{Name: "fake", Extension: ".fake"}}, false)
	e.Page("/", contract.Page{View: "index", Layout: "default"})
	if _, err := e.Build(); err == nil {
		t.Error("a page that names the default layout explicitly needs it to exist")
	}
}

func TestMemoryStorage(t *testing.T) {
	ctx := context.Background()
	s := engine.NewMemoryStorage()
	if _, ok, _ := s.Get(ctx, "a"); ok {
		t.Fatal("empty storage has a value")
	}
	value := []byte("one")
	_ = s.Set(ctx, "a", value, 0)
	value[0] = 'X' // the storage keeps its own copy
	got, ok, err := s.Get(ctx, "a")
	if !ok || err != nil || string(got) != "one" {
		t.Fatalf("Get = %q, %v, %v", got, ok, err)
	}
	got[0] = 'Y'
	if again, _, _ := s.Get(ctx, "a"); string(again) != "one" {
		t.Fatal("changing a returned value changed the stored one")
	}
	_ = s.Set(ctx, "short", []byte("x"), time.Nanosecond)
	time.Sleep(time.Millisecond)
	if _, ok, _ := s.Get(ctx, "short"); ok {
		t.Fatal("an expired value is still there")
	}
	_ = s.Set(ctx, "long", []byte("x"), time.Hour)
	if _, ok, _ := s.Get(ctx, "long"); !ok {
		t.Fatal("a value within its ttl is gone")
	}
	_ = s.Delete(ctx, "a")
	if _, ok, _ := s.Get(ctx, "a"); ok {
		t.Fatal("a deleted value is still there")
	}
	if err := s.Delete(ctx, "missing"); err != nil {
		t.Fatalf("deleting a missing key: %v", err)
	}
	if engine.New(engine.Options{}).Storage() == nil {
		t.Fatal("an engine has memory storage by default")
	}
}

func TestLoaderErrorsReachTheView(t *testing.T) {
	r := &fakeRenderer{}
	e := newTestEngine(r, false)
	e.Page("/", contract.Page{View: "index", Loaders: []contract.Loader{
		contract.Load[int]{Name: "n", Func: func(context.Context, contract.Input) (int, error) { return 0, errors.New("x") }},
	}})
	serve(t, build(t, e), "GET", "/", "")
	b, _ := json.Marshal(r.lastPage.Props.Loaders["n"])
	if string(b) != `{"data":null,"error":{"status":500,"message":"Internal Server Error"}}` {
		t.Errorf("result %s", b)
	}
}

func TestPublicFiles(t *testing.T) {
	r := &fakeRenderer{}
	e := engine.New(engine.Options{Renderer: r, Logger: quiet(), Public: fstest.MapFS{
		"styles.css":      {Data: []byte("body{}")},
		"images/flag.svg": {Data: []byte("<svg/>")},
	}})
	r.desc = contract.Description{Name: "fake", Extension: ".fake"}
	e.Page("/", contract.Page{View: "index"})
	e.Page("/images", contract.Page{View: "images"})
	h := build(t, e)
	rec := serve(t, h, "GET", "/styles.css", "")
	if rec.Code != 200 || rec.Body.String() != "body{}" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") {
		t.Errorf("a public file: %d %q %q", rec.Code, rec.Body, rec.Header().Get("Content-Type"))
	}
	if rec := serve(t, h, "HEAD", "/images/flag.svg", ""); rec.Code != 200 {
		t.Errorf("HEAD of a public file: %d", rec.Code)
	}
	if got := serve(t, h, "GET", "/", "").Body.String(); got != "page:index" {
		t.Errorf("the home page isn't a public file: %q", got)
	}
	if got := serve(t, h, "GET", "/images", "").Body.String(); got != "page:images" {
		t.Errorf("a public folder is never listed; the route answers: %q", got)
	}
	if rec := serve(t, h, "POST", "/styles.css", ""); rec.Code != 404 {
		t.Errorf("POST to a public file goes to routing: %d", rec.Code)
	}
	if rec := serve(t, h, "GET", "/missing.css", ""); rec.Code != 404 {
		t.Errorf("a missing file goes to routing: %d", rec.Code)
	}
	if rec := serve(t, h, "GET", "/../etc/passwd", ""); rec.Code != 404 {
		t.Errorf("paths outside the folder: %d", rec.Code)
	}
}

func TestPublicFilesWithAdapterRoutes(t *testing.T) {
	r := &fakeRenderer{desc: contract.Description{Name: "fake", Extension: ".fake", Routes: []contract.Route{{
		Pattern: "GET /_assets/",
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "asset") }),
	}}}}
	e := engine.New(engine.Options{Renderer: r, Logger: quiet(), Public: fstest.MapFS{"robots.txt": {Data: []byte("hello")}}})
	e.Page("/countries/[code]", contract.Page{View: "country"})
	h := build(t, e)
	if got := serve(t, h, "GET", "/robots.txt", "").Body.String(); got != "hello" {
		t.Errorf("public file next to adapter routes: %q", got)
	}
	if got := serve(t, h, "GET", "/_assets/app.js", "").Body.String(); got != "asset" {
		t.Errorf("adapter route: %q", got)
	}
	// The app's own paths aren't cleaned or redirected by the adapter's mux.
	if rec := serve(t, h, "GET", "/countries/a%2Fb", ""); rec.Code != 200 {
		t.Errorf("an app path next to adapter routes: %d", rec.Code)
	}
}

func TestPublicIndexFiles(t *testing.T) {
	r := &fakeRenderer{desc: contract.Description{Name: "fake", Extension: ".fake"}}
	e := engine.New(engine.Options{Renderer: r, Logger: quiet(), Public: fstest.MapFS{"docs/index.html": {Data: []byte("<h1>docs</h1>")}}})
	h := build(t, e)
	for _, path := range []string{"/docs/", "/docs/index.html"} {
		if rec := serve(t, h, "GET", path, ""); rec.Code != 200 || rec.Body.String() != "<h1>docs</h1>" {
			t.Errorf("%s: %d %q", path, rec.Code, rec.Body)
		}
	}
}

func TestPanicsWhileRendering(t *testing.T) {
	for name, configure := range map[string]func(e *engine.Engine, r *panicRenderer){
		"title": func(e *engine.Engine, _ *panicRenderer) {
			e.Page("/", contract.Page{View: "index", Head: contract.Head{TitleFunc: func(contract.Props) string {
				panic("title bug")
			}}})
		},
		"adapter page": func(e *engine.Engine, r *panicRenderer) {
			r.panicPage = true
			e.Page("/", contract.Page{View: "index"})
		},
		"adapter error page": func(e *engine.Engine, r *panicRenderer) {
			r.panicError = true
			r.panicPage = true
			e.Page("/", contract.Page{View: "index"})
		},
	} {
		r := &panicRenderer{}
		e := engine.New(engine.Options{Renderer: r, Logger: quiet()})
		configure(e, r)
		if rec := serve(t, build(t, e), "GET", "/", ""); rec.Code != 500 {
			t.Errorf("%s: status %d: a panic while rendering must give a 500", name, rec.Code)
		}
	}
}

type panicRenderer struct{ panicPage, panicError bool }

func (p *panicRenderer) Describe() contract.Description {
	return contract.Description{Name: "panic", Extension: ".p"}
}

func (p *panicRenderer) RenderPage(w http.ResponseWriter, _ *http.Request, _ contract.RenderedPage) error {
	if p.panicPage {
		panic("adapter bug")
	}
	_, err := io.WriteString(w, "ok")
	return err
}

func (p *panicRenderer) RenderError(w http.ResponseWriter, _ *http.Request, status int, _ string) error {
	if p.panicError {
		panic("adapter error-page bug")
	}
	w.WriteHeader(status)
	return nil
}

func TestInvalidStatuses(t *testing.T) {
	stop := func(err error) contract.Loader {
		return contract.Load[int]{Name: "x", Required: true, Func: func(context.Context, contract.Input) (int, error) { return 0, err }}
	}
	for err, want := range map[error]int{
		contract.ErrorPage(0, "zero"):                  500,
		contract.ErrorPage(42, "tiny"):                 500,
		contract.Errorf(42, "tiny", errors.New("x")):   500,
		contract.Errorf(302, "found", errors.New("x")): 500,
		contract.Redirect("/next", 200):                302,
	} {
		e := newTestEngine(&fakeRenderer{}, false)
		e.Page("/", contract.Page{View: "index", Loaders: []contract.Loader{stop(err)}})
		if rec := serve(t, build(t, e), "GET", "/", ""); rec.Code != want {
			t.Errorf("%v: status %d, want %d", err, rec.Code, want)
		}
	}
}

func TestPathParameters(t *testing.T) {
	r := &fakeRenderer{}
	var got map[string]string
	e := newTestEngine(r, false)
	echo := contract.Load[int]{Name: "echo", Func: func(_ context.Context, in contract.Input) (int, error) {
		got = in.Params
		return 0, nil
	}}
	e.Page("/c/[code]", contract.Page{View: "c", Loaders: []contract.Loader{echo}})
	e.Page("/d/[...rest]", contract.Page{View: "d", Loaders: []contract.Loader{echo}})
	h := build(t, e)
	if rec := serve(t, h, "GET", "/c/a%2Fb", ""); rec.Code != 200 || got["code"] != "a/b" {
		t.Errorf("an encoded slash stays in one parameter, as in Nuxt: %d %v", rec.Code, got)
	}
	if rec := serve(t, h, "GET", "/c/s%C3%B6der", ""); rec.Code != 200 || got["code"] != "söder" {
		t.Errorf("parameters are decoded: %d %v", rec.Code, got)
	}
	for _, path := range []string{"/d/../../etc/passwd", "/d/a/./b", "/c/..", "/d/%2E%2E/x", "/c/a%2F..%2Fb"} {
		got = nil
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != 404 || got != nil {
			t.Errorf("%s: status %d, params %v: dot segments never reach a loader", path, rec.Code, got)
		}
	}
}

func TestAPIBodyLimitAndErrors(t *testing.T) {
	type in struct {
		Age int `json:"age"`
	}
	for _, dev := range []bool{false, true} {
		e := newTestEngine(&fakeRenderer{}, dev)
		engine.Post(e, "/api/p", func(context.Context, in) (int, error) { return 1, nil })
		h := build(t, e)
		rec := serve(t, h, "POST", "/api/p", `{"age":"old"}`)
		if rec.Code != 400 || dev != strings.Contains(rec.Body.String(), "Go struct field") {
			t.Errorf("dev %v: %d %s: Go's type details only in development", dev, rec.Code, rec.Body)
		}
		big := `{"age":1,"pad":"` + strings.Repeat("x", engine.MaxBodyBytes) + `"}`
		if rec := serve(t, h, "POST", "/api/p", big); rec.Code != 400 {
			t.Errorf("dev %v: a body over the limit: %d", dev, rec.Code)
		}
	}
}

type greeter interface{ Greet(name string) string }

type swedish struct{}

func (swedish) Greet(name string) string { return "Hej, " + name }

func TestProvideAndAPIWith(t *testing.T) {
	r := &fakeRenderer{}
	e := newTestEngine(r, false)
	// Provide with an interface type: loaders and routes ask for greeter.
	engine.Provide[greeter](e, swedish{})
	e.Page("/hello/[name]", contract.Page{View: "hello", Loaders: []contract.Loader{
		contract.LoadWith[greeter, string]{Name: "greeting", Func: func(_ context.Context, g greeter, in contract.Input) (string, error) {
			return g.Greet(in.Params["name"]), nil
		}},
	}})
	type in struct {
		Name string `path:"name"`
	}
	engine.APIWith(e, http.MethodGet, "/api/hello/[name]", func(_ context.Context, g greeter, i in) (string, error) {
		return g.Greet(i.Name), nil
	})
	h := build(t, e)
	serve(t, h, "GET", "/hello/Wove", "")
	if got := r.lastPage.Props.Loaders["greeting"].Data; got != "Hej, Wove" {
		t.Errorf("loader: %v", got)
	}
	if got := strings.TrimSpace(serve(t, h, "GET", "/api/hello/Wove", "").Body.String()); got != `"Hej, Wove"` {
		t.Errorf("API route: %s", got)
	}

	// A route whose dependency isn't provided fails at startup.
	e = newTestEngine(&fakeRenderer{}, false)
	engine.APIWith(e, http.MethodGet, "/api/x", func(context.Context, greeter, struct{}) (int, error) { return 1, nil })
	if _, err := e.Build(); err == nil || !strings.Contains(err.Error(), "greeter") {
		t.Errorf("missing API dependency: %v", err)
	}
	e = newTestEngine(&fakeRenderer{}, false)
	engine.Provide[greeter](e, swedish{})
	engine.Provide[greeter](e, swedish{})
	if _, err := e.Build(); err == nil {
		t.Error("a type provided twice must fail at startup")
	}
}

// oddRoute is an APIRoute that's neither typed nor a contract.Handler.
type oddRoute struct{}

func (oddRoute) RouteMethod() string { return http.MethodGet }
func (oddRoute) RoutePath() string   { return "" }

func TestAPIRouteChecks(t *testing.T) {
	e := newTestEngine(&fakeRenderer{}, false)
	e.APIRoute("/api/odd", oddRoute{})
	if _, err := e.Build(); err == nil || !strings.Contains(err.Error(), "neither a typed route") {
		t.Errorf("an unknown kind of route: %v", err)
	}
	e = newTestEngine(&fakeRenderer{}, false)
	e.APIRoute("/api/x", contract.Handler{Method: "FETCH", Handler: http.NotFoundHandler()})
	if _, err := e.Build(); err == nil || !strings.Contains(err.Error(), `"FETCH"`) {
		t.Errorf("an unknown method: %v", err)
	}
}

func TestTrustedOrigins(t *testing.T) {
	e := engine.New(engine.Options{Renderer: &fakeRenderer{desc: contract.Description{Name: "fake", Extension: ".fake"}}, Logger: quiet(), TrustedOrigins: []string{"https://admin.example.com"}})
	e.Page("/", contract.Page{View: "index", Actions: []contract.Action{
		contract.Act[struct{}]{Func: func(context.Context, struct{}, contract.Input) error { return nil }},
	}})
	h, err := e.Build()
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.Header.Set("Origin", "https://admin.example.com")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("status %d: a trusted origin may post", rec.Code)
	}
	if _, err := engine.New(engine.Options{Renderer: &fakeRenderer{desc: contract.Description{Name: "fake", Extension: ".fake"}}, Logger: quiet(), TrustedOrigins: []string{"not an origin"}}).Build(); err == nil {
		t.Error("an invalid trusted origin must fail")
	}
}
