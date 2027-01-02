package contract

import (
	"context"
	"net/http"
)

// Renderer is a renderer adapter (contracts/renderer.md). It renders pages and
// error pages for one frontend technology. It must not run loaders or
// middleware, depend on the engine or another adapter, or change the props.
type Renderer interface {
	// Describe says what the adapter is and supports.
	Describe() Description
	// RenderPage writes a complete page response.
	RenderPage(w http.ResponseWriter, r *http.Request, page RenderedPage) error
	// RenderError writes an error page in the adapter's own style.
	RenderError(w http.ResponseWriter, r *http.Request, status int, message string) error
}

// RenderedPage is everything an adapter needs to render one page. The route has
// matched, middleware has passed, every loader has finished and nothing stopped
// the page.
type RenderedPage struct {
	// Route is the page's route pattern, for example "/countries/[code]".
	Route string
	// View is the page's view, from its declaration (or its Path).
	View string
	// Layout is the layout's view, or "" if the page has no layout.
	Layout string
	// Title is the page's title, already computed.
	Title string
	// Props holds the loaders' results and the shared values.
	Props Props
	// Deferred names the deferred loaders left out of Props, which the browser
	// fetches straight afterwards with a partial rerun (decision 0014). It's
	// only set for adapters that declare DeferredLoaders.
	Deferred []string
	// Status is the response's status code: 0 means 200. It's 422 when the
	// page is rendered again after an action returned Invalid.
	Status int
	// Action is the action's result after it returned Invalid, else nil.
	Action *ActionResult
}

// RerunHeader is the request header that asks for a partial rerun: a GET to
// the page's own URL with the loaders to rerun, separated by commas
// (decision 0055). The answer is JSON: {"loaders": {...}, "shared": {...}}.
const RerunHeader = "X-Wove-Loaders"

// Description says what an adapter is and which optional features it supports.
type Description struct {
	// Name is the adapter's name, for example "tmpl".
	Name string
	// Extension is its view files' extension, for example ".html". Empty if its
	// views are written in Go code (GoViews).
	Extension string
	// GoViews is true if views are written in Go code and pages use Path.
	GoViews bool
	// Layouts lists the layouts it can render, by name.
	Layouts []string
	// RouteRules lists the route rules it supports (phase 3).
	RouteRules []string
	// Features are its optional features. The engine falls back for each one
	// that's false.
	Features Features
	// Routes are extra routes it needs, such as a JavaScript bundle.
	Routes []Route
}

// Features are a renderer's optional features (contracts/renderer.md).
type Features struct {
	DeferredLoaders  bool
	PartialReruns    bool
	StaticGeneration bool
	WritesRedirects  bool
	Streaming        bool
}

// Route is an extra route an adapter mounts, such as its assets.
type Route struct {
	// Pattern is an http.ServeMux pattern, for example "GET /assets/".
	Pattern string
	Handler http.Handler
}

// RedirectWriter is implemented by adapters that declare WritesRedirects: they
// write redirect responses themselves, for example Inertia's in-app redirects.
type RedirectWriter interface {
	WriteRedirect(w http.ResponseWriter, r *http.Request, location string, status int) error
}

// Lifecycle is implemented by adapters that run their own process, such as a
// Node process for server rendering (phase 2). It starts and stops with the app.
type Lifecycle interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}
