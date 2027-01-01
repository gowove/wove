// Package contract defines what a page is and what a renderer adapter must do,
// independent of how a page is served or rendered. The engine and every adapter
// depend on it; it depends on nothing but the standard library.
//
// It follows contracts/page.md and contracts/renderer.md in
// gowove/framework-design. Every part is a draft until it's built and passes
// its conformance suite (decisions 0030 and 0032); the suites live in
// contract/conformance.
//
// Declarations are plain values, so the code generator can read them without
// running them (decision 0031):
//
//	var Country = contract.Page{
//		View: "[code]",
//		Loaders: []contract.Loader{
//			contract.Load[Country]{Name: "country", Func: loadCountry, Required: true},
//			contract.Load[[]Neighbour]{Name: "neighbours", Func: loadNeighbours},
//		},
//		Head: contract.Head{TitleFunc: countryTitle},
//	}
package contract
