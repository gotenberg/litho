package shape

import (
	"context"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestDashes_Array checks that the lines of a source and a width share one
// array, and that each array made is charged.
func TestDashes_Array(t *testing.T) {
	t.Parallel()
	const n = 1000
	_, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 2*8*n + 7})
	defer done()
	dashes := NewDashes(mem)
	of := func(source *int, width float64) []float64 {
		return dashes.Array(source, width, n, func(out []float64) []float64 {
			for range n {
				out = append(out, width)
			}
			return out
		})
	}
	a, b := new(int), new(int)
	first := of(a, 1)
	if !slices.Equal(first, slices.Repeat([]float64{1}, n)) {
		t.Fatalf("the array holds %d numbers, want %d of 1", len(first), n)
	}
	for range 100 {
		if got := of(a, 1); &got[0] != &first[0] {
			t.Fatal("two lines of a source and a width have an array each")
		}
	}
	if got := of(a, 2); len(got) != n || got[0] != 2 {
		t.Error("a line takes the dashes of a line of another width")
	}
	if got := of(b, 1); got != nil || mem.Err() == nil {
		t.Error("the array of a second source is not charged")
	}
	if got := dashes.Array(a, 3, 0, nil); got != nil {
		t.Errorf("a source of no numbers has the array %v", got)
	}
}
