package limits

import (
	"context"
	"sync/atomic"
)

type drawnKey struct{}

// Drawn counts what a drawing made under a context that carries it
// ([WithDrawn]) charges the conversion's budget for the fragments it makes many
// of from a few words of its source ([TakeDrawn]): the rings of a gradient, the
// lines of a hatch. Whoever holds those fragments gives the charge back once it
// drops them or charges them itself. Without one it lasts as long as the
// conversion.
type Drawn struct{ n atomic.Int64 }

// WithDrawn returns ctx for drawings whose charges d counts.
func WithDrawn(ctx context.Context, d *Drawn) context.Context {
	return context.WithValue(ctx, drawnKey{}, d)
}

// TakeDrawn charges the budget of ctx count times cost bytes of what, and
// counts them for the holder of what is drawn. It is false once the budget
// refuses, which stops the conversion.
func TakeDrawn(ctx context.Context, count, cost int64, what string) bool {
	if !BudgetFrom(ctx).Take(count, cost, what) {
		return false
	}
	if d, _ := ctx.Value(drawnKey{}).(*Drawn); d != nil {
		d.n.Add(count * cost)
	}
	return true
}

// Release gives mem, the budget of the drawings, back what d counted.
func (d *Drawn) Release(mem *Budget) { mem.Release(d.n.Swap(0)) }
