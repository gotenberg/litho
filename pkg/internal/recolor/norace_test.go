//go:build !race

package recolor

// raceEnabled reports a build with the race detector, under which a pool drops
// what it is given at random.
const raceEnabled = false
