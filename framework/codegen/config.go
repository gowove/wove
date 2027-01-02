package codegen

import (
	"bytes"
	"fmt"
	"go/format"
	"go/types"
	"reflect"
	"strings"
	"unicode"

	"golang.org/x/tools/go/packages"
)

// configInfo is what the code generator reads from the app's config package
// (decision 0057).
type configInfo struct {
	pkgPath     string
	hasDefault  bool
	hasValidate bool
	fields      []configField
	public      types.Type // the Public field's type, or nil
}

// configField is one field the environment can set.
type configField struct {
	selector string // such as "Server.Port"
	env      string // the variable's name
	setter   string // the call that sets it, with %s for the field and the value
	zero     string // the check for an empty value, with %s for the field
	required bool
	secret   bool
}

const envPrefix = "WOVE_"

// readConfig reads config.Config and config.Default.
func readConfig(p *packages.Package) (*configInfo, []error) {
	var errs []error
	fail := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf("config/: "+format, args...))
	}
	obj, ok := p.Types.Scope().Lookup("Config").(*types.TypeName)
	if !ok {
		fail("the config package must declare type Config struct (decision 0057)")
		return nil, errs
	}
	st, ok := obj.Type().Underlying().(*types.Struct)
	if !ok {
		fail("Config must be a struct")
		return nil, errs
	}
	c := &configInfo{pkgPath: p.PkgPath}
	if f, ok := p.Types.Scope().Lookup("Default").(*types.Func); ok {
		sig := f.Type().(*types.Signature)
		if sig.Params().Len() != 0 || sig.Results().Len() != 1 || !types.Identical(sig.Results().At(0).Type(), obj.Type()) {
			fail("Default must be func Default() Config")
		}
		c.hasDefault = true
	}
	mset := types.NewMethodSet(types.NewPointer(obj.Type()))
	if sel := mset.Lookup(p.Types, "Validate"); sel != nil {
		sig := sel.Type().(*types.Signature)
		if sig.Params().Len() != 0 || sig.Results().Len() != 1 || sig.Results().At(0).Type().String() != "error" {
			fail("Validate must be func (Config) Validate() error")
		}
		c.hasValidate = true
	}
	seen := map[string]string{}
	var walk func(st *types.Struct, selector, env string)
	walk = func(st *types.Struct, selector, env string) {
		for i := range st.NumFields() {
			f := st.Field(i)
			if !f.Exported() {
				continue
			}
			tag := reflect.StructTag(st.Tag(i))
			sel := strings.TrimPrefix(selector+"."+f.Name(), ".")
			name := env + upperSnake(f.Name())
			if selector == "" && f.Name() == "Public" {
				c.public = f.Type()
			}
			if inner, ok := f.Type().Underlying().(*types.Struct); ok && !isText(f.Type()) {
				walk(inner, sel, name+"_")
				continue
			}
			if e := tag.Get("env"); e != "" {
				name = e
			}
			setter, zero, ok := setterFor(f.Type())
			if !ok {
				fail("Config.%s: a %s can't be read from an environment variable; use a string, number, bool, time.Duration, []string or a type with UnmarshalText", sel, types.TypeString(f.Type(), types.RelativeTo(p.Types)))
				continue
			}
			if other, dup := seen[name]; dup {
				fail("Config.%s and Config.%s both read %s", other, sel, name)
				continue
			}
			seen[name] = sel
			c.fields = append(c.fields, configField{
				selector: sel, env: name, setter: setter, zero: zero,
				required: tag.Get("required") == "true", secret: tag.Get("secret") == "true",
			})
		}
	}
	walk(st, "", envPrefix)
	return c, errs
}

func isText(t types.Type) bool {
	return hasMethod(t, "UnmarshalText") // hasMethod looks at *t
}

// setterFor gives the envconfig call that sets a field of type t, and the
// check for an empty value.
func setterFor(t types.Type) (setter, zero string, ok bool) {
	if n, isNamed := t.(*types.Named); isNamed && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "time" && n.Obj().Name() == "Duration" {
		return "envconfig.Duration(&%s, %s)", "envconfig.Zero(%s)", true
	}
	if isText(t) {
		comparable := types.Comparable(t)
		z := "envconfig.Zero(%s)"
		if !comparable {
			return "", "", false
		}
		return "envconfig.Text(&%s, %s)", z, true
	}
	if s, isSlice := t.Underlying().(*types.Slice); isSlice {
		if b, isBasic := s.Elem().Underlying().(*types.Basic); isBasic && b.Kind() == types.String {
			return "envconfig.Strings(&%s, %s)", "envconfig.Empty(%s)", true
		}
		return "", "", false
	}
	b, isBasic := t.Underlying().(*types.Basic)
	if !isBasic {
		return "", "", false
	}
	z := "envconfig.Zero(%s)"
	switch b.Kind() {
	case types.String:
		return "envconfig.String(&%s, %s)", z, true
	case types.Bool:
		return "envconfig.Bool(&%s, %s)", z, true
	case types.Int, types.Int64:
		return "envconfig.Int(&%s, %s, 64)", z, true
	case types.Int8:
		return "envconfig.Int(&%s, %s, 8)", z, true
	case types.Int16:
		return "envconfig.Int(&%s, %s, 16)", z, true
	case types.Int32:
		return "envconfig.Int(&%s, %s, 32)", z, true
	case types.Uint, types.Uint64:
		return "envconfig.Uint(&%s, %s, 64)", z, true
	case types.Uint8:
		return "envconfig.Uint(&%s, %s, 8)", z, true
	case types.Uint16:
		return "envconfig.Uint(&%s, %s, 16)", z, true
	case types.Uint32:
		return "envconfig.Uint(&%s, %s, 32)", z, true
	case types.Float32:
		return "envconfig.Float(&%s, %s, 32)", z, true
	case types.Float64:
		return "envconfig.Float(&%s, %s, 64)", z, true
	}
	return "", "", false
}

