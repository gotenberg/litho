package odt

import (
	"context"
	"math"
	"net/url"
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
// draw:opacity, draw:opacity-name or style:background-transparency say, in
// that order; w and h are the box's size, 0 when unknown, or a hatch
// ([builder.hatchFill]). It reports whether the fill names one of those
// kinds.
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
//   - libreoffice/odt: odfexport/framebackgrounds.odt fades the color, the
//     gradient and the hatches of its frames of a draw:opacity-name from top
//     to bottom.
func (b *builder) frameFill(st *css.Style, p odf.Props, w, h float64) bool {
	alpha, fade := b.fillAlpha(p)
	switch p.Get("draw:fill") {
	case "solid":
		b.fillColor(st, p, alpha, fade, w, h)
	case "gradient":
		name := p.Get("draw:fill-gradient-name")
		if g := b.draws().Gradients[name]; g != nil && fade != nil {
			coverBox(st, fadedURL(p.Get("draw:opacity-name"), "gradient:"+name))
		} else if g != nil {
			st.BackgroundGradient = cssGradient(g, b.gradient(g.Paint(alpha)), w, h)
		}
	case "bitmap":
		b.fillImage(st, p)
	case "hatch":
		b.hatchFill(st, p, alpha, fade, w, h)
	default:
		return false
	}
	return true
}

// on makes c the color the text built next sits on ([builder.autoColor]), that
// of the text around it when c is none, and returns what puts that back.
func (b *builder) on(c css.Color) func() {
	back := b.backdrop
	if c.A > 0 {
		b.backdrop = c
	}
	return func() { b.backdrop = back }
}

// behindShape returns the color the text of a drawing shape of the graphic
// properties p sits on ([odf.DrawStyles.Behind]), none for a shape without a
// fill.
func (b *builder) behindShape(p odf.Props) css.Color {
	if b.pictureColors.Picture == nil {
		b.pictureColors = odf.PictureColors{Warn: b.warn, Picture: func(img *odf.Element) *layout.Picture {
			return b.picture(img.A(odf.NSXLink, "href"), img.Child(odf.NSOffice, "binary-data"))
		}}
	}
	return b.draws().Behind(p, "solid").Color(b.ctx, &b.pictureColors)
}

// behindFrame returns the color the text of the text frame of geometry g, its
// box st, sits on: that of its draw:fill, else its fo:background-color, else
// none.
func (b *builder) behindFrame(st *css.Style, g frameGeom) css.Color {
	if g.bare {
		return b.behindShape(g.props)
	}
	if f := b.draws().BehindFrame(g.props); f.Paints() {
		return f.Color(b.ctx, &b.pictureColors)
	}
	return st.BackgroundColor
}

// fillColor sets the background of st, a w by h box, to the draw:fill-color
// of the graphic properties p, alpha opaque, or as opaque as the opacity
// gradient fade is at each point.
func (b *builder) fillColor(st *css.Style, p odf.Props, alpha float64, fade *odf.Gradient, w, h float64) {
	col, ok := odf.ParseColor(p.Get("draw:fill-color"))
	switch {
	case !ok:
	case fade != nil:
		st.BackgroundGradient = cssGradient(fade, b.gradient(fade.Fade(typeset.Color(col.CSS()))), w, h)
	default:
		st.BackgroundColor = col.CSS()
		st.BackgroundColor.A *= alpha
	}
}

// coverBox sets the background picture of st to the picture of the URL u,
// drawn once over the whole box.
func coverBox(st *css.Style, u string) {
	whole := css.Dimension{Kind: css.Percent, Value: 1}
	st.BackgroundImage = u
	st.BackgroundRepeat = [2]css.Repeat{css.RepeatNoRepeat, css.RepeatNoRepeat}
	st.BackgroundSize = css.BackgroundSize{Kind: css.SizeExplicit, Width: whole, Height: whole}
}

// fillAlpha returns how opaque the graphic properties p make an area fill, as
// [odf.DrawStyles.Opacity] reads them, else by style:background-transparency.
func (b *builder) fillAlpha(p odf.Props) (alpha float64, fade *odf.Gradient) {
	if v, ok := odf.Percent(p.Get("style:background-transparency")); ok && !p.Has("draw:opacity") && !p.Has("draw:opacity-name") {
		return numeric.Unit(1 - v), nil
	}
	return b.draws().Opacity(p)
}

// fadedURL returns the URL of the picture of the URL u as opaque at each point
// as the opacity gradient name, a draw:opacity of the document, is there
// ([builder.fadedPicture]).
func fadedURL(name, u string) string { return "fade:" + url.QueryEscape(name) + ":" + u }

// fadedPicture returns the picture of a [fadedURL], nil for any other URL: a
// hatch ([hatchURL]) or the draw:gradient that gradient: names, over the
// rectangle it is drawn into, under the opacity gradient.
func (b *builder) fadedPicture(u string) *layout.Picture {
	rest, ok := strings.CutPrefix(u, "fade:")
	if !ok {
		return nil
	}
	name, u, _ := strings.Cut(rest, ":")
	name, err := url.QueryUnescape(name)
	g := b.draws().Opacities[name]
	if err != nil || g == nil {
		return nil
	}
	fade := b.gradient(g.Fade(typeset.Color{A: 1}))
	pic := b.hatchPicture(u)
	if name, ok := strings.CutPrefix(u, "gradient:"); ok && b.draws().Gradients[name] != nil {
		g := b.draws().Gradients[name]
		paint := b.gradient(g.Paint(1))
		pic = overBox(func(_ context.Context, r typeset.Rect) []typeset.Fragment {
			return shape.Fill(typeset.RectOps(r), r, paint)
		})
	}
	if pic == nil {
		return nil
	}
	return overBox(func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		return shape.Faded(typeset.RectOps(r), r, fade, pic.Vector(ctx, r))
	})
}

