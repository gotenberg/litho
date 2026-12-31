package limits_test

import (
	"context"
	"errors"
	"image/color"
	"strings"
	"sync"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestBudget_RefusesPastTheLimitAndSticks pins that a charge past the limit
// is refused before it is accounted, names what was held, cancels the
// conversion's context with the refusal, and that every later charge fails.
func TestBudget_RefusesPastTheLimitAndSticks(t *testing.T) {
	t.Parallel()

	ctx, b, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 100})
	defer done()
	if limits.BudgetFrom(ctx) != b {
		t.Fatal("the context does not carry the budget")
	}
	if err := b.Charge(60, "boxes"); err != nil {
		t.Fatalf("charge under the limit: %v", err)
	}
	b.Release(20)
	if err := b.Charge(60, "boxes"); err != nil {
		t.Fatalf("charge after a release: %v", err)
	}
	if b.Held() != 100 || b.Peak() != 100 {
		t.Errorf("held %d, peak %d, want 100 and 100", b.Held(), b.Peak())
	}
	err := b.Charge(1, "decoded pictures")
	if !errors.Is(err, limits.ErrMemoryBudget) || !strings.Contains(err.Error(), "decoded pictures") {
		t.Fatalf("charge past the limit = %v", err)
	}
	if b.Held() != 100 {
		t.Errorf("a refused charge was accounted: held %d", b.Held())
	}
	if !errors.Is(context.Cause(ctx), limits.ErrMemoryBudget) {
		t.Errorf("context cause = %v, want the refusal", context.Cause(ctx))
	}
	b.Release(100)
	if err := b.Charge(1, "cells"); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("a charge after a refusal = %v, want the refusal", err)
	}
	if err := b.ChargeUnits(1<<40, 1<<40, "cells"); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("an overflowing charge = %v", err)
	}
}

// TestBudget_Nil pins that code run without a budget charges nothing,
// never fails and reads the default limits.
func TestBudget_Nil(t *testing.T) {
	t.Parallel()

	var b *limits.Budget
	if limits.BudgetFrom(context.Background()) != nil {
		t.Fatal("a bare context carries a budget")
	}
	if b.Limits() != limits.Default() {
		t.Errorf("nil budget limits %+v", b.Limits())
	}
	if n, err := b.ChargePicture(1<<13, 1<<13, color.NRGBA64Model); err != nil || n != 0 {
		t.Errorf("nil budget picture: %d, %v", n, err)
	}
	if err := b.ChargeUnits(1<<40, 1<<40, "x"); err != nil || b.Err() != nil || b.Held() != 0 || b.Peak() != 0 {
		t.Errorf("nil budget: %v", err)
	}
	b.Release(1)
}

// TestBudget_ConcurrentCharges pins that the account is exact under the
// goroutines of one conversion.
func TestBudget_ConcurrentCharges(t *testing.T) {
	t.Parallel()

	ctx, b, done := limits.WithBudget(context.Background(), models.Limits{})
	if b.Limits().MaxConvertMemoryBytes != limits.DefaultMaxConvertMemoryBytes || limits.BudgetFrom(ctx) != b {
		t.Fatalf("default budget %+v", b.Limits())
	}
	defer done()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 1000 {
				if err := b.Charge(3, "glyph runs"); err != nil {
					t.Error(err)
					return
				}
				b.Release(1)
			}
		})
	}
	wg.Wait()
	if b.Held() != 8*1000*2 {
		t.Errorf("held %d, want %d", b.Held(), 8*1000*2)
	}
}

// TestBudget_ChargePicture pins the pixel cap of one picture and the cost
// of its decoded pixels.
func TestBudget_ChargePicture(t *testing.T) {
	t.Parallel()

	_, b, done := limits.WithBudget(context.Background(), models.Limits{MaxImagePixels: 100, MaxConvertMemoryBytes: 1000})
	defer done()
	if n, err := b.ChargePicture(10, 10, color.NRGBAModel); err != nil || n != 400 {
		t.Errorf("10 by 10: %d, %v", n, err)
	}
	if _, err := b.ChargePicture(11, 10, color.NRGBAModel); !errors.Is(err, limits.ErrPictureTooLarge) || b.Err() != nil {
		t.Errorf("past the pixel cap: %v, budget %v", err, b.Err())
	}
	if _, err := b.ChargePicture(0, 10, color.NRGBAModel); !errors.Is(err, limits.ErrPictureEmpty) {
		t.Errorf("empty: %v", err)
	}
	if err := b.RefusePicture(limits.ErrPictureEmpty); !errors.Is(err, limits.ErrPictureEmpty) || b.Err() != nil {
		t.Errorf("an empty picture ends the conversion: %v, budget %v", err, b.Err())
	}
	if _, err := b.ChargePicture(10, 10, color.NRGBA64Model); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("deep past the budget: %v", err)
	}
}

