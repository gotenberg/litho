package typeset

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestCellFill_ChargesItsStreams checks that the stream of each cell a page
// draws is charged to the memory budget as the page is written, before it ends:
// one page paints any number of them.
func TestCellFill_ChargesItsStreams(t *testing.T) {
	t.Parallel()
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	w := newDocWriter(ctx, Options{Spool: -1}, Version17, false)
	p := newPageWriter(w, 0, &Page{Width: 100, Height: 100})
	const cells, rings = 8, 400
	for key := range cells {
		pa := &Path{Ops: RectOps(Rect{Width: 100, Height: 100}), Fill: &Fill{Tiling: &Tiling{
			Width: 100, Height: 100, XStep: 100, YStep: 100, Key: key,
			Draw: func(int) Cell {
				var out []Fragment
				for i := range rings {
					// Products of large primes, which a stream holds in
					// two bytes and more each.
					at := float64((key*rings+i)*7919%10007) / 101
					out = append(out, &Path{Ops: RectOps(Rect{X: at, Y: 100 - at, Width: at / 3, Height: at / 7}), Fill: &Fill{Color: Color{A: 1}}})
				}
				return Cell{Content: out}
			},
		}}}
		before := mem.Held()
		if err := p.fragments(ctx, []Fragment{pa}, 1); err != nil {
			t.Fatal(err)
		}
		if held := mem.Held() - before - groupFormCost; held < rings*8 {
			t.Errorf("cell %d of %d rectangles holds %d bytes of the budget beside its form, want its stream", key, rings, held)
		}
	}
}
