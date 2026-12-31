package odp

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// hairline is the width a stroke of svg:stroke-width 0 carries beside
// Line.Hairline. Impress writes such a stroke with a PDF line width of 0,
// the thinnest line the device draws, which Hairline asks for; the width
// sizes its arrowheads and dashes, and draws the line where a builder
// does not honour Hairline: half a point, a device pixel at 150 dpi.
const hairline = 0.5

// fill reads the fill of graphic or drawing-page properties p (ODF 1.3,
// Part 3, 20.118 draw:fill and the properties it selects): def is the
// draw:fill a shape takes when no style sets one, "solid" for a shape as
// Impress's pool gives it, "none" for a page.
func (r *reader) fill(p odf.Props, def string) slides.Fill {
	kind, ok := p.Lookup("draw:fill")
	if !ok {
		kind = def
	}
	alpha, fade := r.draw.Opacity(p)
	f := r.fillAt(p, kind, alpha)
	if fade != nil && f.Kind != slides.FillNone {
		f.Fade = r.gradient(fade.Fade(typeset.Color{A: 1}))
	}
	return f
}

// fillAt returns the fill of kind, a draw:fill, that the properties p select,
// alpha opaque.
func (r *reader) fillAt(p odf.Props, kind string, alpha float64) slides.Fill {
	color := func(key string, d odf.Color) css.Color {
		c, ok := odf.ParseColor(p.Get(key))
		if !ok {
			c = d
		}
		cc := c.CSS()
		cc.A = alpha
		return cc
	}
	switch kind {
	case "solid":
		return slides.Fill{Kind: slides.FillSolid, Color: color("draw:fill-color", odf.ShapeFill)}
	case "gradient":
		g := r.draw.Gradients[p.Get("draw:fill-gradient-name")]
		if g == nil {
			return slides.Fill{Kind: slides.FillSolid, Color: color("draw:fill-color", odf.ShapeFill)}
		}
		return slides.Fill{Kind: slides.FillGradient, Gradient: r.gradient(g.Paint(alpha))}
	case "bitmap":
		img := r.draw.FillImages[p.Get("draw:fill-image-name")]
		if img == nil {
			return slides.Fill{}
		}
		pic := r.picture(img)
		if pic == nil {
			return slides.Fill{}
		}
		if alpha < 1 {
			r.warn("bitmap-opacity", warn.ContentUnsupported, warn.Approximated, "the transparency of a picture fill is not applied")
		}
		rep := p.Get("style:repeat")
		if rep == "" {
			rep = "repeat"
		}
		size := fillImageSize{w: pic.Width, h: pic.Height}
		size.read(p.Get("draw:fill-image-width"), &size.w, &size.relW)
		size.read(p.Get("draw:fill-image-height"), &size.h, &size.relH)
		if rep == "no-repeat" {
			return slides.Fill{Kind: slides.FillPicture, Picture: placedOnce(pic, p.Get("draw:fill-image-ref-point"), size)}
		}
		if rep != "repeat" {
			return slides.Fill{Kind: slides.FillPicture, Picture: pic}
		}
		t := tiling{ref: p.Get("draw:fill-image-ref-point"), size: size}
		t.refX, _ = odf.Percent(p.Get("draw:fill-image-ref-point-x"))
		t.refY, _ = odf.Percent(p.Get("draw:fill-image-ref-point-y"))
		if f := strings.Fields(p.Get("draw:tile-repeat-offset")); len(f) == 2 {
			if v, ok := odf.Percent(f[0]); ok {
				t.offset, t.vertical = clamp(v, 0, 1), f[1] == "vertical"
			}
		}
		if t.plain() {
			if size.w != pic.Width || size.h != pic.Height {
				sized := *pic
				sized.Width, sized.Height = size.w, size.h
				pic = &sized
			}
			return slides.Fill{Kind: slides.FillPicture, Picture: pic, Tile: true}
		}
		return slides.Fill{Kind: slides.FillPicture, Picture: t.picture(pic), Stretched: t.stretched}
	case "hatch":
		lines := r.draw.Hatch(p.Get("draw:fill-hatch-name")).Lines(1, alpha)
		f := slides.Fill{Kind: slides.FillPattern, Hatch: &lines, Color: css.Color(lines.Color)}
		if p.Get("draw:fill-hatch-solid") == "true" {
			f.Background = color("draw:fill-color", odf.ShapeFill)
		}
		return f
	}
	return slides.Fill{}
}

