// Package benchproject writes the generated benchmark project (testing.md):
// an app with as many pages as asked and no external data, for measuring the
// code generator's speed and route matching at scale (decision 0055).
//
// Pages come in sections of ten: an index and a [id] page, each with a page
// declaration and a typed loader, and eight static pages without one.
package benchproject

import (
	"fmt"
	"os"
	"path/filepath"
)

// PagesPerSection is how many pages each section has.
const PagesPerSection = 10

// Write writes an app with pages pages (rounded up to a whole section) to
// dir, with its go.mod pointing at the copy of Wove in wove.
func Write(dir, wove string, pages int) error {
	files := map[string]string{
		"go.mod":                    fmt.Sprintf("module example.com/bench\n\ngo 1.25.0\n\nrequire github.com/gowove/wove v0.0.0\n\nreplace github.com/gowove/wove => %s\n", wove),
		"app/error.html":            "<h1>{{.Message}}</h1>\n",
		"app/layouts/default.html":  "<main>{{.Content}}</main>\n",
		"app/pages/index.html":      "<h1>Benchmark</h1>\n",
		"internal/items/items.go":   itemsGo,
		"server/api/items/items.go": apiGo,
	}
	for s := range Sections(pages) {
		folder := fmt.Sprintf("app/pages/s%03d/", s)
		files[folder+"section.go"] = fmt.Sprintf(sectionGo, s)
		files[folder+"index.html"] = fmt.Sprintf("<h1>Section %d</h1>\n", s)
		files[folder+"[id].html"] = "<h1>{{.Props.item.Data.Name}}</h1>\n"
		for p := range PagesPerSection - 2 {
			files[fmt.Sprintf("%sp%d.html", folder, p)] = fmt.Sprintf("<p>Section %d, page %d</p>\n", s, p)
		}
	}
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Sections is how many sections hold pages pages.
func Sections(pages int) int {
	return (pages + PagesPerSection - 1) / PagesPerSection
}

// Routes are the page routes of an app with pages pages, as Write writes it.
func Routes(pages int) []string {
	routes := []string{"/"}
	for s := range Sections(pages) {
		base := fmt.Sprintf("/s%03d", s)
		routes = append(routes, base, base+"/[id]")
		for p := range PagesPerSection - 2 {
			routes = append(routes, fmt.Sprintf("%s/p%d", base, p))
		}
	}
	return routes
}

const itemsGo = `package items

import "time"

type Item struct {
	ID      string            ` + "`json:\"id\"`" + `
	Name    string            ` + "`json:\"name\"`" + `
	Tags    []string          ` + "`json:\"tags\"`" + `
	Meta    map[string]string ` + "`json:\"meta,omitempty\"`" + `
	Updated time.Time         ` + "`json:\"updated\"`" + `
	Parent  *Item             ` + "`json:\"parent\"`" + `
}
`

const sectionGo = `package s%03d

import (
	"context"

	"example.com/bench/internal/items"
	"github.com/gowove/wove/contract"
)

var Index = contract.Page{
	View: "index",
	Loaders: []contract.Loader{
		contract.Load[[]items.Item]{Name: "items", Func: func(context.Context, contract.Input) ([]items.Item, error) { return nil, nil }},
	},
}

var Item = contract.Page{
	View: "[id]",
	Loaders: []contract.Loader{
		contract.Load[items.Item]{Name: "item", Required: true, Func: func(_ context.Context, in contract.Input) (items.Item, error) {
			return items.Item{ID: in.Params["id"], Name: in.Params["id"]}, nil
		}},
	},
}
`

const apiGo = `package items

import (
	"context"
	"net/http"

	"example.com/bench/internal/items"
	"github.com/gowove/wove/contract"
)

type ItemIn struct {
	ID string ` + "`path:\"id\"`" + `
}

var Get = contract.API[ItemIn, items.Item]{Method: http.MethodGet, Path: "[id]", Func: func(_ context.Context, in ItemIn) (items.Item, error) {
	return items.Item{ID: in.ID}, nil
}}
`
