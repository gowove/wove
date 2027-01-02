package countries

import (
	"context"
	"net/http"

	"example.com/app/internal/countries"
	"example.com/app/internal/services"
	"github.com/gowove/wove/contract"
)

// CountryIn is the input of GET /api/countries/[code].
type CountryIn struct {
	Code   string `path:"code"`
	Fields string `query:"fields"`
}

// GET /api/countries/[code]
var Country = contract.API[CountryIn, countries.Details]{Method: http.MethodGet, Path: "[code]", Func: getCountry}

// GET /api/countries
var All = contract.APIWith[services.Deps, struct{}, []countries.Summary]{Method: http.MethodGet, Func: all}

// NoteIn is the input of POST /api/countries/[code]/notes.
type NoteIn struct {
	Code string `path:"code"`
	Text string `json:"text"`
}

// POST /api/countries/[code]/notes
var AddNote = contract.API[NoteIn, int]{Method: http.MethodPost, Path: "[code]/notes", Func: func(context.Context, NoteIn) (int, error) { return 1, nil }}

func getCountry(context.Context, CountryIn) (countries.Details, error) {
	return countries.Details{}, nil
}

func all(context.Context, services.Deps, struct{}) ([]countries.Summary, error) { return nil, nil }
