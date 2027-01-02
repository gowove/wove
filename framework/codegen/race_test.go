//go:build race

package codegen

// raceEnabled is true when the tests run with the race detector, which slows
// code down too much for time budgets to mean anything.
const raceEnabled = true
