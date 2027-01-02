package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strconv"

	"github.com/gowove/wove/contract"
)

// API adds a typed API route (decision 0022): fn receives the request context
// and an input struct, and returns an output struct or an error. The output is
// sent as JSON; an error carries its status (contract.Errorf, contract.ErrorPage)
// and its public message.
//
// The input is filled from the route parameters (fields tagged `path:"code"`),
// the query string (`query:"q"`) and, for methods with a body, the JSON body.
// In phase 1 this is done by reflection; from phase 2 the code generator writes
// it, along with the TypeScript types.
func API[In, Out any](e *Engine, method, pattern string, fn func(ctx context.Context, in In) (Out, error)) {
	e.Handle(method, pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in In
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
		}
		if err := decodeInput(r, &in, e.opts.Dev); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		out, err := fn(r.Context(), in)
		if err != nil {
			status, message := apiError(err, e.opts.Dev)
			if status >= 500 {
				e.opts.Logger.Error("API route failed", "route", pattern, "error", err)
			}
			writeJSONError(w, status, message)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
}

// APIWith adds a typed API route whose function also receives a dependency of
// type D, provided with Provide (decision 0054). Building fails if none is.
func APIWith[D, In, Out any](e *Engine, method, pattern string, fn func(ctx context.Context, deps D, in In) (Out, error)) {
	e.apiNeeds = append(e.apiNeeds, apiNeed{pattern: pattern, method: method, t: reflect.TypeFor[D]()})
	API(e, method, pattern, func(ctx context.Context, in In) (Out, error) {
		deps, err := contract.Dependency[D](ctx)
		if err != nil {
			var zero Out
			return zero, err
		}
		return fn(ctx, deps, in)
	})
}

type apiNeed struct {
	method, pattern string
	t               reflect.Type
}

// MaxBodyBytes is the largest request body a typed API route reads: 1 MiB.
const MaxBodyBytes = 1 << 20

// Get adds a typed GET API route; see API.
func Get[In, Out any](e *Engine, pattern string, fn func(ctx context.Context, in In) (Out, error)) {
	API(e, http.MethodGet, pattern, fn)
}

// Post adds a typed POST API route; see API.
func Post[In, Out any](e *Engine, pattern string, fn func(ctx context.Context, in In) (Out, error)) {
	API(e, http.MethodPost, pattern, fn)
}

func apiError(err error, dev bool) (int, string) {
	if stop, ok := contract.AsStop(err); ok && !stop.IsRedirect() {
		return stop.Status, stop.Message
	}
	status := contract.ErrorStatus(err)
	if dev {
		return status, err.Error()
	}
	return status, contract.PublicMessage(err)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"status": status, "message": message}})
}

// decodeInput fills in from the request: route parameters, query string and,
// for methods with a body, JSON. Its errors are shown to clients, so in
// production they name the parameter, never Go's types.
func decodeInput(r *http.Request, in any, dev bool) error {
	v := reflect.ValueOf(in).Elem()
	if v.Kind() == reflect.Struct && r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		if err := json.NewDecoder(r.Body).Decode(in); err != nil && !errors.Is(err, io.EOF) {
			if dev {
				return fmt.Errorf("the request body isn't valid JSON: %w", err)
			}
			return errors.New("the request body isn't valid JSON, or has a value of the wrong type")
		}
	}
	if v.Kind() != reflect.Struct {
		return nil
	}
	params := Params(r)
	query := r.URL.Query()
	t := v.Type()
	for i := range t.NumField() {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		var raw, where string
		var ok bool
		if name := field.Tag.Get("path"); name != "" {
			raw, ok = params[name]
			where = fmt.Sprintf("path parameter %q", name)
		} else if name := field.Tag.Get("query"); name != "" {
			ok = query.Has(name)
			raw = query.Get(name)
			where = fmt.Sprintf("query parameter %q", name)
		}
		if !ok {
			continue
		}
		if err := setField(v.Field(i), raw); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	}
	return nil
}

func setField(f reflect.Value, raw string) error {
	switch f.Kind() {
	case reflect.String:
		f.SetString(raw)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, f.Type().Bits())
		if err != nil {
			return fmt.Errorf("%q isn't a whole number", raw)
		}
		f.SetInt(n)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("%q isn't true or false", raw)
		}
		f.SetBool(b)
	default:
		return errors.New("this parameter isn't supported")
	}
	return nil
}
