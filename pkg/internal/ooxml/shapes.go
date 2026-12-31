package ooxml

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// ShapeStyle is the fill and outline of a DrawingML shape (ECMA-376 Part
// 1, 20.1.2.2.35 spPr): nil Fill, Gradient and Blip for no fill, nil Line
// for no outline.
type ShapeStyle struct {
	Fill *css.Color
	// Gradient, when set, fills instead of Fill (20.1.8.33 gradFill).
	Gradient *Gradient
	// Pattern is a pattern fill's preset (20.1.8.47 pattFill prst), ""
	// for none; Fill is then its foreground, PatternBg its background.
	Pattern   string
	PatternBg *css.Color
	// Blip is a picture fill's picture (20.1.8.14 blipFill), nil for none:
	// the caller resolves its relationship into Picture.
	Blip *BlipFill
	Line *css.Color
	// LineGradient, when set, paints the line instead of Line (20.1.2.2.24
	// ln with a gradFill).
	LineGradient *Gradient
	// LineWidth is the outline width in points.
	LineWidth float64
	// Compound is the line's compound kind (20.1.2.2.24 ln cmpd), single
	// unless the shape or its theme line says.
	Compound shape.Compound
	// Dash is the preset dash (20.1.10.48 ST_PresetLineDashVal), "" for a
	// solid line.
	Dash string
	// CustDash is the dash array in points of a custom dash (20.1.8.21
	// custDash) as the line strokes it ([LineDash]), nil for none; it takes
	// over Dash.
	CustDash []float64
	// Cap and Join are the line's cap and join (20.1.10.31 ST_LineCap,
	// 20.1.8.52 to 20.1.8.54): flat and round unless the shape or its
	// theme line says.
	Cap  typeset.LineCap
	Join typeset.LineJoin
	// Head and Tail are the arrowheads (20.1.8.38 headEnd, 20.1.8.57
	// tailEnd).
	Head, Tail shape.Arrowhead
}

// Gradient is a gradient fill: its stops, and a linear gradient's angle
// in degrees clockwise, or a path gradient drawn as radial, or along
// rectangles for a path rect, from the point Off ([shape.Paint] Off).
// Scaled and Upright are those of [shape.Paint].
type Gradient struct {
	Stops   []typeset.ColorStop
	Angle   float64
	Radial  bool
	Rect    bool
	Off     [2]float64
	Scaled  bool
	Upright float64
	// Sampled reports more stops than a shading holds: Stops holds the
	// means of the gradient's colours ([typeset.FitStops]).
	Sampled bool
}

// BlipFill is a picture fill (20.1.8.14 blipFill): its picture's
// relationship ID, and whether it tiles (20.1.8.58 tile) at Scale times
// its natural size, or stretches (20.1.8.56 stretch).
type BlipFill struct {
	Embed string
	Tile  bool
	// ScaleX and ScaleY are the tile's scale (tile sx, sy), 1 by default.
	ScaleX, ScaleY float64
	// Picture is the picture the caller resolved Embed to, nil until it
	// does.
	Picture *typeset.ImageSource
	// Draw draws a vector picture Embed resolved to, Picture nil. It draws
	// under the ctx [ShapeStyle.SetPicture] took, so the fill does not
	// outlive the call that ctx came with.
	Draw func(r typeset.Rect) []typeset.Fragment
	// Width and Height are the picture's natural size in points.
	Width, Height float64
	// FillRect is a stretched picture's fill rectangle, its insets from
	// the shape's left, top, right and bottom edges as fractions
	// (20.1.8.30 fillRect), and Fade how much its blip's alphaModFix
	// (20.1.8.4) takes off its alpha, 0 when absent.
	FillRect [4]float64
	Fade     float64
	// Upright is the turn of the shape, in degrees, that a stretched
	// picture does not follow ([shape.Paint] Upright), 0 for a picture
	// that turns with its shape.
	Upright float64
	// Under is the colour the shape is filled with under the picture, at
	// its own alpha: a VML picture fill's colour. A DrawingML picture
	// fill has none, alpha 0.
	Under css.Color
}

// SetPicture gives the picture fill of s the picture pic its Embed
// resolved to, which ctx draws when it is a vector one; nil leaves the
// fill painting nothing.
func (s *ShapeStyle) SetPicture(ctx context.Context, pic *layout.Picture) {
	if s.Blip == nil || pic == nil {
		return
	}
	b := *s.Blip
	b.Picture, b.Width, b.Height = pic.Source, pic.Width, pic.Height
	if draw := pic.Vector; b.Picture == nil && draw != nil {
		b.Draw = func(r typeset.Rect) []typeset.Fragment { return draw(ctx, r) }
	}
	s.Blip = &b
}

