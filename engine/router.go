package engine

import (
	"fmt"
	"strings"
)

// segment is one part of a route pattern in Nuxt syntax: a static name, a
// parameter "[code]" or a catch-all "[...slug]".
type segmentKind int

const (
	static segmentKind = iota
	param
	catchAll
)

type segment struct {
	kind segmentKind
	text string // the static text, or the parameter's name
}

// parsePattern splits a route pattern such as "/countries/[code]" into its
// segments and checks its syntax.
func parsePattern(pattern string) ([]segment, error) {
	if !strings.HasPrefix(pattern, "/") {
		return nil, fmt.Errorf("route %q must start with /", pattern)
	}
	if pattern == "/" {
		return nil, nil
	}
	if strings.HasSuffix(pattern, "/") {
		return nil, fmt.Errorf("route %q must not end with /", pattern)
	}
	parts := strings.Split(pattern[1:], "/")
	segments := make([]segment, 0, len(parts))
	names := map[string]bool{}
	for i, part := range parts {
		switch {
		case part == "":
			return nil, fmt.Errorf("route %q has an empty segment", pattern)
		case strings.HasPrefix(part, "[...") && strings.HasSuffix(part, "]"):
			name := part[4 : len(part)-1]
			if i != len(parts)-1 {
				return nil, fmt.Errorf("route %q: the catch-all %s must be the last segment", pattern, part)
			}
			if err := checkParamName(pattern, name, names); err != nil {
				return nil, err
			}
			segments = append(segments, segment{kind: catchAll, text: name})
		case strings.HasPrefix(part, "[") && strings.HasSuffix(part, "]"):
			name := part[1 : len(part)-1]
			if err := checkParamName(pattern, name, names); err != nil {
				return nil, err
			}
			segments = append(segments, segment{kind: param, text: name})
		case strings.ContainsAny(part, "[]"):
			return nil, fmt.Errorf("route %q: a segment is either a name or a whole [parameter], not %q", pattern, part)
		default:
			segments = append(segments, segment{kind: static, text: part})
		}
	}
	return segments, nil
}

func checkParamName(pattern, name string, seen map[string]bool) error {
	if name == "" || strings.ContainsAny(name, "[]./") {
		return fmt.Errorf("route %q has an invalid parameter name %q", pattern, name)
	}
	if seen[name] {
		return fmt.Errorf("route %q uses the parameter %q twice", pattern, name)
	}
	seen[name] = true
	return nil
}

// node is a node of the router's tree, one per path segment.
type node struct {
	statics  map[string]*node
	param    *node
	catchAll *node
	name     string // the parameter's name, for param and catch-all nodes
	value    *route
}

// router matches request paths against route patterns. Static segments beat
// parameters, and parameters beat catch-alls. Routes without parameters are
// also kept in a map, so matching them doesn't allocate.
type router struct {
	exact map[string]*route
	root  node
}

func newRouter() *router {
	return &router{exact: map[string]*route{}}
}

// add adds a route. It fails for a pattern that's already taken, or one that
// clashes with another, such as /a/[x] next to /a/[y].
func (rt *router) add(pattern string, value *route) error {
	segments, err := parsePattern(pattern)
	if err != nil {
		return err
	}
	n := &rt.root
	for _, s := range segments {
		switch s.kind {
		case static:
			if n.statics == nil {
				n.statics = map[string]*node{}
			}
			child, ok := n.statics[s.text]
			if !ok {
				child = &node{}
				n.statics[s.text] = child
			}
			n = child
		case param:
			if n.param == nil {
				n.param = &node{name: s.text}
			} else if n.param.name != s.text {
				return fmt.Errorf("route %q clashes with another route: [%s] and [%s] in the same place", pattern, s.text, n.param.name)
			}
			n = n.param
		case catchAll:
			if n.catchAll == nil {
				n.catchAll = &node{name: s.text}
			} else if n.catchAll.name != s.text {
				return fmt.Errorf("route %q clashes with another route: [...%s] and [...%s] in the same place", pattern, s.text, n.catchAll.name)
			}
			n = n.catchAll
		}
	}
	if n.value != nil {
		return fmt.Errorf("two routes for %q", pattern)
	}
	n.value = value
	if !hasParams(segments) {
		rt.exact[pattern] = value
	}
	return nil
}

func hasParams(segments []segment) bool {
	for _, s := range segments {
		if s.kind != static {
			return true
		}
	}
	return false
}

// match finds the route for a request path, and its parameters.
func (rt *router) match(path string) (*route, map[string]string, bool) {
	if len(path) > 1 && path[len(path)-1] == '/' {
		path = path[:len(path)-1]
	}
	if v, ok := rt.exact[path]; ok {
		return v, nil, true
	}
	if path == "" || path[0] != '/' {
		return nil, nil, false
	}
	var params map[string]string
	v := rt.root.match(path[1:], &params)
	return v, params, v != nil
}

// match matches the rest of a path, after the leading slash, against the
// subtree at n.
func (n *node) match(rest string, params *map[string]string) *route {
	if rest == "" {
		if n.value != nil {
			return n.value
		}
		// A catch-all also matches no segments at all: /about/[...slug] matches /about.
		if n.catchAll != nil && n.catchAll.value != nil {
			setParam(params, n.catchAll.name, "")
			return n.catchAll.value
		}
		return nil
	}
	part, tail, hasTail := strings.Cut(rest, "/")
	if part == "" {
		return nil // an empty segment, as in /a//b
	}
	if child, ok := n.statics[part]; ok {
		if v := child.next(tail, hasTail, params); v != nil {
			return v
		}
	}
	if n.param != nil {
		if v := n.param.next(tail, hasTail, params); v != nil {
			setParam(params, n.param.name, part)
			return v
		}
	}
	if n.catchAll != nil && n.catchAll.value != nil {
		setParam(params, n.catchAll.name, rest)
		return n.catchAll.value
	}
	return nil
}

func (n *node) next(tail string, hasTail bool, params *map[string]string) *route {
	if !hasTail {
		return n.match("", params)
	}
	if tail == "" {
		return nil
	}
	return n.match(tail, params)
}

func setParam(params *map[string]string, name, value string) {
	if *params == nil {
		*params = map[string]string{}
	}
	(*params)[name] = value
}
