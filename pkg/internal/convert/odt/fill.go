package odt

import (
	"context"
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

// frameFill sets the background of st, the box of a text frame, to the area
// fill its graphic properties p name (ODF 1.3, Part 3, 20.142 draw:fill): a
// color, a gradient or a bitmap, made as transparent as draw:opacity,
// draw:opacity-name or style:background-transparency say, in that order, or a
// hatch ([builder.hatchFill]).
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
func (b *builder) frameFill(st *css.Style, p odf.Props) {
	alpha, fade := b.fillAlpha(p)
	switch p.Get("draw:fill") {
	case "solid":
		b.fillColor(st, p, alpha, fade)
	case "gradient":
		if name := p.Get("draw:fill-gradient-name"); b.draws().Gradients[name] != nil {
			coverBox(st, fillURL(p, fade, "gradient", alpha, name))
		}
	case "bitmap":
		b.fillImage(st, p)
	case "hatch":
		b.hatchFill(st, p, alpha, fade)
	}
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
// box st, sits on: that of its draw:fill, else its fo:background-color, or its
// page's ([builder.pageFill]), else none. A fill that st does not draw is none.
func (b *builder) behindFrame(st *css.Style, g frameGeom) css.Color {
	if !filled(st) {
		return css.Color{}
	}
	if g.bare {
		return b.behindShape(g.props)
	}
	if f := b.draws().BehindFrame(g.props); f.Paints() {
		return f.Color(b.ctx, &b.pictureColors)
	}
	return odf.OverWhite(st.BackgroundColor)
}

// filled reports whether the box of the style st has a background to draw.
func filled(st *css.Style) bool { return st.BackgroundImage != "" || st.BackgroundColor.A > 0 }

// fillColor sets the background of st to the draw:fill-color of the graphic
// properties p, alpha opaque, or as opaque as the opacity gradient fade is at
// each point.
func (b *builder) fillColor(st *css.Style, p odf.Props, alpha float64, fade *odf.Gradient) {
	col, ok := odf.ParseColor(p.Get("draw:fill-color"))
	switch {
	case !ok:
	case fade != nil:
		coverBox(st, fillURL(p, fade, "color", alpha, p.Get("draw:fill-color")))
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

// fillURL returns the URL of the picture that fills the box it is drawn over
// with the kind of fill that value names, alpha opaque, or as opaque at each
// point as the opacity gradient fade, the draw:opacity-name of the graphic
// properties p, is there ([builder.fillPicture]): a "gradient" or a "hatch" by
// its name, or a "color".
func fillURL(p odf.Props, fade *odf.Gradient, kind string, alpha float64, value string) string {
	u := kind + ":" + strconv.FormatFloat(alpha, 'g', -1, 64) + ":" + value
	if fade != nil {
		u = "fade:" + url.QueryEscape(p.Get("draw:opacity-name")) + ":" + u
	}
	return u
}

// fillPicture returns the vector picture of a [fillURL], nil for any other URL.
func (b *builder) fillPicture(u string) *layout.Picture {
	kind, rest, _ := strings.Cut(u, ":")
	first, value, ok := strings.Cut(rest, ":")
	if !ok {
		return nil
	}
	if kind == "fade" {
		name, err := url.QueryUnescape(first)
		g, pic := b.draws().Opacities[name], b.fillPicture(value)
		if err != nil || g == nil || pic == nil {
			return nil
		}
		fade := b.gradient(g.Fade(typeset.Color{A: 1}))
		return overBox(func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
			return shape.Faded(typeset.RectOps(r), r, fade.Placed(ctx, typeset.Identity, nil), pic.Vector(ctx, r))
		})
	}
	alpha, err := strconv.ParseFloat(first, 64)
	if err != nil {
		return nil
	}
	alpha = numeric.Unit(alpha)
	var paint shape.Paint
	switch kind {
	case "hatch":
		return b.hatchPicture(value, alpha)
	case "gradient":
		g := b.draws().Gradients[value]
		if g == nil {
			return nil
		}
		paint = b.gradient(g.Paint(alpha))
	case "color":
		c, ok := odf.ParseColor(value)
		if !ok {
			return nil
		}
		paint = shape.Paint{Kind: shape.PaintSolid, Color: typeset.Color(c.CSS())}
		paint.Color.A *= alpha
	default:
		return nil
	}
	return overBox(func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		return shape.Fill(typeset.RectOps(r), r, paint.Placed(ctx, typeset.Identity, nil))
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

// hatchFill sets the background of st to the hatch a draw:fill hatch names
// (ODF 1.3, Part 3, 20.145 draw:fill-hatch-name, 16.42.5 draw:hatch): its
// lines over the whole area, alpha opaque or as opaque as the opacity
// gradient fade, over draw:fill-color when draw:fill-hatch-solid is true
// (20.146).
func (b *builder) hatchFill(st *css.Style, p odf.Props, alpha float64, fade *odf.Gradient) {
	if p.Get("draw:fill-hatch-solid") == "true" {
		b.fillColor(st, p, alpha, fade)
	}
	if st.BackgroundImage != "" {
		// The color under the lines, a picture, is the layer below theirs.
		st.BackgroundRest = &css.BackgroundLists{Images: []css.LayerImage{{URL: st.BackgroundImage}}}
	}
	coverBox(st, fillURL(p, fade, "hatch", alpha, p.Get("draw:fill-hatch-name")))
}

// hatchPicture returns the vector picture of the hatch name, a draw:hatch of
// the document, alpha opaque over the rectangle it is drawn into, in Writer's
// spacing ([writerHatchScale]).
func (b *builder) hatchPicture(name string, alpha float64) *layout.Picture {
	lines := b.draws().Hatch(name).Lines(writerHatchScale, alpha)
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
	if !limits.BudgetFrom(b.ctx).Take(int64(len(p.Stops)), int64(unsafe.Sizeof(typeset.ColorStop{})), "gradient stops") {
		p.Stops = nil
	}
	return p
}