// TestPixelCost pins the cost of a decoded pixel by colour model: the
// bytes a pixel of the image type the Go decoders return takes.
func TestPixelCost(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		m    color.Model
		want int64
	}{
		{color.GrayModel, 1},
		{color.Palette{color.Black, color.White}, 1},
		{color.Gray16Model, 2},
		{color.YCbCrModel, 3},
		{color.CMYKModel, 4},
		{color.NRGBAModel, 4},
		{color.RGBAModel, 4},
		{color.NYCbCrAModel, 4},
		{color.RGBA64Model, 8},
		{color.NRGBA64Model, 8},
	} {
		if got := limits.PixelCost(tc.m); got != tc.want {
			t.Errorf("PixelCost(%T) = %d, want %d", tc.m, got, tc.want)
		}
	}
}

// TestBudget_TakeEffectPixels checks that a budget's effect pixels take
// what fits under the limit, refuse what would pass it without accounting
// it, refuse a count that is not positive, and that a nil budget takes any
// positive count.
func TestBudget_TakeEffectPixels(t *testing.T) {
	_, b, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	if !b.TakeEffectPixels(60, 100) || !b.TakeEffectPixels(40, 100) {
		t.Fatal("pixels within the limit refused")
	}
	if b.TakeEffectPixels(1, 100) {
		t.Error("a pixel past the limit taken")
	}
	if b.TakeEffectPixels(0, 100) || b.TakeEffectPixels(-5, 100) {
		t.Error("a count of no pixel taken")
	}
	if !b.TakeEffectPixels(50, 150) {
		t.Error("a refusal accounted its pixels")
	}
	var none *limits.Budget
	if !none.TakeEffectPixels(1<<40, 1) {
		t.Error("the nil budget refused")
	}
}

// TestTrace_KeepsTheAccountAtItsPeak pins the trace of an account: at its
// peak it holds each charge by name and each release by its line.
func TestTrace_KeepsTheAccountAtItsPeak(t *testing.T) {
	t.Parallel()
	_, b, end := limits.WithBudget(context.Background(), models.Limits{})
	defer end()
	tr := b.Trace()
	if err := b.Charge(300, "cells"); err != nil {
		t.Fatal(err)
	}
	if err := b.Charge(200, "XML trees"); err != nil {
		t.Fatal(err)
	}
	b.Release(150)
	if err := b.Charge(100, "cells"); err != nil {
		t.Fatal(err)
	}
	b.Release(450)
	peak, held := tr.Peak()
	if peak != 500 || len(held) != 2 || held[0] != (limits.TraceEntry{"cells", 300}) || held[1] != (limits.TraceEntry{"XML trees", 200}) {
		t.Errorf("peak %d, %+v; want 500 of 300 cells and 200 XML trees", peak, held)
	}
}

