package officefx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// square returns the source of a 20 point square at (10, 10).
func square() *Source {
	r := typeset.Rect{X: 10, Y: 10, Width: 20, Height: 20}
	ops := []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 10, Y: 10}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 30, Y: 10}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 30, Y: 30}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 10, Y: 30}}},
		{Kind: typeset.ClosePath},
	}
	return &Source{Paths: []effect.Path{{Ops: ops}}, Bounds: r, Color: typeset.Color{B: 1, A: 1}}
}

// every returns one of each effect.
func every() *css.OfficeEffects {
	return &css.OfficeEffects{
		Reflection: &css.OfficeReflection{Blur: 0.5, StartAlpha: 0.5, EndPos: 0.5, FadeDir: 90, SX: 1, SY: -1, Align: css.RectAlign{Y: 1}},
		Shadow:     &css.OfficeShadow{Color: css.Color{A: 0.5}, Blur: 6, Dist: 5, SX: 1, SY: 1},
		Glow:       &css.OfficeGlow{Color: css.Color{R: 1, A: 0.4}, Radius: 6},
	}
}

func TestUnder_PaintsReflectionShadowGlowInOrder(t *testing.T) {
	var px effect.Page
	frags, _, err := Under(context.Background(), square(), every(), &px)
	if err != nil {
		t.Fatal(err)
	}
	if len(frags) != 3 {
		t.Fatalf("%d fragments, want 3", len(frags))
	}
	refl, shadow, glow := frags[0].(*typeset.Image), frags[1].(*typeset.Image), frags[2].(*typeset.Image)
	for i, img := range []*typeset.Image{refl, shadow, glow} {
		if img.Parent != nil || img.Source == nil || img.Source.Alpha == nil {
			t.Errorf("image %d: %+v, want an artifact with a soft mask", i, img)
		}
	}
	// The reflection hangs from the square's bottom, within its blur's
	// margin.
	if y := refl.Rect.Y; y < 29 || y > 30 {
		t.Errorf("reflection starts at %.2f, want the bottom 30 less its margin", y)
	}
	// The shadow is moved 5 points right: its box's centre lies 5 points
	// right of the square's.
	if c := shadow.Rect.X + shadow.Rect.Width/2; c < 24.5 || c > 25.5 {
		t.Errorf("shadow centred at %.2f, want 25", c)
	}
	// The glow reaches its radius out of the square on every side.
	if glow.Rect.X > 10-5.5 || glow.Rect.X+glow.Rect.Width < 30+5.5 {
		t.Errorf("glow over %+v, want 6 points out of the square", glow.Rect)
	}
}

// TestUnder_SameBytesOnEveryArchitecture pins the SHA-256 of the samples
// and soft masks every effect writes for a fixed input: the effect engine
// and this package compute in integers and in rounded products, so amd64
// and arm64 write the same bytes.
func TestUnder_SameBytesOnEveryArchitecture(t *testing.T) {
	var px effect.Page
	src := square()
	frags, _, err := Under(context.Background(), src, every(), &px)
	if err != nil {
		t.Fatal(err)
	}
	src.Content = []typeset.Fragment{&typeset.Path{Ops: src.Paths[0].Ops, Fill: &typeset.Fill{Color: typeset.Color{G: 1, A: 1}}}}
	soft, _, err := Content(context.Background(), src, &css.OfficeEffects{SoftEdge: 4}, &px)
	if err != nil {
		t.Fatal(err)
	}
	frags = append(frags, soft)
	want := []string{
		"d3797929959efa93",
		"2d8b3dc335b8c794",
		"ff2c1c95edc6f100",
		"a624fda508aac586",
	}
	for i, f := range frags {
		img := f.(*typeset.Image)
		h := sha256.New()
		h.Write(img.Source.Samples)
		h.Write(img.Source.Alpha)
		if got := hex.EncodeToString(h.Sum(nil))[:16]; got != want[i] {
			t.Errorf("effect %d: %s, want %s", i, got, want[i])
		}
	}
}