// overBox returns the picture that draw draws over the rectangle it is given,
// of no size and no proportions of its own.
func overBox(draw func(ctx context.Context, r typeset.Rect) []typeset.Fragment) *layout.Picture {
	return &layout.Picture{Width: 1, Height: 1, NoNaturalWidth: true, NoNaturalHeight: true, NoRatio: true, Vector: draw}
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
// lines over the whole area, a w by h box, alpha opaque or as opaque as the
// opacity gradient fade, over draw:fill-color when draw:fill-hatch-solid is
// true (20.146).
func (b *builder) hatchFill(st *css.Style, p odf.Props, alpha float64, fade *odf.Gradient, w, h float64) {
	if p.Get("draw:fill-hatch-solid") == "true" {
		b.fillColor(st, p, alpha, fade, w, h)
	}
	name := p.Get("draw:fill-hatch-name")
	u := hatchURL(name, alpha)
	if fade != nil {
		u = fadedURL(p.Get("draw:opacity-name"), u)
	}
	if st.BackgroundGradient != nil {
		// The color under the lines, a gradient, is the layer below theirs.
		st.BackgroundRest = &css.BackgroundLists{Images: []css.LayerImage{{Gradient: st.BackgroundGradient}}}
		st.BackgroundGradient = nil
	}
	coverBox(st, u)
}

// hatchPicture returns the vector picture of a [hatchURL], nil for any
// other URL: the hatch over the rectangle it is drawn into, in Writer's spacing
// ([writerHatchScale]).
func (b *builder) hatchPicture(u string) *layout.Picture {
	rest, ok := strings.CutPrefix(u, "hatch:")
	if !ok {
		return nil
	}
	a, name, ok := strings.Cut(rest, ":")
	alpha, err := strconv.ParseFloat(a, 64)
	if !ok || err != nil {
		return nil
	}
	lines := b.draws().Hatch(name).Lines(writerHatchScale, numeric.Unit(alpha))
	if lines.Style == office.HatchTriple {
		// Writer turns the third set of its own areas the other way.
		lines.Style = office.HatchTripleBack
	}
	return overBox(func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		return lines.Draw(ctx, typeset.RectOps(r), r, typeset.Identity)
	})
}

// draws returns the document's drawing styles, indexed on first use.
func (b *builder) draws() *odf.DrawStyles {
	if b.drawStyles == nil {
		b.drawStyles = odf.NewDrawStyles(limits.BudgetFrom(b.ctx), b.pkg)
	}
	return b.drawStyles
}

// gradient returns p, the paint of a gradient ([odf.Gradient.Paint],
// [odf.Gradient.Fade]), with the warning near for one drawn as another kind.
// Every area of the style holds its own copy, which is charged: a refusal stops
// the conversion, which reports it.
func (b *builder) gradient(p shape.Paint, near string) shape.Paint {
	if near != "" {
		b.warn(near, warn.ContentUnsupported, warn.Approximated, near)
	}
	if !limits.BudgetFrom(b.ctx).Take(int64(len(p.Stops)), int64(unsafe.Sizeof(css.GradientStop{})), "gradient stops") {
		p.Stops = nil
	}
	return p
}

// cssGradient returns the CSS gradient of p, the paint of the gradient g
// ([builder.gradient]), over a w by h box, h 0 while it waits for its content.
func cssGradient(g *odf.Gradient, p shape.Paint, w, h float64) *css.Gradient {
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