// gradient returns the model's gradient of the paint p ([odf.Gradient.Paint],
// [odf.Gradient.Fade]), with the warning near for one drawn as another kind.
func (r *reader) gradient(p shape.Paint, near string) *slides.Gradient {
	if near != "" {
		r.warn(near, warn.ContentUnsupported, warn.Approximated, near)
	}
	out := &slides.Gradient{Angle: p.Angle, Radial: p.Radial, Circle: p.Circle, Tile: p.Tile, Rings: p.Rings, Page: p.Page, CenterX: 0.5, CenterY: 0.5}
	// Every shape of the style holds its own copy. A refusal stops the
	// conversion, which reports it.
	if !r.model.Take(len(p.Stops), slides.StopSize, "gradient stops") {
		return out
	}
	out.Stops = make([]slides.Stop, len(p.Stops))
	for i, st := range p.Stops {
		out.Stops[i] = slides.Stop{Position: st.Offset, Color: css.Color(st.Color)}
	}
	return out
}

// line reads the stroke of graphic properties p (ODF 1.3, Part 3, 20.167
// draw:stroke, 20.410 svg:stroke-width, 20.408 svg:stroke-color, 20.168
// draw:stroke-dash, 20.171 svg:stroke-linecap, draw:stroke-linejoin,
// 20.146 and 20.143 the markers): a stroke no style sets is solid, as
// Impress's pool draws it; a dash is drawn as svx draws it at the
// stroke's width; joins are round unless a style says otherwise.
func (r *reader) line(p odf.Props) slides.Line {
	stroke, ok := p.Lookup("draw:stroke")
	if !ok {
		stroke = "solid"
	}
	if stroke == "none" {
		return slides.Line{}
	}
	w, _ := odf.Length(p.Get("svg:stroke-width"))
	w = max(w, 0)
	c, ok := odf.ParseColor(p.Get("svg:stroke-color"))
	if !ok {
		c = odf.ShapeStroke
	}
	ln := slides.Line{Width: w, Color: c.CSS()}
	if v, ok := odf.Percent(p.Get("svg:stroke-opacity")); ok {
		ln.Color.A = math.Max(0, math.Min(1, v))
	}
	if stroke == "dash" {
		name := p.Get("draw:stroke-dash")
		ln.Dash = r.draw.DashArray(name, w)
		if d := r.draw.Dashes[name]; d != nil && d.Style == "round" {
			ln.Cap = slides.CapRound
		}
	}
	if w == 0 {
		ln.Width, ln.Hairline = hairline, true
	}
	switch p.Get("svg:stroke-linecap") {
	case "round":
		ln.Cap = slides.CapRound
	case "square":
		ln.Cap = slides.CapSquare
	}
	switch p.Get("draw:stroke-linejoin") {
	case "miter":
		ln.Join = slides.JoinMiter
	case "bevel":
		ln.Join = slides.JoinBevel
	default:
		ln.Join = slides.JoinRound
	}
	ln.Head = slides.Arrow{Outline: r.draw.LineEnd(limits.BudgetFrom(r.ctx), p, "start", odf.MarkerWidth, r.warn)}
	ln.Tail = slides.Arrow{Outline: r.draw.LineEnd(limits.BudgetFrom(r.ctx), p, "end", odf.MarkerWidth, r.warn)}
	return ln
}