// TestUnder_PagePixelsSpent checks that effects past the page's pixels are
// drawn coarser, over the same area, and say so.
func TestUnder_PagePixelsSpent(t *testing.T) {
	var px, fresh effect.Page
	for px.Take(effect.Resolution{W: 1 << 13, H: 1 << 13}) {
	}
	frags, notes, err := Under(context.Background(), square(), every(), &px)
	if err != nil || !notes.Reduced {
		t.Errorf("notes %+v, error %v, want the effects reduced", notes, err)
	}
	want, _, err := Under(context.Background(), square(), every(), &fresh)
	if err != nil || len(frags) != len(want) {
		t.Fatalf("%d fragments past the page's pixels, want %d (%v)", len(frags), len(want), err)
	}
	for i := range frags {
		got, full := frags[i].(*typeset.Image), want[i].(*typeset.Image)
		if n := got.Source.Width * got.Source.Height; n > 1<<12 {
			t.Errorf("effect %d takes %d pixels, want at most 4096", i, n)
		}
		if math.Abs(got.Rect.X-full.Rect.X) > 0.01 || math.Abs(got.Rect.Width-full.Rect.Width) > full.Rect.Width/20 {
			t.Errorf("effect %d covers %v, want about %v", i, got.Rect, full.Rect)
		}
	}
}

func TestSincosDeg_Exact(t *testing.T) {
	for _, tc := range []struct{ deg, s, c float64 }{{0, 0, 1}, {90, 1, 0}, {180, 0, -1}, {270, -1, 0}, {-90, -1, 0}, {450, 1, 0}} {
		s, c := sincosDeg(tc.deg)
		if s != tc.s || c != tc.c {
			t.Errorf("sincos(%v) = %v, %v, want %v, %v", tc.deg, s, c, tc.s, tc.c)
		}
	}
}

// TestUnder_ShadowSkewsBeforeScaling checks that a shadow skewed and
// scaled about the bottom right of its square is skewed first, as Word
// and PowerPoint draw a perspective shadow: the top-left corner, 20 points
// above the bottom, moves 20 points left by a skew of 45 degrees, not the
// 5 points left a skew after a vertical scale of a quarter moves it.
func TestUnder_ShadowSkewsBeforeScaling(t *testing.T) {
	var px effect.Page
	fx := &css.OfficeEffects{Shadow: &css.OfficeShadow{Color: css.Color{A: 1}, Blur: 1.5, SX: 1, SY: 0.25, KX: 45, Align: css.RectAlign{X: 1, Y: 1}}}
	frags, _, err := Under(context.Background(), square(), fx, &px)
	if err != nil || len(frags) != 1 {
		t.Fatalf("%d fragments, error %v, want the shadow", len(frags), err)
	}
	r := frags[0].(*typeset.Image).Rect
	if left := r.X + 1.5; math.Abs(left-(-10)) > 0.5 {
		t.Errorf("shadow's left edge at %.2f, want -10", left)
	}
	if top := r.Y + 1.5; math.Abs(top-25) > 0.5 {
		t.Errorf("shadow's top edge at %.2f, want 25, a quarter of the square above its bottom", top)
	}
}

