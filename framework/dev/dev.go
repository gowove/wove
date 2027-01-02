// Package dev is `wove dev`: it serves the app on one port while watching its
// files. On a change it regenerates the code, rebuilds the app, restarts it
// and tells the browser to reload. A build error is shown in the browser
// until it's fixed.
//
// The app runs as a child process on a private port, which it reads from the
// PORT environment variable; WOVE_DEV is set to "true" so it can turn on
// development mode. Vite joins this process with the Vue adapter
// (decision 0055).
package dev

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gowove/wove/framework/codegen"
)

// Config says what to run.
type Config struct {
	// Root is the app's module root.
	Root string
	// ViewExt is the view files' extension, such as ".html".
	ViewExt string
	// Listener is where the app is served.
	Listener net.Listener
	// Log receives wove dev's own messages and the app's output.
	Log io.Writer
	// Interval is how often files are checked for changes; 300 ms by default.
	Interval time.Duration
}

// ReloadPath is the event stream the browser listens on for reloads.
const ReloadPath = "/_wove/dev/reload"

// reloadScript is added to every HTML page.
const reloadScript = `<script>new EventSource("` + ReloadPath + `").onmessage=()=>location.reload()</script>`

// Run serves the app until ctx is done.
func Run(ctx context.Context, cfg Config) error {
	if cfg.Interval == 0 {
		cfg.Interval = 300 * time.Millisecond
	}
	if cfg.Log == nil {
		cfg.Log = io.Discard
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d := &devServer{cfg: cfg, binary: filepath.Join(cfg.Root, ".wove", "dev", "app"), ready: make(chan struct{})}
	srv := &http.Server{Handler: d, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	watching := make(chan struct{})
	go func() {
		defer close(watching)
		d.watch(ctx)
	}()
	err := srv.Serve(cfg.Listener)
	cancel()
	<-watching // a rebuild in progress ends with ctx
	d.stop()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

type devServer struct {
	cfg    Config
	binary string
	gen    codegen.Generator

	mu       sync.Mutex
	proxy    *httputil.ReverseProxy // nil while building or after a failed build
	buildErr string
	child    *child
	ready    chan struct{} // closed once the first build has finished
	readyOne sync.Once
	clients  map[chan struct{}]bool
}

func (d *devServer) logf(format string, args ...any) {
	fmt.Fprintf(d.cfg.Log, "wove dev: "+format+"\n", args...)
}

func (d *devServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == ReloadPath {
		d.events(w, r)
		return
	}
	select {
	case <-d.ready:
	case <-r.Context().Done():
		return
	}
	d.mu.Lock()
	proxy, buildErr := d.proxy, d.buildErr
	d.mu.Unlock()
	if proxy == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(w, "<!DOCTYPE html><title>Build failed</title><h1>The app doesn't build</h1><pre>%s</pre>%s", html.EscapeString(buildErr), reloadScript)
		return
	}
	proxy.ServeHTTP(w, r)
}

// events streams a message each time the app is rebuilt.
func (d *devServer) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming isn't supported", http.StatusInternalServerError)
		return
	}
	ch := make(chan struct{}, 1)
	d.mu.Lock()
	if d.clients == nil {
		d.clients = map[chan struct{}]bool{}
	}
	d.clients[ch] = true
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.clients, ch)
		d.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			if _, err := io.WriteString(w, "data: reload\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (d *devServer) notify() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for ch := range d.clients {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// watch rebuilds the app at the start and after every change.
func (d *devServer) watch(ctx context.Context) {
	last := d.snapshot()
	d.rebuild(ctx, false)
	ticker := time.NewTicker(d.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		now := d.snapshot()
		viewsOnly, changed := true, false
		for p, v := range now {
			if last[p] != v {
				changed, viewsOnly = true, viewsOnly && d.isView(p)
			}
		}
		for p := range last {
			if _, ok := now[p]; !ok {
				changed, viewsOnly = true, viewsOnly && d.isView(p)
			}
		}
		if !changed {
			continue
		}
		last = now
		d.logf("a file changed; rebuilding")
		d.rebuild(ctx, viewsOnly)
	}
}

// isView says whether p, relative to the root, is a view file.
func (d *devServer) isView(p string) bool {
	return strings.HasPrefix(p, "app/") && strings.HasSuffix(p, d.cfg.ViewExt)
}

// snapshot fingerprints the files that can change the app, by their path
// relative to the root: every file except generated code, build output and
// dependencies.
func (d *devServer) snapshot() map[string]string {
	files := map[string]string{}
	_ = filepath.WalkDir(d.cfg.Root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(d.cfg.Root, p)
		rel = filepath.ToSlash(rel)
		if e.IsDir() {
			switch rel {
			case ".wove", ".git", "node_modules", "internal/wovegen":
				return filepath.SkipDir
			}
			return nil
		}
		if info, err := e.Info(); err == nil {
			files[rel] = fmt.Sprintf("%d %d", info.Size(), info.ModTime().UnixNano())
		}
		return nil
	})
	return files
}

