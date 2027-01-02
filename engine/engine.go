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
	"reflect"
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
	// TrustedOrigins are other origins, such as "https://admin.example.com",
	// whose pages may post to this app's page actions. Cross-origin
	// protection refuses every other cross-origin post (decision 0024).
	TrustedOrigins []string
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
	deps       contract.Dependencies
	depErrs    []error
	apiNeeds   []apiNeed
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
		deps:       contract.Dependencies{},
	}
}

// Provide makes value available to every loader and API route that needs a
// dependency of type D, such as the app's struct of services (decision 0054).
// Each type is provided once.
func Provide[D any](e *Engine, value D) {
	e.provide(reflect.TypeFor[D](), value)
}

// ProvideValue is Provide with the value's own type, for callers that hold it
// as any.
func (e *Engine) ProvideValue(value any) {
	e.provide(reflect.TypeOf(value), value)
}

func (e *Engine) provide(t reflect.Type, value any) {
	if _, dup := e.deps[t]; dup {
		e.depErrs = append(e.depErrs, fmt.Errorf("the dependency type %v is provided twice", t))
		return
	}
	e.deps[t] = value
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

// Layout declares a layout's loaders. A layout's name is its view file's name
// (decision 0038), and the declaration is optional: a layout file the adapter
// lists is used without one. layout.View defaults to name.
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
	actions    map[string]contract.Action // by name; nil without actions
}

// Build checks everything the contract forbids, such as duplicate shared-value
// names, and returns the app's handler.
func (e *Engine) Build() (http.Handler, error) {
	if e.opts.Renderer == nil {
		return nil, errors.New("engine: no renderer: set Options.Renderer")
	}
	desc := e.opts.Renderer.Describe()
	errs := slices.Clone(e.depErrs)
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	for _, n := range e.apiNeeds {
		if _, ok := e.deps[n.t]; !ok {
			fail("API route %s %s needs a dependency of type %v; provide one with engine.Provide", n.method, n.pattern, n.t)
		}
	}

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

	cop := http.NewCrossOriginProtection()
	for _, o := range e.opts.TrustedOrigins {
		if err := cop.AddTrustedOrigin(o); err != nil {
			return nil, fmt.Errorf("engine: Options.TrustedOrigins: %w", err)
		}
	}
	s := &server{
		opts:     e.opts,
		renderer: e.opts.Renderer,
		desc:     desc,
		router:   rt,
		shared:   slices.Clone(e.shared),
		deps:     e.deps,
		cop:      cop,
	}
	var h http.Handler = s
	if len(desc.Routes) > 0 {
		h = adapterRoutes(desc.Routes, s)
	}
	// Public files are served first, before the adapter's routes and routing,
	// like Nitro's public assets.
	if e.opts.Public != nil {
		h = publicFiles(e.opts.Public, h)
	}
	for i := len(e.server) - 1; i >= 0; i-- {
		h = e.server[i](h)
	}
	return h, nil
}

// adapterRoutes sends requests that match one of the adapter's routes to it,
// and everything else to next. Only the adapter's own patterns go through
// http.ServeMux, so the app's paths aren't cleaned or redirected by it.
func adapterRoutes(routes []contract.Route, next http.Handler) http.Handler {
	mux := http.NewServeMux()
	for _, r := range routes {
		mux.Handle(r.Pattern, r.Handler)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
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

	// Layouts (decisions 0022 and 0038): a layout's name is its view file's
	// name, and its declaration is optional. A declared layout's view must be
	// one the adapter can render; so must a layout a page names explicitly.
	// Only the default layout may be missing altogether, in an app without
	// layouts, and then pages render without one.
	var layout contract.Layout
	hasLayout := false
	if name := page.LayoutName(); name != "" {
		l, declared := e.layouts[name]
		view := name
		if declared && l.View != "" {
			view = l.View
		}
		canRender := slices.Contains(desc.Layouts, view)
		switch {
		case canRender:
			layout, hasLayout = l, true
			built.layoutView = view
		case declared:
			return nil, fmt.Errorf("%s: the %s adapter can't render the layout %q: no view %q (is its view file missing?)", where, desc.Name, name, view)
		case name != contract.DefaultLayout || page.Layout != "":
			return nil, fmt.Errorf("%s: no layout named %q", where, name)
		}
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
			if n, ok := l.(contract.NeedsDependency); ok {
				if _, provided := e.deps[n.DependencyType()]; !provided {
					return fmt.Errorf("%s: the loader %q needs a dependency of type %v; provide one with engine.Provide", where, name, n.DependencyType())
				}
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

	for _, a := range page.Actions {
		name := a.ActionName()
		switch {
		case name == "" && len(page.Actions) > 1:
			return nil, fmt.Errorf("%s: a page with several actions must name each of them", where)
		case built.actions[name] != nil:
			return nil, fmt.Errorf("%s: two actions are named %q", where, name)
		}
		if n, ok := a.(contract.NeedsDependency); ok {
			if _, provided := e.deps[n.DependencyType()]; !provided {
				return nil, fmt.Errorf("%s: the action %q needs a dependency of type %v; provide one with engine.Provide", where, name, n.DependencyType())
			}
		}
		if built.actions == nil {
			built.actions = map[string]contract.Action{}
		}
		built.actions[name] = a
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
