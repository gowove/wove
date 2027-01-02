package regions

import (
	"context"

	"example.com/app/internal/regions"
	"github.com/gowove/wove/contract"
)

// Region's view is in a folder with brackets, so its declaration is here, in
// the nearest folder without (decision 0022).
var Region = contract.Page{
	View: "[region]/index",
	Loaders: []contract.Loader{
		contract.Load[regions.Summary]{Name: "region", Func: func(context.Context, contract.Input) (regions.Summary, error) {
			return regions.Summary{}, nil
		}},
	},
}
