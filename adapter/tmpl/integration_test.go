package tmpl_test

import (
	"context"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/gowove/wove/adapter/tmpl"
	"github.com/gowove/wove/contract"
	"github.com/gowove/wove/engine"
)

// A small version of the reference app: the engine and the Go templates
// adapter together, as phase 1's hand-wired app will use them.

type country struct {
	Code, Name string
	Area       int
	Borders    []string
}

var countries = map[string]country{
	"swe": {Code: "swe", Name: "Sweden", Area: 450295, Borders: []string{"fin", "nor"}},
	"fin": {Code: "fin", Name: "Finland", Area: 338424, Borders: []string{"nor", "swe"}},
	"nor": {Code: "nor", Name: "Norway", Area: 323802, Borders: []string{"fin", "swe"}},
	"bad": {Code: "bad", Name: "<Bad & Co>", Area: 1, Borders: []string{"broken"}},
}

func loadCountry(_ context.Context, in contract.Input) (country, error) {
	if in.Params["code"] == "err" {
		return country{}, errors.New("the countries API answered 500")
	}
	c, ok := countries[in.Params["code"]]
	if !ok {
		return country{}, contract.ErrorPage(http.StatusNotFound, "")
	}
	return c, nil
}

func loadNeighbours(_ context.Context, in contract.Input) ([]country, error) {
	var out []country
	for _, code := range countries[in.Params["code"]].Borders {
		n, ok := countries[code]
		if !ok {
			return nil, errors.New("neighbour missing")
		}
		out = append(out, n)
	}
	return out, nil
}

func countriesApp(t *testing.T) http.Handler {
	t.Helper()
	r, err := tmpl.New(os.DirFS("testdata/countries"), tmpl.Options{Funcs: template.FuncMap{
		"area": func(n int) string { return formatThousands(n) + " km²" },
	}})
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(engine.Options{Renderer: r, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	e.Layout("default", contract.Layout{View: "default"})
	e.Page("/", contract.Page{View: "index", Head: contract.Head{Title: "Countries of the world – Countries"}})
	e.Page("/countries", contract.Page{View: "countries/index", Head: contract.Head{Title: "All countries – Countries"},
		Loaders: []contract.Loader{contract.Load[[]country]{Name: "countries", Required: true,
			Func: func(context.Context, contract.Input) ([]country, error) {
				return []country{countries["fin"], countries["nor"], countries["swe"]}, nil
			}}}})
	e.Page("/countries/[code]", contract.Page{View: "countries/[code]",
		Loaders: []contract.Loader{
			contract.Load[country]{Name: "country", Required: true, Func: loadCountry},
			contract.Load[[]country]{Name: "neighbours", Func: loadNeighbours},
		},
		Head: contract.Head{TitleFunc: func(p contract.Props) string {
			c, _ := contract.Data[country](p, "country")
			return c.Name + " – Countries"
		}},
	})
	h, err := e.Build()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func formatThousands(n int) string {
	digits := strconv.Itoa(n)
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	return b.String()
}

func get(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

func TestCountriesApp(t *testing.T) {
	h := countriesApp(t)

	status, body := get(t, h, "/")
	if status != 200 || !strings.Contains(body, "<title>Countries of the world – Countries</title>") ||
		!strings.Contains(body, `<link rel="stylesheet" href="/styles.css" />`) {
		t.Errorf("home: %d\n%s", status, body)
	}

	status, body = get(t, h, "/countries")
	if status != 200 || strings.Count(body, "<tr><td>") != 3 || !strings.Contains(body, "450,295 km²") {
		t.Errorf("all countries: %d\n%s", status, body)
	}

	status, body = get(t, h, "/countries/swe")
	for _, want := range []string{"<title>Sweden – Countries</title>", "<h1>Sweden</h1>", `<a href="/countries/fin">Finland</a>`} {
		if !strings.Contains(body, want) {
			t.Errorf("one country: missing %q in\n%s", want, body)
		}
	}
	if status != 200 {
		t.Errorf("one country: status %d", status)
	}

	// Data is escaped, and a failed non-required loader shows its message.
	_, body = get(t, h, "/countries/bad")
	if !strings.Contains(body, "&lt;Bad &amp; Co&gt;") || strings.Contains(body, "<Bad") {
		t.Errorf("escaping:\n%s", body)
	}
	if !strings.Contains(body, "Neighbours couldn&#39;t be loaded.") && !strings.Contains(body, "Neighbours couldn't be loaded.") {
		t.Errorf("failed neighbours:\n%s", body)
	}

	for path, want := range map[string]struct {
		status int
		title  string
	}{
		"/countries/xyz": {404, "Page not found – Countries"},
		"/no-such-page":  {404, "Page not found – Countries"},
		"/countries/err": {500, "Something went wrong – Countries"},
	} {
		status, body := get(t, h, path)
		if status != want.status || !strings.Contains(body, "<title>"+want.title+"</title>") {
			t.Errorf("%s: %d\n%s", path, status, body)
		}
	}
}
