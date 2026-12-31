package slides

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestShapeText_SizesBox checks the box a text sizes: along its lines and
// across them, larger and smaller, from the edge its anchors name, for a text
// area that is a part of the box, for vertical lines and for a turned shape.
func TestShapeText_SizesBox(t *testing.T) {
	at := typeset.Rect{X: 100, Y: 200, Width: 60, Height: 40}
	draw := func(set func(s *Shape)) typeset.Rect {
		s := box(at.X, at.Y, at.Width, at.Height, para("Alpha bravo charlie delta", RunStyle{Families: []string{"Liberation Sans"}, Size: 10, Color: css.Color{A: 1}}))
		s.Text.Insets = [4]float64{1, 2, 3, 4}
		s.Text.FontLineSpacing, s.Text.Wrap = true, false
		s.Line = Line{Width: 1, Color: red}
		set(s)
		d := deck(&Slide{Shapes: []*Shape{s}})
		d.Fallback = text.FallbackLibreOffice
		var ps []placedPath
		paths(convert(t, d, office.Options{}).Pages[0].Content, typeset.Identity, &ps)
		if len(ps) != 1 {
			t.Fatalf("%d paths, want the outline", len(ps))
		}
		return ps[0].bounds()
	}
	// The line is 110.1 points long and 11.2 high.
	one := draw(func(s *Shape) { s.Text.SizeAlong, s.Text.SizeAcross, s.Text.SizeDown = true, true, true })
	w, h := one.Width, one.Height
	if !near(w, 110.1+6, 0.1) || !near(h, 11.2+4, 0.1) {
		t.Fatalf("a line takes %g by %g points", w, h)
	}
	sin, cos := math.Sincos(math.Pi / 6)
	for _, tt := range []struct {
		name string
		set  func(s *Shape)
		want typeset.Rect
	}{
		{"both, from the top", func(s *Shape) { s.Text.SizeAlong, s.Text.SizeAcross, s.Text.SizeDown = true, true, true }, typeset.Rect{X: 130 - w/2, Y: 200, Width: w, Height: h}},
		{"from the left and the middle", func(s *Shape) {
			s.Text.SizeAlong, s.Text.SizeAcross, s.Text.SizeDown = true, true, true
			s.Text.HorizontalAnchor, s.Text.Anchor = HorizontalLeft, AnchorMiddle
		}, typeset.Rect{X: 100, Y: 220 - h/2, Width: w, Height: h}},
		{"from the right and the bottom", func(s *Shape) {
			s.Text.SizeAlong, s.Text.SizeAcross, s.Text.SizeDown = true, true, true
			s.Text.HorizontalAnchor, s.Text.Anchor = HorizontalEnd, AnchorBottom
		}, typeset.Rect{X: 160 - w, Y: 240 - h, Width: w, Height: h}},
		{"only larger", func(s *Shape) { s.Text.SizeAlong, s.Text.SizeAcross = true, true }, typeset.Rect{X: 130 - w/2, Y: 200, Width: w, Height: 40}},
		{"neither", func(*Shape) {}, at},
		{"vertical lines", func(s *Shape) {
			s.Text.SizeAlong, s.Text.SizeAcross, s.Text.SizeDown = true, true, true
			s.Text.Vertical, s.Text.Insets = css.VerticalRL, [4]float64{4, 1, 2, 3}
		}, typeset.Rect{X: 160 - h, Y: 220 - w/2, Width: h, Height: w}},
		{"a text area of half the box", func(s *Shape) {
			s.Text.SizeAlong, s.Text.SizeAcross, s.Text.SizeDown = true, true, true
			s.Geometry = &shape.Geometry{Preset: "diamond"}
		}, typeset.Rect{X: 130 - w, Y: 200, Width: 2 * w, Height: 2 * h}},
		{"sideways lines", func(s *Shape) {
			s.Text.SizeAlong, s.Text.SizeAcross, s.Text.SizeDown = true, true, true
			s.Text.Vertical = css.SidewaysLR
		}, at},
	} {
		if got := draw(tt.set); !rectNear(got, tt.want, 0.05) {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
	// A turned box keeps its corner: its text sizes it before its turn.
	got := draw(func(s *Shape) {
		s.Text.SizeAlong, s.Text.SizeAcross, s.Text.SizeDown = true, true, true
		s.Text.HorizontalAnchor, s.Rotation = HorizontalLeft, 30
	})
	x, y := 130-30*cos+20*sin, 220-30*sin-20*cos
	if want := (typeset.Rect{X: x - h*sin, Y: y, Width: w*cos + h*sin, Height: w*sin + h*cos}); !rectNear(got, want, 0.05) {
		t.Errorf("turned: %+v, want %+v", got, want)
	}
}
