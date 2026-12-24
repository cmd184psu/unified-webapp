//go:build race

package lint

// raceEnabled is true when the tests run under the race detector, which slows wall-clock-bounded
// tests several times over.
const raceEnabled = true