// LargerTiles reports whether the picture fill of s, tiled over a shape fitted
// to r, draws larger tiles than the document's, those being more than
// [shape.MaxTileCells] ([shape.TileSize]).
func (s ShapeStyle) LargerTiles(r typeset.Rect) bool {
	b := s.Blip
	if b == nil || !b.Tile || b.Fade >= 1 || b.Picture == nil && b.Draw == nil {
		return false
	}
	w, h := b.Width*b.ScaleX, b.Height*b.ScaleY
	if !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) {
		return false
	}
	_, _, grown := shape.TileSize(r, w, h)
	return grown
}

// maxVectorTiles is the copies of a vector picture past which a tiled fill
// draws them as one tiling pattern ([shape.Tiled]): each copy draws the whole
// picture again.
const maxVectorTiles = 64

// drawn returns the vector picture fill b of the path ops of a shape fitted to
// r: the picture over the fill rectangle (20.1.8.30 fillRect), or repeated
// at its size, or a larger one that fits [shape.MaxTileCells]
// ([shape.TileSize]), from the top left (20.1.8.58 tile), clipped to the
// path, over the color under it.
func (b *BlipFill) drawn(ops []typeset.PathOp, r typeset.Rect, m shape.FillMode) []typeset.Fragment {
	var out []typeset.Fragment
	if u := b.Under; u.A > 0 {
		out = shape.Fill(ops, r, shape.Paint{Kind: shape.PaintSolid, Color: shape.Shade(typeset.Color(u), m)})
	}
	if b.Fade >= 1 {
		return out
	}
	at := typeset.Rect{
		X: r.X + float64(b.FillRect[0]*r.Width), Y: r.Y + float64(b.FillRect[1]*r.Height),
		Width: r.Width * (1 - b.FillRect[0] - b.FillRect[2]), Height: r.Height * (1 - b.FillRect[1] - b.FillRect[3]),
	}
	var content []typeset.Fragment
	w, h := b.Width*b.ScaleX, b.Height*b.ScaleY
	tiles := b.Tile && numeric.PositiveFinite(w) && numeric.PositiveFinite(h)
	if tiles {
		w, h, _ = shape.TileSize(r, w, h)
	}
	cols, rows := math.Ceil(r.Width/w), math.Ceil(r.Height/h)
	switch {
	case tiles && cols*rows > maxVectorTiles:
		content = []typeset.Fragment{shape.Tiled(r, typeset.Rect{X: r.X, Y: r.Y, Width: w, Height: h}, b.Draw(typeset.Rect{Width: w, Height: h}))}
	case tiles:
		for i := range int(cols * rows) {
			content = append(content, b.Draw(typeset.Rect{X: r.X + float64(float64(i%int(cols))*w), Y: r.Y + float64(float64(i/int(cols))*h), Width: w, Height: h})...)
		}
	case at.Width > 0 && at.Height > 0:
		content = b.Draw(at)
	}
	if len(content) == 0 {
		return out
	}
	g := &typeset.Group{Clip: &typeset.Path{Ops: ops}, Content: content}
	if b.Fade > 0 {
		g.Opacity = 1 - b.Fade
	}
	return append(out, g)
}

// fill returns the fragments that fill the path ops of a shape fitted to
// r, in the fill mode m.
func (s ShapeStyle) fill(ops []typeset.PathOp, r typeset.Rect, m shape.FillMode) []typeset.Fragment {
	if s.Blip != nil && s.Blip.Draw != nil {
		return s.Blip.drawn(ops, r, m)
	}
	return shape.Fill(ops, r, s.paint(m))
}

// officeLeastLine is the width in points of the narrowest line Word,
// Excel and PowerPoint print. ECMA-376 Part 1, 20.1.2.2.24 ln w gives a
// width down to 0 and states no least one.
//
// # Corpus evidence
//
//   - All Office corpora: no reference strokes a line under 0.14 point,
//     and 462 of them stroke lines at 0.14; the next widths are 0.157,
//     0.225 and 0.229.
//   - litho/xlsx: chartex_region_map's fallback rectangle, w 1 (one EMU),
//     prints at 0.14 point; libreoffice/xlsx chart2/funnel1.xlsx and
//     color_funnel.xlsx likewise.
//   - poi/docx: integration/stress017.docx's footer line, w 0, prints at
//     0.14 point; litho/docx tracked-changes-marked-ref's lines of w 0
//     and libreoffice/docx ooxmlimport/groupshape-fontname.docx's of w 0
//     and 635 (0.05 point) print at 0.14 and no other width under 0.85.
//   - litho/pptx: handouts-2-ref's six frames of w 1270 (0.1 point) and
//     line-styles' line of w 0 print at 0.14 point;
//     libreoffice/pptx oox/tdf149551_vert_and_padding.pptx's two of w 0
//     likewise.
//   - libreoffice/xlsx: chart2/bartest-stroke.xlsx's chart lines of w 0,
//     and libreoffice/pptx chart2/tdf128345_ChartArea_CG_TS.pptx's,
//     print at 0.14 point.
const officeLeastLine = 0.14

