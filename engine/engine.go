// Package engine is Wove's server, the Nitro equivalent: routing, route and
// server middleware, loaders with the contract's stop ranking, layouts, shared
// values, storage and API routes. It depends only on the contract, and knows
// nothing about any frontend: a renderer adapter writes pages and error pages.
//
// In phase 1, apps register their pages by hand:
//
//	e := engine.New(engine.Options{Renderer: tmpl.New(os.DirFS("app"))})
//	e.Layout("default", contract.Layout{View: "default"})
//	e.Page("/countries/[code]", pages.Country)
//	handler, err := e.Build()
//
// From phase 2, the code generator writes this registration.
package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"

	"github.com/gowove/wove/contract"
)

// Options configure an engine.
type Options struct {
	// Renderer is the project's default adapter. Required.
	Renderer contract.Renderer
	// Dev shows errors' full text to visitors, as in development. In
	// production only their public message is shown (decision 0043).
	Dev bool
	// Storage is the engine's key-value storage. Defaults to memory.
	Storage Storage
	// Logger receives errors and panics. Defaults to slog.Default().
	Logger *slog.Logger
	// Public holds files served as they are, like Nuxt's public/ folder: a GET
	// or HEAD request for a file there is answered with it, before routing.
	// Folders aren't listed.
	Public fs.FS
}

// Engine collects an app's pages, layouts, middleware, shared values and API
// routes. Build checks them and returns the app's http.Handler.
type Engine struct {
	opts       Options
	pages      []pageEntry
	layouts    map[string]contract.Layout
	middleware map[string]contract.Middleware
	shared     []contract.SharedValue
	server     []func(http.Handler) http.Handler
	apis       []apiEntry
}

type pageEntry struct {
	pattern string
	page    contract.Page
}

type apiEntry struct {
	method  string
	pattern string
	handler http.Handler
}

