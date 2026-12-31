package odt

import (
	"context"
	"math"
	"strconv"
	"strings"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// frameFill sets the background of st, the box of a text frame, to the
// area fill its graphic properties p name (ODF 1.3, Part 3, 20.142
// draw:fill): a colour, a gradient or a bitmap, made as transparent as
// draw:opacity, the mean of a draw:opacity-name gradient's ends or
// style:background-transparency say, in that order; w and h are the
// box's size, 0 when unknown, or a hatch ([builder.hatchFill]). It
// reports whether the fill names one of those kinds.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/fdo81223.odt prints its frame of
//     draw:fill solid and style:background-transparency 100%, whose colour
//     is the default graphic style's, unfilled.
//   - libreoffice/odt: odfexport/framebackgrounds.odt prints frames of a
//     colour at 55% opacity, of a linear gradient and of a tiled bitmap.
//   - libreoffice/odt: odfimport/fdo90130-2.odt prints its frame's
//     radial gradient, yellow at the centre.
func (b *builder) frameFill(st *css.Style, p odf.Props, w, h float64) bool {
	alpha, graded := b.fillAlpha(p)
	switch p.Get("draw:fill") {
	case "solid":
		if col, ok := odf.ParseColor(p.Get("draw:fill-color")); ok {
			st.BackgroundColor = col.CSS()
			st.BackgroundColor.A *= alpha
		}
	case "gradient":
		if g := b.draws().Gradients[p.Get("draw:fill-gradient-name")]; g != nil {
			st.BackgroundGradient = b.cssGradient(g, alpha, w, h)
		}
	case "bitmap":
		b.fillImage(st, p)
		return true
	case "hatch":
		b.hatchFill(st, p, alpha)
	default:
		return false
	}
	if graded {
		b.warn("fill-opacity-gradient", warn.ContentUnsupported, warn.Approximated, "a transparency gradient is drawn at its mean opacity")
	}
	return true
}

// fillAlpha returns the opacity the graphic properties p give an area fill,
// and whether it is the mean of a gradient's.
func (b *builder) fillAlpha(p odf.Props) (alpha float64, graded bool) {
	alpha = 1
	switch {
	case p.Has("draw:opacity"):
		if v, ok := odf.Percent(p.Get("draw:opacity")); ok {
			alpha = numeric.Unit(v)
		}
	case p.Has("draw:opacity-name"):
		if g := b.draws().Opacities[p.Get("draw:opacity-name")]; g != nil {
			alpha = numeric.Unit(float64(g.StartValue+g.EndValue) / 2)
			graded = g.StartValue != g.EndValue
		}
	case p.Has("style:background-transparency"):
		if v, ok := odf.Percent(p.Get("style:background-transparency")); ok {
			alpha = numeric.Unit(1 - v)
		}
	}
	return alpha, graded
}

// writerHatchScale is how much wider apart Writer draws the lines of a
// hatch that fills a page or a frame than draw:distance says: it reads
// the distance, kept in hundredths of a millimetre, as twips, 2540/1440
// times the length.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/sw_hatch.odt fills its page with a hatch
//     of draw:distance 0.203 cm whose lines print 10.15 points apart.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, page and frame
//     hatches of 0.2, 0.5 and 1 cm print their lines 10, 25 and 50 points
//     apart, single, double and triple alike.
const writerHatchScale = 2540.0 / 1440

// hatchURL returns the URL of the picture that draws the hatch name, a
// draw:hatch of the document, over the area it fills ([builder.hatchPicture]).
func hatchURL(name string, alpha float64) string {
	return "hatch:" + strconv.FormatFloat(alpha, 'g', -1, 64) + ":" + name
}

// hatchFill sets the background of st to the hatch a draw:fill hatch names
// (ODF 1.3, Part 3, 20.145 draw:fill-hatch-name, 16.42.5 draw:hatch): its
// lines over the whole area, alpha opaque, over draw:fill-color when
// draw:fill-hatch-solid is true (20.146).
func (b *builder) hatchFill(st *css.Style, p odf.Props, alpha float64) {
	if p.Get("draw:fill-hatch-solid") == "true" {
		if col, ok := odf.ParseColor(p.Get("draw:fill-color")); ok {
			st.BackgroundColor = col.CSS()
			st.BackgroundColor.A *= alpha
		}
	}
	name := p.Get("draw:fill-hatch-name")
	if b.draws().Hatches[name] == nil {
		return
	}
	st.BackgroundImage = hatchURL(name, alpha)
	st.BackgroundRepeat = [2]css.Repeat{css.RepeatNoRepeat, css.RepeatNoRepeat}
	st.BackgroundSize = css.BackgroundSize{Kind: css.SizeExplicit, Width: css.Dimension{Kind: css.Percent, Value: 1}, Height: css.Dimension{Kind: css.Percent, Value: 1}}
}

// hatchPicture returns the vector picture of a [hatchURL], nil for any
// other URL or a hatch the document lacks: the hatch over the rectangle it is
// drawn into, in Writer's spacing ([writerHatchScale]).
func (b *builder) hatchPicture(u string) *layout.Picture {
	rest, ok := strings.CutPrefix(u, "hatch:")
	if !ok {
		return nil
	}
	a, name, ok := strings.Cut(rest, ":")
	alpha, err := strconv.ParseFloat(a, 64)
	h := b.draws().Hatches[name]
	if !ok || err != nil || h == nil {
		return nil
	}
	col := typeset.Color(h.Color.CSS())
	col.A = numeric.Unit(alpha)
	style := office.ParseHatchStyle(h.Style)
	return &layout.Picture{
		Width: 1, Height: 1, NoNaturalWidth: true, NoNaturalHeight: true, NoRatio: true,
		Vector: func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
			return office.Hatch(limits.BudgetFrom(ctx), style, h.Distance*writerHatchScale, h.Rotation, col, typeset.RectOps(r), r)
		},
	}
}

