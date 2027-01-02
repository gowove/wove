package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(nil, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "Usage") {
		t.Errorf("no command: %d %q", code, errOut.String())
	}
	if code := run([]string{"help"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "prepare") {
		t.Errorf("help: %d %q", code, out.String())
	}
	errOut.Reset()
	if code := run([]string{"serve"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), `unknown command "serve"`) {
		t.Errorf("unknown: %d %q", code, errOut.String())
	}
	if code := run([]string{"prepare", "-nope"}, &out, &errOut); code != 2 {
		t.Errorf("bad flag: %d", code)
	}
}

func TestPrepare(t *testing.T) {
	t.Setenv("GOWORK", "off")
	wove, _ := filepath.Abs("../..")
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":               "module example.com/app\n\ngo 1.25.0\n\nrequire github.com/gowove/wove v0.0.0\n\nreplace github.com/gowove/wove => " + wove + "\n",
		"app/pages/index.html": "<h1>Home</h1>",
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}
	var out, errOut bytes.Buffer
	// Run from a subfolder: prepare finds the module root.
	if code := run([]string{"prepare", "-C", filepath.Join(dir, "app", "pages")}, &out, &errOut); code != 0 {
		t.Fatalf("prepare: %d %s", code, errOut.String())
	}
	for _, f := range []string{"internal/wovegen/wovegen.go", ".wove/types/pages.d.ts"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s wasn't written: %v", f, err)
		}
	}
	os.WriteFile(filepath.Join(dir, "app/pages/p.go"), []byte("package p\n\nimport \"github.com/gowove/wove/contract\"\n\nvar Home = contract.Page{View: \"missing\"}\n"), 0o644)
	errOut.Reset()
	if code := run([]string{"prepare", "-C", dir}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "doesn't exist") {
		t.Errorf("a broken app: %d %q", code, errOut.String())
	}
	if code := run([]string{"prepare", "-C", "/"}, &out, &errOut); code != 1 {
		t.Errorf("outside a module: %d", code)
	}
}

func TestDevCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"dev", "-nope"}, &out, &errOut); code != 2 {
		t.Errorf("bad flag: %d", code)
	}
	if code := run([]string{"dev", "-C", "/"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "go.mod") {
		t.Errorf("outside a module: %d %q", code, errOut.String())
	}
	errOut.Reset()
	if code := run([]string{"dev", "-addr", "bad address"}, &out, &errOut); code != 1 {
		t.Errorf("a bad address: %d %q", code, errOut.String())
	}
	// Serving stops when the context ends. It runs in an empty module, so
	// nothing is generated in this repository.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/empty\n\ngo 1.25.0\n"), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out.Reset()
	if code := devCommand(ctx, []string{"-C", dir, "-addr", "127.0.0.1:0"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "serving on") {
		t.Errorf("a cancelled dev server: %d %q %q", code, out.String(), errOut.String())
	}
}

func TestBuild(t *testing.T) {
	t.Setenv("GOWORK", "off")
	wove, _ := filepath.Abs("../..")
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":               "module example.com/app\n\ngo 1.25.0\n\nrequire github.com/gowove/wove v0.0.0\n\nreplace github.com/gowove/wove => " + wove + "\n",
		"app/pages/index.html": "<h1>Home</h1>",
		"main.go":              "package main\n\nimport \"example.com/app/internal/wovegen\"\n\nfunc main() { _ = wovegen.Views }\n",
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}
	var out, errOut bytes.Buffer
	bin := filepath.Join(t.TempDir(), "app")
	if code := run([]string{"build", "-C", dir, "-o", bin}, &out, &errOut); code != 0 {
		t.Fatalf("build: %d %s", code, errOut.String())
	}
	if _, err := os.Stat(bin); err != nil || !strings.Contains(out.String(), bin) {
		t.Errorf("the binary wasn't written: %v %q", err, out.String())
	}
	os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() { undefined() }\n"), 0o644)
	errOut.Reset()
	if code := run([]string{"build", "-C", dir, "-o", bin}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "undefined") {
		t.Errorf("a Go error: %d %q", code, errOut.String())
	}
	if code := run([]string{"build", "-C", "/"}, &out, &errOut); code != 1 {
		t.Errorf("outside a module: %d", code)
	}
	if code := run([]string{"build", "-nope"}, &out, &errOut); code != 2 {
		t.Errorf("bad flag: %d", code)
	}
}
