package tmpl_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"testing"

	"github.com/gowove/wove/adapter/tmpl"
	"github.com/gowove/wove/contract"
	"github.com/gowove/wove/contract/conformance"
)

var (
	propsRe = regexp.MustCompile(`(?s)<script id="props" type="application/json">(.*?)</script>`)
	titleRe = regexp.MustCompile(`<title>(.*?)</title>`)
)

func TestRendererContract(t *testing.T) {
	conformance.Renderer(t, conformance.RendererHarness{
		New: func(t *testing.T) contract.Renderer {
			r, err := tmpl.New(os.DirFS("testdata/conformance"), tmpl.Options{})
			if err != nil {
				t.Fatal(err)
			}
			return r
		},
		PropsView:  "props",
		ActionView: "action",
		Layout:     "default",
		Extract: func(body []byte) (json.RawMessage, string, bool, error) {
			props := propsRe.FindSubmatch(body)
			if props == nil {
				return nil, "", false, errors.New("no props script in the page")
			}
			var title string
			if m := titleRe.FindSubmatch(body); m != nil {
				title = string(m[1])
			}
			return props[1], title, bytes.Contains(body, []byte(`id="layout"`)), nil
		},
	})
}
