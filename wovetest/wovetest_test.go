package wovetest_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gowove/wove/contract"
	"github.com/gowove/wove/engine"
	"github.com/gowove/wove/wovetest"
)

type deps struct{ Greeting string }

var greet = contract.LoadWith[deps, string]{Name: "greeting", Func: func(_ context.Context, d deps, in contract.Input) (string, error) {
	return d.Greeting + ", " + in.Params["name"], nil
}}

var user = contract.Share[string]{Name: "user", Func: func(ctx context.Context) string {
	if v, ok := ctx.Value(userKey{}).(string); ok {
		return v
	}
	return "guest"
}}

type userKey struct{}

func register(e *engine.Engine) {
	engine.Provide(e, deps{Greeting: "Hej"})
	e.Share(user)
	e.RouteMiddleware("login", func(ctx context.Context, r *http.Request) (context.Context, error) {
		if r.Header.Get("Cookie") == "" {
			return ctx, contract.Redirect("/login", 0)
		}
		return context.WithValue(ctx, userKey{}, "ada"), nil
	})
	e.Page("/hello/[name]", contract.Page{View: "hello", Head: contract.Head{TitleFunc: func(p contract.Props) string {
		s, _ := contract.Data[string](p, "greeting")
		return s
	}}, Loaders: []contract.Loader{
		greet,
		contract.Load[int]{Name: "later", Deferred: true, Func: func(context.Context, contract.Input) (int, error) { return 42, nil }},
	}})
	e.Page("/private", contract.Page{View: "private", Middleware: []string{"login"}})
	e.Page("/broken", contract.Page{View: "broken", Loaders: []contract.Loader{
		contract.Load[int]{Name: "x", Required: true, Func: func(context.Context, contract.Input) (int, error) { return 0, errors.New("database down") }},
	}})
	type in struct {
		Name string `json:"name"`
	}
	type out struct {
		Message string `json:"message"`
	}
	engine.Post(e, "/api/greet", func(_ context.Context, i in) (out, error) { return out{Message: "Hej, " + i.Name}, nil })
}

func TestPage(t *testing.T) {
	app := wovetest.New(t, register)
	page := app.Get("/hello/Wove")
	if page.Status != 200 || !page.Rendered || page.View != "hello" || page.Layout != "default" || page.Title != "Hej, Wove" {
		t.Fatalf("page %+v", page)
	}
	if s, _ := contract.Data[string](page.Props, "greeting"); s != "Hej, Wove" {
		t.Errorf("greeting %q", s)
	}
	if page.Props.Shared["user"] != "guest" {
		t.Errorf("shared %v", page.Props.Shared)
	}
	if len(page.Deferred) != 1 || page.Deferred[0] != "later" {
		t.Errorf("deferred %v", page.Deferred)
	}

	if p := app.Get("/private"); p.Status != 302 || p.Location != "/login" || p.Rendered {
		t.Errorf("redirect %+v", p)
	}
	r := httptest.NewRequest(http.MethodGet, "/private", nil)
	r.Header.Set("Cookie", "session=1")
	if p := app.Page(r); !p.Rendered || p.Props.Shared["user"] != "ada" {
		t.Errorf("with a cookie %+v", p)
	}
	if p := app.Get("/broken"); p.Status != 500 || p.Error != "database down" {
		t.Errorf("error page in development: %+v", p)
	}
	prod := wovetest.New(t, register, wovetest.Options{Production: true})
	if p := prod.Get("/broken"); p.Error == "database down" {
		t.Error("production hides internal error text")
	}
}

func TestRerun(t *testing.T) {
	app := wovetest.New(t, register)
	rr := app.Rerun("/hello/Wove", "later")
	if rr.Status != 200 || rr.Loaders["later"].Data != float64(42) || len(rr.Loaders) != 1 || rr.Shared["user"] != "guest" {
		t.Errorf("rerun %+v", rr)
	}
	if rr := app.Rerun("/hello/Wove", "nope"); rr.Status != 400 || rr.Error == nil {
		t.Errorf("unknown name %+v", rr)
	}
	if rr := app.Rerun("/private", "x"); rr.Status != 302 || rr.Location != "/login" {
		t.Errorf("redirect %+v", rr)
	}
}

func TestAPI(t *testing.T) {
	app := wovetest.New(t, register)
	var out struct{ Message string }
	if status := app.API(http.MethodPost, "/api/greet", map[string]string{"name": "Wove"}, &out); status != 200 || out.Message != "Hej, Wove" {
		t.Errorf("status %d, %+v", status, out)
	}
	if status := app.API(http.MethodGet, "/api/greet", nil, nil); status != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", status)
	}
}

func TestRunLoader(t *testing.T) {
	got, err := wovetest.RunLoader(context.Background(), greet, contract.Input{Params: map[string]string{"name": "test"}}, deps{Greeting: "Hi"})
	if err != nil || got != "Hi, test" {
		t.Errorf("%v, %v", got, err)
	}
	if _, err := wovetest.RunLoader(context.Background(), greet, contract.Input{}); err == nil {
		t.Error("a missing dependency is an error")
	}
	if v := wovetest.SharedValue(context.WithValue(context.Background(), userKey{}, "ada"), user); v != "ada" {
		t.Errorf("shared %v", v)
	}
}

// failT records a failure instead of failing, to test New's own check.
type failT struct {
	testing.TB
	failed bool
}

func (f *failT) Helper()               {}
func (f *failT) Fatalf(string, ...any) { f.failed = true; panic(f) }
func (f *failT) Fatal(...any)          { f.failed = true; panic(f) }

func TestNewFailsForABrokenApp(t *testing.T) {
	ft := &failT{TB: t}
	func() {
		defer func() { _ = recover() }()
		wovetest.New(ft, func(e *engine.Engine) {
			e.Page("/", contract.Page{View: "index", Layout: "missing"})
		}, wovetest.Options{Features: &contract.Features{}})
	}()
	if !ft.failed {
		t.Error("New must fail the test when the app doesn't build")
	}
}

type signUp struct {
	Email string `form:"email"`
}

func TestPost(t *testing.T) {
	app := wovetest.New(t, func(e *engine.Engine) {
		e.Page("/join", contract.Page{View: "join", Actions: []contract.Action{
			contract.Act[signUp]{Name: "signup", Func: func(_ context.Context, in signUp, _ contract.Input) error {
				if in.Email == "" {
					return contract.Invalid(contract.FieldErrors{"email": "Required"})
				}
				return contract.Redirect("/welcome", 0)
			}},
		}})
		e.Page("/one", contract.Page{View: "one", Actions: []contract.Action{
			contract.Act[struct{}]{Func: func(context.Context, struct{}, contract.Input) error { return nil }},
		}})
	})
	if p := app.Post("/join?from=home", "signup", url.Values{"email": {"ada@example.com"}}); p.Status != http.StatusSeeOther || p.Location != "/welcome" {
		t.Errorf("success: %d %q", p.Status, p.Location)
	}
	p := app.Post("/join", "signup", url.Values{})
	if p.Status != http.StatusUnprocessableEntity || !p.Rendered || p.Action == nil || p.Action.Errors["email"] != "Required" {
		t.Errorf("invalid: %+v", p)
	}
	if p := app.Post("/one", "", nil); p.Status != http.StatusSeeOther || p.Location != "/one" {
		t.Errorf("an unnamed action: %d %q", p.Status, p.Location)
	}
}