// New returns an engine.
func New(opts Options) *Engine {
	if opts.Storage == nil {
		opts.Storage = NewMemoryStorage()
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Engine{
		opts:       opts,
		layouts:    map[string]contract.Layout{},
		middleware: map[string]contract.Middleware{},
	}
}

// Storage returns the engine's storage.
func (e *Engine) Storage() Storage { return e.opts.Storage }

// Page adds a page at a route pattern in Nuxt syntax, such as
// "/countries/[code]" or "/about/[...slug]".
//
// The page's View is the path of its view file under the app's pages folder,
// without the extension, for example "countries/[code]". (In a page
// declaration, View is relative to the declaration's folder; the code
// generator resolves it when it writes this registration, from phase 2.)
func (e *Engine) Page(pattern string, page contract.Page) {
	e.pages = append(e.pages, pageEntry{pattern: pattern, page: page})
}

// Layout adds a layout by name.
func (e *Engine) Layout(name string, layout contract.Layout) {
	e.layouts[name] = layout
}

// RouteMiddleware adds named route middleware, which pages list by name.
func (e *Engine) RouteMiddleware(name string, m contract.Middleware) {
	e.middleware[name] = m
}

// Share adds a shared value, added to every page.
func (e *Engine) Share(v contract.SharedValue) {
	e.shared = append(e.shared, v)
}

// Use adds server middleware, which runs on every request, before routing.
// The first added runs first.
func (e *Engine) Use(m func(http.Handler) http.Handler) {
	e.server = append(e.server, m)
}

// Handle adds an API route that answers method at pattern with a plain
// handler. Its route parameters are available through Params.
func (e *Engine) Handle(method, pattern string, h http.Handler) {
	e.apis = append(e.apis, apiEntry{method: method, pattern: pattern, handler: h})
}

// route is what the router finds: a page, or API handlers by method.
type route struct {
	pattern string
	page    *builtPage
	apis    map[string]http.Handler
}

type builtPage struct {
	page       contract.Page
	view       string
	layoutView string
	loaders    []job
	middleware []contract.Middleware
}

// Build checks everything the contract forbids, such as duplicate shared-value
// names, and returns the app's handler.
func (e *Engine) Build() (http.Handler, error) {
	if e.opts.Renderer == nil {
		return nil, errors.New("engine: no renderer: set Options.Renderer")
	}
	desc := e.opts.Renderer.Describe()
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	sharedNames := map[string]bool{}
	for _, v := range e.shared {
		name := v.SharedName()
		switch {
		case name == "":
			fail("a shared value has no name")
		case sharedNames[name]:
			fail("two shared values are named %q", name)
		}
		sharedNames[name] = true
	}

	rt := newRouter()
	for _, p := range e.pages {
		built, err := e.buildPage(p, desc)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if err := rt.add(p.pattern, &route{pattern: p.pattern, page: built}); err != nil {
			errs = append(errs, err)
		}
	}
	apiRoutes := map[string]*route{}
	for _, a := range e.apis {
		r, ok := apiRoutes[a.pattern]
		if !ok {
			r = &route{pattern: a.pattern, apis: map[string]http.Handler{}}
			if err := rt.add(a.pattern, r); err != nil {
				errs = append(errs, err)
				continue
			}
			apiRoutes[a.pattern] = r
		}
		if _, dup := r.apis[a.method]; dup {
			fail("two API handlers for %s %s", a.method, a.pattern)
		}
		r.apis[a.method] = a.handler
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("engine: %w", errors.Join(errs...))
	}

	s := &server{
		opts:     e.opts,
		renderer: e.opts.Renderer,
		desc:     desc,
		router:   rt,
		shared:   slices.Clone(e.shared),
	}
	var h http.Handler = s
	if e.opts.Public != nil {
		h = publicFiles(e.opts.Public, h)
	}
	if len(desc.Routes) > 0 {
		mux := http.NewServeMux()
		for _, r := range desc.Routes {
			mux.Handle(r.Pattern, r.Handler)
		}
		mux.Handle("/", s)
		h = mux
	}
	for i := len(e.server) - 1; i >= 0; i-- {
		h = e.server[i](h)
	}
	return h, nil
}

func (e *Engine) buildPage(p pageEntry, desc contract.Description) (*builtPage, error) {
	page := p.page
	where := fmt.Sprintf("page %s", p.pattern)
	switch {
	case page.View != "" && page.Path != "":
		return nil, fmt.Errorf("%s: a page has either View or Path, not both", where)
	case page.View == "" && page.Path == "":
		return nil, fmt.Errorf("%s: a page needs a View (or a Path for adapters with Go views)", where)
	case desc.GoViews && page.View != "":
		return nil, fmt.Errorf("%s: the %s adapter writes views in Go code, so the page needs Path, not View", where, desc.Name)
	case !desc.GoViews && page.Path != "":
		return nil, fmt.Errorf("%s: the %s adapter uses view files, so the page needs View, not Path", where, desc.Name)
	}
	built := &builtPage{page: page, view: page.View}
	if page.Path != "" {
		built.view = page.Path
	}

	var layout contract.Layout
	hasLayout := false
	if name := page.LayoutName(); name != "" {
		l, ok := e.layouts[name]
		switch {
		case ok && !slices.Contains(desc.Layouts, name):
			return nil, fmt.Errorf("%s: the %s adapter can't render the layout %q (is its view file missing?)", where, desc.Name, name)
		case ok:
			layout, hasLayout = l, true
			built.layoutView = l.View
		case name != contract.DefaultLayout:
			return nil, fmt.Errorf("%s: no layout named %q", where, name)
		}
		// A page without a declared default layout renders without one.
	}

	names := map[string]bool{}
	add := func(level int, loaders []contract.Loader, owner string) error {
		for i, l := range loaders {
			name := l.LoaderName()
			switch {
			case name == "":
				return fmt.Errorf("%s: a loader of the %s has no name", where, owner)
			case names[name]:
				return fmt.Errorf("%s: two loaders are named %q (loader names must be unique within a page and its layout)", where, name)
			case l.IsRequired() && l.IsDeferred():
				return fmt.Errorf("%s: the loader %q can't be both required and deferred", where, name)
			}
			names[name] = true
			built.loaders = append(built.loaders, job{loader: l, level: level, index: i})
		}
		return nil
	}
	if hasLayout {
		if err := add(0, layout.Loaders, "layout"); err != nil {
			return nil, err
		}
	}
	if err := add(1, page.Loaders, "page"); err != nil {
		return nil, err
	}

	for _, name := range page.Middleware {
		m, ok := e.middleware[name]
		if !ok {
			return nil, fmt.Errorf("%s: no route middleware named %q", where, name)
		}
		built.middleware = append(built.middleware, m)
	}
	return built, nil
}