// rebuild regenerates the code, builds the app and restarts it. If anything
// fails, the old app is stopped and the error is shown instead. When only
// view files changed, the code generator skips type-checking (decision 0055).
func (d *devServer) rebuild(ctx context.Context, viewsOnly bool) {
	defer d.readyOne.Do(func() { close(d.ready) })
	defer d.notify()
	start := time.Now()
	err := d.build(ctx, viewsOnly)
	d.stop()
	if err == nil {
		err = d.start(ctx)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil {
		d.proxy, d.buildErr = nil, err.Error()
		d.logf("%v", err)
		return
	}
	d.buildErr = ""
	d.logf("ready in %s", time.Since(start).Round(time.Millisecond))
}

func (d *devServer) build(ctx context.Context, viewsOnly bool) error {
	var files []codegen.File
	var err error
	if viewsOnly {
		files, err = d.gen.Views()
	} else {
		files, err = d.gen.Generate(codegen.Config{Root: d.cfg.Root, ViewExt: d.cfg.ViewExt})
	}
	if err == nil {
		err = codegen.Write(d.cfg.Root, files)
	}
	if err != nil {
		return fmt.Errorf("generating code:\n%w", err)
	}
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "go", "build", "-o", d.binary, ".")
	cmd.Dir = d.cfg.Root
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go build:\n%s", strings.TrimSpace(out.String()))
	}
	return nil
}

func (d *devServer) start(ctx context.Context) error {
	port, err := freePort()
	if err != nil {
		return err
	}
	cmd := exec.Command(d.binary)
	cmd.Dir = d.cfg.Root
	cmd.Env = append(os.Environ(), "PORT="+strconv.Itoa(port), "WOVE_DEV=true")
	cmd.Stdout, cmd.Stderr = d.cfg.Log, d.cfg.Log
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting the app: %w", err)
	}
	c := &child{cmd: cmd, done: make(chan struct{})}
	go func() { c.err = cmd.Wait(); close(c.done) }()
	addr := "127.0.0.1:" + strconv.Itoa(port)
	deadline := time.Now().Add(15 * time.Second)
	for {
		if c, err := net.DialTimeout("tcp", addr, 100*time.Millisecond); err == nil {
			c.Close()
			break
		}
		select {
		case <-c.done:
			return fmt.Errorf("the app stopped before it listened on PORT=%d: %v", port, c.err)
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			return fmt.Errorf("the app didn't listen on PORT=%d within 15 s", port)
		}
	}
	target := &url.URL{Scheme: "http", Host: addr}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = injectReload
	d.mu.Lock()
	d.child, d.proxy = c, proxy
	d.mu.Unlock()
	go func() {
		<-c.done
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.child == c {
			d.child, d.proxy, d.buildErr = nil, nil, "the app stopped; save a file to rebuild it"
		}
	}()
	return nil
}

// child is the running app.
type child struct {
	cmd  *exec.Cmd
	done chan struct{} // closed once it has exited; err is then set
	err  error
}

// stop ends the running app, if any: politely first, then by force.
func (d *devServer) stop() {
	d.mu.Lock()
	c := d.child
	d.child, d.proxy = nil, nil
	d.mu.Unlock()
	if c == nil {
		return
	}
	_ = c.cmd.Process.Signal(os.Interrupt)
	select {
	case <-c.done:
	case <-time.After(3 * time.Second):
		_ = c.cmd.Process.Kill()
		<-c.done
	}
}

// injectReload adds the reload script to HTML pages.
func injectReload(res *http.Response) error {
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") || res.Header.Get("Content-Encoding") != "" {
		return nil
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		return err
	}
	if i := bytes.LastIndex(body, []byte("</body>")); i >= 0 {
		body = append(body[:i], append([]byte(reloadScript), body[i:]...)...)
	} else {
		body = append(body, reloadScript...)
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
	res.ContentLength = int64(len(body))
	res.Header.Set("Content-Length", strconv.Itoa(len(body)))
	return nil
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}