// TestUnder_ShadowOfOnePaint checks that the shadow of a shape of one
// translucent paint, a fill or a line, has its alpha and the corners of its
// line, and that one of a shape of two paints is opaque.
func TestUnder_ShadowOfOnePaint(t *testing.T) {
	ops := square().Paths[0].Ops
	fill := &typeset.Fill{Color: typeset.Color{R: 1, A: 0.4}}
	line := &typeset.Stroke{Color: typeset.Color{R: 1, A: 0.4}, Width: 4}
	for _, tc := range []struct {
		name         string
		fill         *typeset.Fill
		line         *typeset.Stroke
		left         float64
		edge, center uint8
	}{
		{"fill", fill, nil, 10, 102, 102},
		{"line", nil, line, 8, 102, 0},
		{"both", fill, line, 8, 255, 255},
	} {
		p := &typeset.Path{Ops: ops, Fill: tc.fill, Stroke: tc.line}
		src := &Source{Paths: Outlines(nil, p), Bounds: square().Bounds, Content: []typeset.Fragment{p}}
		var px effect.Page
		frags, _, err := Under(t.Context(), src, &css.OfficeEffects{Shadow: &css.OfficeShadow{Color: css.Color{A: 1}, SX: 1, SY: 1}}, &px)
		if err != nil || len(frags) != 1 {
			t.Fatalf("%s: %d fragments, error %v", tc.name, len(frags), err)
		}
		im := frags[0].(*typeset.Image)
		pix, err := im.Source.Decode(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		at := func(x, y float64) uint8 {
			px, py := (x-im.Rect.X)*float64(im.Source.Width)/im.Rect.Width, (y-im.Rect.Y)*float64(im.Source.Height)/im.Rect.Height
			_, _, _, a := pix.At(int(px), int(py)).RGBA()
			return uint8(a >> 8)
		}
		if corner, center := at(tc.left+0.3, tc.left+0.3), at(20, 20); corner != tc.edge || center != tc.center {
			t.Errorf("%s: alpha %d in the corner and %d in the middle, want %d and %d", tc.name, corner, center, tc.edge, tc.center)
		}
	}
}

// TestContent_TranslucentFill checks that a fill overlay fills a translucent
// shape whole, and that the shadow inside a translucent fill, lined or not,
// lets through what the fill does.
func TestContent_TranslucentFill(t *testing.T) {
	const alpha = 0.4
	for _, line := range []*typeset.Stroke{nil, {Color: typeset.Color{A: 1}, Width: 2}} {
		p := &typeset.Path{Ops: square().Paths[0].Ops, Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: alpha}}, Stroke: line}
		src := &Source{Paths: Outlines(nil, p), Fills: square().Paths, Bounds: square().Bounds, Content: []typeset.Fragment{p}}
		center := func(f typeset.Fragment) uint8 {
			im := f.(*typeset.Image)
			pix, err := im.Source.Decode(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			px, py := (20-im.Rect.X)*float64(im.Source.Width)/im.Rect.Width, (20-im.Rect.Y)*float64(im.Source.Height)/im.Rect.Height
			_, _, _, a := pix.At(int(px), int(py)).RGBA()
			return uint8(a >> 8)
		}
		var px effect.Page
		drawn, _, err := Content(t.Context(), src, &css.OfficeEffects{FillOverlay: &css.OfficeOverlay{Color: css.Color{B: 1, A: 1}}}, &px)
		if err != nil {
			t.Fatal(err)
		}
		if a := center(drawn); a != 255 {
			t.Errorf("line %v: overlaid alpha %d, want 255", line != nil, a)
		}
		inner, _, err := Inner(t.Context(), src, &css.OfficeEffects{InnerShadow: &css.OfficeShadow{Color: css.Color{A: 1}, Blur: 2}}, &px)
		if err != nil {
			t.Fatal(err)
		}
		if a, want := float64(center(inner)), 255*alpha*(1-alpha); math.Abs(a-want) > 3 {
			t.Errorf("line %v: inner shadow alpha %.0f, want %.0f", line != nil, a, want)
		}
	}
}

// TestOverlayContent_Outline checks that an overlay kept by a coverage paints a
// translucent content opaque where the coverage is whole, by the coverage on
// its outline, and nothing on a pixel of the outline the content leaves empty.
func TestOverlayContent_Outline(t *testing.T) {
	surface := func(f effect.Format, pix ...uint8) *effect.Surface {
		s, err := effect.New(t.Context(), f, len(pix)/int(f), 1, effect.Grid{})
		if err != nil {
			t.Fatal(err)
		}
		copy(s.Pix, pix)
		return s
	}
	c := surface(effect.RGBA, 0, 0, 0, 0, 0, 0, 128, 128, 0, 0, 128, 128, 0, 0, 0, 0)
	layer := surface(effect.RGBA, 255, 0, 0, 255, 255, 0, 0, 255, 255, 0, 0, 255, 255, 0, 0, 255)
	cover := surface(effect.Coverage, 255, 255, 100, 100)
	if err := OverlayContent(t.Context(), c, layer, cover, effect.Normal); err != nil {
		t.Fatal(err)
	}
	for i, want := range []uint8{255, 255, 100, 0} {
		if got := c.Pix[4*i+3]; got != want {
			t.Errorf("pixel %d: alpha %d, want %d", i, got, want)
		}
	}
}

// TestReflectionMap locks the map of a full reflection aligned bottom
// left: the bounds mirrored about their bottom edge, then moved dist down.
func TestReflectionMap(t *testing.T) {
	t.Parallel()
	b := typeset.Rect{X: 10, Y: 10, Width: 40, Height: 20}
	m := ReflectionMap(&css.OfficeReflection{SX: 1, SY: -1, Dist: 5, Dir: 90, Align: css.RectAlign{X: 0, Y: 1}}, b)
	for _, c := range [][4]float64{{10, 10, 10, 55}, {50, 30, 50, 35}} {
		if x, y := m.ApplyXY(c[0], c[1]); math.Abs(x-c[2]) > 1e-9 || math.Abs(y-c[3]) > 1e-9 {
			t.Errorf("(%g, %g) maps to (%g, %g), want (%g, %g)", c[0], c[1], x, y, c[2], c[3])
		}
	}
}
