package benchproject

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	if err := Write(dir, "/wove", 25); err != nil {
		t.Fatal(err)
	}
	views := 0
	filepath.Walk(filepath.Join(dir, "app", "pages"), func(p string, info os.FileInfo, err error) error {
		if strings.HasSuffix(p, ".html") {
			views++
		}
		return err
	})
	// 25 pages round up to 3 sections of ten, plus the home page.
	if views != 31 || len(Routes(25)) != 31 {
		t.Errorf("%d views and %d routes, want 31", views, len(Routes(25)))
	}
	if err := Write("/dev/null/x", "/wove", 1); err == nil {
		t.Error("writing where it can't must fail")
	}
}
