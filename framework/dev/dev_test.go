package dev

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const mainGo = `package main

import (
	"net/http"
	"os"

	"example.com/app/internal/wovegen"
	"github.com/gowove/wove/adapter/tmpl"
	"github.com/gowove/wove/engine"
)

func main() {
	r, err := tmpl.New(wovegen.Views, tmpl.Options{})
	if err != nil {
		panic(err)
	}
	e := engine.New(engine.Options{Renderer: r, Dev: os.Getenv("WOVE_DEV") == "true"})
	wovegen.Register(e)
	h, err := e.Build()
	if err != nil {
		panic(err)
	}
	panic(http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), h))
}
`

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestDev(t *testing.T) {
	if testing.Short() {
		t.Skip("builds an app several times")
	}
	t.Setenv("GOWORK", "off")
	wove, _ := filepath.Abs("../..")
	dir := t.TempDir()
	write(t, dir, "go.mod", "module example.com/app\n\ngo 1.25.0\n\nrequire github.com/gowove/wove v0.0.0\n\nreplace github.com/gowove/wove => "+wove+"\n")
	write(t, dir, "main.go", mainGo)
	write(t, dir, "app/pages/index.html", "<html><body><h1>Home</h1></body></html>")

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + l.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var log strings.Builder
	go func() {
		done <- Run(ctx, Config{Root: dir, ViewExt: ".html", Listener: l, Log: &syncWriter{b: &log}, Interval: 50 * time.Millisecond})
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()

	status, body := get(t, base+"/")
	if status != 200 || !strings.Contains(body, "Home") || !strings.Contains(body, ReloadPath+`").onmessage`) {
		t.Fatalf("first page: %d %q", status, body)
	}
	if i, j := strings.Index(body, "<script>"), strings.Index(body, "</body>"); i < 0 || i > j {
		t.Errorf("the reload script goes before </body>: %q", body)
	}

	// Listen for reloads, as the browser does.
	res, err := http.Get(base + ReloadPath)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	reloads := make(chan struct{}, 10)
	go func() {
		s := bufio.NewScanner(res.Body)
		for s.Scan() {
			if s.Text() == "data: reload" {
				reloads <- struct{}{}
			}
		}
	}()
	waitReload := func(what string) {
		t.Helper()
		select {
		case <-reloads:
		case <-time.After(60 * time.Second):
			t.Fatalf("no reload after %s; log:\n%s", what, log.String())
		}
	}

	write(t, dir, "app/pages/index.html", "<html><body><h1>Welcome back</h1></body></html>")
	waitReload("changing a view")
	if status, body := get(t, base+"/"); status != 200 || !strings.Contains(body, "Welcome back") {
		t.Errorf("after changing the view: %d %q", status, body)
	}

	write(t, dir, "main.go", mainGo+"\nfunc broken() { undefined() }\n")
	waitReload("breaking the Go code")
	if status, body := get(t, base+"/"); status != 500 || !strings.Contains(body, "go build") || !strings.Contains(body, "undefined") {
		t.Errorf("a build error is shown in the browser: %d %q", status, body)
	}

	write(t, dir, "main.go", mainGo)
	waitReload("fixing the Go code")
	if status, _ := get(t, base+"/"); status != 200 {
		t.Errorf("after fixing: %d", status)
	}
	write(t, dir, "app/pages/p.go", "package p\n\nimport \"github.com/gowove/wove/contract\"\n\nvar Home = contract.Page{View: \"missing\"}\n")
	waitReload("a declaration for a missing view")
	if status, body := get(t, base+"/"); status != 500 || !strings.Contains(body, "generating code") {
		t.Errorf("a code generator error is shown too: %d %q", status, body)
	}
}

type syncWriter struct {
	mu sync.Mutex
	b  *strings.Builder
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func TestInjectReload(t *testing.T) {
	for _, c := range []struct{ typ, encoding, body, want string }{
		{"text/html; charset=utf-8", "", "<p>x</p>", "<p>x</p>" + reloadScript},
		{"application/json", "", "{}", "{}"},
		{"text/html", "gzip", "zzz", "zzz"},
	} {
		res := &http.Response{Header: http.Header{"Content-Type": {c.typ}}, Body: io.NopCloser(strings.NewReader(c.body))}
		if c.encoding != "" {
			res.Header.Set("Content-Encoding", c.encoding)
		}
		if err := injectReload(res); err != nil {
			t.Fatal(err)
		}
		if b, _ := io.ReadAll(res.Body); string(b) != c.want {
			t.Errorf("%s: %q, want %q", c.typ, b, c.want)
		}
	}
}
