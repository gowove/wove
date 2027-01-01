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
		"/api/countries/a?limit=x":  `{"error":{"message":"Limit: \"x\" isn't a whole number","status":400}}`,
		"/api/countries/a?full=foo": `{"error":{"message":"Full: \"foo\" isn't true or false","status":400}}`,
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

func TestDefaultLayoutIsOptional(t *testing.T) {
	r := &fakeRenderer{}
	e := newTestEngine(r, false)
	e.Page("/", contract.Page{View: "index"})
	serve(t, build(t, e), "GET", "/", "")
	if r.lastPage.Layout != "" {
		t.Errorf("layout %q: without a declared default layout, a page renders without one", r.lastPage.Layout)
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