// OfficeLineWidth returns the width in points a line of DrawingML width w
// (ECMA-376 Part 1, 20.1.2.2.24 ln w) prints at in Word, Excel and
// PowerPoint: w, or the narrowest line they print when w is narrower, a
// width of 0 included.
func OfficeLineWidth(w float64) float64 {
	return max(w, officeLeastLine)
}

// ParseShapeStyle reads a shape's properties spPr and its style reference
// (wps:style or p:style): the theme fill fillRef names when spPr sets no
// fill, and each line property spPr's a:ln leaves unset from the theme
// line lnRef names, colors resolved in theme. dashes makes the array of a
// custom dash.
func ParseShapeStyle(dashes *shape.Dashes, spPr, style *Element, theme *Theme) ShapeStyle {
	var s ShapeStyle
	fillSet := false
	if fill := spPr.Child(NSA, "solidFill"); fill != nil {
		if c, ok := SchemeColor(fill, theme); ok {
			s.Fill = &c
		}
		fillSet = true
	} else if spPr.Child(NSA, "noFill") != nil {
		fillSet = true
	} else if bf := spPr.Child(NSA, "blipFill"); bf != nil {
		s.Blip = parseBlipFill(bf)
		fillSet = true
	} else if pf := spPr.Child(NSA, "pattFill"); pf != nil {
		s.Pattern = attrOr(pf, "prst")
		if s.Pattern == "" {
			// 20.1.8.47 pattFill gives prst no default: a missing one draws
			// pct5, the first value of 20.1.10.51 ST_PresetPatternVal.
			s.Pattern = "pct5"
		}
		fg := css.Color{A: 1}
		if c, ok := SchemeColor(pf.Child(NSA, "fgClr"), theme); ok {
			fg = c
		}
		bg := css.Color{R: 1, G: 1, B: 1, A: 1}
		if c, ok := SchemeColor(pf.Child(NSA, "bgClr"), theme); ok {
			bg = c
		}
		s.Fill, s.PatternBg = &fg, &bg
		fillSet = true
	} else if g := spPr.Child(NSA, "gradFill"); g != nil {
		s.Gradient = parseGradient(g, theme)
		if s.Gradient != nil {
			c := css.Color{R: s.Gradient.Stops[0].Color.R, G: s.Gradient.Stops[0].Color.G, B: s.Gradient.Stops[0].Color.B, A: s.Gradient.Stops[0].Color.A}
			s.Fill = &c
		}
		fillSet = true
	}
	ln := spPr.Child(NSA, "ln")
	themeLn, ph, phOK := themeLine(style, theme)
	lns := []*Element{ln, themeLn}
	s.LineWidth = 0.75
	for _, l := range lns {
		if v, ok := EMU(attrOr(l, "w")); ok && v >= 0 {
			s.LineWidth = OfficeLineWidth(v)
			break
		}
	}
	for _, l := range lns {
		if v := attrOr(l, "cmpd"); v != "" {
			s.Compound = shape.ParseCompound(v)
			break
		}
	}
	switch {
	case lineFill(ln) != nil:
		switch fill := lineFill(ln); fill.Local {
		case "solidFill":
			if c, ok := SchemeColor(fill, theme); ok {
				s.Line = &c
			}
		case "gradFill":
			if s.LineGradient = parseGradient(fill, theme); s.LineGradient != nil {
				first := s.LineGradient.Stops[0].Color
				s.Line = new(css.Color(first))
			}
		case "pattFill":
			if c, ok := SchemeColor(fill.Child(NSA, "fgClr"), theme); ok {
				s.Line = &c
			}
		}
	case themeLn != nil:
		// The theme's line paints its own solid fill, phClr standing for
		// the reference's colour (20.1.4.2.19 lnRef), and the reference's
		// colour for any other fill or none.
		switch fill := lineFill(themeLn); {
		case fill == nil || fill.Local == "gradFill" || fill.Local == "pattFill":
			s.Line = phOf(ph, phOK)
		case fill.Local == "solidFill":
			if c, ok := DrawingColor(fill, themeResolver(theme, phOf(ph, phOK))); ok {
				s.Line = &c
			}
		}
	case style != nil:
		if c, ok := SchemeColor(style.Child(NSA, "lnRef"), theme); ok {
			s.Line = &c
		}
	}
	parseLineStyle(dashes, &s, lns)
	if style != nil && !fillSet {
		s.themeFill(style.Child(NSA, "fillRef"), theme)
	}
	return s
}

