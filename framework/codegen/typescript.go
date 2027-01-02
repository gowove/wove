package codegen

import (
	"fmt"
	"go/types"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// tsTypes turns Go types into TypeScript, following encoding/json: what a
// loader's data looks like once it's sent to the browser.
type tsTypes struct {
	named  map[string]*types.Named // every named struct type used, by its full Go name
	errs   []error
	active map[types.Type]bool // guards against types that contain themselves
}

func newTSTypes() *tsTypes {
	return &tsTypes{named: map[string]*types.Named{}, active: map[types.Type]bool{}}
}

// placeholder stands for a named struct type until every name is known.
func placeholder(key string) string { return "\x00" + key + "\x00" }

var placeholderRE = regexp.MustCompile("\x00([^\x00]*)\x00")

func (g *tsTypes) fail(where, format string, args ...any) string {
	g.errs = append(g.errs, fmt.Errorf("%s: %s", where, fmt.Sprintf(format, args...)))
	return "unknown"
}

func hasMethod(t types.Type, name string) bool {
	obj, _, _ := types.LookupFieldOrMethod(types.NewPointer(t), true, nil, name)
	_, ok := obj.(*types.Func)
	return ok
}

func group(s string) string {
	if strings.Contains(s, " ") {
		return "(" + s + ")"
	}
	return s
}

// expr is the TypeScript for t.
func (g *tsTypes) expr(t types.Type, where string) string {
	if g.active[t] {
		return "unknown"
	}
	switch t := types.Unalias(t).(type) {
	case *types.Named:
		obj := t.Obj()
		if obj.Pkg() != nil && obj.Pkg().Path() == "time" && obj.Name() == "Time" {
			return "string"
		}
		if obj.Pkg() != nil && obj.Pkg().Path() == "encoding/json" && obj.Name() == "RawMessage" {
			return "unknown"
		}
		if hasMethod(t, "MarshalJSON") {
			return "unknown"
		}
		if hasMethod(t, "MarshalText") {
			return "string"
		}
		if _, ok := t.Underlying().(*types.Struct); ok {
			key := types.TypeString(t, nil)
			g.named[key] = t
			return placeholder(key)
		}
		g.active[t] = true
		defer delete(g.active, t)
		return g.expr(t.Underlying(), where)
	case *types.Basic:
		switch {
		case t.Info()&types.IsBoolean != 0:
			return "boolean"
		case t.Info()&types.IsString != 0:
			return "string"
		case t.Info()&(types.IsInteger|types.IsFloat) != 0:
			return "number"
		}
		return g.fail(where, "%s can't be sent as JSON", t)
	case *types.Pointer:
		return g.expr(t.Elem(), where) + " | null"
	case *types.Slice:
		if b, ok := types.Unalias(t.Elem()).(*types.Basic); ok && b.Kind() == types.Uint8 {
			return "string" // base64, as encoding/json sends []byte
		}
		return group(g.expr(t.Elem(), where)) + "[] | null"
	case *types.Array:
		return group(g.expr(t.Elem(), where)) + "[]"
	case *types.Map:
		k := types.Unalias(t.Key())
		if b, ok := k.Underlying().(*types.Basic); !ok || b.Info()&(types.IsString|types.IsInteger) == 0 {
			if !hasMethod(k, "MarshalText") {
				return g.fail(where, "a map with %s keys can't be sent as JSON", t.Key())
			}
		}
		return "Record<string, " + g.expr(t.Elem(), where) + "> | null"
	case *types.Struct:
		return g.object(t, where, "")
	case *types.Interface:
		return "unknown"
	}
	return g.fail(where, "%s can't be sent as JSON", t)
}

var identRE = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

func tsKey(s string) string {
	if identRE.MatchString(s) {
		return s
	}
	return strconv.Quote(s)
}

type tsField struct {
	name, typ string
	optional  bool
}

// fields lists the JSON fields of a struct, with embedded structs' fields
// promoted, as encoding/json does. Outer fields win over promoted ones.
func (g *tsTypes) fields(st *types.Struct, where string) []tsField {
	var out, promoted []tsField
	for i := range st.NumFields() {
		f := st.Field(i)
		tag, opts, _ := strings.Cut(reflect.StructTag(st.Tag(i)).Get("json"), ",")
		if tag == "-" && opts == "" {
			continue
		}
		if f.Embedded() && tag == "" {
			et := types.Unalias(f.Type())
			if p, ok := et.(*types.Pointer); ok {
				et = types.Unalias(p.Elem())
			}
			if inner, ok := et.Underlying().(*types.Struct); ok && !hasMethod(et, "MarshalJSON") {
				promoted = append(promoted, g.fields(inner, where)...)
				continue
			}
		}
		if !f.Exported() {
			continue
		}
		name := tag
		if name == "" {
			name = f.Name()
		}
		typ := g.expr(f.Type(), where+"."+f.Name())
		hasOpt := func(o string) bool { return strings.Contains(","+opts+",", ","+o+",") }
		if hasOpt("string") {
			if _, ok := types.Unalias(f.Type()).Underlying().(*types.Basic); ok {
				typ = "string"
			}
		}
		out = append(out, tsField{name: name, typ: typ, optional: hasOpt("omitempty") || hasOpt("omitzero")})
	}
	seen := map[string]bool{}
	for _, f := range out {
		seen[f.name] = true
	}
	for _, f := range promoted {
		if !seen[f.name] {
			seen[f.name] = true
			out = append(out, f)
		}
	}
	return out
}

func (g *tsTypes) object(st *types.Struct, where, indent string) string {
	return render(g.fields(st, where), indent)
}

// input is the TypeScript for an API route's input, split as the engine fills
// it: fields tagged `path` come from the route's parameters, fields tagged
// `query` from the query string, and, for methods with a body, the other
// fields from the JSON body.
func (g *tsTypes) input(t types.Type, method, where string) string {
	hasBody := method != "GET" && method != "HEAD"
	st, ok := types.Unalias(t).Underlying().(*types.Struct)
	if !ok {
		if hasBody {
			return "{\n  body: " + g.expr(t, where) + "\n}"
		}
		return "{}"
	}
	var params, query []tsField
	var rest []*types.Var
	var tags []string
	for i := range st.NumFields() {
		f := st.Field(i)
		tag := reflect.StructTag(st.Tag(i))
		switch {
		case !f.Exported():
		case tag.Get("path") != "":
			params = append(params, tsField{name: tag.Get("path"), typ: g.expr(f.Type(), where+"."+f.Name())})
		case tag.Get("query") != "":
			query = append(query, tsField{name: tag.Get("query"), typ: g.expr(f.Type(), where+"."+f.Name()), optional: true})
		default:
			rest = append(rest, f)
			tags = append(tags, st.Tag(i))
		}
	}
	var parts []tsField
	if len(params) > 0 {
		parts = append(parts, tsField{name: "params", typ: render(params, "")})
	}
	if len(query) > 0 {
		parts = append(parts, tsField{name: "query", typ: render(query, "")})
	}
	if hasBody && len(rest) > 0 {
		parts = append(parts, tsField{name: "body", typ: g.object(types.NewStruct(rest, tags), where, "")})
	}
	return render(parts, "")
}

// form is the TypeScript for an action's form fields, named as the engine
// reads them: by `form` tag, else `json` tag, else the Go name. Fields from
// the path or query string aren't part of the form.
func (g *tsTypes) form(t types.Type, where string) []tsField {
	st, ok := types.Unalias(t).Underlying().(*types.Struct)
	if !ok {
		return nil
	}
	var out []tsField
	for i := range st.NumFields() {
		f := st.Field(i)
		tag := reflect.StructTag(st.Tag(i))
		if !f.Exported() || tag.Get("path") != "" || tag.Get("query") != "" {
			continue
		}
		name := tag.Get("form")
		if name == "" {
			name, _, _ = strings.Cut(tag.Get("json"), ",")
		}
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name()
		}
		out = append(out, tsField{name: name, typ: g.expr(f.Type(), where+"."+f.Name())})
	}
	return out
}

