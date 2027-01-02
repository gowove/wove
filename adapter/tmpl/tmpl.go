// Package tmpl is the Go templates adapter: pages rendered on the server with
// html/template, with no JavaScript. It's the adapter that proves the contract
// in phase 1, and the official no-JavaScript option from phase 3
// (contracts/renderer.md).
//
// Views live in a file system laid out like Nuxt's app folder:
//
//	pages/index.html
//	pages/countries/[code].html
//	layouts/default.html
//	error.html
//
// In phase 1 the views are read from disk at runtime (os.DirFS accepts bracket
// names such as [code].html); from phase 2 the code generator packs them into
// the binary (decisions 0022 and 0034).
//
// A page template receives a View: .Title, .Props, and the functions data,
// error, shared and json. A layout template receives the same, plus .Content,
// the rendered page, and .Head, what the page defined in a {{define "head"}}
// block, such as a meta description. (That block is specific to this adapter:
// the contract's head is the title only in phase 1.) The error template,
// error.html, receives .Status and .Message.
package tmpl

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/gowove/wove/contract"
)

// Options configure the adapter.
type Options struct {
	// Funcs are extra template functions, for example number formatting.
	Funcs template.FuncMap
	// Reload parses templates on every request, for development.
	Reload bool
}

// Renderer is the Go templates adapter.
type Renderer struct {
	fsys    fs.FS
	opts    Options
	layouts []string
	cache   sync.Map // view path -> *template.Template
}

// New returns the adapter, reading views from fsys.
func New(fsys fs.FS, opts Options) (*Renderer, error) {
	r := &Renderer{fsys: fsys, opts: opts}
	entries, err := fs.ReadDir(fsys, "layouts")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("tmpl: reading layouts: %w", err)
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), Extension) {
			r.layouts = append(r.layouts, strings.TrimSuffix(e.Name(), Extension))
		}
	}
	sort.Strings(r.layouts)
	return r, nil
}

// Extension is the Go templates adapter's view extension.
const Extension = ".html"

// Describe implements contract.Renderer.
func (r *Renderer) Describe() contract.Description {
	return contract.Description{
		Name:      "tmpl",
		Extension: Extension,
		Layouts:   append([]string(nil), r.layouts...),
		// Phase 1: no optional features; deferred loaders and partial reruns
		// fall back, and static generation comes with generate in phase 3.
	}
}

// View is what page and layout templates receive.
type View struct {
	Title string
	Props contract.Props
	// Content is the rendered page, for layouts.
	Content template.HTML
	// Head is the page's {{define "head"}} block, rendered, for layouts.
	Head template.HTML
	// Action is the action's result when the page is rendered again after a
	// form action returned invalid fields (decision 0024), else nil. Use
	// {{with .Action}}{{index .Errors "email"}}{{end}} to show an error, and
	// .Action.Values to fill the form in again.
	Action *contract.ActionResult
}

// ErrorView is what the error template receives.
type ErrorView struct {
	Status  int
	Message string
}

func (r *Renderer) funcs(props contract.Props) template.FuncMap {
	m := template.FuncMap{
		// data returns a loader's data, or nil if it failed.
		"data": func(loader string) any { return props.Loaders[loader].Data },
		// error returns a loader's error, or nil.
		"error": func(loader string) *contract.ResultError { return props.Loaders[loader].Error },
		// shared returns a shared value.
		"shared": func(name string) any { return props.Shared[name] },
		// json writes a value as JSON, for example inside a script tag.
		"json": func(v any) (template.JS, error) {
			b, err := json.Marshal(v)
			return template.JS(b), err
		},
	}
	for name, fn := range r.opts.Funcs {
		m[name] = fn
	}
	return m
}

// load parses a template file. Templates are parsed once, unless Reload is set;
// the functions are bound per request with Clone.
func (r *Renderer) load(name string) (*template.Template, error) {
	if !r.opts.Reload {
		if t, ok := r.cache.Load(name); ok {
			return t.(*template.Template), nil
		}
	}
	if !fs.ValidPath(name) {
		return nil, fmt.Errorf("tmpl: invalid view path %q", name)
	}
	src, err := fs.ReadFile(r.fsys, name)
	if err != nil {
		return nil, fmt.Errorf("tmpl: %w", err)
	}
	t, err := template.New(path.Base(name)).Funcs(r.funcs(contract.Props{})).Parse(string(src))
	if err != nil {
		return nil, fmt.Errorf("tmpl: parsing %s: %w", name, err)
	}
	if !r.opts.Reload {
		r.cache.Store(name, t)
	}
	return t, nil
}

func (r *Renderer) execute(name string, props contract.Props, data any) ([]byte, error) {
	body, _, err := r.executeWithHead(name, props, data)
	return body, err
}

// executeWithHead renders a template, and its "head" block if it defines one.
func (r *Renderer) executeWithHead(name string, props contract.Props, data any) (body, head []byte, err error) {
	t, err := r.load(name)
	if err != nil {
		return nil, nil, err
	}
	t, err = t.Clone()
	if err != nil {
		return nil, nil, err
	}
	t = t.Funcs(r.funcs(props))
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, nil, fmt.Errorf("tmpl: rendering %s: %w", name, err)
	}
	if h := t.Lookup("head"); h != nil {
		var hbuf bytes.Buffer
		if err := h.Execute(&hbuf, data); err != nil {
			return nil, nil, fmt.Errorf("tmpl: rendering the head block of %s: %w", name, err)
		}
		head = hbuf.Bytes()
	}
	return buf.Bytes(), head, nil
}

// RenderPage implements contract.Renderer. The page is rendered into a buffer
// first, so a template error is returned before anything is written.
func (r *Renderer) RenderPage(w http.ResponseWriter, _ *http.Request, page contract.RenderedPage) error {
	view := View{Title: page.Title, Props: page.Props, Action: page.Action}
	body, head, err := r.executeWithHead("pages/"+page.View+Extension, page.Props, view)
	if err != nil {
		return err
	}
	if page.Layout != "" {
		view.Content = template.HTML(body)
		view.Head = template.HTML(head)
		body, err = r.execute("layouts/"+page.Layout+Extension, page.Props, view)
		if err != nil {
			return err
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if page.Status != 0 {
		w.WriteHeader(page.Status)
	}
	_, err = w.Write(body)
	return err
}

// RenderError implements contract.Renderer, with error.html if the app has one
// (decision 0038), or a plain page otherwise. If error.html itself fails, the
// plain page is written and the error returned, so the visitor still gets the
// right status.
func (r *Renderer) RenderError(w http.ResponseWriter, _ *http.Request, status int, message string) error {
	body, err := r.execute("error"+Extension, contract.Props{}, ErrorView{Status: status, Message: message})
	if err != nil {
		body = []byte(fmt.Sprintf("<!doctype html>\n<title>%d %s</title>\n<h1>%s</h1>\n",
			status, template.HTMLEscapeString(http.StatusText(status)), template.HTMLEscapeString(message)))
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, werr := w.Write(body); werr != nil {
		return werr
	}
	return err
}