// initialisms are Go's common initialisms, as the Go style guides list them,
// used to split runs of them: CountriesAPIURL is COUNTRIES_API_URL.
var initialisms = []string{
	"ACL", "API", "ASCII", "CPU", "CSS", "DNS", "EOF", "GUID", "HTML", "HTTPS", "HTTP", "ID", "IP", "JSON",
	"LHS", "QPS", "RAM", "RHS", "RPC", "SLA", "SMTP", "SQL", "SSH", "TCP", "TLS", "TTL", "UDP", "UI", "UID",
	"UUID", "URI", "URL", "UTF8", "VM", "XML", "XMPP", "XSRF", "XSS", "JWT", "CORS", "CSRF", "SSR", "OAUTH",
}

// upperSnake turns a Go name into an environment variable's: APISecret is
// API_SECRET, MaxConns is MAX_CONNS and CountriesAPIURL is COUNTRIES_API_URL.
func upperSnake(name string) string {
	// Split at case changes: "CountriesAPIURL" → "Countries", "APIURL".
	r := []rune(name)
	var words []string
	start := 0
	for i := 1; i < len(r); i++ {
		prev, c := r[i-1], r[i]
		nextLower := i+1 < len(r) && unicode.IsLower(r[i+1])
		if unicode.IsUpper(c) && (unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower)) {
			words = append(words, string(r[start:i]))
			start = i
		}
	}
	words = append(words, string(r[start:]))
	var out []string
	for _, w := range words {
		out = append(out, splitInitialisms(strings.ToUpper(w), w == strings.ToUpper(w))...)
	}
	return strings.Join(out, "_")
}

// splitInitialisms splits a run of capitals into known initialisms, such as
// APIURL into API and URL; a run it can't split whole stays as it is.
func splitInitialisms(w string, allCaps bool) []string {
	if !allCaps || len(w) <= 1 {
		return []string{w}
	}
	var parts []string
	for rest := w; rest != ""; {
		found := false
		for _, in := range initialisms {
			if strings.HasPrefix(rest, in) {
				parts, rest, found = append(parts, in), rest[len(in):], true
				break
			}
		}
		if !found {
			return []string{w}
		}
	}
	return parts
}

// writeConfig writes internal/wovegen/config.go.
func writeConfig(c *configInfo) ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "// %s\n\npackage wovegen\n\nimport (\n", header)
	b.WriteString("\t\"errors\"\n\n")
	if len(c.fields) > 0 {
		b.WriteString("\t\"github.com/gowove/wove/framework/envconfig\"\n")
	}
	fmt.Fprintf(&b, "\tappconfig %q\n)\n\n", c.pkgPath)
	b.WriteString("// LoadConfig reads the app's config (decision 0057): the defaults from\n")
	b.WriteString("// config.Default, then the environment, through lookup (os.LookupEnv in\n")
	b.WriteString("// production). Every problem is reported at once, each naming the field and\n")
	b.WriteString("// the variable.\n")
	b.WriteString("func LoadConfig(lookup func(string) (string, bool)) (appconfig.Config, error) {\n")
	if c.hasDefault {
		b.WriteString("\tc := appconfig.Default()\n")
	} else {
		b.WriteString("\tvar c appconfig.Config\n")
	}
	b.WriteString("\tvar errs []error\n")
	for _, f := range c.fields {
		field := "c." + f.selector
		if f.secret {
			fmt.Fprintf(&b, "\tif !"+f.zero+" {\n\t\terrs = append(errs, envconfig.SecretDefault(%q, %q))\n\t}\n", field, "Config."+f.selector, f.env)
		}
		fmt.Fprintf(&b, "\tif v, ok := lookup(%q); ok {\n", f.env)
		fmt.Fprintf(&b, "\t\tif err := "+f.setter+"; err != nil {\n", field, "v")
		fmt.Fprintf(&b, "\t\t\terrs = append(errs, envconfig.Invalid(%q, %q, v, err))\n\t\t}\n\t}\n", "Config."+f.selector, f.env)
		if f.required {
			fmt.Fprintf(&b, "\tif "+f.zero+" {\n\t\terrs = append(errs, envconfig.Missing(%q, %q))\n\t}\n", field, "Config."+f.selector, f.env)
		}
	}
	b.WriteString("\tif err := errors.Join(errs...); err != nil {\n\t\treturn c, err\n\t}\n")
	if c.hasValidate {
		b.WriteString("\treturn c, c.Validate()\n}\n")
	} else {
		b.WriteString("\treturn c, nil\n}\n")
	}
	return format.Source(b.Bytes())
}
