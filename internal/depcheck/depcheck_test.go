// Package depcheck enforces the dependency rules between Wove's layers
// (architecture/overview.md in gowove/framework-design, decisions 0004 and 0033):
//
//   - the contract depends on the standard library only;
//   - the engine depends on the contract only;
//   - each adapter depends on the contract only, never on the engine or on
//     another adapter.
//
// It runs as an ordinary test, so `go test ./...` fails when a rule is broken.
package depcheck

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

const module = "github.com/gowove/wove"

type pkg struct {
	ImportPath string
	Deps       []string
	Standard   bool
}

// layer names the layer a package of this module belongs to, or "" for none.
func layer(importPath string) string {
	rest, ok := strings.CutPrefix(importPath, module+"/")
	if !ok {
		return ""
	}
	switch {
	case rest == "contract" || strings.HasPrefix(rest, "contract/"):
		return "contract"
	case rest == "engine" || strings.HasPrefix(rest, "engine/"):
		return "engine"
	case strings.HasPrefix(rest, "adapter/"):
		// Each adapter is its own layer: adapter/tmpl, adapter/vue, ...
		name, _, _ := strings.Cut(strings.TrimPrefix(rest, "adapter/"), "/")
		return "adapter/" + name
	}
	return ""
}

// allowed reports whether a package in layer from may depend on dep.
func allowed(from string, dep pkg) bool {
	if dep.Standard {
		return true
	}
	to := layer(dep.ImportPath)
	switch {
	case from == "contract":
		return to == "contract"
	case from == "engine":
		return to == "engine" || to == "contract"
	case strings.HasPrefix(from, "adapter/"):
		return to == from || to == "contract"
	}
	return true
}

func listPackages(t *testing.T) []pkg {
	t.Helper()
	cmd := exec.Command("go", "list", "-deps", "-json", module+"/...")
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	var pkgs []pkg
	dec := json.NewDecoder(&out)
	for dec.More() {
		var p pkg
		if err := dec.Decode(&p); err != nil {
			t.Fatalf("decoding go list output: %v", err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

func TestDependencyRules(t *testing.T) {
	pkgs := listPackages(t)
	byPath := make(map[string]pkg, len(pkgs))
	for _, p := range pkgs {
		byPath[p.ImportPath] = p
	}
	for _, p := range pkgs {
		from := layer(p.ImportPath)
		if from == "" {
			continue
		}
		for _, d := range p.Deps {
			dep, ok := byPath[d]
			if !ok {
				dep = pkg{ImportPath: d}
			}
			if !allowed(from, dep) {
				t.Errorf("%s (%s) must not depend on %s", p.ImportPath, from, d)
			}
		}
	}
}

func TestLayer(t *testing.T) {
	tests := map[string]string{
		module + "/contract":           "contract",
		module + "/contract/conform":   "contract",
		module + "/engine":             "engine",
		module + "/adapter/tmpl":       "adapter/tmpl",
		module + "/adapter/tmpl/inner": "adapter/tmpl",
		module + "/internal/depcheck":  "",
		"net/http":                     "",
	}
	for path, want := range tests {
		if got := layer(path); got != want {
			t.Errorf("layer(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestAllowed(t *testing.T) {
	std := pkg{ImportPath: "net/http", Standard: true}
	contract := pkg{ImportPath: module + "/contract"}
	engine := pkg{ImportPath: module + "/engine"}
	tmpl := pkg{ImportPath: module + "/adapter/tmpl"}
	vue := pkg{ImportPath: module + "/adapter/vue"}
	outside := pkg{ImportPath: "example.com/other"}
	tests := []struct {
		from string
		dep  pkg
		want bool
	}{
		{"contract", std, true},
		{"contract", engine, false},
		{"contract", outside, false},
		{"engine", contract, true},
		{"engine", tmpl, false},
		{"engine", outside, false},
		{"adapter/tmpl", contract, true},
		{"adapter/tmpl", engine, false},
		{"adapter/tmpl", vue, false},
		{"adapter/tmpl", tmpl, true},
	}
	for _, tt := range tests {
		if got := allowed(tt.from, tt.dep); got != tt.want {
			t.Errorf("allowed(%q, %s) = %v, want %v", tt.from, tt.dep.ImportPath, got, tt.want)
		}
	}
}
