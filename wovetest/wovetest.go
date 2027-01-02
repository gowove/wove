// Package wovetest helps apps test their pages, loaders and API routes
// without starting a server (testing.md, decision 0055).
//
//	func TestCountry(t *testing.T) {
//		app := wovetest.New(t, func(e *engine.Engine) {
//			engine.Provide(e, services.Deps{Countries: fakeClient()})
//			wovegen.Register(e)
//		})
//		page := app.Get("/countries/SWE")
//		if page.Status != 200 || page.Title != "Sweden" { ... }
//		country, _ := contract.Data[countries.Details](page.Props, "country")
//	}
//
// Pages are rendered by a recording adapter, so tests see exactly what an
// adapter would receive: the view, the layout, the title and the props.
package wovetest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/gowove/wove/contract"
	"github.com/gowove/wove/engine"
)

// Options change how New builds the app.
type Options struct {
	// Layouts are the layouts the recording adapter can render, by name. The
	// default is "default".
	Layouts []string
	// Features are the recording adapter's optional features. The default is
	// deferred loaders and partial reruns, as the Vue adapter declares.
	Features *contract.Features
	// Production shows errors as production does, with public messages only.
	// By default errors are shown in full, as in development.
	Production bool
}

// App is an app built in memory for a test.
type App struct {
	t       testing.TB
	handler http.Handler
	rec     *recorder
}

// New builds the app: register adds its pages, layouts, middleware, shared
// values, API routes and dependencies, usually by calling the generated
// wovegen.Register. The test fails if the app doesn't build.
func New(t testing.TB, register func(e *engine.Engine), opts ...Options) *App {
	t.Helper()
	var o Options
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.Layouts == nil {
		o.Layouts = []string{contract.DefaultLayout}
	}
	features := contract.Features{DeferredLoaders: true, PartialReruns: true}
	if o.Features != nil {
		features = *o.Features
	}
	rec := &recorder{layouts: o.Layouts, features: features}
	e := engine.New(engine.Options{Renderer: rec, Dev: !o.Production})
	register(e)
	h, err := e.Build()
	if err != nil {
		t.Fatalf("wovetest: the app doesn't build: %v", err)
	}
	return &App{t: t, handler: h, rec: rec}
}

// Page is a page response.
type Page struct {
	// Status is the response's status code.
	Status int
	// Rendered is true if the adapter rendered the page; false for an error
	// page or a redirect.
	Rendered bool
	// View and Layout are the page's view and layout, as the adapter got them.
	View, Layout string
	// Title is the page's computed title.
	Title string
	// Props are the loaders' results and the shared values.
	Props contract.Props
	// Deferred names the loaders left for the browser to fetch.
	Deferred []string
	// Action is the action's result when a form action returned invalid
	// fields and the page was rendered again with status 422.
	Action *contract.ActionResult
	// Error is the error page's message, if the adapter rendered one.
	Error string
	// Location is where a redirect points.
	Location string
	// Response is the raw response.
	Response *http.Response
}

// Get requests a page.
func (a *App) Get(path string) *Page {
	a.t.Helper()
	return a.Page(httptest.NewRequest(http.MethodGet, path, nil))
}

// Page sends a request for a page, for tests that need headers or cookies.
func (a *App) Page(r *http.Request) *Page {
	a.t.Helper()
	res := a.Do(r)
	p := &Page{Status: res.StatusCode, Location: res.Header.Get("Location"), Response: res}
	if v := res.Header.Get(recordHeader); v != "" {
		a.rec.mu.Lock()
		rendered, ok := a.rec.pages[v]
		delete(a.rec.pages, v)
		a.rec.mu.Unlock()
		if ok {
			p.Rendered = true
			p.View, p.Layout, p.Title = rendered.View, rendered.Layout, rendered.Title
			p.Props, p.Deferred, p.Action = rendered.Props, rendered.Deferred, rendered.Action
		}
	}
	if res.Header.Get(errorHeader) != "" {
		b, _ := io.ReadAll(res.Body)
		p.Error = string(b)
	}
	return p
}