// themeFill sets the fill a shape's style reference ref names when its
// properties set none (ECMA-376 Part 1, 20.1.4.2.10 fillRef, idx 1 or
// more into 20.1.4.1.13 fillStyleLst): the theme's solid or gradient
// fill, phClr standing for the reference's colour; the reference's
// colour for any other fill of the theme or any other idx.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/dml-gradientfill-theme.docx: Word
//     paints a rectangle of fillRef idx 2 of accent1 with the theme's
//     second fill, a gradient of phClr tinted from 50 to 15 per cent,
//     pale blue at its top, where the reference's colour alone is
//     accent1's dark blue.
func (s *ShapeStyle) themeFill(ref *Element, theme *Theme) {
	ph, ok := SchemeColor(ref, theme)
	idx, _ := Int(attrOr(ref, "idx"))
	var fill *Element
	if theme != nil && idx >= 1 && idx <= len(theme.FillStyles) {
		fill = theme.FillStyles[idx-1]
	}
	switch {
	case fill != nil && fill.Local == "solidFill":
		if c, ok := DrawingColor(fill, themeResolver(theme, phOf(ph, ok))); ok {
			s.Fill = &c
		}
	case fill != nil && fill.Local == "gradFill":
		if g := parseGradientIn(fill, themeResolver(theme, phOf(ph, ok))); g != nil {
			s.Gradient = g
			first := g.Stops[0].Color
			s.Fill = new(css.Color(first))
		}
	case ok:
		// A copy, so that ph stays off the heap in the cases above.
		c := ph
		s.Fill = &c
	}
}

// phOf returns c when ok, nil otherwise.
func phOf(c css.Color, ok bool) *css.Color {
	if !ok {
		return nil
	}
	return &c
}

// themeLine returns the theme line style a shape's style reference names
// (ECMA-376 Part 1, 20.1.4.2.19 lnRef, idx 1 or more into 20.1.4.1.21
// lnStyleLst) and the reference's colour, which phClr stands for in it;
// false when it names none.
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlexport/dml-shape-title.docx, Shape.docx,
//     fdo70942.docx and five more print the outline of lnRef idx 2 at the
//     theme's 25,400 EMU, 2 points, where the shape's spPr gives no width;
//     layout/tdf138782.docx at 12,700 EMU with the theme's miter join.
//   - libreoffice/docx: ooxmlexport/dml-gradientfill-theme.docx and
//     fdo77117.docx paint lnRef idx 1 of accent1 4F81BD as 74,126,187,
//     the theme line's phClr under its shade 95% and satMod 105%.
//   - litho/docx shapes-presets: 74 outlines of idx 2 at 1 point with miter
//     joins, the theme's 12,700 EMU and a:miter.
//   - libreoffice/xlsx: sc/groupShape.xlsx, tdf142881.xlsx,
//     tdf135828_Shape_Rect.xlsx and two more, litho/xlsx
//     groups_connectors and shapes_textboxes, poi/xlsx 50299.xlsx: Excel
//     prints the theme's width and join likewise.
func themeLine(style *Element, theme *Theme) (*Element, css.Color, bool) {
	ref := style.Child(NSA, "lnRef")
	idx, ok := Int(attrOr(ref, "idx"))
	if !ok || theme == nil || idx < 1 || idx > len(theme.LineStyles) {
		return nil, css.Color{}, false
	}
	c, ok := SchemeColor(ref, theme)
	return theme.LineStyles[idx-1], c, ok
}

// lineFill returns the fill of a line (20.1.2.2.24 ln: noFill, solidFill,
// gradFill or pattFill), nil when it sets none.
func lineFill(ln *Element) *Element {
	for _, k := range ln.Kids() {
		if k.Space == NSA && (k.Local == "noFill" || k.Local == "solidFill" || k.Local == "gradFill" || k.Local == "pattFill") {
			return k
		}
	}
	return nil
}

