package countries

import (
	"context"

	"example.com/app/internal/countries"
	"example.com/app/internal/services"
	"github.com/gowove/wove/contract"
)

var All = contract.Page{
	View: "index",
	Loaders: []contract.Loader{
		contract.LoadWith[services.Deps, []countries.Summary]{Name: "countries", Required: true, Func: loadAll},
	},
}

const countryLoader = "country"

var Country = contract.Page{
	View:   "[code]",
	Layout: "plain",
	Loaders: []contract.Loader{
		contract.Load[countries.Details]{Name: countryLoader, Required: true, Func: loadCountry},
		&contract.Load[int]{Name: "visits", Deferred: true, Func: func(context.Context, contract.Input) (int, error) { return 1, nil }},
	},
	Actions: []contract.Action{
		contract.Act[NoteForm]{Name: "note", Func: addNote},
		contract.ActWith[services.Deps, struct{}]{Name: "forget", Func: func(context.Context, services.Deps, struct{}, contract.Input) error { return nil }},
	},
}

// NoteForm is the note action's form.
type NoteForm struct {
	Code   string   `path:"code"`
	Text   string   `form:"text"`
	Stars  int      `json:"stars,omitempty"`
	Tags   []string `form:"tags"`
	Secret string   `form:"-"`
	Public bool
}

func addNote(_ context.Context, in NoteForm, _ contract.Input) error {
	if in.Text == "" {
		return contract.Invalid(contract.FieldErrors{"text": "Write something"})
	}
	return nil
}

func loadAll(context.Context, services.Deps, contract.Input) ([]countries.Summary, error) {
	return nil, nil
}

func loadCountry(context.Context, contract.Input) (countries.Details, error) {
	return countries.Details{}, nil
}
