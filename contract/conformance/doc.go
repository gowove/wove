// Package conformance holds the contract's conformance suites
// (decision 0032), published with the contract so outside authors can run them
// too:
//
//   - Engine checks that an engine honours the page contract: loaders run in
//     parallel, stops follow the fixed ranking, required loaders, panics,
//     layouts, route middleware, shared values and startup checks.
//   - Renderer checks that an adapter honours the renderer contract.
//
// Each suite covers the contract parts built so far (phase 1). Parts from later
// phases add their tests when they're built.
package conformance
