// Package codegen is Wove's code generator (decision 0003). It reads an app's
// folders and its Go source statically, with go/packages and go/types, without
// running it (decision 0031), and writes:
//
//   - internal/wovegen/wovegen.go: a Register function that registers every
//     page and layout with the engine;
//   - .wove/types/pages.d.ts: a TypeScript type for every page's loaders.
//
// Neither is committed; `wove prepare` regenerates them (decision 0043).
package codegen

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// view is one view file under app/pages or app/layouts.
type view struct {
	path  string // relative to its folder, without the extension: "countries/[code]"
	route string // the route pattern, for pages: "/countries/[code]"
}

// scanViews lists the view files with the given extension under dir.
func scanViews(dir, ext string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ext) {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		out = append(out, strings.TrimSuffix(filepath.ToSlash(rel), ext))
		return nil
	})
	if os.IsNotExist(err) {
		return nil, nil
	}
	sort.Strings(out)
	return out, err
}

// routeFor turns a view path into its route, as in Nuxt: "index" is its
// folder, and everything else keeps its name, brackets included.
func routeFor(viewPath string) string {
	segments := strings.Split(viewPath, "/")
	if segments[len(segments)-1] == "index" {
		segments = segments[:len(segments)-1]
	}
	return "/" + strings.Join(segments, "/")
}

// pageViews scans app/pages and checks that no two views give one route.
func pageViews(root, ext string) ([]view, error) {
	paths, err := scanViews(filepath.Join(root, "app", "pages"), ext)
	if err != nil {
		return nil, err
	}
	byRoute := map[string]string{}
	var views []view
	for _, p := range paths {
		r := routeFor(p)
		if other, dup := byRoute[r]; dup {
			return nil, fmt.Errorf("app/pages/%s%s and app/pages/%s%s both give the route %s", other, ext, p, ext, r)
		}
		byRoute[r] = p
		views = append(views, view{path: p, route: r})
	}
	sort.Slice(views, func(i, j int) bool { return views[i].route < views[j].route })
	return views, nil
}

// declarationFolder is where a view's declaration must live (decision 0022):
// the nearest folder, starting with the view's own, whose path contains no
// brackets. It's relative to the pages folder, "" for the folder itself.
func declarationFolder(viewPath string) string {
	dir := path.Dir(viewPath)
	if dir == "." {
		return ""
	}
	segments := strings.Split(dir, "/")
	for i, s := range segments {
		if strings.ContainsAny(s, "[]") {
			return strings.Join(segments[:i], "/")
		}
	}
	return dir
}
