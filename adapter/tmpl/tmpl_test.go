package tmpl_test

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gowove/wove/adapter/tmpl"
	"github.com/gowove/wove/contract"
)

func render(t *testing.T, r *tmpl.Renderer, page contract.RenderedPage) (*httptest.ResponseRecorder, error) {
	t.Helper()
	rec := httptest.NewRecorder()
	err := r.RenderPage(rec, httptest.NewRequest(http.MethodGet, "/", nil), page)
	return rec, err
}

func TestDescribe(t *testing.T) {
	r, err := tmpl.New(os.DirFS("testdata/countries"), tmpl.Options{})
	if err != nil {
		t.Fatal(err)
	}
	d := r.Describe()
	if d.Name != "tmpl" || d.Extension != ".html" || len(d.Layouts) != 1 || d.Layouts[0] != "default" {
		t.Errorf("description %+v", d)
	}
	r, err = tmpl.New(fstest.MapFS{}, tmpl.Options{})
	if err != nil || len(r.Describe().Layouts) != 0 {
		t.Errorf("an app without layouts: %v, %+v", err, r.Describe())
	}
}

func TestReadingLayoutsFails(t *testing.T) {
	// A file named layouts can't be read as a folder.
	if _, err := tmpl.New(fstest.MapFS{"layouts": {Data: []byte("x")}}, tmpl.Options{}); err == nil {
		t.Error("New should fail when layouts can't be read")
	}
}

func TestTemplateErrors(t *testing.T) {
	r, err := tmpl.New(os.DirFS("testdata/broken"), tmpl.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for view, want := range map[string]string{
		"missing": "pages/missing.html",
		"parse":   "parsing pages/parse.html",
		"exec":    "rendering pages/exec.html",
		"../oops": "invalid view path",
	} {
		rec, err := render(t, r, contract.RenderedPage{View: view})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %q", view, err, want)
		}
		if rec.Body.Len() != 0 {
			t.Errorf("%s: nothing may be written when rendering fails", view)
		}
	}
	rec, err := render(t, r, contract.RenderedPage{View: "exec", Layout: "missing"})
	if err == nil || rec.Body.Len() != 0 {
		t.Errorf("missing layout: %v", err)
	}
}

func TestErrorPages(t *testing.T) {
	plain, _ := tmpl.New(fstest.MapFS{}, tmpl.Options{})
	rec := httptest.NewRecorder()
	if err := plain.RenderError(rec, httptest.NewRequest(http.MethodGet, "/", nil), 404, "No <such> page"); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "<h1>No &lt;such&gt; page</h1>") {
		t.Errorf("plain error page: %d %s", rec.Code, rec.Body)
	}

	broken, _ := tmpl.New(os.DirFS("testdata/broken"), tmpl.Options{})
	rec = httptest.NewRecorder()
	err := broken.RenderError(rec, httptest.NewRequest(http.MethodGet, "/", nil), 500, "Oops")
	if err == nil || rec.Code != 500 || !strings.Contains(rec.Body.String(), "<h1>Oops</h1>") {
		t.Errorf("a broken error.html falls back to the plain page and reports the error: %v, %d %s", err, rec.Code, rec.Body)
	}
}

func TestReloadAndFuncs(t *testing.T) {
	fsys := fstest.MapFS{"pages/index.html": {Data: []byte("one {{shout .Title}}")}}
	r, _ := tmpl.New(fsys, tmpl.Options{Reload: true, Funcs: template.FuncMap{"shout": strings.ToUpper}})
	if rec, err := render(t, r, contract.RenderedPage{View: "index", Title: "hi"}); err != nil || rec.Body.String() != "one HI" {
		t.Fatalf("first render: %v %q", err, rec.Body)
	}
	fsys["pages/index.html"] = &fstest.MapFile{Data: []byte("two {{shout .Title}}")}
	if rec, _ := render(t, r, contract.RenderedPage{View: "index", Title: "hi"}); rec.Body.String() != "two HI" {
		t.Errorf("with Reload, templates are read again: %q", rec.Body)
	}

	cached, _ := tmpl.New(fsys, tmpl.Options{Funcs: template.FuncMap{"shout": strings.ToUpper}})
	render(t, cached, contract.RenderedPage{View: "index", Title: "a"})
	fsys["pages/index.html"] = &fstest.MapFile{Data: []byte("three")}
	if rec, _ := render(t, cached, contract.RenderedPage{View: "index", Title: "a"}); rec.Body.String() != "two A" {
		t.Errorf("without Reload, templates are parsed once: %q", rec.Body)
	}
}

func TestTemplateFunctions(t *testing.T) {
	fsys := fstest.MapFS{"pages/index.html": {Data: []byte(
		`{{data "a"}}|{{with error "b"}}{{.Status}} {{.Message}}{{end}}|{{shared "user"}}|<script>var x = {{json (data "a")}};</script>`)}}
	r, _ := tmpl.New(fsys, tmpl.Options{})
	rec, err := render(t, r, contract.RenderedPage{View: "index", Props: contract.Props{
		Loaders: map[string]contract.Result{
			"a": {Data: "x"},
			"b": {Error: &contract.ResultError{Status: 503, Message: "later"}},
		},
		Shared: map[string]any{"user": "ada"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.Body.String(); got != `x|503 later|ada|<script>var x = "x";</script>` {
		t.Errorf("functions: %s", got)
	}
}

func TestHeadBlock(t *testing.T) {
	fsys := fstest.MapFS{
		"pages/index.html":     {Data: []byte(`{{define "head"}}<meta name="description" content="{{.Title}} page">{{end}}<h1>{{.Title}}</h1>`)},
		"pages/plain.html":     {Data: []byte(`<h1>plain</h1>`)},
		"pages/bad.html":       {Data: []byte(`{{define "head"}}{{.Nope}}{{end}}x`)},
		"layouts/default.html": {Data: []byte(`<head>{{.Head}}</head><body>{{.Content}}</body>`)},
	}
	r, _ := tmpl.New(fsys, tmpl.Options{})
	rec, err := render(t, r, contract.RenderedPage{View: "index", Layout: "default", Title: "Home"})
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.Body.String(); got != `<head><meta name="description" content="Home page"></head><body><h1>Home</h1></body>` {
		t.Errorf("head block: %s", got)
	}
	rec, _ = render(t, r, contract.RenderedPage{View: "plain", Layout: "default"})
	if got := rec.Body.String(); got != `<head></head><body><h1>plain</h1></body>` {
		t.Errorf("a page without a head block: %s", got)
	}
	if _, err := render(t, r, contract.RenderedPage{View: "bad", Layout: "default"}); err == nil {
		t.Error("a failing head block must fail the render")
	}
}
