package odp

import (
	"context"
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The colours Impress's item pool paints with when no style gives one:
// the default shape fill, 0x729fcf, and line, 0x3465a4 (svx's
// COL_DEFAULT_SHAPE_FILLING and COL_DEFAULT_SHAPE_STROKE).
var (
	poolFill   = odf.Color{R: 0x72, G: 0x9f, B: 0xcf}
	poolStroke = odf.Color{R: 0x34, G: 0x65, B: 0xa4}
)

// hairline is the width a stroke of svg:stroke-width 0 carries beside
// Line.Hairline. Impress writes such a stroke with a PDF line width of 0,
// the thinnest line the device draws, which Hairline asks for; the width
// sizes its arrowheads and dashes, and draws the line where a builder
// does not honour Hairline: half a point, a device pixel at 150 dpi.
const hairline = 0.5

// opacity returns the opacity of a fill: draw:opacity, else 1 less
// draw:transparency (ODF 1.3, Part 3, 20.152 and 20.169), 1 when
// neither is set. A draw:opacity-name gradient is approximated by its
// mean, with a warning, and left out, with one too, beside a draw:opacity
// that is opaque.
//
// # Corpus evidence
//
//   - probe, odg, odp: a fill of a transparency gradient and a draw:opacity
//     of 100% prints with the gradient, one of 50% evenly at 50%.
func (r *reader) opacity(p odf.Props) float64 {
	if v, ok := odf.Percent(p.Get("draw:opacity")); ok {
		if g := r.draw.Opacities[p.Get("draw:opacity-name")]; g != nil && v >= 1 && (g.StartValue < 1 || g.EndValue < 1) {
			r.approximated("opacity-gradient-left-out", "a transparency gradient beside an opacity of 100% is not drawn")
		}
		return math.Max(0, math.Min(1, v))
	}
	if v, ok := odf.Percent(p.Get("draw:transparency")); ok {
		return math.Max(0, math.Min(1, 1-v))
	}
	if g := r.draw.Opacities[p.Get("draw:opacity-name")]; g != nil {
		if g.StartValue != g.EndValue {
			r.warn("opacity-gradient", warn.ContentUnsupported, warn.Approximated, "a transparency gradient is drawn as its mean opacity")
		}
		return (g.StartValue + g.EndValue) / 2
	}
	return 1
}

// fill reads the fill of graphic or drawing-page properties p (ODF 1.3,
// Part 3, 20.118 draw:fill and the properties it selects): def is the
// draw:fill a shape takes when no style sets one, "solid" for a shape as
// Impress's pool gives it, "none" for a page.
func (r *reader) fill(p odf.Props, def string) slides.Fill {
	kind, ok := p.Lookup("draw:fill")
	if !ok {
		kind = def
	}
	if kind == "none" {
		return slides.Fill{}
	}
	alpha := r.opacity(p)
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
		return slides.Fill{Kind: slides.FillSolid, Color: color("draw:fill-color", poolFill)}
	case "gradient":
		g := r.draw.Gradients[p.Get("draw:fill-gradient-name")]
		if g == nil {
			return slides.Fill{Kind: slides.FillSolid, Color: color("draw:fill-color", poolFill)}
		}
		return slides.Fill{Kind: slides.FillGradient, Gradient: r.gradient(g, alpha)}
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
		h := r.draw.Hatches[p.Get("draw:fill-hatch-name")]
		if h == nil {
			return slides.Fill{}
		}
		f := slides.Fill{Kind: slides.FillPattern, Pattern: hatchPattern(h), Color: h.Color.CSS()}
		f.Color.A = alpha
		if p.Get("draw:fill-hatch-solid") == "true" {
			f.Background = color("draw:fill-color", poolFill)
		}
		r.warn("hatch", warn.ContentUnsupported, warn.Approximated, "hatches are drawn as the nearest preset pattern")
		return f
	}
	return slides.Fill{}
}