// Post sends a form to a page's action, as a browser on the same site does
// (decision 0024). An empty name is for a page's only, unnamed action. A
// successful action answers with a redirect: see Page.Location.
func (a *App) Post(path, action string, form url.Values) *Page {
	a.t.Helper()
	if action != "" {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path += sep + contract.ActionParam + "=" + url.QueryEscape(action)
	}
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	return a.Page(r)
}

// Do sends any request to the app and returns the response.
func (a *App) Do(r *http.Request) *http.Response {
	a.t.Helper()
	rec := httptest.NewRecorder()
	a.handler.ServeHTTP(rec, r)
	return rec.Result()
}

// Rerun is a partial rerun's answer.
type Rerun struct {
	Status int
	// Loaders are the rerun loaders' results, as JSON sends them: data is
	// decoded into plain maps, slices, strings, numbers and booleans.
	Loaders map[string]contract.Result
	Shared  map[string]any
	// Error is set when the rerun stopped with an error.
	Error *contract.ResultError
	// Location is where a redirect points.
	Location string
}

// Rerun asks the page at path to rerun only the named loaders, as the browser
// does (decision 0014).
func (a *App) Rerun(path string, loaders ...string) *Rerun {
	a.t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set(contract.RerunHeader, strings.Join(loaders, ","))
	res := a.Do(r)
	out := &Rerun{Status: res.StatusCode, Location: res.Header.Get("Location")}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return out
	}
	var body struct {
		Loaders map[string]contract.Result `json:"loaders"`
		Shared  map[string]any             `json:"shared"`
		Error   *contract.ResultError      `json:"error"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		a.t.Fatalf("wovetest: the rerun of %s didn't answer JSON (does the page's adapter support partial reruns?): %v", path, err)
	}
	out.Loaders, out.Shared, out.Error = body.Loaders, body.Shared, body.Error
	return out
}

// API calls an API route. body, if not nil, is sent as JSON, and the answer
// is decoded into out, if not nil. It returns the status code.
func (a *App) API(method, path string, body, out any) int {
	a.t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			a.t.Fatalf("wovetest: encoding the request body: %v", err)
		}
		reader = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, path, reader)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	res := a.Do(r)
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			a.t.Fatalf("wovetest: decoding the answer of %s %s: %v", method, path, err)
		}
	}
	return res.StatusCode
}

// RunLoader runs one loader directly, with fake input and, for a LoadWith
// loader, its dependencies. It returns what the loader returned.
func RunLoader(ctx context.Context, l contract.Loader, in contract.Input, deps ...any) (any, error) {
	d := contract.Dependencies{}
	for _, v := range deps {
		d[reflect.TypeOf(v)] = v
	}
	if in.Params == nil {
		in.Params = map[string]string{}
	}
	ctx = contract.WithRequestScope(contract.WithDependencies(ctx, d))
	return l.Run(ctx, in)
}

// SharedValue computes a shared value, as the engine does for every page.
func SharedValue(ctx context.Context, v contract.SharedValue) any {
	return v.Value(ctx)
}

const (
	recordHeader = "X-Wovetest-Page"
	errorHeader  = "X-Wovetest-Error"
)

// recorder is the recording adapter: it keeps each rendered page for Page to
// pick up, instead of writing HTML.
type recorder struct {
	layouts  []string
	features contract.Features
	mu       sync.Mutex
	pages    map[string]contract.RenderedPage
	next     int
}

func (r *recorder) Describe() contract.Description {
	return contract.Description{Name: "wovetest", Extension: ".html", Layouts: r.layouts, Features: r.features}
}

func (r *recorder) RenderPage(w http.ResponseWriter, _ *http.Request, page contract.RenderedPage) error {
	r.mu.Lock()
	if r.pages == nil {
		r.pages = map[string]contract.RenderedPage{}
	}
	r.next++
	id := strconv.Itoa(r.next)
	r.pages[id] = page
	r.mu.Unlock()
	w.Header().Set(recordHeader, id)
	status := page.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	return nil
}

func (r *recorder) RenderError(w http.ResponseWriter, _ *http.Request, status int, message string) error {
	w.Header().Set(errorHeader, "1")
	w.WriteHeader(status)
	_, err := io.WriteString(w, message)
	return err
}
