package svg

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// eachFill calls yield for each path d fills when drawn w by h CSS pixels
// large, in paint order.
func eachFill(d *Document, w, h float64, yield func(*typeset.Path)) {
	var walk func([]typeset.Fragment)
	walk = func(l []typeset.Fragment) {
		for _, f := range l {
			switch f := f.(type) {
			case *typeset.Group:
				walk(f.Content)
			case *typeset.Path:
				if f.Fill != nil {
					yield(f)
				}
			}
		}
	}
	walk(d.Draw(context.Background(), typeset.Rect{Width: w * ptPerPx, Height: h * ptPerPx}))
}

// drawnFills returns the colors [eachFill] fills.
func drawnFills(d *Document, w, h float64) []typeset.Color {
	var out []typeset.Color
	eachFill(d, w, h, func(p *typeset.Path) { out = append(out, p.Fill.Color) })
	return out
}

// drawnWidth returns how far right [eachFill] reaches, in user units.
func drawnWidth(d *Document, w, h float64) float64 {
	var x float64
	eachFill(d, w, h, func(p *typeset.Path) {
		for _, op := range p.Ops {
			x = max(x, op.P[0].X)
		}
	})
	return x
}

func parseSized(t testing.TB, ctx context.Context, src string) *Document {
	t.Helper()
	d, err := Parse(ctx, []byte(src), Options{ViewportAsDrawn: true})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

const sizedSource = `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="200" viewBox="0 0 200 100"><style>
	rect { fill: #0f0 } circle { display: none } path { fill: #00f }
	@media (max-width: 250px) { rect { fill: #f00 } }
	@media (height <= 60px) { circle { display: inline } }
	@media (orientation: portrait) { rect { fill: #000 } }
	@media (min-aspect-ratio: 5/1) { rect { display: none } }
	@media (max-width: 100px) { @media (min-width: 90px) { @layer { path { display: none } } rect { fill: #fff } } }
	</style><rect width="200" height="100"/><circle r="9"/><path d="M0 0h1v1z"/></svg>`

func TestDraw_MediaQueriesSeeTheDrawnSize(t *testing.T) {
	lime, red, black, white, blue := typeset.Color{G: 1, A: 1}, typeset.Color{R: 1, A: 1}, typeset.Color{A: 1}, typeset.Color{R: 1, G: 1, B: 1, A: 1}, typeset.Color{B: 1, A: 1}
	d := parseSized(t, t.Context(), sizedSource)
	for range 2 {
		for _, tc := range []struct {
			w, h float64
			want []typeset.Color
		}{
			{400, 200, []typeset.Color{lime, blue}},
			{251, 200, []typeset.Color{lime, blue}},
			{250.4, 200, []typeset.Color{red, blue}},
			{250.5, 200, []typeset.Color{lime, blue}},
			{200, 60, []typeset.Color{red, black, blue}},
			{120, 121, []typeset.Color{black, blue}},
			{500, 100, []typeset.Color{blue}},
			{95, 80, []typeset.Color{white}},
			{0.2, 0.1, []typeset.Color{black, black, blue}},
		} {
			if got := drawnFills(d, tc.w, tc.h); !slices.Equal(got, tc.want) {
				t.Errorf("drawn %g by %g, it fills %v, want %v", tc.w, tc.h, got, tc.want)
			}
		}
	}
	natural, err := Parse(t.Context(), []byte(sizedSource), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := drawnFills(natural, 100, 50), []typeset.Color{lime, blue}; !slices.Equal(got, want) {
		t.Errorf("without ViewportAsDrawn it fills %v, want %v", got, want)
	}
}

func TestDraw_ViewportUnitsSeeTheDrawnSize(t *testing.T) {
	for _, attr := range []string{`width="50vw"`, `width="50svw"`, `style="width:calc(40VW + 10vi)"`, `width="1" style="--w:50dvw;width:var(--w)"`, `width="50cqw"`, `style="width:if(media(width > 150px):100px;else:50px)"`} {
		d := parseSized(t, t.Context(), `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="200"><rect height="9" `+attr+`/></svg>`)
		for _, w := range []float64{200, 100, 200} {
			if got, want := drawnWidth(d, w, 100), w/2; math.Abs(got-want) > 0.01 {
				t.Errorf("%s drawn %g wide spans %g pixels, want %g", attr, w, got, want)
			}
		}
	}
}

// TestDraw_SizesShareWhatTheyCan checks that a drawing whose size changes
// nothing has one set of styles, and one whose media queries answer alike at
// two sizes one drawing.
func TestDraw_SizesShareWhatTheyCan(t *testing.T) {
	for _, src := range []string{
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 9 9"><style>rect{fill:red}@media print{rect{fill:blue}}@media (prefers-color-scheme:dark){rect{fill:#fff}}</style><rect width="9" height="9"/></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 9 9"><path id="a5vw" class="b-9vh" d="M0 0h9v9z"/><text>vw 5 v</text></svg>`,
	} {
		if parseSized(t, t.Context(), src).sizing != nil {
			t.Errorf("the drawing is styled at each size: %s", src)
		}
	}
	d := parseSized(t, t.Context(), sizedSource)
	for i := range 1000 {
		drawnFills(d, 110+float64(i%100), 70)
	}
	if n := len(d.sizing.sized); n != 2 {
		t.Errorf("%d drawings are kept, want 2", n)
	}
}

// TestDraw_SizesAreBounded checks that the styles of each size are charged:
// many sizes of a large drawing end with the limit's error, those of a small
// one hold no more than the drawings kept.
func TestDraw_SizesAreBounded(t *testing.T) {
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	d := parseSized(t, ctx, `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="200"><rect width="50vw" height="9"/></svg>`)
	draw := func(d *Document, w int) { d.Draw(ctx, typeset.Rect{Width: float64(w), Height: 100}) }
	for w := range 2000 {
		draw(d, w+1)
	}
	if err := mem.Err(); err != nil || mem.Held() > 1<<20 {
		t.Errorf("2,000 sizes of a small drawing hold %d bytes: %v", mem.Held(), err)
	}
	var sheet strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&sheet, "@media (min-width:%dpx){.c%d{fill:red}}", i, i)
	}
	d = parseSized(t, ctx, `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="200"><style>`+sheet.String()+`</style>`+strings.Repeat(`<rect class="c1" width="9" height="9"/>`, 2000)+`</svg>`)
	for w := 0; w < 2000 && mem.Err() == nil; w++ {
		draw(d, w+1)
	}
	if limits.Field(mem.Err()) != "MaxConvertMemoryBytes" {
		t.Errorf("2,000 sizes of a large drawing end with %v", mem.Err())
	}
}
