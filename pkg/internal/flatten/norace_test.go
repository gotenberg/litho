//go:build !race

package flatten

// raceEnabled reports a build with the race detector, whose instrumentation
// allocates past what the package itself does.
const raceEnabled = false
