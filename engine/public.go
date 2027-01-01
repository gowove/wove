package engine

import (
	"io"
	"io/fs"
	"net/http"
	"strings"
)

// publicFiles answers GET and HEAD requests for files in fsys, and passes
// everything else on. A path ending in "/" is answered with that folder's
// index.html, if it has one; folders are never listed.
func publicFiles(fsys fs.FS, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" || strings.HasSuffix(name, "/") {
			name += "index.html"
		}
		if !fs.ValidPath(name) || !serveFile(w, r, fsys, name) {
			next.ServeHTTP(w, r)
		}
	})
}

// serveFile serves one file, with its modification time, ranges and
// conditional requests when the file system allows it. It reports whether the
// file exists.
func serveFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) bool {
	f, err := fsys.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return false
	}
	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, r, info.Name(), info.ModTime(), rs)
		return true
	}
	// Without seeking, serve it whole; the content type comes from the name.
	data, err := io.ReadAll(f)
	if err != nil {
		return false
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), strings.NewReader(string(data)))
	return true
}
