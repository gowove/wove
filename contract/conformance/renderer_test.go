package conformance_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"testing"

	"github.com/gowove/wove/contract"
	"github.com/gowove/wove/contract/conformance"
)

// minimal is the smallest adapter that honours the renderer contract: it writes
// the props as JSON inside a tiny HTML page.
type minimal struct{}

func (minimal) Describe() contract.Description {
	return contract.Description{Name: "minimal", Extension: ".min", Layouts: []string{"default"},
		Routes: []contract.Route{{Pattern: "GET /_min/", Handler: http.NotFoundHandler()}}}
}

func (minimal) RenderPage(w http.ResponseWriter, _ *http.Request, p contract.RenderedPage) error {
	var props []byte
	var err error
	if p.View == "action" {
		props, err = json.Marshal(p.Action)
	} else {
		props, err = json.Marshal(p.Props)
	}
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if p.Status != 0 {
		w.WriteHeader(p.Status)
	}
	layout := ""
	if p.Layout != "" {
		layout = `<div id="layout"></div>`
	}
	_, err = fmt.Fprintf(w, "<title>%s</title>%s<script id=\"props\">%s</script>", html.EscapeString(p.Title), layout, props)
	return err
}

func (minimal) RenderError(w http.ResponseWriter, _ *http.Request, status int, message string) error {
	w.WriteHeader(status)
	_, err := io.WriteString(w, html.EscapeString(message))
	return err
}

var (
	propsRe = regexp.MustCompile(`<script id="props">(.*)</script>`)
	titleRe = regexp.MustCompile(`<title>(.*)</title>`)
)

func extract(body []byte) (json.RawMessage, string, bool, error) {
	props := propsRe.FindSubmatch(body)
	if props == nil {
		return nil, "", false, errors.New("no props in the page")
	}
	title := titleRe.FindSubmatch(body)
	return props[1], string(title[1]), bytes.Contains(body, []byte(`id="layout"`)), nil
}

func TestRendererSuiteAcceptsAMinimalAdapter(t *testing.T) {
	conformance.Renderer(t, conformance.RendererHarness{
		New:        func(*testing.T) contract.Renderer { return minimal{} },
		PropsView:  "props",
		ActionView: "action",
		Layout:     "default",
		Extract:    extract,
	})
}
