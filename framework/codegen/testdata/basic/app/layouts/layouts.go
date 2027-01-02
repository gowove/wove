package layouts

import (
	"context"

	"github.com/gowove/wove/contract"
)

var Default = contract.Layout{
	View: "default",
	Loaders: []contract.Loader{
		contract.Load[[]string]{Name: "menu", Func: func(context.Context, contract.Input) ([]string, error) { return nil, nil }},
	},
}
