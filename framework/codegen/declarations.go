package codegen

import (
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

const contractPath = "github.com/gowove/wove/contract"

// kind is what a declaration declares.
type kind string

const (
	pageKind   kind = "page"
	layoutKind kind = "layout"
	apiKind    kind = "API route"
)

var kinds = []kind{pageKind, layoutKind, apiKind}

// baseFor is the folder, relative to the app's root, that holds a kind's
// declarations.
func baseFor(k kind) string {
	switch k {
	case pageKind:
		return "app/pages"
	case layoutKind:
		return "app/layouts"
	}
	return "server/api"
}

// actionInfo is one page action (decision 0024).
type actionInfo struct {
	name string
	in   types.Type
}

// apiInfo is what an API route declaration says (decision 0056).
type apiInfo struct {
	method, path string
	in, out      types.Type // nil for a contract.Handler
}

type loaderInfo struct {
	name     string
	data     types.Type
	deferred bool
}

// declaration is a page or layout declaration read from the app's source.
type declaration struct {
	kind    kind
	pkgPath string
	folder  string // relative to app/pages or app/layouts; "" for the folder itself
	name    string // the variable's name
	view    string // relative to folder
	loaders []loaderInfo
	actions []actionInfo
	api     apiInfo
	where   string // file:line, relative to the app's root
}

func (d declaration) fullView() string { return path.Join(d.folder, d.view) }

// program is what the code generator reads from the app's Go code.
type program struct {
	decls  []declaration
	config *configInfo // nil without a config package
}

// loadProgram type-checks the packages under app/pages, app/layouts and
// server/api, and the config package, and reads their declarations, without
// running them (decision 0031).
func loadProgram(root string) (program, error) {
	var patterns []string
	for _, k := range kinds {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(baseFor(k)))); err == nil {
			patterns = append(patterns, "./"+baseFor(k)+"/...")
		}
	}
	if _, err := os.Stat(filepath.Join(root, "config")); err == nil {
		patterns = append(patterns, "./config")
	}
	if len(patterns) == 0 {
		return program{}, nil
	}
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo |
			// Type-check the dependencies from source rather than reading the
			// compiler's export data, whose format changes between Go releases.
			packages.NeedImports | packages.NeedDeps,
		Dir: root,
	}
	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		return program{}, fmt.Errorf("reading the app's Go code: %w", err)
	}
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].PkgPath < pkgs[j].PkgPath })
	var errs []error
	for _, p := range pkgs {
		for _, e := range p.Errors {
			errs = append(errs, errors.New(e.Error()))
		}
	}
	if len(errs) > 0 {
		return program{}, errors.Join(errs...)
	}
	var prog program
	for _, p := range pkgs {
		if len(p.GoFiles) == 0 {
			continue
		}
		dir := filepath.Dir(p.GoFiles[0])
		if dir == filepath.Join(root, "config") {
			c, cerrs := readConfig(p)
			prog.config = c
			errs = append(errs, cerrs...)
			continue
		}
		k, folder, ok := classify(root, dir)
		if !ok {
			continue
		}
		r := reader{root: root, pkg: p, kind: k, folder: folder}
		for _, f := range p.Syntax {
			r.file(f)
		}
		prog.decls = append(prog.decls, r.decls...)
		errs = append(errs, r.errs...)
	}
	return prog, errors.Join(errs...)
}

// classify says which views folder dir is in, and where in it.
func classify(root, dir string) (kind, string, bool) {
	for _, k := range kinds {
		rel, err := filepath.Rel(filepath.Join(root, filepath.FromSlash(baseFor(k))), dir)
		if err == nil && rel != ".." && !filepath.IsAbs(rel) && (len(rel) < 3 || rel[:3] != ".."+string(filepath.Separator)) {
			if rel == "." {
				rel = ""
			}
			return k, filepath.ToSlash(rel), true
		}
	}
	return "", "", false
}

type reader struct {
	root   string
	pkg    *packages.Package
	kind   kind
	folder string
	decls  []declaration
	errs   []error
}

func (r *reader) pos(p token.Pos) string {
	pos := r.pkg.Fset.Position(p)
	if rel, err := filepath.Rel(r.root, pos.Filename); err == nil {
		pos.Filename = filepath.ToSlash(rel)
	}
	return fmt.Sprintf("%s:%d", pos.Filename, pos.Line)
}

func (r *reader) fail(p token.Pos, format string, args ...any) {
	r.errs = append(r.errs, fmt.Errorf("%s: %s", r.pos(p), fmt.Sprintf(format, args...)))
}