// render writes fields as a TypeScript object type.
func render(fields []tsField, indent string) string {
	if len(fields) == 0 {
		return "{}"
	}
	var b strings.Builder
	b.WriteString("{\n")
	for _, f := range fields {
		opt := ""
		if f.optional {
			opt = "?"
		}
		fmt.Fprintf(&b, "%s  %s%s: %s\n", indent, tsKey(f.name), opt, strings.ReplaceAll(f.typ, "\n", "\n"+indent+"  "))
	}
	b.WriteString(indent + "}")
	return b.String()
}

// reserved are the names the generated file defines itself.
var reserved = map[string]bool{"LoaderError": true, "Result": true, "PageLoaders": true, "LayoutLoaders": true, "APIRoutes": true, "PublicConfig": true, "PageActions": true}

var nonIdent = regexp.MustCompile(`[^A-Za-z0-9_]+`)

// interfaces renders every named struct type used, and names them: a type's
// own name, or its package's name and its own when two types share a name.
func (g *tsTypes) interfaces() (string, map[string]string) {
	rendered := map[string]string{}
	for {
		var todo []string
		for key := range g.named {
			if _, done := rendered[key]; !done {
				todo = append(todo, key)
			}
		}
		if len(todo) == 0 {
			break
		}
		sort.Strings(todo)
		for _, key := range todo {
			n := g.named[key]
			rendered[key] = g.object(n.Underlying().(*types.Struct), n.Obj().Name(), "")
		}
	}
	keys := make([]string, 0, len(rendered))
	for k := range rendered {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	base := func(n *types.Named) string {
		name := n.Obj().Name()
		if args := n.TypeArgs(); args != nil {
			for i := range args.Len() {
				name += nonIdent.ReplaceAllString(exportName(types.TypeString(args.At(i), func(p *types.Package) string { return "" })), "")
			}
		}
		return name
	}
	count := map[string]int{}
	for _, k := range keys {
		count[base(g.named[k])]++
	}
	names := map[string]string{}
	used := map[string]bool{}
	for _, k := range keys {
		n := g.named[k]
		name := base(n)
		if count[name] > 1 || reserved[name] {
			if n.Obj().Pkg() != nil {
				name = exportName(n.Obj().Pkg().Name()) + name
			}
		}
		for i := 2; used[name] || reserved[name]; i++ {
			name = fmt.Sprintf("%s%d", base(n), i)
		}
		used[name] = true
		names[k] = name
	}
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "\nexport interface %s %s\n", names[k], rendered[k])
	}
	return b.String(), names
}

func exportName(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// resolve swaps each placeholder for its type's name.
func resolve(s string, names map[string]string) string {
	return placeholderRE.ReplaceAllStringFunc(s, func(m string) string { return names[m[1:len(m)-1]] })
}
