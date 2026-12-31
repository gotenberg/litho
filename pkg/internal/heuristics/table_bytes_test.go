package heuristics

import (
	"runtime"
	"testing"
	"unsafe"

	"github.com/gotenberg/litho/pkg/models"
)

// TestDetectTablesCopiesElementsOnce pins that looking for a table copies the
// elements of a page once, to those that show. It is not parallel: it counts
// the bytes the process allocates.
func TestDetectTablesCopiesElementsOnce(t *testing.T) {
	const n = 20_000
	elements := make([]models.TextElement, n)
	for i := range elements {
		elements[i] = models.TextElement{Text: "a", X: float64(i % 100), Y: float64(i / 100 * 12), FontSize: 10}
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	tables, err := DetectTables(elements, nil, 1<<20)
	if err != nil || len(tables) != 0 {
		t.Fatalf("%d tables, %v, want none in one column of text", len(tables), err)
	}
	runtime.ReadMemStats(&after)
	const size = uint64(n * unsafe.Sizeof(models.TextElement{}))
	if got := after.TotalAlloc - before.TotalAlloc; got < size || got > size*3/2 {
		t.Errorf("%d bytes allocated for elements of %d", got, size)
	}
}
