package tmpl_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gowove/wove/adapter/tmpl"
	"github.com/gowove/wove/contract"
	"github.com/gowove/wove/engine"
)

// Rendering and the whole request flow, for the micro-benchmarks testing.md
// asks for (route matching is benchmarked in the engine).

func benchCountries() []country {
	out := make([]country, 250)
	for i := range out {
		out[i] = country{Code: "c" + string(rune('a'+i%26)), Name: "Country", Area: 100000 + i}
	}
	return out
}

func BenchmarkRenderCountryList(b *testing.B) {
	r, err := tmpl.New(os.DirFS("testdata/countries"), tmpl.Options{Funcs: map[string]any{"area": func(int) string { return "1 km²" }}})
	if err != nil {
		b.Fatal(err)
	}
	page := contract.RenderedPage{View: "countries/index", Layout: "default", Title: "All countries – Countries",
		Props: contract.Props{Loaders: map[string]contract.Result{"countries": {Data: benchCountries()}}}}
	req := httptest.NewRequest(http.MethodGet, "/countries", nil)
	b.ReportAllocs()
	for b.Loop() {
		if err := r.RenderPage(httptest.NewRecorder(), req, page); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRequestCountryPage(b *testing.B) {
	r, err := tmpl.New(os.DirFS("testdata/countries"), tmpl.Options{Funcs: map[string]any{"area": func(int) string { return "1 km²" }}})
	if err != nil {
		b.Fatal(err)
	}
	e := engine.New(engine.Options{Renderer: r, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	e.Layout("default", contract.Layout{View: "default"})
	e.Page("/countries/[code]", contract.Page{View: "countries/[code]", Loaders: []contract.Loader{
		contract.Load[country]{Name: "country", Required: true, Func: loadCountry},
		contract.Load[[]country]{Name: "neighbours", Func: loadNeighbours},
	}})
	h, err := e.Build()
	if err != nil {
		b.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/countries/swe", nil)
	b.ReportAllocs()
	for b.Loop() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			b.Fatalf("status %d", rec.Code)
		}
	}
}