// parseLineStyle reads a line's dash, cap, join and arrowheads
// (20.1.2.2.24 ln), each from the first line of lns that sets it: the
// shape's own, then the theme's its style names. A line that sets no join
// is round.
func parseLineStyle(dashes *shape.Dashes, s *ShapeStyle, lns []*Element) {
	s.Join = typeset.RoundJoin
	var custom *Element
	for _, ln := range lns {
		if d := ln.Child(NSA, "prstDash"); d != nil {
			if v := attrOr(d, "val"); v != "solid" {
				s.Dash = v
			}
			break
		}
		if custom = ln.Child(NSA, "custDash"); custom != nil {
			break
		}
	}
	for _, ln := range lns {
		if v, ok := ln.Attr("cap"); ok {
			switch v {
			case "rnd":
				s.Cap = typeset.RoundCap
			case "sq":
				s.Cap = typeset.SquareCap
			}
			break
		}
	}
	s.setCustomDash(dashes, custom)
	for _, ln := range lns {
		switch {
		case ln.Child(NSA, "round") != nil:
		case ln.Child(NSA, "bevel") != nil:
			s.Join = typeset.BevelJoin
		case ln.Child(NSA, "miter") != nil:
			s.Join = typeset.MiterJoin
		default:
			continue
		}
		break
	}
	for _, ln := range lns {
		if e := ln.Child(NSA, "headEnd"); e != nil {
			s.Head = arrowhead(e)
			break
		}
	}
	for _, ln := range lns {
		if e := ln.Child(NSA, "tailEnd"); e != nil {
			s.Tail = arrowhead(e)
			break
		}
	}
}

// setCustomDash gives the line of s, its width and its cap set, the custom dash
// el, nil for none. One whose lengths are all zero draws solid.
func (s *ShapeStyle) setCustomDash(dashes *shape.Dashes, el *Element) {
	if el == nil {
		return
	}
	// The lengths as they are stated: a round cap lengthens each gap.
	stated := LineDash(dashes, el, s.LineWidth, typeset.ButtCap)
	if slices.ContainsFunc(stated, func(v float64) bool { return v > 0 }) {
		s.CustDash = LineDash(dashes, el, s.LineWidth, s.Cap)
	}
}

// arrowhead reads a headEnd or tailEnd (20.1.8.38, 20.1.10.33
// ST_LineEndType, 20.1.10.32 and 20.1.10.34 the sizes).
func arrowhead(e *Element) shape.Arrowhead {
	var a shape.Arrowhead
	switch attrOr(e, "type") {
	case "triangle":
		a.Kind = shape.ArrowTriangle
	case "stealth":
		a.Kind = shape.ArrowStealth
	case "diamond":
		a.Kind = shape.ArrowDiamond
	case "oval":
		a.Kind = shape.ArrowOval
	case "arrow":
		a.Kind = shape.ArrowOpen
	default:
		return a
	}
	size := func(v string) shape.ArrowSize {
		switch v {
		case "sm":
			return shape.ArrowSmall
		case "lg":
			return shape.ArrowLarge
		}
		return shape.ArrowMedium
	}
	a.Width, a.Length = size(attrOr(e, "w")), size(attrOr(e, "len"))
	return a
}

// shadingStops is [typeset.FitStops] for stops in any order. A gradient
// fitted in two stops takes a third between them: Office eases a gradient of
// two stops alone ([Ramp]).
func shadingStops(stops []typeset.ColorStop) ([]typeset.ColorStop, bool) {
	if len(stops) <= typeset.MaxShadingStops {
		return stops, false
	}
	slices.SortStableFunc(stops, func(a, b typeset.ColorStop) int { return cmp.Compare(a.Offset, b.Offset) })
	out, sampled := typeset.FitStops(stops)
	if len(out) == 2 {
		at := (out[0].Offset + out[1].Offset) / 2
		out = slices.Insert(out, 1, typeset.ColorStop{Offset: at, Color: typeset.StopColor(out, at)})
	}
	return out, sampled
}

// SampledStops reports whether s is painted, filled or stroked, with a
// gradient of more stops than a shading holds ([Gradient.Sampled]).
func (s ShapeStyle) SampledStops() bool {
	return s.Gradient != nil && s.Gradient.Sampled || s.LineGradient != nil && s.LineGradient.Sampled
}

// parseGradient reads a gradient fill (20.1.8.33 gradFill): its stops
// (20.1.8.36 gs, pos in 1/1000 of a percent), blended as Office blends
// them ([Ramp]), a linear one's angle
// (20.1.8.41 lin ang, 60,000ths of a degree), or a path one (20.1.8.46
// path) drawn as radial, or along rectangles for a path rect. nil without
// a stop.
func parseGradient(g *Element, theme *Theme) *Gradient {
	out := parseGradientStops(g, theme)
	if out != nil {
		out.Stops = rampStops(out.Stops)
	}
	return out
}