// TestBudget_TakesTheTagsBeforeItRefuses locks what a charge past the limit
// does with the tags charged: it takes them all back, whatever it charges,
// and is refused when it does not fit without them, or under strict limits.
func TestBudget_TakesTheTagsBeforeItRefuses(t *testing.T) {
	budget := func(t *testing.T) *limits.Budget {
		t.Helper()
		_, b, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1000})
		t.Cleanup(done)
		if err := b.Charge(300, "cells"); err != nil {
			t.Fatal(err)
		}
		if err := b.ChargeTags(2, 300); err != nil {
			t.Fatal(err)
		}
		if b.Held() != 900 || b.TagsRefused() {
			t.Fatalf("%d bytes held, tags refused %v, want 900 and the tags kept", b.Held(), b.TagsRefused())
		}
		return b
	}
	t.Run("by the tags", func(t *testing.T) {
		b := budget(t)
		if err := b.ChargeTags(1, 101); err != nil || !b.TagsRefused() || b.Held() != 300 {
			t.Fatalf("%v, refused %v, %d bytes held, want the 300 of the cells", err, b.TagsRefused(), b.Held())
		}
		if err := b.ChargeTags(1<<40, 1<<40); err != nil || b.Held() != 300 {
			t.Errorf("a later tag: %v, %d bytes held, want none for it", err, b.Held())
		}
		if err := b.Charge(701, "cells"); !errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("err = %v, want ErrMemoryBudget", err)
		}
	})
	t.Run("by another charge", func(t *testing.T) {
		b := budget(t)
		if err := b.Charge(700, "glyph runs"); err != nil || !b.TagsRefused() || b.Held() != 1000 {
			t.Errorf("%v, refused %v, %d bytes held, want 1000 without the tags", err, b.TagsRefused(), b.Held())
		}
	})
	t.Run("by a charge that never fits", func(t *testing.T) {
		if err := budget(t).Charge(701, "glyph runs"); !errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("err = %v, want ErrMemoryBudget", err)
		}
	})
	t.Run("strict", func(t *testing.T) {
		b := budget(t)
		b.SetStrict()
		if err := b.ChargeTags(1, 101); !errors.Is(err, limits.ErrMemoryBudget) || b.TagsRefused() {
			t.Errorf("err = %v, want ErrMemoryBudget", err)
		}
	})
	t.Run("released", func(t *testing.T) {
		b := budget(t)
		b.ReleaseTags()
		if err := b.Charge(700, "glyph runs"); err != nil || b.TagsRefused() || b.Held() != 1000 {
			t.Errorf("%v, refused %v, %d bytes held, want 1000 and no refusal", err, b.TagsRefused(), b.Held())
		}
	})
}

// TestBudget_ChargeSpare pins what the memory a conversion can do without gives
// way to: any charge that does not fit beside it, before the tags do.
func TestBudget_ChargeSpare(t *testing.T) {
	t.Parallel()
	_, b, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1000})
	defer done()
	if err := errors.Join(b.Charge(200, "cells"), b.ChargeTags(1, 100)); err != nil {
		t.Fatal(err)
	}
	drops := 0
	drop := func() { drops++; b.ReleaseSpare(600) }
	if !b.ChargeSpare(600, "pictures", drop) || b.Held() != 900 || b.Passing() != 300 || b.Left() != 700 {
		t.Fatalf("%d bytes held, %d passing, %d left, want 900, 300 and 700", b.Held(), b.Passing(), b.Left())
	}
	if b.ChargeSpare(101, "pictures", drop) || drops != 0 || b.Err() != nil {
		t.Errorf("spare bytes past the limit: %d drops, %v, want them left out alone", drops, b.Err())
	}
	if err := b.Charge(700, "boxes"); err != nil || drops != 1 || b.TagsRefused() || b.Held() != 1000 || b.Left() != 0 {
		t.Errorf("%v, %d drops, tags refused %v, %d bytes held, want 1000 and the tags kept", err, drops, b.TagsRefused(), b.Held())
	}
	if err := b.Charge(200, "boxes"); !errors.Is(err, limits.ErrMemoryBudget) || drops != 1 {
		t.Errorf("err = %v after %d drops, want ErrMemoryBudget and nothing dropped again", err, drops)
	}
	if b.ChargeSpare(1, "pictures", drop) {
		t.Error("spare bytes charged after a refusal")
	}
}

// TestBudget_ChargeSpareInAPool pins that a conversion gives up what it can do
// without rather than wait for the pool, or be refused as past it.
func TestBudget_ChargeSpareInAPool(t *testing.T) {
	t.Parallel()
	const mib = 1 << 20
	for name, charge := range map[string]func(*limits.Budget) error{
		"of its own": func(b *limits.Budget) error { return b.Charge(60*mib, "boxes") },
		"shared":     func(b *limits.Budget) error { return b.ChargeOnce("font", 60*mib, "fonts") },
	} {
		p := limits.NewPool(100*mib, 1, nil)
		_, b, done := limits.WithBudget(t.Context(), models.Limits{})
		defer done()
		l := p.Conversion(t.Context())
		if _, err := b.Lease(t.Context(), l, false); err != nil {
			t.Fatal(err)
		}
		if err := b.Charge(30*mib, "cells"); err != nil {
			t.Fatal(err)
		}
		drops := 0
		drop := func() { drops++; b.ReleaseSpare(50 * mib) }
		if b.ChargeSpare(90*mib, "pictures", drop) || b.Held() != 30*mib || !b.ChargeSpare(50*mib, "pictures", drop) || p.Stats().Held < 80*mib {
			t.Errorf("%s: %d MiB held, %d of the pool, want 80 with the spare ones that fit", name, b.Held()/mib, p.Stats().Held/mib)
		}
		if err := charge(b); err != nil || drops != 1 || b.Held() != 90*mib || p.Peak() > 100*mib {
			t.Errorf("%s: %v, %d drops, %d MiB held, a peak of %d of the pool", name, err, drops, b.Held()/mib, p.Peak()/mib)
		}
		l.End()
		if p.Stats().Held != 0 {
			t.Errorf("%s: the pool holds %d bytes at the end", name, p.Stats().Held)
		}
	}
}

