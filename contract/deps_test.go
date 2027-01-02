package contract

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

type services struct{ Greeting string }

func TestLoadWith(t *testing.T) {
	l := LoadWith[services, string]{Name: "hello", Required: true, Func: func(_ context.Context, s services, in Input) (string, error) {
		return s.Greeting + " " + in.Params["name"], nil
	}}
	var loader Loader = l
	if loader.LoaderName() != "hello" || !loader.IsRequired() || loader.IsDeferred() {
		t.Fatalf("description: %+v", l)
	}
	if (LoadWith[services, int]{Deferred: true}).IsDeferred() != true {
		t.Fatal("IsDeferred")
	}
	if l.DependencyType() != reflect.TypeFor[services]() {
		t.Fatalf("DependencyType = %v", l.DependencyType())
	}
	ctx := WithDependencies(context.Background(), Dependencies{reflect.TypeFor[services](): services{Greeting: "hej"}})
	got, err := loader.Run(ctx, Input{Params: map[string]string{"name": "Wove"}})
	if err != nil || got != "hej Wove" {
		t.Fatalf("Run = %v, %v", got, err)
	}
	if _, err := loader.Run(context.Background(), Input{}); err == nil || !strings.Contains(err.Error(), "services") {
		t.Fatalf("without the dependency: %v", err)
	}
}
