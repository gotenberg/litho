//go:build !race

package slides

// raceEnabled reports a build with the race detector, whose instrumentation
// allocates past what the builder itself does.
const raceEnabled = false