// gradient returns the model's gradient of the draw:gradient g ([odf.Gradient.Paint]),
// its colours alpha opaque, with a warning for one drawn as another kind.
func (r *reader) gradient(g *odf.Gradient, alpha float64) *slides.Gradient {
	p, near := g.Paint(alpha)
	if near != "" {
		r.warn("gradient-"+g.Style, warn.ContentUnsupported, warn.Approximated, near)
	}
	out := &slides.Gradient{Angle: p.Angle, Radial: p.Radial, Circle: p.Circle, Tile: p.Tile, CenterX: (1 + p.Off[0]) / 2, CenterY: (1 + p.Off[1]) / 2}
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

// hatchPattern maps a draw:hatch (ODF 1.3, Part 3, 16.42.5) onto the
// DrawingML pattern preset of the same lines (ECMA-376 Part 1, 20.1.10.51)
// by angle and spacing: horizontal, vertical or diagonal lines, crossed
// for a double or a triple hatch, at the angle nearest its draw:rotation,
// and the preset whose line spacing is nearest draw:distance. The presets'
// 8 by 8 cells, a pixel being 0.75 pt, space their lines 4 pixels apart
// (3 pt), the narrow ones 2 (1.5 pt), the large grid 8 (6 pt); a
// diagonal preset's lines lie 4 pixels apart along the axes, 2.1 pt
// apart across.
func hatchPattern(h *odf.Hatch) string {
	a := math.Mod(math.Round(h.Rotation/45)*45, 180)
	if a < 0 {
		a += 180
	}
	d := h.Distance
	narrow := d > 0 && d < (1.5+3)/2
	cross := h.Style == "double" || h.Style == "triple"
	switch {
	case cross && (a == 45 || a == 135):
		return "diagCross"
	case cross && d >= (3+6)/2:
		return "lgGrid"
	case cross:
		return "cross"
	case a == 0 && narrow:
		return "narHorz"
	case a == 0:
		return "horz"
	case a == 90 && narrow:
		return "narVert"
	case a == 90:
		return "vert"
	case a == 45:
		return "upDiag"
	}
	return "dnDiag"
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
		c = poolStroke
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
	ln.Head = r.arrow(p, "start", ln.Width)
	ln.Tail = r.arrow(p, "end", ln.Width)
	return ln
}

// arrow reads a line end, draw:marker-start or draw:marker-end with its
// width (ODF 1.3, Part 3, 20.146 to 20.148, 20.143 to 20.145), mapped
// onto the DrawingML arrowhead of the nearest shape by the marker's name,
// and sized relative to the medium arrowhead, three times the line's
// width (ECMA-376 Part 1, 20.1.10.32 and 20.1.10.34): a 0.3 cm marker on
// a 0.1 cm line is the medium size, 1.
func (r *reader) arrow(p odf.Props, end string, lineWidth float64) slides.Arrow {
	name := p.Get("draw:marker-" + end)
	m := r.draw.Markers[name]
	if name == "" || m == nil {
		return slides.Arrow{}
	}
	a := slides.Arrow{Kind: markerKind(name), Width: 1, Length: 1}
	if mw, ok := odf.Length(p.Get("draw:marker-" + end + "-width")); ok && mw > 0 && lineWidth > 0 {
		a.Width = mw / (3 * lineWidth)
		a.Length = a.Width
		if m.ViewBox[2] > 0 {
			a.Length = a.Width * m.ViewBox[3] / m.ViewBox[2]
		}
	}
	return a
}

// markerKind maps a draw:marker's name onto the DrawingML arrowhead kind
// of the same shape: LibreOffice's markers "Circle", "Square 45" and
// "Diamond", "Arrow concave", "Line Arrow" and the arrows and triangles
// otherwise; the names are XML-encoded, "_20_" for a space.
func markerKind(name string) slides.ArrowKind {
	n := strings.ToLower(strings.ReplaceAll(name, "_20_", " "))
	switch {
	case strings.Contains(n, "circle"), strings.Contains(n, "oval"), strings.Contains(n, "dot"):
		return slides.ArrowOval
	case strings.Contains(n, "diamond"), strings.Contains(n, "square"):
		return slides.ArrowDiamond
	case strings.Contains(n, "concave"), strings.Contains(n, "stealth"):
		return slides.ArrowStealth
	case strings.Contains(n, "line arrow"), strings.Contains(n, "open"):
		return slides.ArrowOpen
	}
	return slides.ArrowTriangle
}

// textBodyProps reads how a shape's text sits in it from its graphic
// properties p (ODF 1.3, Part 3, 20.217 fo:padding, 20.174
// draw:textarea-vertical-align, 20.230 fo:wrap-option, 20.98
// draw:auto-grow-height, 20.130 draw:fit-to-size, 20.360
// style:shrink-to-fit, 19.232 fo:column-count, 20.404 style:writing-mode,
// LibreOffice's loext:writing-mode first). A text frame wraps at its width unless it grows with its text
// (draw:auto-grow-width), whatever fo:wrap-option says, as Impress lays a
// text frame out; a shape's text wraps unless fo:wrap-option is no-wrap.
// A text frame grows with its text unless draw:auto-grow-height is
// false, Impress's default for a frame; text that shrinks to fit shrinks
// only in a shape that does not grow.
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
func (r *reader) textBodyProps(tb *slides.TextBody, p odf.Props, frame bool) {
	if tb == nil {
		return
	}
	if v, ok := odf.Length(p.Get("fo:padding")); ok {
		tb.Insets = [4]float64{v, v, v, v}
	}
	for i, side := range [4]string{"top", "right", "bottom", "left"} {
		if v, ok := odf.Length(p.Get("fo:padding-" + side)); ok {
			tb.Insets[i] = v
		}
	}
	switch p.Get("draw:textarea-vertical-align") {
	case "middle":
		tb.Anchor = slides.AnchorMiddle
	case "bottom":
		tb.Anchor = slides.AnchorBottom
	}
	// The block of lines across the text area (20.385
	// draw:textarea-horizontal-align): justify, Impress's block, and left
	// span the area.
	switch p.Get("draw:textarea-horizontal-align") {
	case "center":
		tb.HorizontalAnchor = slides.HorizontalCenter
	case "right":
		tb.HorizontalAnchor = slides.HorizontalEnd
	}
	if frame {
		tb.Wrap = p.Get("draw:auto-grow-width") != "true"
	} else {
		tb.Wrap = p.Get("fo:wrap-option") != "no-wrap"
	}
	grow := p.Get("draw:auto-grow-height")
	grows := grow == "true" || frame && grow == ""
	if grows {
		tb.Autofit = slides.AutofitGrow
	}
	// A shape that grows with its text never needs to shrink it: Impress
	// grows it and prints the text at its size.
	switch fit := p.Get("draw:fit-to-size"); {
	case p.Get("style:shrink-to-fit") == "true", fit == "shrink-to-fit":
		if !grows {
			tb.Autofit = slides.AutofitShrink
		}
	case fit == "true", fit == "all":
		tb.Autofit = slides.AutofitStretch
	}
	// LibreOffice's extension overflow-behavior clip, which it writes in
	// the loext namespace and reads in the style one too, cuts the text
	// at the shape's text area.
	tb.Clip = p.Get("loext:overflow-behavior") == "clip" || p.Get("style:overflow-behavior") == "clip"
	if n, err := intconv.Atoi(p.Get("fo:column-count")); err == nil && n > 1 {
		tb.Columns = min(n, maxColumns)
		tb.ColumnGap, _ = odf.Length(p.Get("fo:column-gap"))
	}
	// LibreOffice writes the turned modes as loext:writing-mode beside a
	// style:writing-mode an ODF 1.3 reader understands, and reads the
	// extension first.
	wm := p.Get("loext:writing-mode")
	if wm == "" {
		wm = p.Get("style:writing-mode")
	}
	switch wm {
	case "tb-rl", "tb":
		tb.Vertical = css.VerticalRL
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
