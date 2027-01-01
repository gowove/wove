package engine

import (
	"io/fs"
	"net/http"
	"strings"
)

// publicFiles answers GET and HEAD requests for files in fsys, and passes
// everything else on. Folders are never listed.
func publicFiles(fsys fs.FS, next http.Handler) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" || !fs.ValidPath(name) {
			next.ServeHTTP(w, r)
			return
		}
		if info, err := fs.Stat(fsys, name); err != nil || info.IsDir() {
			next.ServeHTTP(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})
}