// parseGradientIn is [parseGradient] for a gradient whose scheme colours
// scheme resolves, a theme's fill style where phClr stands for a colour.
func parseGradientIn(g *Element, scheme SchemeResolver) *Gradient {
	out := gradientStops(g, func(gs *Element) (css.Color, bool) { return DrawingColor(gs, scheme) })
	if out != nil {
		out.Stops = rampStops(out.Stops)
	}
	return out
}

// parseGradientStops reads a gradient fill as [parseGradient] does,
// without blending its stops ([Ramp]).
func parseGradientStops(g *Element, theme *Theme) *Gradient {
	return gradientStops(g, func(gs *Element) (css.Color, bool) { return SchemeColor(gs, theme) })
}

// GradientScaled reports a linear gradient whose direction lin scales to its
// box (20.1.8.41 lin scaled, false when absent; [shape.Paint] Scaled).
//
// # Corpus evidence
//
//   - litho/docx shapes-fills-lines: Word runs a gradient of 45 degrees,
//     scaled, over a box of 93 by 64 points at 55.3 degrees.
//   - litho/pptx fill-gradient, background-gradient: PowerPoint runs one over
//     a box of 126 by 97 points at 52.4 degrees and over a slide of 960 by
//     540 at 60.6, and one of 135 degrees that is not scaled at 135.
//   - libreoffice/pptx sd/subtitle-animation-save.pptx: PowerPoint runs a
//     scaled gradient of 102 degrees over a slide of 960 by 540 points at
//     96.8.
//   - openxmlsdk/xlsx O14ISOStrict/Excel/xl8galry.xlsx: Excel runs one of 45
//     degrees over charts of 508 by 345 points at 55.8.
func GradientScaled(lin *Element) bool {
	v, ok := lin.Attr("scaled")
	return ok && OnOff(v, true)
}

// gradientStops reads a gradient fill's stops, each colour by color, and
// its direction.
func gradientStops(g *Element, color func(*Element) (css.Color, bool)) *Gradient {
	out := &Gradient{}
	kids := g.Child(NSA, "gsLst").Kids()
	for i, gs := range kids {
		if !gs.Is(NSA, "gs") {
			continue
		}
		c, ok := color(gs)
		if !ok {
			continue
		}
		pos, err := strconv.ParseFloat(attrOr(gs, "pos"), 64)
		if err != nil || math.IsNaN(pos) {
			pos = 0
		}
		if out.Stops == nil {
			out.Stops = make([]typeset.ColorStop, 0, len(kids)-i)
		}
		out.Stops = append(out.Stops, typeset.ColorStop{Offset: pos / 100000, Color: typeset.Color(c)})
	}
	if len(out.Stops) == 0 {
		return nil
	}
	out.Stops, out.Sampled = shadingStops(out.Stops)
	if lin := g.Child(NSA, "lin"); lin != nil {
		if v, err := strconv.ParseFloat(attrOr(lin, "ang"), 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
			out.Angle = v / 60000
		}
		out.Scaled = GradientScaled(lin)
	} else if p := g.Child(NSA, "path"); p != nil {
		out.Radial = attrOr(p, "path") != "rect"
		if out.Rect = !out.Radial; out.Rect {
			// The middle of the rectangle the gradient starts from
			// (20.1.8.31 fillToRect), one of no size in Office's own.
			side := func(name string) float64 {
				v, _ := Int(attrOr(p.Child(NSA, "fillToRect"), name))
				return float64(v) / 100000
			}
			out.Off = [2]float64{side("l") - side("r"), side("t") - side("b")}
		}
	}
	return out
}

// maxFillRectInset bounds how far past a shape's box, in shares of its
// size, a picture's fill rectangle or its crop ([ParsePicture]) reaches.
// Anti-DoS guard, not spec-mandated (20.1.8.30 sets no bound): ten times the
// box keeps the picture within reach of a renderer, and Office writes a few
// tenths.
const maxFillRectInset = 10

// maxFillRectShare is the largest inset [parseBlipFill] keeps from a side of
// a shape's box, and [ParsePicture] crops from a side of a picture, in
// shares of the size: under 1, so that one side alone leaves some of it.
// Not spec-mandated.
const maxFillRectShare = 0.99

