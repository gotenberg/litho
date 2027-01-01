//go:build !race

package xlsx_test

// raceEnabled reports a build with the race detector, under which a
// conversion takes ten times as long.
const raceEnabled = false
