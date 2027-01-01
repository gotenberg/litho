//go:build !race

package svg

// raceEnabled reports a build with the race detector, under which the tests that
// compute the pixels of large pictures take fifteen times as long.
const raceEnabled = false