// parseBlipFill reads a shape's picture fill (20.1.8.14 blipFill): its
// blip's embed, and its tile (20.1.8.58: sx, sy in thousandths of a
// percent, 100% by default) or its stretch.
func parseBlipFill(bf *Element) *BlipFill {
	b := &BlipFill{ScaleX: 1, ScaleY: 1}
	b.Embed, _ = bf.Child(NSA, "blip").AttrNS(NSR, "embed")
	if a := bf.Child(NSA, "blip").Child(NSA, "alphaModFix"); a != nil {
		if v, ok := Int(attrOr(a, "amt")); ok {
			b.Fade = 1 - max(0, min(float64(v)/100000, 1))
		}
	}
	if fr := bf.Child(NSA, "stretch").Child(NSA, "fillRect"); fr != nil {
		for i, name := range [4]string{"l", "t", "r", "b"} {
			if v, ok := Int(attrOr(fr, name)); ok {
				b.FillRect[i] = max(-maxFillRectInset, min(maxFillRectShare, float64(v)/100000))
			}
		}
	}
	if t := bf.Child(NSA, "tile"); t != nil {
		b.Tile = true
		if v, ok := Int(attrOr(t, "sx")); ok && v > 0 {
			b.ScaleX = float64(v) / 100000
		}
		if v, ok := Int(attrOr(t, "sy")); ok && v > 0 {
			b.ScaleY = float64(v) / 100000
		}
	}
	return b
}

// Paint returns the fragments that draw the geometry g fitted to r with
// style s: each path the geometry fills painted with the fill, shaded
// for a lighten or darken path (ECMA-376 Part 1, 20.1.10.37), then each
// path it strokes drawn with the line, its dash, cap, join and
// arrowheads (shape.Fill, shape.Stroke). A nil g is the rectangle r. A
// gradient line too detailed for mem refuses it ([shape.GradientStroke]).
func (s ShapeStyle) Paint(mem *limits.Budget, g *shape.Geometry, r typeset.Rect) []typeset.Fragment {
	if s.Fill == nil && s.Gradient == nil && s.Line == nil && s.Blip == nil {
		return nil
	}
	paths := shape.Paths(g, r)
	var strokes []typeset.Fragment
	for _, p := range paths {
		if p.Stroke && s.Line != nil && s.LineWidth > 0 {
			c := typeset.Color(*s.Line)
			dash, lc := s.dash()
			l := shape.Line{
				Width: s.LineWidth, Color: c, Cap: lc, Join: s.Join,
				Dash: dash, Head: s.Head, Tail: s.Tail, Compound: s.Compound,
			}
			if g := s.LineGradient; g != nil {
				if frags := shape.GradientStroke(mem, p.Ops, l, shape.Paint{Kind: shape.PaintGradient, Stops: g.Stops, Angle: g.Angle, Radial: g.Radial}, r); frags != nil {
					strokes = appendOwned(strokes, frags)
					continue
				}
			}
			strokes = appendOwned(strokes, shape.Stroke(mem, p.Ops, l))
		}
	}
	return appendOwned(s.fills(paths, r), strokes)
}

// Fills returns the fragments [ShapeStyle.Paint] draws under the lines of g:
// its fills, nil for a shape that is a line alone.
func (s ShapeStyle) Fills(g *shape.Geometry, r typeset.Rect) []typeset.Fragment {
	if s.Fill == nil && s.Gradient == nil && s.Blip == nil {
		return nil
	}
	return s.fills(shape.Paths(g, r), r)
}

// fills returns the fills of paths, a geometry's fitted to r.
func (s ShapeStyle) fills(paths []shape.Path, r typeset.Rect) []typeset.Fragment {
	var out []typeset.Fragment
	for _, p := range paths {
		if p.Fill {
			out = appendOwned(out, s.fill(p.Ops, r, p.Mode))
		}
	}
	return out
}

// appendOwned appends frags to dst, and returns frags itself when dst holds
// nothing: each fill and stroke returns a slice of its own.
func appendOwned(dst, frags []typeset.Fragment) []typeset.Fragment {
	if len(dst) == 0 && len(frags) > 0 {
		return frags
	}
	return append(dst, frags...)
}

// PaintOps returns the fragments that fill the outline ops, fitted to r,
// with the style's fill, then stroke it with the style's line, its dash,
// cap and join.
func (s ShapeStyle) PaintOps(ops []typeset.PathOp, r typeset.Rect) []typeset.Fragment {
	out := s.fill(ops, r, shape.FillNorm)
	if s.Line != nil && s.LineWidth > 0 {
		c := typeset.Color(*s.Line)
		dash, lc := s.dash()
		out = appendOwned(out, shape.Stroke(nil, ops, shape.Line{Width: s.LineWidth, Color: c, Cap: lc, Join: s.Join, Dash: dash, Compound: s.Compound}))
	}
	return out
}

