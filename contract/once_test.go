package contract

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestOnceOutsideARequest(t *testing.T) {
	calls := 0
	for range 2 {
		v, err := Once(context.Background(), "k", func(context.Context) (int, error) { calls++; return 7, nil })
		if v != 7 || err != nil {
			t.Fatalf("Once = %v, %v", v, err)
		}
	}
	if calls != 2 {
		t.Fatalf("outside a request, Once calls fn every time: %d calls", calls)
	}
}

func TestOnceSharesWithinARequest(t *testing.T) {
	ctx := WithRequestScope(context.Background())
	var calls atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := Once(ctx, "country:swe", func(context.Context) (string, error) {
				calls.Add(1)
				return "Sweden", nil
			})
			if v != "Sweden" || err != nil {
				t.Errorf("Once = %q, %v", v, err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("fn ran %d times, want once", calls.Load())
	}
	other, _ := Once(ctx, "country:nor", func(context.Context) (string, error) { return "Norway", nil })
	if other != "Norway" {
		t.Fatalf("another key: %q", other)
	}
}

func TestOnceSharesErrorsAndPanics(t *testing.T) {
	ctx := WithRequestScope(context.Background())
	boom := errors.New("boom")
	for range 2 {
		if _, err := Once(ctx, "e", func(context.Context) (int, error) { return 0, boom }); !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
	}
	for range 2 {
		func() {
			defer func() {
				if recover() != "bug" {
					t.Fatal("every caller sees the panic")
				}
			}()
			_, _ = Once(ctx, "p", func(context.Context) (int, error) { panic("bug") })
		}()
	}
}

func TestOnceTypeMismatch(t *testing.T) {
	ctx := WithRequestScope(context.Background())
	_, _ = Once(ctx, "k", func(context.Context) (int, error) { return 1, nil })
	if _, err := Once(ctx, "k", func(context.Context) (string, error) { return "x", nil }); err == nil {
		t.Fatal("using one key with two types must be an error")
	}
	// A nil value of an interface type is fine.
	if v, err := Once(ctx, "nil", func(context.Context) (error, error) { return nil, nil }); v != nil || err != nil {
		t.Fatalf("nil value: %v, %v", v, err)
	}
}

func TestOnceRunsOnTheRequestContext(t *testing.T) {
	type key struct{}
	reqCtx := context.WithValue(context.Background(), key{}, "request")
	ctx := WithRequestScope(reqCtx)
	loaderCtx, cancel := context.WithCancel(ctx)
	cancel() // the loader that starts the call is already cancelled
	v, err := Once(loaderCtx, "k", func(ctx context.Context) (string, error) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return ctx.Value(key{}).(string), nil
	})
	if v != "request" || err != nil {
		t.Fatalf("the shared call must run on the request's context: %q, %v", v, err)
	}
}