func (r *reader) file(f *ast.File) {
	for _, d := range f.Decls {
		gen, ok := d.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				var value ast.Expr
				if i < len(vs.Values) {
					value = vs.Values[i]
				}
				r.variable(name, value)
			}
		}
	}
}

// contractKind says whether t is a declaration type from the contract.
func contractKind(t types.Type) (kind, bool) {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil || n.Obj().Pkg().Path() != contractPath {
		return "", false
	}
	switch n.Obj().Name() {
	case "Page":
		return pageKind, true
	case "Layout":
		return layoutKind, true
	case "API", "APIWith", "Handler":
		return apiKind, true
	}
	return "", false
}

func (r *reader) variable(name *ast.Ident, value ast.Expr) {
	obj := r.pkg.TypesInfo.Defs[name]
	if obj == nil {
		return
	}
	k, ok := contractKind(obj.Type())
	if !ok {
		return
	}
	if k != r.kind {
		r.fail(name.Pos(), "%s is a%s %s declaration, but it's in %s", name.Name, article(k), k, baseFor(r.kind))
		return
	}
	if !name.IsExported() {
		r.fail(name.Pos(), "%s must be exported, so the generated code can register it", name.Name)
		return
	}
	var lit *ast.CompositeLit
	if value != nil {
		lit, _ = ast.Unparen(value).(*ast.CompositeLit)
	}
	if lit == nil {
		r.fail(name.Pos(), "%s must be a plain value, written as a contract.%s{...} literal (decision 0031)", name.Name, typeName(k))
		return
	}
	if k == apiKind {
		r.apiRoute(name, obj.Type(), lit)
		return
	}
	d := declaration{kind: k, pkgPath: r.pkg.PkgPath, folder: r.folder, name: name.Name, where: r.pos(name.Pos())}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			r.fail(elt.Pos(), "%s: name each field, as in View: \"index\"", name.Name)
			return
		}
		switch kv.Key.(*ast.Ident).Name {
		case "View":
			s, ok := r.stringConstant(kv.Value)
			if !ok {
				r.fail(kv.Value.Pos(), "%s: View must be a string constant (decision 0031)", name.Name)
				return
			}
			d.view = s
		case "Path":
			r.fail(kv.Value.Pos(), "%s: Path is for adapters whose views are written in Go code, which don't exist yet; use View", name.Name)
			return
		case "Loaders":
			loaders, ok := r.loaders(name.Name, kv.Value)
			if !ok {
				return
			}
			d.loaders = loaders
		case "Actions":
			actions, ok := r.actions(name.Name, kv.Value)
			if !ok {
				return
			}
			d.actions = actions
		}
	}
	if d.view == "" {
		r.fail(name.Pos(), "%s: View is missing; it names the view file, relative to this folder", name.Name)
		return
	}
	r.decls = append(r.decls, d)
}

func typeName(k kind) string {
	switch k {
	case pageKind:
		return "Page"
	case layoutKind:
		return "Layout"
	}
	return "API"
}

func article(k kind) string {
	if k == apiKind {
		return "n"
	}
	return ""
}

// apiRoute reads an API route declaration (decision 0056).
func (r *reader) apiRoute(name *ast.Ident, t types.Type, lit *ast.CompositeLit) {
	d := declaration{kind: apiKind, pkgPath: r.pkg.PkgPath, folder: r.folder, name: name.Name, where: r.pos(name.Pos())}
	if args := types.Unalias(t).(*types.Named).TypeArgs(); args != nil {
		d.api.in, d.api.out = args.At(args.Len()-2), args.At(args.Len()-1)
	}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			r.fail(elt.Pos(), "%s: name each field, as in Method: http.MethodGet", name.Name)
			return
		}
		field := kv.Key.(*ast.Ident).Name
		if field != "Method" && field != "Path" {
			continue
		}
		s, ok := r.stringConstant(kv.Value)
		if !ok {
			r.fail(kv.Value.Pos(), "%s: %s must be a string constant (decision 0031)", name.Name, field)
			return
		}
		if field == "Method" {
			d.api.method = s
		} else {
			d.api.path = s
		}
	}
	if d.api.method == "" {
		r.fail(name.Pos(), "%s: Method is missing; use one of net/http's constants, such as http.MethodGet", name.Name)
		return
	}
	if strings.HasPrefix(d.api.path, "/") {
		r.fail(name.Pos(), "%s: Path is relative to the folder, so it can't start with /", name.Name)
		return
	}
	r.decls = append(r.decls, d)
}

