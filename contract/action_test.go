package contract

import (
	"context"
	"errors"
	"testing"
)

func TestActions(t *testing.T) {
	bad := errors.New("bad form")
	failDecode := func(any) error { return bad }
	a := Act[struct{}]{Name: "a", Func: func(context.Context, struct{}, Input) error { return nil }}
	if a.ActionName() != "a" || a.Call(context.Background(), Input{}, failDecode) != bad {
		t.Error("Act returns the decode error as is")
	}
	w := ActWith[int, struct{}]{Name: "w", Func: func(_ context.Context, n int, _ struct{}, _ Input) error {
		if n != 7 {
			return errors.New("wrong dependency")
		}
		return nil
	}}
	if w.ActionName() != "w" || w.DependencyType().Kind().String() != "int" {
		t.Error("ActWith's name and dependency type")
	}
	if w.Call(context.Background(), Input{}, failDecode) != bad {
		t.Error("ActWith returns the decode error as is")
	}
	if err := w.Call(context.Background(), Input{}, func(any) error { return nil }); err == nil {
		t.Error("a missing dependency is an error")
	}
	ctx := WithDependencies(context.Background(), Dependencies{w.DependencyType(): 7})
	if err := w.Call(ctx, Input{}, func(any) error { return nil }); err != nil {
		t.Error(err)
	}
	var invalid *InvalidError
	if err := Invalid(FieldErrors{"x": "y"}); !errors.As(err, &invalid) || invalid.Fields["x"] != "y" || err.Error() == "" {
		t.Error("Invalid")
	}
}
