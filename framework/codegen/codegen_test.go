package codegen

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func init() { os.Setenv("GOWORK", "off") }

func wovePath(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestGolden compares the generated files with the golden files (decision
// 0018). Run `go test ./framework/codegen -update` to rewrite them.
func TestGolden(t *testing.T) {
	files, err := Generate(Config{Root: "testdata/basic", ViewExt: ".html"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		golden := filepath.Join("testdata", "basic.want", filepath.Base(f.Path)+".golden")
		if *update {
			if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(golden, f.Content, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != string(f.Content) {
			t.Errorf("%s differs from %s; run with -update if the change is intended\n--- got\n%s", f.Path, golden, f.Content)
		}
	}
}

// copyApp copies a test app to a temporary folder, pointing its go.mod at
// this copy of Wove.
func copyApp(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if info.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	fixReplace(t, dst)
	return dst
}

func fixReplace(t *testing.T, dir string) {
	t.Helper()
	p := filepath.Join(dir, "go.mod")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(b), "=> ../../../..", "=> "+wovePath(t), 1)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestGeneratedCodeBuilds writes the generated code into a copy of the test
// app and builds and vets it.
func TestGeneratedCodeBuilds(t *testing.T) {
	dir := copyApp(t, "testdata/basic")
	files, err := Generate(Config{Root: dir, ViewExt: ".html"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}
	// Writing again leaves unchanged files alone.
	info, _ := os.Stat(filepath.Join(dir, GoFile))
	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.Stat(filepath.Join(dir, GoFile)); !again.ModTime().Equal(info.ModTime()) {
		t.Error("an unchanged file was rewritten")
	}
	for _, args := range [][]string{{"build", "./..."}, {"vet", "./internal/wovegen"}} {
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
}

const goMod = "module example.com/app\n\ngo 1.25.0\n\nrequire github.com/gowove/wove v0.0.0\n\nreplace github.com/gowove/wove => ../../../..\n"

func writeApp(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files["go.mod"] = goMod
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fixReplace(t, dir)
	return dir
}

const imports = "package p\n\nimport (\n\t\"context\"\n\n\t\"github.com/gowove/wove/contract\"\n)\n\nvar _ context.Context\n\n"

const apiImports = "package p\n\nimport (\n\t\"net/http\"\n\n\t\"github.com/gowove/wove/contract\"\n)\n\n"

func TestErrors(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"missing view", map[string]string{
			"app/pages/p.go": imports + `var Home = contract.Page{View: "home"}` + "\n",
		}, "app/pages/p.go:11: Home points to app/pages/home.html, which doesn't exist"},
		{"two declarations for one view", map[string]string{
			"app/pages/index.html": "",
			"app/pages/p.go":       imports + "var A = contract.Page{View: \"index\"}\nvar B = contract.Page{View: \"index\"}\n",
		}, "app/pages/p.go:12: B and A (app/pages/p.go:11) both declare app/pages/index.html"},
		{"wrong folder", map[string]string{
			"app/pages/countries/index.html": "",
			"app/pages/p.go":                 imports + `var All = contract.Page{View: "countries/index"}` + "\n",
		}, "app/pages/p.go:11: All must be in app/pages/countries, the nearest folder of its view without brackets (decision 0022)"},
		{"two views for one route", map[string]string{
			"app/pages/about.html":       "",
			"app/pages/about/index.html": "",
		}, "app/pages/about.html and app/pages/about/index.html both give the route /about"},
		{"view computed at runtime", map[string]string{
			"app/pages/index.html": "",
			"app/pages/p.go":       imports + "func name() string { return \"index\" }\n\nvar Home = contract.Page{View: name()}\n",
		}, "app/pages/p.go:13: Home: View must be a string constant (decision 0031)"},
		{"declaration not a literal", map[string]string{
			"app/pages/p.go": imports + "func home() contract.Page { return contract.Page{} }\n\nvar Home = home()\n",
		}, "app/pages/p.go:13: Home must be a plain value, written as a contract.Page{...} literal (decision 0031)"},
		{"unexported declaration", map[string]string{
			"app/pages/index.html": "",
			"app/pages/p.go":       imports + `var home = contract.Page{View: "index"}` + "\n\nvar _ = home\n",
		}, "app/pages/p.go:11: home must be exported"},
		{"loader name not a constant", map[string]string{
			"app/pages/index.html": "",
			"app/pages/p.go": imports + "var n = \"x\"\n\nvar Home = contract.Page{View: \"index\", Loaders: []contract.Loader{\n" +
				"\tcontract.Load[int]{Name: n, Func: func(context.Context, contract.Input) (int, error) { return 0, nil }},\n}}\n",
		}, "app/pages/p.go:14: Home: loader 1: Name must be a string constant (decision 0031)"},
		{"Deferred computed", map[string]string{
			"app/pages/index.html": "",
			"app/pages/p.go": imports + "var d = true\n\nvar Home = contract.Page{View: \"index\", Loaders: []contract.Loader{\n" +
				"\tcontract.Load[int]{Name: \"x\", Deferred: d, Func: func(context.Context, contract.Input) (int, error) { return 0, nil }},\n}}\n",
		}, "Home: loader 1: Deferred must be true or false"},
		{"loaders built at runtime", map[string]string{
			"app/pages/index.html": "",
			"app/pages/p.go":       imports + "func loaders() []contract.Loader { return nil }\n\nvar Home = contract.Page{View: \"index\", Loaders: loaders()}\n",
		}, "Home: Loaders must be a []contract.Loader{...} literal"},
		{"data that can't be JSON", map[string]string{
			"app/pages/index.html": "",
			"app/pages/p.go": imports + "var Home = contract.Page{View: \"index\", Loaders: []contract.Loader{\n" +
				"\tcontract.Load[chan int]{Name: \"c\", Func: func(context.Context, contract.Input) (chan int, error) { return nil, nil }},\n}}\n",
		}, `app/pages/p.go:11: loader "c": chan int can't be sent as JSON`},
		{"layout declared in pages", map[string]string{
			"app/pages/p.go": imports + `var Main = contract.Layout{View: "main"}` + "\n",
		}, "Main is a layout declaration, but it's in app/pages"},
		{"Path", map[string]string{
			"app/pages/p.go": imports + `var Home = contract.Page{Path: "home"}` + "\n",
		}, "Home: Path is for adapters whose views are written in Go code"},
		{"no View", map[string]string{
			"app/pages/p.go": imports + `var Home = contract.Page{Layout: "plain"}` + "\n",
		}, "Home: View is missing"},
		{"two API routes for one method and path", map[string]string{
			"server/api/p.go": apiImports + "var A = contract.Handler{Method: http.MethodGet, Path: \"x\", Handler: http.NotFoundHandler()}\n" +
				"var B = contract.Handler{Method: http.MethodGet, Path: \"x\", Handler: http.NotFoundHandler()}\n",
		}, "server/api/p.go:10: B and A (server/api/p.go:9) are both GET /api/x"},
		{"API route without a method", map[string]string{
			"server/api/p.go": apiImports + "var A = contract.Handler{Path: \"x\", Handler: http.NotFoundHandler()}\n",
		}, "A: Method is missing"},
		{"API path computed", map[string]string{
			"server/api/p.go": apiImports + "var p = \"x\"\n\nvar A = contract.Handler{Method: http.MethodGet, Path: p, Handler: http.NotFoundHandler()}\n",
		}, "A: Path must be a string constant (decision 0031)"},
		{"API path absolute", map[string]string{
			"server/api/p.go": apiImports + "var A = contract.Handler{Method: http.MethodGet, Path: \"/x\", Handler: http.NotFoundHandler()}\n",
		}, "A: Path is relative to the folder"},
		{"API route in pages", map[string]string{
			"app/pages/p.go": apiImports + "var A = contract.Handler{Method: http.MethodGet, Handler: http.NotFoundHandler()}\n",
		}, "A is an API route declaration, but it's in app/pages"},
		{"API route not a literal", map[string]string{
			"server/api/p.go": apiImports + "func h() contract.Handler { return contract.Handler{Handler: http.NotFoundHandler()} }\n\nvar A = h()\n",
		}, "A must be a plain value, written as a contract.API{...} literal"},
		{"Go error", map[string]string{
			"app/pages/p.go": "package p\n\nvar x int = \"text\"\n",
		}, "cannot use"},
		{"action not a literal", map[string]string{
			"app/pages/index.html": "",
			"app/pages/p.go":       "package p\n\nimport \"github.com/gowove/wove/contract\"\n\nvar acts = []contract.Action{}\n\nvar Home = contract.Page{View: \"index\", Actions: acts}\n",
		}, "Home: Actions must be a []contract.Action{...} literal"},
		{"action of another type", map[string]string{
			"app/pages/index.html": "",
			"app/pages/p.go":       "package p\n\nimport \"github.com/gowove/wove/contract\"\n\nvar a contract.Action\n\nvar Home = contract.Page{View: \"index\", Actions: []contract.Action{a}}\n",
		}, "Home: action 1 must be a contract.Act or contract.ActWith literal"},
		{"action name computed", map[string]string{
			"app/pages/index.html": "",
			"app/pages/p.go":       "package p\n\nimport \"github.com/gowove/wove/contract\"\n\nvar n = \"x\"\n\nvar Home = contract.Page{View: \"index\", Actions: []contract.Action{contract.Act[struct{}]{Name: n}}}\n",
		}, "Home: action 1: Name must be a string constant"},
		{"config without Config", map[string]string{
			"config/config.go": "package config\n\ntype Settings struct{}\n",
		}, "must declare type Config struct"},
		{"config not a struct", map[string]string{
			"config/config.go": "package config\n\ntype Config int\n",
		}, "Config must be a struct"},
		{"config Default's signature", map[string]string{
			"config/config.go": "package config\n\ntype Config struct{}\n\nfunc Default() *Config { return nil }\n",
		}, "Default must be func Default() Config"},
		{"config Validate's signature", map[string]string{
			"config/config.go": "package config\n\ntype Config struct{}\n\nfunc (Config) Validate() bool { return true }\n",
		}, "Validate must be func (Config) Validate() error"},
		{"config field type", map[string]string{
			"config/config.go": "package config\n\ntype Config struct{ Limits map[string]int }\n",
		}, "Config.Limits: a map[string]int can't be read"},
		{"config variable twice", map[string]string{
			"config/config.go": "package config\n\ntype Config struct {\n\tPort int `env:\"PORT\"`\n\tOther int `env:\"PORT\"`\n}\n",
		}, "Config.Port and Config.Other both read PORT"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, err := Generate(Config{Root: writeApp(t, c.files), ViewExt: ".html"})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %v\nwant it to contain %q", err, c.want)
			}
		})
	}
	if _, err := Generate(Config{Root: t.TempDir(), ViewExt: "html"}); err == nil {
		t.Error("an extension without a dot must be refused")
	}
}

func TestViewsOnly(t *testing.T) {
	dir := writeApp(t, map[string]string{"app/pages/index.html": "", "app/pages/about.html": ""})
	files, err := Generate(Config{Root: dir, ViewExt: ".html"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(files[0].Content), `e.Page("/about", contract.Page{View: "about"})`) {
		t.Errorf("a page without a declaration is registered with its view alone:\n%s", files[0].Content)
	}
}

func TestRouteFor(t *testing.T) {
	for view, want := range map[string]string{
		"index": "/", "about": "/about", "countries/index": "/countries", "countries/[code]": "/countries/[code]",
		"about/[...slug]": "/about/[...slug]", "regions/[region]/index": "/regions/[region]",
	} {
		if got := routeFor(view); got != want {
			t.Errorf("routeFor(%q) = %q, want %q", view, got, want)
		}
	}
	for view, want := range map[string]string{
		"index": "", "countries/[code]": "countries", "regions/[region]/index": "regions", "regions/[region]/stats/index": "regions", "[lang]/index": "",
	} {
		if got := declarationFolder(view); got != want {
			t.Errorf("declarationFolder(%q) = %q, want %q", view, got, want)
		}
	}
}
