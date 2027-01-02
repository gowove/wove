package contract

import (
	"context"
	"reflect"
)

// Action is one named form action of a page (decision 0024). A form posts to
// the page's own URL, naming the action in the query string (?action=create);
// a page with one action can leave the name out. Declare actions with Act or
// ActWith.
type Action interface {
	// ActionName returns the action's name, unique within its page. A page's
	// only action may have an empty name.
	ActionName() string
	// Call decodes the form into the action's input and runs it. It returns
	// the decode error as is, so the engine can answer 400.
	Call(ctx context.Context, in Input, decode func(form any) error) error
}

// Act declares an action whose form input has type In: a struct filled from
// the form's fields, named by `form` tags (or `json` tags for JSON bodies,
// such as Inertia's forms), and from path parameters and the query string by
// `path` and `query` tags.
//
// Func returns nil on success, and the engine redirects back to the page
// with 303 See Other (post-redirect-get). It can also return:
//   - Redirect, to go elsewhere; the status becomes 303
//   - Invalid, with an error per field: the page is rendered again with status
//     422, its loaders run, and the view receives the action's result
//   - ErrorPage, for an error page
//
// Any other error is a 500.
type Act[In any] struct {
	Name string
	Func func(ctx context.Context, in In, page Input) error
}

// ActionName implements Action.
func (a Act[In]) ActionName() string { return a.Name }

// Call implements Action.
func (a Act[In]) Call(ctx context.Context, page Input, decode func(form any) error) error {
	var in In
	if err := decode(&in); err != nil {
		return err
	}
	return a.Func(ctx, in, page)
}

// ActWith is Act for an action whose function also receives a dependency of
// type D, provided with engine.Provide (decision 0054).
type ActWith[D, In any] struct {
	Name string
	Func func(ctx context.Context, deps D, in In, page Input) error
}

// ActionName implements Action.
func (a ActWith[D, In]) ActionName() string { return a.Name }

// DependencyType implements NeedsDependency.
func (a ActWith[D, In]) DependencyType() reflect.Type { return reflect.TypeFor[D]() }

// Call implements Action.
func (a ActWith[D, In]) Call(ctx context.Context, page Input, decode func(form any) error) error {
	var in In
	if err := decode(&in); err != nil {
		return err
	}
	deps, err := Dependency[D](ctx)
	if err != nil {
		return err
	}
	return a.Func(ctx, deps, in, page)
}

// FieldErrors are validation errors by form field name.
type FieldErrors map[string]string

// InvalidError is the error Invalid returns.
type InvalidError struct {
	Fields FieldErrors
}

func (e *InvalidError) Error() string { return "the form has invalid fields" }

// Invalid returns validation errors from an action: the page is rendered
// again with status 422, and the view receives them in the action's result.
func Invalid(fields FieldErrors) error {
	return &InvalidError{Fields: fields}
}

// ActionResult is what a view receives after an action returned Invalid.
type ActionResult struct {
	// Name is the action's name.
	Name string `json:"name"`
	// Errors holds an error per invalid field.
	Errors FieldErrors `json:"errors"`
	// Values holds the submitted values, by field name, so the form can be
	// filled in again. A field sent more than once keeps its first value.
	Values map[string]string `json:"values"`
}

// ActionParam is the query parameter that names the action.
const ActionParam = "action"