// textBodyProps reads how a shape's text sits in it from the graphic
// properties of its style ss (ODF 1.3, Part 3, 20.217 fo:padding, 20.174
// draw:textarea-vertical-align, 20.230 fo:wrap-option, 20.98
// draw:auto-grow-height, 20.99 draw:auto-grow-width, 20.130
// draw:fit-to-size, 20.360 style:shrink-to-fit, 17.12 style:columns,
// 20.404 style:writing-mode, LibreOffice's loext:writing-mode first, and a
// tb-rl of the shape's own style before either, [odf.OwnWritingMode]).
//
// The text sizes the shape that holds it as Impress sizes it. A text frame
// or a caption grows in height unless draw:auto-grow-height is false, in width
// where draw:auto-grow-width is true, and its text wraps where the frame does
// not grow along the lines, whatever fo:wrap-option says. A custom shape
// takes the size of its text, a smaller one too, unless
// draw:auto-grow-height is false: across the lines, and along them where
// fo:wrap-option is no-wrap; its draw:auto-grow-width changes nothing. An
// empty text sizes no custom shape. Text that shrinks to fit shrinks only in
// a shape it does not size.
//
// The columns of a text are equal ones, their style:column set aside. They hold
// wrapped lines alone: those of a frame, a custom shape or a text that shrinks.
//
// # Corpus evidence
//
//   - probe, odp: fit-outline.odp, ten and twenty lines of 24-point text
//     in a 20 by 8 cm outline placeholder whose style states
//     style:shrink-to-fit true and no draw:auto-grow-height: Impress grows
//     the frame to the text and prints every line at 24 points; with
//     draw:auto-grow-height false (fit-levels.odp) it shrinks them.
//   - libreoffice/odp: sd/tdf149551_btlr.odp and sd/tdf149551_tbrl90.odp,
//     shapes of loext:writing-mode bt-lr and tb-rl90 under a parent style
//     of style:writing-mode lr-tb, print their text turned a quarter turn
//     counterclockwise and clockwise.
//   - probe, odg, odp, ods: two centered lines under a
//     textarea-horizontal-align of left stand centered on each other at the
//     left of a rectangle, a custom shape, a frame and a line, and in the
//     middle of them under justify, whether the lines wrap or not.
//   - probe, odg, odp: a custom shape and a text frame 3 by 1.5 cm hold a line
//     of 4 cm. The frame prints 4 cm wide under a draw:auto-grow-width of
//     true, whatever its fo:wrap-option, and wraps without; the custom
//     shape prints 4 cm wide and one line high under a fo:wrap-option of
//     no-wrap, whatever its draw:auto-grow-width, and two lines high under
//     wrap; both print at their size under a draw:auto-grow-height and a
//     draw:auto-grow-width of false.
//   - probe, odg, odp: with vertical lines the frame grows down to one line
//     under a draw:auto-grow-height of true and to the left under a
//     draw:auto-grow-width of true.
//   - probe, odg, odp, ods, odt: a line longer than a custom shape that does
//     not grow starts at its left padding under a
//     draw:textarea-horizontal-align of left, stands in its middle under center
//     and ends at its right one under right, whatever its paragraph's
//     fo:text-align; under justify or none the shape's own text style places it
//     ([odf.OverflowBefore]). A vertical one starts at the top under a
//     draw:textarea-vertical-align of top, stands in the middle under middle,
//     justify and none, and ends at the bottom under bottom.
func (r *reader) textBodyProps(tb *slides.TextBody, ss *shapeStyle, holder textHolder) {
	if tb == nil {
		return
	}
	p := ss.graphic
	tb.Insets = odf.ShapePadding(p, tb.Insets)
	switch p.Get("draw:textarea-vertical-align") {
	case "middle":
		tb.Anchor = slides.AnchorMiddle
	case "bottom":
		tb.Anchor = slides.AnchorBottom
	}
	// The block of lines across the text area (20.385
	// draw:textarea-horizontal-align): justify, Impress's block, spans it.
	switch p.Get("draw:textarea-horizontal-align") {
	case "left":
		tb.HorizontalAnchor = slides.HorizontalLeft
	case "center":
		tb.HorizontalAnchor = slides.HorizontalCenter
	case "right":
		tb.HorizontalAnchor = slides.HorizontalEnd
	}
	tb.Wrap = p.Get("fo:wrap-option") != "no-wrap"
	tb.AnchoredOverflow = true
	align := ""
	for _, l := range slices.Concat(ss.text, ss.shapeText) {
		if !l.shapeAuto {
			align = cmp.Or(l.para.Get("fo:text-align"), align)
		}
	}
	tb.OverflowBefore = odf.OverflowBefore(align, r.absoluteAlign)
	grows := (holder == holdsFrame || holder == holdsCustom) && p.Get("draw:auto-grow-height") != "false"
	// A shape that grows with its text never needs to shrink it: Impress
	// grows it and prints the text at its size.
	switch fit := p.Get("draw:fit-to-size"); {
	case p.Get("style:shrink-to-fit") == "true", fit == "shrink-to-fit":
		if !grows {
			tb.Autofit = slides.AutofitShrink
		}
	case fit == "true", fit == "all":
		tb.Autofit = slides.AutofitStretch
		grows = false
	}
	// LibreOffice's extension overflow-behavior clip, which it writes in
	// the loext namespace and reads in the style one too, cuts the text
	// at the shape's text area.
	tb.Clip = p.Get("loext:overflow-behavior") == "clip" || p.Get("style:overflow-behavior") == "clip"
	// LibreOffice writes the turned modes as loext:writing-mode beside a
	// style:writing-mode an ODF 1.3 reader understands, and reads the
	// extension first.
	wm := p.Get("loext:writing-mode")
	switch own := ss.mode; {
	case own == "tb-rl", wm == "" && own == "lr-tb":
		wm = own
	case wm == "":
		wm = p.Get("style:writing-mode")
	}
	if holder == holdsConnector && ss.mode != "tb-rl" && wm != "rl-tb" && wm != "rl" {
		wm = "" // No other mode turns the text of a connector.
	}
	switch wm {
	case "tb-rl", "tb":
		tb.Vertical = css.VerticalRL
		turnTextArea(tb, p)
	case "tb-lr":
		tb.Vertical = css.VerticalLR
	case "tb-rl90":
		// LibreOffice's extension values of style:writing-mode beyond
		// ODF 1.3's 20.404: the text turned a quarter turn clockwise, or
		// counterclockwise reading bottom to top.
		tb.Vertical = css.SidewaysRL
	case "bt-lr":
		tb.Vertical = css.SidewaysLR
	case "rl-tb", "rl":
		tb.RightToLeft = true
	}
	switch {
	case holder == holdsFrame:
		wide := p.Get("draw:auto-grow-width") == "true" && tb.Autofit != slides.AutofitStretch
		tb.SizeAlong, tb.SizeAcross = wide, grows
		if tb.Vertical == css.VerticalRL {
			tb.SizeAlong, tb.SizeAcross = grows, wide
		}
		tb.Wrap = !tb.SizeAlong
	case holder == holdsCustom && slices.ContainsFunc(tb.Paragraphs, func(p slides.Paragraph) bool { return len(p.Runs) > 0 }):
		tb.SizeAlong, tb.SizeAcross, tb.SizeDown = grows && !tb.Wrap, grows, true
	}
	wraps := tb.Wrap && tb.Autofit != slides.AutofitStretch
	if holder == holdsOther {
		wraps = tb.Autofit == slides.AutofitShrink
	}
	if cols := p.Child("style:columns"); cols != nil && wraps {
		if n, err := intconv.Atoi(cols.A(odf.NSFO, "column-count")); err == nil && n > 1 {
			tb.Columns, tb.ColumnsEven = min(n, maxColumns), true
			tb.ColumnGap, _ = odf.Length(cols.A(odf.NSFO, "column-gap"))
		}
	}
}

