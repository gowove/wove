package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"runtime/debug"
	"strings"

	"github.com/gowove/wove/contract"
)

// actionRender is what a page rendered again after an action needs.
type actionRender struct {
	ctx    context.Context // after the route middleware
	query  url.Values      // the page's query, without the action's name
	result *contract.ActionResult
}

// serveAction runs a page action (decision 0024): cross-origin protection,
// route middleware, then the action, and answers with a redirect, the page
// again with status 422, or an error page. Action responses are never cached.
func (s *server) serveAction(w http.ResponseWriter, r *http.Request, rt *route, params map[string]string) {
	w.Header().Set("Cache-Control", "no-store")
	if err := s.cop.Check(r); err != nil {
		s.renderError(w, r, http.StatusForbidden, "This form was sent from another site.")
		return
	}
	page := rt.page
	if params == nil {
		params = map[string]string{}
	}
	query := r.URL.Query()
	name := query.Get(contract.ActionParam)
	query.Del(contract.ActionParam)
	action, ok := page.actions[name]
	if !ok {
		s.renderError(w, r, http.StatusBadRequest, fmt.Sprintf("This page has no action named %q.", name))
		return
	}

	ctx := contract.WithDependencies(context.WithValue(r.Context(), paramsKey{}, params), s.deps)
	for _, m := range page.middleware {
		next, panicMsg, err := runMiddleware(ctx, m, r)
		if panicMsg != "" {
			s.opts.Logger.Error("panic in route middleware", "route", rt.pattern, "panic", panicMsg)
			s.renderError(w, r, http.StatusInternalServerError, s.panicMessage(panicMsg))
			return
		}
		if err != nil {
			s.writeStopOrError(w, r, false, err, rt.pattern)
			return
		}
		ctx = next
	}

	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
	}
	var values map[string]string
	var inputErr error
	in := contract.Input{Params: params, Query: query}
	panicMsg, err := callAction(ctx, action, in, func(form any) error {
		values, inputErr = decodeForm(r.WithContext(ctx), form, s.opts.Dev)
		return inputErr
	})
	var invalid *contract.InvalidError
	switch {
	case panicMsg != "":
		s.opts.Logger.Error("panic in action", "route", rt.pattern, "action", name, "panic", panicMsg)
		s.renderError(w, r, http.StatusInternalServerError, s.panicMessage(panicMsg))
	case inputErr != nil:
		s.renderError(w, r, http.StatusBadRequest, inputErr.Error())
	case err == nil:
		// Post-redirect-get: back to the page, without the action's name.
		back := url.URL{Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: query.Encode()}
		s.redirect(w, r, back.String(), http.StatusSeeOther)
	case errors.As(err, &invalid):
		result := &contract.ActionResult{Name: name, Errors: invalid.Fields, Values: values}
		if result.Errors == nil {
			result.Errors = contract.FieldErrors{}
		}
		s.servePage(w, r, rt, params, &actionRender{ctx: ctx, query: query, result: result})
	default:
		if stop, ok := contract.AsStop(err); ok && stop.IsRedirect() {
			s.redirect(w, r, stop.Location, http.StatusSeeOther)
			return
		}
		s.writeStopOrError(w, r, false, err, rt.pattern)
	}
}

func callAction(ctx context.Context, a contract.Action, in contract.Input, decode func(any) error) (panicMsg string, err error) {
	defer func() {
		if v := recover(); v != nil {
			panicMsg = fmt.Sprintf("%v\n%s", v, debug.Stack())
		}
	}()
	return "", a.Call(ctx, in, decode)
}

// decodeForm fills an action's input from the request: a JSON body (as
// Inertia's forms send) by `json` tags, or an HTML form by `form` tags, then
// path parameters and the query string by `path` and `query` tags. It also
// returns the submitted values, to fill the form in again.
func decodeForm(r *http.Request, in any, dev bool) (map[string]string, error) {
	values := map[string]string{}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	v := reflect.ValueOf(in).Elem()
	if mediaType == "application/json" {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return values, errors.New("the form is too large")
		}
		var raw map[string]any
		if json.Unmarshal(body, &raw) == nil {
			for k, x := range raw {
				switch x := x.(type) {
				case string:
					values[k] = x
				case nil, map[string]any, []any:
				default:
					values[k] = fmt.Sprint(x)
				}
			}
		}
		if err := json.Unmarshal(body, in); err != nil && len(body) > 0 {
			if dev {
				return values, fmt.Errorf("the form's JSON isn't valid: %w", err)
			}
			return values, errors.New("the form's JSON isn't valid, or has a value of the wrong type")
		}
	} else {
		var err error
		if mediaType == "multipart/form-data" {
			err = r.ParseMultipartForm(MaxBodyBytes)
		} else {
			err = r.ParseForm()
		}
		if err != nil {
			return values, errors.New("the form couldn't be read")
		}
		for k, vs := range r.PostForm {
			if len(vs) > 0 {
				values[k] = vs[0]
			}
		}
		if v.Kind() == reflect.Struct {
			t := v.Type()
			for i := range t.NumField() {
				f := t.Field(i)
				name := formName(f)
				if name == "" {
					continue
				}
				vs, ok := r.PostForm[name]
				if !ok || len(vs) == 0 {
					continue
				}
				fv := v.Field(i)
				if fv.Kind() == reflect.Slice && fv.Type().Elem().Kind() == reflect.String {
					fv.Set(reflect.ValueOf(vs).Convert(fv.Type()))
					continue
				}
				if err := setField(fv, vs[0]); err != nil {
					return values, fmt.Errorf("form field %q: %w", name, err)
				}
			}
		}
	}
	if err := decodeTags(r, v); err != nil {
		return values, err
	}
	return values, nil
}

// formName is a field's name in an HTML form: its `form` tag, else its
// `json` tag's name, else its Go name. Fields filled from the path or query,
// and unexported fields, have none.
func formName(f reflect.StructField) string {
	if !f.IsExported() || f.Tag.Get("path") != "" || f.Tag.Get("query") != "" {
		return ""
	}
	if name := f.Tag.Get("form"); name != "" {
		if name == "-" {
			return ""
		}
		return name
	}
	if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" {
		if name == "-" {
			return ""
		}
		return name
	}
	return f.Name
}
