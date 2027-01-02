package engine

import (
	"github.com/gowove/wove/internal/benchproject"
	"strings"
	"testing"
)

func testRouter(t testing.TB, patterns ...string) *router {
	t.Helper()
	rt := newRouter()
	for _, p := range patterns {
		if err := rt.add(p, &route{pattern: p}); err != nil {
			t.Fatalf("add %q: %v", p, err)
		}
	}
	return rt
}

func TestRouterMatch(t *testing.T) {
	rt := testRouter(t,
		"/",
		"/countries",
		"/countries/new",
		"/countries/[code]",
		"/countries/[code]/cities",
		"/countries/[...rest]",
		"/regions/[region]",
		"/about/[...slug]",
		"/docs/[section]/[page]",
	)
	tests := []struct {
		path    string
		pattern string
		params  map[string]string
	}{
		{"/", "/", nil},
		{"/countries", "/countries", nil},
		{"/countries/", "/countries", nil},
		{"/countries/new", "/countries/new", nil},
		{"/countries/swe", "/countries/[code]", map[string]string{"code": "swe"}},
		{"/countries/swe/cities", "/countries/[code]/cities", map[string]string{"code": "swe"}},
		{"/countries/swe/towns", "/countries/[...rest]", map[string]string{"rest": "swe/towns"}},
		{"/countries/a/b/c", "/countries/[...rest]", map[string]string{"rest": "a/b/c"}},
		{"/regions/europe", "/regions/[region]", map[string]string{"region": "europe"}},
		{"/about", "/about/[...slug]", map[string]string{"slug": ""}},
		{"/about/data/sources", "/about/[...slug]", map[string]string{"slug": "data/sources"}},
		{"/docs/intro/start", "/docs/[section]/[page]", map[string]string{"section": "intro", "page": "start"}},
	}
	for _, tt := range tests {
		r, params, ok := rt.match(tt.path)
		if !ok {
			t.Errorf("%s: no match, want %s", tt.path, tt.pattern)
			continue
		}
		if r.pattern != tt.pattern {
			t.Errorf("%s: matched %s, want %s", tt.path, r.pattern, tt.pattern)
		}
		if len(params) != len(tt.params) {
			t.Errorf("%s: params %v, want %v", tt.path, params, tt.params)
		}
		for k, v := range tt.params {
			if params[k] != v {
				t.Errorf("%s: param %s = %q, want %q", tt.path, k, params[k], v)
			}
		}
	}
	for _, path := range []string{"/regions", "/regions/europe/x", "/docs/intro", "/nope", "", "countries", "/countries//swe", "/docs//x"} {
		if r, _, ok := rt.match(path); ok {
			t.Errorf("%q matched %s, want no match", path, r.pattern)
		}
	}
}

func TestRouterRejectsBadPatterns(t *testing.T) {
	for _, pattern := range []string{
		"countries", "/countries/", "/a//b", "/[...rest]/more", "/[]", "/[a]/[a]",
		"/x[code]", "/[a.b]", "/[...]",
	} {
		if _, err := parsePattern(pattern); err == nil {
			t.Errorf("parsePattern(%q) accepted a bad pattern", pattern)
		}
	}
}

func TestRouterRejectsClashes(t *testing.T) {
	for _, pair := range [][2]string{
		{"/a/[x]", "/a/[y]"},
		{"/a/[...x]", "/a/[...y]"},
		{"/a/b", "/a/b"},
		{"/a/[x]", "/a/[x]"},
	} {
		rt := testRouter(t, pair[0])
		if err := rt.add(pair[1], &route{}); err == nil {
			t.Errorf("adding %s next to %s should fail", pair[1], pair[0])
		}
	}
}

// Matching a static route must take under 1 µs with no allocations
// (testing.md's performance budget).
func TestStaticMatchDoesNotAllocate(t *testing.T) {
	rt := testRouter(t, "/", "/countries", "/countries/[code]", "/about/[...slug]")
	allocs := testing.AllocsPerRun(1000, func() {
		if _, _, ok := rt.match("/countries"); !ok {
			t.Fatal("no match")
		}
	})
	if allocs != 0 {
		t.Fatalf("matching a static route allocates %v times, want 0", allocs)
	}
}

