package contract

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
)

func TestLayoutName(t *testing.T) {
	tests := []struct {
		page Page
		want string
	}{
		{Page{}, DefaultLayout},
		{Page{Layout: "wide"}, "wide"},
		{Page{Layout: "wide", NoLayout: true}, ""},
		{Page{NoLayout: true}, ""},
	}
	for _, tt := range tests {
		if got := tt.page.LayoutName(); got != tt.want {
			t.Errorf("%+v.LayoutName() = %q, want %q", tt.page, got, tt.want)
		}
	}
}

func TestLoad(t *testing.T) {
	l := Load[string]{
		Name:     "greeting",
		Required: true,
		Func: func(_ context.Context, in Input) (string, error) {
			return "hello " + in.Params["name"], nil
		},
	}
	var loader Loader = l
	if loader.LoaderName() != "greeting" || !loader.IsRequired() || loader.IsDeferred() {
		t.Fatalf("unexpected loader description: %+v", l)
	}
	got, err := loader.Run(context.Background(), Input{Params: map[string]string{"name": "Wove"}})
	if err != nil || got != "hello Wove" {
		t.Fatalf("Run = %v, %v", got, err)
	}
	if !(Load[int]{Deferred: true}).IsDeferred() {
		t.Fatal("IsDeferred = false, want true")
	}
}

func TestStops(t *testing.T) {
	page := ErrorPage(http.StatusNotFound, "")
	s, ok := AsStop(page)
	if !ok || s.Status != 404 || s.Message != "Not Found" || s.IsRedirect() {
		t.Fatalf("ErrorPage: %+v, %v", s, ok)
	}
	if page.Error() != "error page 404: Not Found" {
		t.Fatalf("Error() = %q", page.Error())
	}

	redirect := Redirect("/login", 0)
	s, ok = AsStop(fmt.Errorf("wrapped: %w", redirect))
	if !ok || s.Status != http.StatusFound || s.Location != "/login" || !s.IsRedirect() {
		t.Fatalf("Redirect: %+v, %v", s, ok)
	}
	if redirect.Error() != "redirect 302 to /login" {
		t.Fatalf("Error() = %q", redirect.Error())
	}
	if s, ok := AsStop(Redirect("/x", http.StatusSeeOther)); !ok || s.Status != 303 {
		t.Fatalf("Redirect with status: %+v", s)
	}
	if _, ok := AsStop(errors.New("plain")); ok {
		t.Fatal("AsStop(plain error) = true")
	}
}

func TestStatusErrors(t *testing.T) {
	inner := errors.New("connection refused")
	err := Errorf(http.StatusServiceUnavailable, "The data is unavailable.", inner)
	if ErrorStatus(err) != 503 || PublicMessage(err) != "The data is unavailable." {
		t.Fatalf("status %d, message %q", ErrorStatus(err), PublicMessage(err))
	}
	if !errors.Is(err, inner) {
		t.Fatal("StatusError doesn't unwrap")
	}
	if err.Error() != "503 The data is unavailable.: connection refused" {
		t.Fatalf("Error() = %q", err.Error())
	}
	if got := (&StatusError{Status: 418, Public: "short"}).Error(); got != "418 short" {
		t.Fatalf("Error() = %q", got)
	}

	plain := errors.New("boom")
	if ErrorStatus(plain) != 500 || PublicMessage(plain) != "Internal Server Error" {
		t.Fatalf("plain: %d %q", ErrorStatus(plain), PublicMessage(plain))
	}
	noPublic := &StatusError{Status: http.StatusBadGateway}
	if PublicMessage(noPublic) != "Bad Gateway" {
		t.Fatalf("PublicMessage without public text = %q", PublicMessage(noPublic))
	}
	if ErrorStatus(&StatusError{}) != 500 {
		t.Fatal("a StatusError without a status should count as 500")
	}
}

func TestData(t *testing.T) {
	p := Props{Loaders: map[string]Result{
		"name":   {Data: "Sweden"},
		"broken": {Error: &ResultError{Status: 500, Message: "x"}},
	}}
	if v, ok := Data[string](p, "name"); !ok || v != "Sweden" {
		t.Fatalf("Data = %q, %v", v, ok)
	}
	if _, ok := Data[int](p, "name"); ok {
		t.Fatal("Data with the wrong type = true")
	}
	if _, ok := Data[string](p, "broken"); ok {
		t.Fatal("Data of a failed loader = true")
	}
	if _, ok := Data[string](p, "missing"); ok {
		t.Fatal("Data of a missing loader = true")
	}
}

func TestShare(t *testing.T) {
	type key struct{}
	s := Share[string]{Name: "user", Func: func(ctx context.Context) string {
		v, _ := ctx.Value(key{}).(string)
		return v
	}}
	var sv SharedValue = s
	ctx := context.WithValue(context.Background(), key{}, "ada")
	if sv.SharedName() != "user" || sv.Value(ctx) != "ada" {
		t.Fatalf("shared value: %q %v", sv.SharedName(), sv.Value(ctx))
	}
}
