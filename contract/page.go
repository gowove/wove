package contract

import (
	"context"
	"net/url"
)

// Page is a page declaration: everything about a page except its view file,
// which decides the route (decision 0022).
type Page struct {
	// View is the view file this page belongs to, relative to the declaration's
	// folder and without its extension, for example "[code]" or "index".
	View string
	// Path is used instead of View by adapters whose views are written in Go
	// code. A page has either View or Path, never both.
	Path string
	// Layout names the page's layout. Empty means "default".
	Layout string
	// NoLayout opts the page out of layouts.
	NoLayout bool
	// Middleware lists named route middleware, run in this order before the
	// loaders.
	Middleware []string
	// Loaders run in parallel. Their order is the "declared order" used when
	// ranking stops (decision 0021).
	Loaders []Loader
	// Actions are the page's named form actions (decision 0024).
	Actions []Action
	// Head holds the page's title (phase 1); meta tags come in phase 2.
	Head Head
}

// LayoutName returns the name of the page's layout, or "" if it has none.
func (p Page) LayoutName() string {
	if p.NoLayout {
		return ""
	}
	if p.Layout == "" {
		return DefaultLayout
	}
	return p.Layout
}

// DefaultLayout is the layout a page uses unless it chooses another.
const DefaultLayout = "default"

// Layout is a layout declaration. A layout wraps pages and can have its own
// loaders, which run in parallel with the page's (decision 0010).
type Layout struct {
	// View is the layout's view file, for example "default".
	View string
	// Loaders run in parallel with the page's loaders. Their names must not
	// clash with the page's.
	Loaders []Loader
}

// Head is a page's title and, from phase 2, its meta tags.
type Head struct {
	// Title is a fixed title.
	Title string
	// TitleFunc computes the title from the loaders' results, after they've
	// run. It takes precedence over Title.
	TitleFunc func(Props) string
}

// Input is what a loader receives besides its context: the route's parameters
// and the query string.
type Input struct {
	// Params holds the route parameters by name, for example "code" for
	// /countries/[code]. A catch-all parameter holds the rest of the path,
	// segments joined with "/".
	Params map[string]string
	// Query is the request's query string.
	Query url.Values
}

// Loader is one named loader of a page or layout. Declare loaders with Load.
type Loader interface {
	// LoaderName returns the loader's name, unique within a page and its layout.
	LoaderName() string
	// IsRequired reports whether a failure of this loader stops the page.
	IsRequired() bool
	// IsDeferred reports whether the loader is left out of the first response
	// (phase 2). A deferred loader can't be required.
	IsDeferred() bool
	// Run runs the loader. The data is returned as any, so the engine can treat
	// all loaders alike.
	Run(ctx context.Context, in Input) (any, error)
}

// Load declares a loader whose data has type T. It's a plain value, so the code
// generator can read its name, flags and type without running it.
//
// Func returns the loader's data, or an error. To stop the page, return
// ErrorPage or Redirect as the error.
type Load[T any] struct {
	Name     string
	Func     func(ctx context.Context, in Input) (T, error)
	Required bool
	Deferred bool
}

// LoaderName implements Loader.
func (l Load[T]) LoaderName() string { return l.Name }

// IsRequired implements Loader.
func (l Load[T]) IsRequired() bool { return l.Required }

// IsDeferred implements Loader.
func (l Load[T]) IsDeferred() bool { return l.Deferred }

// Run implements Loader.
func (l Load[T]) Run(ctx context.Context, in Input) (any, error) {
	return l.Func(ctx, in)
}