// textHolder is what holds a text, which decides how its box takes one of
// another size and which writing modes turn it.
type textHolder uint8

const (
	// holdsOther is a shape no text sizes.
	holdsOther textHolder = iota
	// holdsFrame is a text frame or a caption, holdsCustom a custom shape.
	holdsFrame
	holdsCustom
	// holdsConnector is a connector, which no text sizes either.
	holdsConnector
)

// turnTextArea turns the text area of tb, of the graphic properties p, a
// quarter turn clockwise with its vertical lines: its padding, the left one
// before the lines and the top one before the first of them. The alignments
// stay those of the page: draw:textarea-horizontal-align places the lines
// across the area, from its right edge unless it says center or left, and
// draw:textarea-vertical-align along them, where none is the block of justify.
//
// # Corpus evidence
//
//   - probe, odg, odp: text frames and custom shapes of tb-rl print their
//     lines 1 cm below the top edge with a fo:padding-left of 1 cm and 1 cm
//     from the right one with a fo:padding-top of 1 cm, in the middle with a
//     textarea-horizontal-align of center, against the left edge and down to
//     the bottom one with left and a textarea-vertical-align of bottom.
//   - probe, odg, odp: a custom shape sized to its vertical line grows down
//     under a textarea-vertical-align of top, up under bottom, and both ways
//     under middle, justify and none.
func turnTextArea(tb *slides.TextBody, p odf.Props) {
	in := tb.Insets
	tb.Insets = [4]float64{in[3], in[0], in[1], in[2]}
	switch tb.Anchor {
	case slides.AnchorMiddle:
		tb.HorizontalAnchor = slides.HorizontalCenter
	case slides.AnchorBottom:
		tb.HorizontalAnchor = slides.HorizontalEnd
	case slides.AnchorTop:
		tb.HorizontalAnchor = slides.HorizontalStart
		if p.Get("draw:textarea-vertical-align") == "top" {
			tb.HorizontalAnchor = slides.HorizontalLeft
		}
	}
	switch p.Get("draw:textarea-horizontal-align") {
	case "center":
		tb.Anchor = slides.AnchorMiddle
	case "left":
		tb.Anchor = slides.AnchorBottom
	default:
		tb.Anchor = slides.AnchorTop
	}
}

