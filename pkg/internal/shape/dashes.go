package shape

import (
	"sync"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// Dashes makes the dash arrays of the lines of a document that name their
// dash in one place, a stroke dash or a theme's line. The lines of one source
// and one width share one array ([Line] Dash), so the memory of a document
// follows its dashes and not the lines that use them. Its methods are safe
// for concurrent use.
type Dashes struct {
	mem *limits.Budget

	mu   sync.Mutex
	made map[dashKey][]float64
}

// dashKey names the dash array of a source for a line width.
type dashKey struct {
	source any
	width  float64
}

// NewDashes returns a Dashes that charges its arrays to mem.
func NewDashes(mem *limits.Budget) *Dashes {
	return &Dashes{mem: mem, made: map[dashKey][]float64{}}
}

// Array returns the dash array of source for a line width wide, which its
// lines share: don't change it. The first call for a source and a width
// charges n numbers and makes the array with fill, which appends as many at
// most to the empty slice it is given. source is a comparable value, such as
// the pointer to the element that states the dash. Array returns nil for no
// numbers, and when the budget refuses them, which stops the conversion.
func (d *Dashes) Array(source any, width float64, n int, fill func([]float64) []float64) []float64 {
	if n <= 0 {
		return nil
	}
	key := dashKey{source: source, width: width}
	d.mu.Lock()
	defer d.mu.Unlock()
	if made, ok := d.made[key]; ok {
		return made
	}
	if !d.mem.Take(int64(n), int64(unsafe.Sizeof(width)), "line dashes") {
		return nil
	}
	made := fill(make([]float64, 0, n))
	d.made[key] = made
	return made
}
