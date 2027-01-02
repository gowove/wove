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