// maxColumns bounds the text columns of a shape: 16, Impress's own limit
// (the column dialog's maximum).
const maxColumns = 16

// fillImageSize is the size a picture fill paints its picture at
// (ODF 1.3, Part 3, 20.128 draw:fill-image-width and its height twin): a
// length, or a fraction of the filled area when relW or relH is set.
type fillImageSize struct {
	w, h       float64
	relW, relH float64
}

// read reads one side: a positive length or percentage replaces the
// natural size; 0 keeps it.
func (fillImageSize) read(v string, abs, rel *float64) {
	if f, ok := odf.Percent(v); ok && f > 0 {
		*rel = f
	} else if l, ok := odf.Length(v); ok && l > 0 {
		*abs = l
	}
}

// placedOnce returns a picture that, stretched over an area as the model
// draws a fill picture, paints pic once at size at the reference point
// ref of the area (ODF 1.3, Part 3, 20.125 draw:fill-image-ref-point:
// top-left, top, top-right, left, center, right, bottom-left, bottom,
// bottom-right; center when absent), as Impress draws a fill of
// style:repeat no-repeat (19.515).
func placedOnce(pic *layout.Picture, ref string, size fillImageSize) *layout.Picture {
	src := pic
	return &layout.Picture{Width: pic.Width, Height: pic.Height, NoRatio: true, Vector: func(ctx context.Context, area typeset.Rect) []typeset.Fragment {
		w, h := size.w, size.h
		if size.relW > 0 {
			w = area.Width * size.relW
		}
		if size.relH > 0 {
			h = area.Height * size.relH
		}
		x := area.X + float64((area.Width-w)/2)
		y := area.Y + float64((area.Height-h)/2)
		if strings.Contains(ref, "left") {
			x = area.X
		} else if strings.Contains(ref, "right") {
			x = area.X + area.Width - w
		}
		if strings.HasPrefix(ref, "top") {
			y = area.Y
		} else if strings.HasPrefix(ref, "bottom") {
			y = area.Y + area.Height - h
		}
		at := typeset.Rect{X: x, Y: y, Width: w, Height: h}
		content := src.Paint(ctx, at)
		return []typeset.Fragment{&typeset.Group{Clip: &typeset.Path{Ops: typeset.RectOps(area)}, Content: content}}
	}}
}

// clamp returns v within [lo, hi].
func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// maxTiles is the tiles past which a tiled picture fill draws them as one
// tiling pattern: 10,000. A slide tiled with a 1 cm picture holds a few
// hundred.
const maxTiles = 10_000

// tiling is how a picture fill of style:repeat repeat (ODF 1.3, Part 3,
// 20.341) lays its tiles: their size, the reference point of the area a
// tile is aligned with (20.125 draw:fill-image-ref-point), the movement
// after it as fractions of a tile (20.126 and 20.127
// draw:fill-image-ref-point-x and -y), and the shift of every other row,
// or column when vertical, as a fraction of a tile (20.133
// draw:tile-repeat-offset), as Impress draws them.
type tiling struct {
	ref        string
	refX, refY float64
	offset     float64
	vertical   bool
	size       fillImageSize
}

// plain reports a tiling the model's corner-anchored Tile draws: tiles of
// a fixed size from the top-left corner, unshifted.
func (t tiling) plain() bool {
	return (t.ref == "" || t.ref == "top-left") && t.refX == 0 && t.refY == 0 && t.offset == 0 && t.size.relW == 0 && t.size.relH == 0
}

// tile returns the size of one tile over area as the document gives it.
func (t tiling) tile(area typeset.Rect) (w, h float64) {
	w, h = t.size.w, t.size.h
	if t.size.relW > 0 {
		w = float64(area.Width * t.size.relW)
	}
	if t.size.relH > 0 {
		h = float64(area.Height * t.size.relH)
	}
	return w, h
}