// The time budget: under 1 µs for a static route (testing.md). The measurement
// is around 15 ns, so a noisy runner can't fail it by accident. It's skipped
// under the race detector, which slows matching down a hundredfold; CI's bench
// job runs it without.
func TestStaticMatchIsUnderOneMicrosecond(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("benchmark-based budget check; not meaningful under the race detector")
	}
	result := testing.Benchmark(BenchmarkMatchStatic)
	if ns := result.NsPerOp(); ns >= 1000 {
		t.Fatalf("matching a static route takes %d ns, over the 1 µs budget", ns)
	}
}

// TestMatchAtScaleIsUnderOneMicrosecond checks the same budget with the
// routes of the 1,000-page benchmark project (testing.md).
func TestMatchAtScaleIsUnderOneMicrosecond(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("benchmark-based budget check; not meaningful under the race detector")
	}
	for name, bench := range map[string]func(*testing.B){"static": BenchmarkMatchStatic1000, "dynamic": BenchmarkMatchDynamic1000} {
		if ns := testing.Benchmark(bench).NsPerOp(); ns >= 1000 {
			t.Errorf("matching a %s route among 1,000 takes %d ns, over the 1 µs budget", name, ns)
		}
	}
}

func BenchmarkMatchStatic1000(b *testing.B) {
	rt := testRouter(b, benchproject.Routes(1000)...)
	b.ReportAllocs()
	for b.Loop() {
		rt.match("/s099/p7")
	}
}

func BenchmarkMatchDynamic1000(b *testing.B) {
	rt := testRouter(b, benchproject.Routes(1000)...)
	b.ReportAllocs()
	for b.Loop() {
		rt.match("/s099/item-42")
	}
}

func BenchmarkMatchStatic(b *testing.B) {
	rt := testRouter(b, "/", "/countries", "/countries/[code]", "/regions/[region]", "/about/[...slug]")
	b.ReportAllocs()
	for b.Loop() {
		rt.match("/countries")
	}
}

func BenchmarkMatchDynamic(b *testing.B) {
	rt := testRouter(b, "/", "/countries", "/countries/[code]", "/regions/[region]", "/about/[...slug]")
	b.ReportAllocs()
	for b.Loop() {
		rt.match("/countries/swe")
	}
}

func FuzzRouterMatch(f *testing.F) {
	for _, seed := range []string{"/", "/countries/swe", "/about/a/b", "//", "/countries//x", "/x/"} {
		f.Add(seed)
	}
	rt := testRouter(f, "/", "/countries", "/countries/new", "/countries/[code]", "/countries/[code]/cities", "/about/[...slug]")
	f.Fuzz(func(t *testing.T, path string) {
		r, params, ok := rt.match(path)
		if !ok {
			return
		}
		// Whatever matched, its parameters must come from the path.
		for name, value := range params {
			if value != "" && !strings.Contains(path, value) {
				t.Fatalf("%q matched %s with %s=%q, which isn't in the path", path, r.pattern, name, value)
			}
		}
		if strings.Contains(r.pattern, "[code]") && (params["code"] == "" || strings.Contains(params["code"], "/")) {
			t.Fatalf("%q: [code] = %q must be one non-empty segment", path, params["code"])
		}
	})
}

func FuzzParsePattern(f *testing.F) {
	for _, seed := range []string{"/", "/countries/[code]", "/about/[...slug]", "/[a]/[b]", "x", "/[...a]/b"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, pattern string) {
		segments, err := parsePattern(pattern)
		if err != nil {
			return
		}
		// A pattern that parses can be added to a router and matched.
		rt := newRouter()
		if err := rt.add(pattern, &route{pattern: pattern}); err != nil {
			t.Fatalf("parsed %q but can't add it: %v", pattern, err)
		}
		if !hasParams(segments) {
			if _, _, ok := rt.match(pattern); !ok {
				t.Fatalf("static pattern %q doesn't match itself", pattern)
			}
		}
	})
}