// draws returns the document's drawing styles, indexed on first use.
func (b *builder) draws() *odf.DrawStyles {
	if b.drawStyles == nil {
		b.drawStyles = odf.NewDrawStyles(limits.BudgetFrom(b.ctx), b.pkg)
	}
	return b.drawStyles
}

// gradient returns the paint of the draw:gradient g, its colours alpha
// opaque ([odf.Gradient.Paint]), with a warning for one drawn as another
// kind. Every area of the style holds its own copy, which is charged: a
// refusal stops the conversion, which reports it.
func (b *builder) gradient(g *odf.Gradient, alpha float64) shape.Paint {
	p, near := g.Paint(alpha)
	if near != "" {
		b.warn("gradient-"+g.Style, warn.ContentUnsupported, warn.Approximated, near)
	}
	if !limits.BudgetFrom(b.ctx).Take(int64(len(p.Stops)), int64(unsafe.Sizeof(css.GradientStop{})), "gradient stops") {
		p.Stops = nil
	}
	return p
}

// cssGradient returns the CSS gradient that paints the draw:gradient g over
// a w by h box, h 0 while it waits for its content, its colours alpha opaque
// ([builder.gradient]).
func (b *builder) cssGradient(g *odf.Gradient, alpha, w, h float64) *css.Gradient {
	p := b.gradient(g, alpha)
	pct := func(v float64) css.Dimension { return css.Dimension{Kind: css.Percent, Value: v} }
	out := &css.Gradient{Kind: css.LinearGradient, Angle: p.Angle + 90, Stops: make([]css.GradientStop, len(p.Stops))}
	for i, st := range p.Stops {
		out.Stops[i] = css.GradientStop{Color: css.Color(st.Color), Position: pct(st.Offset)}
	}
	if !p.Radial {
		return out
	}
	out.Kind, out.Size, out.Center = css.RadialGradient, css.RadialExplicit, [2]css.Dimension{pct(g.CX), pct(g.CY)}
	if out.Circle = p.Circle && w > 0 && h > 0; out.Circle {
		out.Radius[0] = css.Pts(math.Sqrt(float64(w*w)+float64(h*h)) / 2)
	} else {
		// The ellipse through the box's corners, which a circle is drawn as
		// too in a box whose height is not known.
		out.Radius = [2]css.Dimension{pct(math.Sqrt2 / 2), pct(math.Sqrt2 / 2)}
	}
	return out
}