// TestBudget_ChargeOnce pins the charge of memory a conversion shares: once
// a key, whole for each conversion, and refused as any charge is.
func TestBudget_ChargeOnce(t *testing.T) {
	t.Parallel()
	key := new(int)
	for range 2 {
		_, b, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 100})
		defer done()
		for range 3 {
			if err := b.ChargeOnce(key, 60, "installed fonts"); err != nil {
				t.Fatal(err)
			}
		}
		if b.Held() != 60 {
			t.Errorf("held %d bytes, want the 60 of the key", b.Held())
		}
		if err := b.ChargeOnce(new(int), 60, "installed fonts"); !errors.Is(err, limits.ErrMemoryBudget) || !strings.Contains(err.Error(), "installed fonts") {
			t.Errorf("a second key past the limit: %v", err)
		}
		if err := b.ChargeOnce(key, 60, "installed fonts"); !errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("a charged key after a refusal: %v, want the refusal", err)
		}
	}
	var none *limits.Budget
	if err := none.ChargeOnce(key, 1<<40, "installed fonts"); err != nil {
		t.Errorf("a nil budget: %v", err)
	}
}

// TestBudgetPart locks the budget of a part of a conversion: its own memory
// against its own limit, the shared memory listed for the whole, once each,
// and a refusal that ends the part alone.
func TestBudgetPart(t *testing.T) {
	whole, b, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1000, MaxImagePixels: 7})
	defer done()
	b.SetStrict()
	ctx, part, end := b.Part(whole, 100)
	defer end()
	if limits.BudgetFrom(ctx) != part || !part.Strict() || part.Limits().MaxImagePixels != 7 || part.Limits().MaxConvertMemoryBytes != 100 {
		t.Fatalf("part with the limits %+v, strict %v", part.Limits(), part.Strict())
	}
	for range 2 {
		if err := part.ChargeOnce("font", 600, "fonts"); err != nil {
			t.Fatalf("shared memory is held against the part: %v", err)
		}
	}
	if err := part.Charge(90, "glyph runs"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := part.PassShares(b); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.Held(); got != 600 {
		t.Errorf("the whole holds %d bytes, want the 600 shared", got)
	}
	if err := part.Charge(20, "glyph runs"); !errors.Is(err, limits.ErrMemoryBudget) || ctx.Err() == nil {
		t.Errorf("a part past its limit: %v, ctx %v", err, ctx.Err())
	}
	if b.Err() != nil || whole.Err() != nil {
		t.Errorf("the refusal of a part reached the whole: %v, %v", b.Err(), whole.Err())
	}
	if _, small, end := b.Part(whole, 5000); small.Limits().MaxConvertMemoryBytes != 1000 {
		t.Errorf("a part may hold %d bytes, want the whole's 1000 at most", small.Limits().MaxConvertMemoryBytes)
	} else {
		end()
	}
}

// TestBudget_Passing pins what a conversion laid out in parts gives back
// after each: all the part charged but what the conversion shares or keeps.
func TestBudget_Passing(t *testing.T) {
	t.Parallel()

	_, b, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1000})
	defer done()
	if err := b.Charge(100, "boxes"); err != nil {
		t.Fatal(err)
	}
	before := b.Passing()
	if err := b.ChargeOnce(new(int), 60, "installed fonts"); err != nil {
		t.Fatal(err)
	}
	if err := b.Charge(50, "a picture the parts share"); err != nil {
		t.Fatal(err)
	}
	b.Keep(50)
	if err := b.Charge(30, "boxes"); err != nil {
		t.Fatal(err)
	}
	if got := b.Passing() - before; got != 30 {
		t.Errorf("the part passes %d bytes, want 30", got)
	}
	b.Release(b.Passing() - before)
	if b.Held() != 210 {
		t.Errorf("held %d, want 210", b.Held())
	}
	if none := limits.BudgetFrom(context.Background()); none.Passing() != 0 {
		t.Error("a conversion without a budget passes bytes")
	}
	limits.BudgetFrom(context.Background()).Keep(1)
}