func (r *reader) stringConstant(e ast.Expr) (string, bool) {
	tv, ok := r.pkg.TypesInfo.Types[e]
	if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(tv.Value), true
}

func (r *reader) loaders(decl string, e ast.Expr) ([]loaderInfo, bool) {
	lit, ok := ast.Unparen(e).(*ast.CompositeLit)
	if !ok {
		r.fail(e.Pos(), "%s: Loaders must be a []contract.Loader{...} literal (decision 0031)", decl)
		return nil, false
	}
	var out []loaderInfo
	for i, elt := range lit.Elts {
		x := ast.Unparen(elt)
		if u, ok := x.(*ast.UnaryExpr); ok && u.Op == token.AND {
			x = u.X
		}
		l, ok := x.(*ast.CompositeLit)
		var named *types.Named
		if ok {
			named, _ = types.Unalias(r.pkg.TypesInfo.TypeOf(l)).(*types.Named)
		}
		if named == nil || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != contractPath ||
			(named.Obj().Name() != "Load" && named.Obj().Name() != "LoadWith") {
			r.fail(elt.Pos(), "%s: loader %d must be a contract.Load or contract.LoadWith literal (decision 0031)", decl, i+1)
			return nil, false
		}
		info := loaderInfo{data: named.TypeArgs().At(named.TypeArgs().Len() - 1)}
		for _, f := range l.Elts {
			kv, ok := f.(*ast.KeyValueExpr)
			if !ok {
				r.fail(f.Pos(), "%s: loader %d: name each field, as in Name: \"countries\"", decl, i+1)
				return nil, false
			}
			if kv.Key.(*ast.Ident).Name == "Deferred" {
				tv, ok := r.pkg.TypesInfo.Types[kv.Value]
				if !ok || tv.Value == nil || tv.Value.Kind() != constant.Bool {
					r.fail(kv.Value.Pos(), "%s: loader %d: Deferred must be true or false, not computed (decision 0031)", decl, i+1)
					return nil, false
				}
				info.deferred = constant.BoolVal(tv.Value)
			}
			if kv.Key.(*ast.Ident).Name == "Name" {
				s, ok := r.stringConstant(kv.Value)
				if !ok {
					r.fail(kv.Value.Pos(), "%s: loader %d: Name must be a string constant (decision 0031)", decl, i+1)
					return nil, false
				}
				info.name = s
			}
		}
		if info.name == "" {
			r.fail(elt.Pos(), "%s: loader %d has no Name", decl, i+1)
			return nil, false
		}
		out = append(out, info)
	}
	return out, true
}

// actions reads a page's Actions: each must be a contract.Act or
// contract.ActWith literal with a constant Name (decision 0031).
func (r *reader) actions(decl string, e ast.Expr) ([]actionInfo, bool) {
	lit, ok := ast.Unparen(e).(*ast.CompositeLit)
	if !ok {
		r.fail(e.Pos(), "%s: Actions must be a []contract.Action{...} literal (decision 0031)", decl)
		return nil, false
	}
	var out []actionInfo
	for i, elt := range lit.Elts {
		x := ast.Unparen(elt)
		if u, ok := x.(*ast.UnaryExpr); ok && u.Op == token.AND {
			x = u.X
		}
		l, ok := x.(*ast.CompositeLit)
		var named *types.Named
		if ok {
			named, _ = types.Unalias(r.pkg.TypesInfo.TypeOf(l)).(*types.Named)
		}
		if named == nil || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != contractPath ||
			(named.Obj().Name() != "Act" && named.Obj().Name() != "ActWith") {
			r.fail(elt.Pos(), "%s: action %d must be a contract.Act or contract.ActWith literal (decision 0031)", decl, i+1)
			return nil, false
		}
		info := actionInfo{in: named.TypeArgs().At(named.TypeArgs().Len() - 1)}
		for _, f := range l.Elts {
			kv, ok := f.(*ast.KeyValueExpr)
			if !ok {
				r.fail(f.Pos(), "%s: action %d: name each field, as in Name: \"create\"", decl, i+1)
				return nil, false
			}
			if kv.Key.(*ast.Ident).Name == "Name" {
				s, ok := r.stringConstant(kv.Value)
				if !ok {
					r.fail(kv.Value.Pos(), "%s: action %d: Name must be a string constant (decision 0031)", decl, i+1)
					return nil, false
				}
				info.name = s
			}
		}
		out = append(out, info)
	}
	return out, true
}