// tilesOver returns how many tiles of w by h cover area, with those that
// cross its edges.
func tilesOver(area typeset.Rect, w, h float64) float64 {
	return (area.Width/w + 2) * (area.Height/h + 2)
}

// stretched reports whether the picture of t draws one copy over the whole
// area, its tiles having no size, or tiles larger than the document sizes them
// ([shape.TileSize]).
func (t tiling) stretched(area typeset.Rect) (stretched, larger bool) {
	w, h := t.tile(area)
	if !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) {
		return true, false
	}
	_, _, larger = shape.TileSize(area, w, h)
	return false, larger
}

// picture returns a picture that, stretched over an area as the model
// draws a fill picture, paints pic tiled over it as t says, clipped to
// the area.
func (t tiling) picture(pic *layout.Picture) *layout.Picture {
	src := pic
	return &layout.Picture{Width: pic.Width, Height: pic.Height, NoRatio: true, Vector: func(ctx context.Context, area typeset.Rect) []typeset.Fragment {
		w, h := t.tile(area)
		draw := func(at typeset.Rect) []typeset.Fragment { return src.Paint(ctx, at) }
		if !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) {
			return draw(area)
		}
		w, h, _ = shape.TileSize(area, w, h)
		// The tile aligned with the reference point, then moved.
		x0, y0 := area.X+float64((area.Width-w)/2), area.Y+float64((area.Height-h)/2)
		if strings.Contains(t.ref, "left") || t.ref == "" {
			x0 = area.X
		} else if strings.Contains(t.ref, "right") {
			x0 = area.X + area.Width - w
		}
		if strings.HasPrefix(t.ref, "top") || t.ref == "" {
			y0 = area.Y
		} else if strings.HasPrefix(t.ref, "bottom") {
			y0 = area.Y + area.Height - h
		}
		x0 += float64(t.refX * w)
		y0 += float64(t.refY * h)
		if tilesOver(area, w, h) > maxTiles {
			return []typeset.Fragment{t.pattern(area, typeset.Rect{X: x0, Y: y0, Width: w, Height: h}, draw)}
		}
		// The first row and column at or before the area's corner, of the
		// same parity as the aligned tile's.
		col0 := 2*math.Floor((area.X-x0)/w/2) - 2
		row0 := 2*math.Floor((area.Y-y0)/h/2) - 2
		var content []typeset.Fragment
		for row := row0; y0+float64(row*h) < area.Y+area.Height+h; row++ {
			for col := col0; x0+float64(col*w) < area.X+area.Width+w; col++ {
				x, y := x0+float64(col*w), y0+float64(row*h)
				if t.offset > 0 && t.vertical && int(col)%2 != 0 {
					y += float64(t.offset * h)
				} else if t.offset > 0 && !t.vertical && int(row)%2 != 0 {
					x += float64(t.offset * w)
				}
				if x+w <= area.X || y+h <= area.Y || x >= area.X+area.Width || y >= area.Y+area.Height {
					continue
				}
				if ctx.Err() != nil {
					return nil
				}
				content = append(content, draw(typeset.Rect{X: x, Y: y, Width: w, Height: h})...)
			}
		}
		return []typeset.Fragment{&typeset.Group{Clip: &typeset.Path{Ops: typeset.RectOps(area)}, Content: content}}
	}}
}

// pattern returns the path that fills area with the tiles of t as one tiling
// pattern, tile the one aligned with the reference point: a cell of one tile,
// or of two rows, or columns when vertical, the second one shifted.
func (t tiling) pattern(area, tile typeset.Rect, draw func(typeset.Rect) []typeset.Fragment) *typeset.Path {
	cell := tile
	at := typeset.Rect{Width: tile.Width, Height: tile.Height}
	content := draw(at)
	if t.offset > 0 {
		if t.vertical {
			cell.Width *= 2
			at.X, at.Y = tile.Width, float64(t.offset*tile.Height)
			content = append(content, draw(at)...)
			at.Y -= tile.Height
		} else {
			cell.Height *= 2
			at.X, at.Y = float64(t.offset*tile.Width), tile.Height
			content = append(content, draw(at)...)
			at.X -= tile.Width
		}
		content = append(content, draw(at)...)
	}
	return shape.Tiled(area, cell, content)
}
