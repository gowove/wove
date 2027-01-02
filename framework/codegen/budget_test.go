package codegen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gowove/wove/internal/benchproject"
)

// benchApp writes the generated benchmark project with pages pages.
func benchApp(tb testing.TB, pages int) string {
	tb.Helper()
	wove, err := filepath.Abs("../..")
	if err != nil {
		tb.Fatal(err)
	}
	dir := tb.TempDir()
	if err := benchproject.Write(dir, wove, pages); err != nil {
		tb.Fatal(err)
	}
	return dir
}

// TestBudgets checks decision 0055's budgets on the benchmark project with
// 100 pages: a new view file updates the routes within 200 ms, and a full
// run, with type-checking, takes under 2 s. It also checks the project's
// generated code builds.
func TestBudgets(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("timing check; not meaningful under the race detector")
	}
	dir := benchApp(t, 100)
	var g Generator
	cfg := Config{Root: dir, ViewExt: ".html"}
	// The first run warms the caches a running `wove dev` would have warm.
	if _, err := g.Generate(cfg); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	files, err := g.Generate(cfg)
	if full := time.Since(start); err != nil || full > 2*time.Second {
		t.Errorf("a full run took %s (budget 2 s): %v", full, err)
	}
	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the benchmark project doesn't build: %v\n%s", err, out)
	}

	if err := os.WriteFile(filepath.Join(dir, "app/pages/s000/new.html"), []byte("<p>New</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	files, err = g.Views()
	if views := time.Since(start); err != nil || views > 200*time.Millisecond {
		t.Errorf("updating the routes took %s (budget 200 ms): %v", views, err)
	}
	if !contains(files, `e.Page("/s000/new"`) {
		t.Error("the new view's route is missing")
	}
}

func contains(files []File, s string) bool {
	for _, f := range files {
		if f.Path == GoFile {
			return strings.Contains(string(f.Content), s)
		}
	}
	return false
}

func benchmarkViews(b *testing.B, pages int) {
	var g Generator
	if _, err := g.Generate(Config{Root: benchApp(b, pages), ViewExt: ".html"}); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := g.Views(); err != nil {
			b.Fatal(err)
		}
	}
}

func benchmarkFull(b *testing.B, pages int) {
	cfg := Config{Root: benchApp(b, pages), ViewExt: ".html"}
	for b.Loop() {
		var g Generator
		if _, err := g.Generate(cfg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkViews100(b *testing.B)  { benchmarkViews(b, 100) }
func BenchmarkViews1000(b *testing.B) { benchmarkViews(b, 1000) }
func BenchmarkFull100(b *testing.B)   { benchmarkFull(b, 100) }
func BenchmarkFull1000(b *testing.B)  { benchmarkFull(b, 1000) }

// TestViewsAfterAFailure checks Views runs a full run when the last one
// failed, since it has no declarations to reuse.
func TestViewsAfterAFailure(t *testing.T) {
	dir := copyApp(t, "testdata/basic")
	decl := filepath.Join(dir, "app/pages/pages.go")
	if err := os.WriteFile(decl, []byte("package pages\n\nimport \"github.com/gowove/wove/contract\"\n\nvar Home = contract.Page{View: \"missing\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var g Generator
	if _, err := g.Generate(Config{Root: dir, ViewExt: ".html"}); err == nil {
		t.Fatal("a declaration for a missing view must fail")
	}
	if err := os.Remove(decl); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Views(); err != nil {
		t.Errorf("Views after the fix: %v", err)
	}
}

func TestUpperSnake(t *testing.T) {
	for in, want := range map[string]string{
		"APISecret": "API_SECRET", "CountriesAPIURL": "COUNTRIES_API_URL", "MaxConns": "MAX_CONNS",
		"Port": "PORT", "HTTPSPort": "HTTPS_PORT", "UserID": "USER_ID", "ABC": "ABC", "Level2Cache": "LEVEL2_CACHE", "X": "X",
	} {
		if got := upperSnake(in); got != want {
			t.Errorf("upperSnake(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestLoadConfig runs the generated config loader with different
// environments (decision 0057).
func TestLoadConfig(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the test app")
	}
	dir := copyApp(t, "testdata/basic")
	files, err := Generate(Config{Root: dir, ViewExt: ".html"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}
	main := "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\n\t\"example.com/app/internal/wovegen\"\n)\n\n" +
		"func main() {\n\tc, err := wovegen.LoadConfig(os.LookupEnv)\n\tif err != nil {\n\t\tfmt.Println(err)\n\t\treturn\n\t}\n" +
		"\tfmt.Printf(\"%s %d %s %v %v %v %s %s %d %s\", c.CountriesAPIURL, c.Port, c.APISecret, c.Debug, c.Timeout, c.Origins, c.Level, c.Bind, c.Server.MaxConns, c.Public.SiteName)\n}\n"
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "show"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd", "show", "main.go"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "show")
	build := exec.Command("go", "build", "-o", bin, "./cmd/show")
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	run := func(env ...string) string {
		cmd := exec.Command(bin)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	if got, want := run("WOVE_API_SECRET=s3cret"), "http://localhost:4000 3000 s3cret false 5s []  invalid IP 0 Countries"; got != want {
		t.Errorf("defaults: %q", got)
	}
	got := run("WOVE_API_SECRET=k", "PORT=8080", "WOVE_COUNTRIES_API_URL=http://api", "WOVE_DEBUG=true", "WOVE_TIMEOUT=1m",
		"WOVE_ORIGINS=a.com, b.com", "WOVE_LEVEL=debug", "WOVE_BIND=127.0.0.1", "WOVE_SERVER_MAX_CONNS=100", "WOVE_PUBLIC_SITE_NAME=Länder")
	if want := "http://api 8080 k true 1m0s [a.com b.com] debug 127.0.0.1 100 Länder"; got != want {
		t.Errorf("overrides:\n got %q\nwant %q", got, want)
	}
	got = run("PORT=abc", "WOVE_SERVER_MAX_CONNS=70000", "WOVE_BIND=nope")
	for _, want := range []string{`config field Config.Port: PORT="abc"`, "Config.Server.MaxConns: WOVE_SERVER_MAX_CONNS", "Config.Bind: WOVE_BIND", "Config.APISecret is required: set WOVE_API_SECRET"} {
		if !strings.Contains(got, want) {
			t.Errorf("every problem at once: %q lacks %q", got, want)
		}
	}
	if got := run("WOVE_API_SECRET=k", "PORT=-1"); got != "Port must be positive" {
		t.Errorf("Validate runs last: %q", got)
	}

	// A secret with a default in code is refused, whatever the environment says.
	cfg := filepath.Join(dir, "config", "config.go")
	src, _ := os.ReadFile(cfg)
	os.WriteFile(cfg, []byte(strings.Replace(string(src), "Port: 3000,", `Port: 3000, APISecret: "oops",`, 1)), 0o644)
	build = exec.Command("go", "build", "-o", bin, "./cmd/show")
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := run("WOVE_API_SECRET=k"); !strings.Contains(got, "Config.APISecret is a secret, so it can't have a default") {
		t.Errorf("a secret's default: %q", got)
	}
}
