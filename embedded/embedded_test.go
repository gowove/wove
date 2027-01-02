package embedded

import (
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"
)

var views = FS{
	"error.html":                  "<h1>{{.Message}}</h1>",
	"layouts/default.html":        "<main>{{.Content}}</main>",
	"pages/index.html":            "<h1>Home</h1>",
	"pages/countries/[code].html": "<h1>A country</h1>",
	"pages/countries/index.html":  "",
}

// TestFS runs the standard library's own checks for file systems.
func TestFS(t *testing.T) {
	if err := fstest.TestFS(views, "error.html", "layouts/default.html", "pages/index.html", "pages/countries/[code].html", "pages/countries/index.html"); err != nil {
		t.Fatal(err)
	}
}

func TestErrors(t *testing.T) {
	for _, name := range []string{"missing.html", "pages/missing", "/abs", "../up"} {
		if _, err := views.Open(name); err == nil {
			t.Errorf("Open(%q) must fail", name)
		}
		if _, err := views.ReadFile(name); err == nil {
			t.Errorf("ReadFile(%q) must fail", name)
		}
		if _, err := views.ReadDir(name); err == nil {
			t.Errorf("ReadDir(%q) must fail", name)
		}
		if _, err := views.Stat(name); err == nil {
			t.Errorf("Stat(%q) must fail", name)
		}
	}
	if _, err := views.ReadFile("pages"); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("reading a folder: %v", err)
	}
	d, _ := views.Open("pages")
	if _, err := d.Read(make([]byte, 1)); err == nil {
		t.Error("reading a folder as a file must fail")
	}
	if entries, err := (FS{}).ReadDir("."); err != nil || len(entries) != 0 {
		t.Errorf("an empty FS has an empty root: %v, %v", entries, err)
	}
	matches, err := fs.Glob(views, "pages/*/*.html")
	if err != nil || len(matches) != 2 {
		t.Errorf("Glob: %v, %v", matches, err)
	}
}