// dash returns the dash array in points of the line and the cap it is
// stroked with: the custom dash when there is one, else the preset's, as
// [OfficeDash] draws it under the line's cap.
func (s ShapeStyle) dash() ([]float64, typeset.LineCap) {
	if len(s.CustDash) > 0 {
		return s.CustDash, dashedCap(s.Cap)
	}
	return OfficeDash(shape.PresetDash(s.Dash, s.LineWidth), s.LineWidth, s.Cap)
}

// OfficeDash returns the dash array dash of a line width wide as Word,
// Excel and PowerPoint stroke it under the cap c, and the cap they stroke
// it with: a round cap shortens each dash by one width and lengthens each
// gap by as much, so that the caps end where the dash and the gap meet; a
// square cap strokes the lengths as they are with butt caps. A solid line
// keeps its cap. It changes dash in place and returns it.
//
// # Corpus evidence
//
//   - litho/docx shapes-fills-lines: Word strokes sysDash and
//     sysDashDotDot at 2.5 points under round caps as 5 5 and 5 5 0 5 0 5,
//     and sysDot and lgDashDot at 3.5 points under square caps as 3.5 3.5
//     and 28 10.5 3.5 10.5 with butt caps; its solid square-capped line
//     keeps the square cap.
//   - poi/xlsx: spreadsheet/56514.xlsx, Excel strokes a 10-point round
//     dot as 0 20.
//   - litho/pptx line-dashes: PowerPoint strokes dot, sysDot, dash,
//     dashDot, lgDash, lgDashDot, lgDashDotDot and sysDash at 4 points
//     under round caps as 0 16, 0 8, 12 16, 12 16 0 16, 28 16, 28 16 0 16,
//     28 16 0 16 0 16 and 8 8, and its flat-capped dashes at their
//     lengths. No PowerPoint drawing shows a dash under a square cap.
func OfficeDash(dash []float64, width float64, c typeset.LineCap) ([]float64, typeset.LineCap) {
	if len(dash) == 0 {
		return nil, c
	}
	if c == typeset.RoundCap {
		w := max(width, 0)
		for i := range dash {
			if i%2 == 0 {
				dash[i] = max(dash[i]-w, 0)
			} else {
				dash[i] += w
			}
		}
	}
	return dash, dashedCap(c)
}

// dashedCap returns the cap Office strokes a dashed line of the cap c with
// ([OfficeDash]).
func dashedCap(c typeset.LineCap) typeset.LineCap {
	if c == typeset.SquareCap {
		return typeset.ButtCap
	}
	return c
}

// paint returns the fill of a path of fill mode m.
func (s ShapeStyle) paint(m shape.FillMode) shape.Paint {
	if s.Blip != nil {
		if s.Blip.Picture == nil || s.Blip.Fade >= 1 {
			return shape.Paint{}
		}
		u := s.Blip.Under
		p := shape.Paint{
			Kind: shape.PaintPicture, Picture: s.Blip.Picture, Opacity: 1 - s.Blip.Fade, Upright: s.Blip.Upright,
			Color: shape.Shade(typeset.Color(u), m),
		}
		if s.Blip.Tile {
			p.TileWidth, p.TileHeight = s.Blip.Width*s.Blip.ScaleX, s.Blip.Height*s.Blip.ScaleY
		} else {
			p.FillRect = s.Blip.FillRect
		}
		return p
	}
	if s.Gradient != nil {
		// shape.Fill draws a copy of the stops: an unshaded path passes the
		// style's own.
		stops := s.Gradient.Stops
		if m != shape.FillNorm {
			stops = make([]typeset.ColorStop, len(s.Gradient.Stops))
			for i, st := range s.Gradient.Stops {
				stops[i] = typeset.ColorStop{Offset: st.Offset, Color: shape.Shade(st.Color, m)}
			}
		}
		return shape.Paint{Kind: shape.PaintGradient, Stops: stops, Angle: s.Gradient.Angle, Radial: s.Gradient.Radial, Rect: s.Gradient.Rect, Off: s.Gradient.Off, Scaled: s.Gradient.Scaled, Upright: s.Gradient.Upright}
	}
	if s.Pattern != "" && s.Fill != nil && s.PatternBg != nil {
		fg, bg := s.Fill, s.PatternBg
		return shape.Paint{
			Kind: shape.PaintPattern, Pattern: s.Pattern,
			Color:      shape.Shade(typeset.Color(*fg), m),
			Background: shape.Shade(typeset.Color(*bg), m),
		}
	}
	if s.Fill == nil {
		return shape.Paint{}
	}
	c := typeset.Color(*s.Fill)
	return shape.Paint{Kind: shape.PaintSolid, Color: shape.Shade(c, m)}
}
