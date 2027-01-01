package docx

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// pxPt is the size of a VML pixel, the unit of a top-level shape's
// unitless lengths (ECMA-376 Part 4, 14.1.2.19).
const pxPt = 0.75

// vml builds the VML drawings of a w:pict or w:object (ECMA-376 Part 4,
// 14.1): groups of shapes, text boxes, pictures, and rectangles, rounded
// rectangles, ovals and lines with their fill and stroke. A shape
// positioned absolutely is anchored by its style's offsets and its
// w10:wrap as a DrawingML anchor is; any other sits in the line.
func (d *document) vml(s *story, c *ooxml.Element, st *css.Style, sink *inlineSink, depth int) {
	d.readShapeTypes(c)
	drawn := false
	for _, k := range c.Kids() {
		if d.err != nil {
			break
		}
		if k.Space != ooxml.NSV || k.Local == "shapetype" {
			continue
		}
		vs := ooxml.ParseVMLStyle(attrOr(k, "style"))
		if vs["visibility"] == "hidden" || vs["display"] == "none" {
			continue
		}
		w, h := vmlSize(k, vs, pxPt)
		w, h = d.vmlRelativeSize(vs, w, h)
		n := d.vmlShape(s, k, vs, st, w, h, vs["position"] != "absolute", vmlPose{}, depth)
		if n == nil {
			continue
		}
		drawn = true
		if k.Local == "group" && vs["position"] != "absolute" {
			d.markInlineGroup(n, true)
		}
		if vs["position"] == "absolute" {
			p := vmlPlacement(k, vs, w, h)
			if d.vmlLineBox(k, vs) {
				fitLineWidth(n)
			}
			rot, _, _ := vs.Transform()
			alignTurned(&p, n, rot)
			d.place(p, n, sink)
		}
		sink.add(n)
	}
	if !drawn && c.Local == "object" {
		d.warn(warn.ContentUnsupported, warn.Omitted, "an embedded object without a picture is left out")
	}
}

// vmlLineBox reports whether the VML shape k of style vs is a text box
// whose text runs on one line a paragraph (Part 4, 14.1.2.19 style
// mso-wrap-style none) and whose width can follow it ([fitLineWidth]):
// unturned, left to right, a rectangle without a shadow.
func (d *document) vmlLineBox(k *ooxml.Element, vs ooxml.VMLStyle) bool {
	tb := k.Child(ooxml.NSV, "textbox")
	if tb == nil || tb.Child(ooxml.NSW, "txbxContent") == nil || vs["mso-wrap-style"] != "none" {
		return false
	}
	if rot, _, _ := vs.Transform(); rot != 0 {
		return false
	}
	if vmlFlow(ooxml.ParseVMLStyle(attrOr(tb, "style"))) != "" {
		return false
	}
	if geom := d.vmlGeometry(k); geom != "" && geom != "rect" {
		return false
	}
	col, _, _ := vmlShadow(k)
	return col == nil
}

// readShapeTypes records the shape type numbers of the v:shapetype
// children of c, which later shapes name by id (Part 4, 14.1.2.20).
func (d *document) readShapeTypes(c *ooxml.Element) {
	for _, k := range c.Kids() {
		if !k.Is(ooxml.NSV, "shapetype") {
			continue
		}
		d.vmlTypeElems[attrOr(k, "id")] = k
		spt, ok := k.AttrNS(ooxml.NSO, "spt")
		if !ok {
			continue
		}
		if v, ok := ooxml.Int(spt); ok {
			d.vmlTypes[attrOr(k, "id")] = v
		}
	}
}

// vmlSize returns the size of a VML shape in points: its style's width
// and height in units of unit points each, a line's extent between its
// end points.
func vmlSize(k *ooxml.Element, vs ooxml.VMLStyle, unit float64) (float64, float64) {
	w, _ := vs.Length("width", unit)
	h, _ := vs.Length("height", unit)
	if k.Local == "line" {
		x0, y0 := vmlPoint(attrOr(k, "from"))
		x1, y1 := vmlPoint(attrOr(k, "to"))
		w, h = math.Abs(x1-x0), math.Abs(y1-y0)
	}
	if k.Local == "polyline" {
		w, h = 0, 0
		for _, p := range polylinePoints(k) {
			w, h = max(w, p[0]), max(h, p[1])
		}
	}
	return max(0, w), max(0, h)
}

// polylinePoints returns the points of a v:polyline (ECMA-376 Part 4,
// 14.1.2.15 points: x and y pairs separated by commas or spaces, lengths
// of a unit or, bare, of pixels, as a v:line's ends), in points from the
// shape's anchor; a pair that does not read ends the list.
func polylinePoints(k *ooxml.Element) [][2]float64 {
	f := strings.FieldsFunc(attrOr(k, "points"), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	var out [][2]float64
	for i := 0; i+1 < len(f); i += 2 {
		x, okX := ooxml.Measure(strings.TrimSuffix(f[i], "px"), pxPt)
		y, okY := ooxml.Measure(strings.TrimSuffix(f[i+1], "px"), pxPt)
		if !okX || !okY {
			break
		}
		out = append(out, [2]float64{x, y})
	}
	return out
}

// polylineSource returns the path of a v:polyline as a VML path over its
// box from its anchor to its farthest point, in hundredths of a point, so
// that [shape.VML] draws it; false for fewer than two points.
func polylineSource(k *ooxml.Element) (shape.VMLSource, bool) {
	pts := polylinePoints(k)
	if len(pts) < 2 {
		return shape.VMLSource{}, false
	}
	var b strings.Builder
	w, h := 0.0, 0.0
	for i, p := range pts {
		switch i {
		case 0:
			b.WriteString("m")
		case 1:
			b.WriteString("l")
		default:
			b.WriteString(",")
		}
		b.WriteString(strconv.FormatFloat(math.Round(p[0]*100), 'f', 0, 64) + "," + strconv.FormatFloat(math.Round(p[1]*100), 'f', 0, 64))
		w, h = max(w, p[0]), max(h, p[1])
	}
	b.WriteString(" e")
	return shape.VMLSource{Path: b.String(), SizeX: max(w*100, 1), SizeY: max(h*100, 1)}, true
}

// vmlRelativeSize returns the size of a VML shape of style vs whose style
// gives it w by h points: an mso-width-percent or mso-height-percent
// above 0 sizes that side as that share, in tenths of a percent, of the
// area its mso-width-relative or mso-height-relative names, the page when
// it names none (MS-OI29500, 2.1.1394), as wp14:sizeRelH and sizeRelV
// size a DrawingML one ([document.relativeSize]). A shape whose page is
// not known keeps its size.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlimport/n779627b.docx: Word draws a header's
//     v:roundrect of width 545.6pt, height 751.35pt, mso-width-percent
//     920 and mso-height-percent 940 and no relative area, centred on a
//     612 by 792 point page, about 563 by 744 points, 92 and 94 per cent
//     of the page.
func (d *document) vmlRelativeSize(vs ooxml.VMLStyle, w, h float64) (float64, float64) {
	if d.page == nil {
		return w, h
	}
	if pct, ok := ooxml.Int(vs["mso-width-percent"]); ok && pct > 0 {
		_, aw := hArea(d.page, vmlSizeRel(vs["mso-width-relative"], false))
		w = float64(float64(min(pct, maxVMLPercent)) / 1000 * aw)
	}
	if pct, ok := ooxml.Int(vs["mso-height-percent"]); ok && pct > 0 {
		_, ah := vArea(d.page, vmlSizeRel(vs["mso-height-relative"], true))
		h = float64(float64(min(pct, maxVMLPercent)) / 1000 * ah)
	}
	return w, h
}

// maxVMLPercent bounds a VML size percentage, in tenths of a percent.
// Anti-DoS guard, not spec-mandated: Word writes at most 1000, the whole
// area; ten times it keeps a shape within ten pages' size.
const maxVMLPercent = 10000

// vmlPercent reads a VML position percentage v, in tenths of a percent, as
// a share; false for none, which Word writes as -10001 or leaves out
// (MS-OI29500, 2.1.1394, mso-left-percent and mso-top-percent).
func vmlPercent(v string) (float64, bool) {
	pct, ok := ooxml.Int(v)
	if !ok || pct < -maxVMLPercent || pct > maxVMLPercent {
		return 0, false
	}
	return float64(pct) / 1000, true
}

// vmlSizeRel maps a VML mso-width-relative or mso-height-relative value
// (MS-OI29500, 2.1.1394) to the area it names, the page when empty.
func vmlSizeRel(v string, vertical bool) string {
	if v == "" {
		return "page"
	}
	return vmlRel(v, vertical)
}

// vmlPoint parses a VML point ("10pt,20pt", Part 4, 14.1.2.12 from) in
// points.
func vmlPoint(s string) (float64, float64) {
	a, b, _ := strings.Cut(s, ",")
	x, _ := ooxml.Measure(strings.TrimSuffix(strings.TrimSpace(a), "px"), pxPt)
	y, _ := ooxml.Measure(strings.TrimSuffix(strings.TrimSpace(b), "px"), pxPt)
	return x, y
}

// vmlRel maps a VML mso-position-horizontal-relative or
// mso-position-vertical-relative value (MS-OI29500, 2.1.1394) to its
// DrawingML name (20.4.3.4, 20.4.3.5): text is the column horizontally
// and the paragraph vertically.
func vmlRel(v string, vertical bool) string {
	switch v {
	case "page", "margin":
		return v
	case "char":
		return "character"
	case "line":
		return "line"
	case "left-margin-area":
		return "leftMargin"
	case "right-margin-area":
		return "rightMargin"
	case "top-margin-area":
		return "topMargin"
	case "bottom-margin-area":
		return "bottomMargin"
	case "inner-margin-area":
		return "insideMargin"
	case "outer-margin-area":
		return "outsideMargin"
	}
	if vertical {
		return "paragraph"
	}
	return "column"
}

// vmlWrapDistance is the room, top, right, bottom and left, in points,
// the text keeps from a VML shape that states no mso-wrap-distance
// (Part 4, 14.1.2.19): 9 points at its sides, none above and below it.
//
// # Corpus evidence
//
//   - probe, docx: beside a 200-point VML text box of w10:wrap square
//     at the right margin, its left edge at 339 points, Word ends the
//     lines of 2.73-point "l " cells at 327.5: within 9 points of the
//     edge and the next cell, where a DrawingML box of distL 0 at 340
//     lets them run to 338.22.
//   - litho/docx shapes-vml: beside a right-aligned VML text box of
//     square wrap whose left edge Word prints at 338.75 points, Word
//     moves "leading" to the next line, where it would end at 330.2,
//     past 329.75.
var vmlWrapDistance = [4]float64{0, 9, 0, 9}

// vmlPlacement returns the placement of an absolutely positioned VML
// shape: its margin-left and margin-top (with left and top) offsets, a
// line's from the nearer of its end points (Part 4, 14.1.2.12 from and
// to), its mso-left-percent and mso-top-percent of the area it is placed
// from in place of them, its mso-position alignments and references, a
// negative z-index behind the text ([ooxml.VMLBehind]), and its w10:wrap
// (none when absent: in front of the text).
//
// # Corpus evidence
//
//   - litho/docx shapes-vml: Word prints a line from 330pt,6pt to
//     420pt,56pt starting 330 pt right of the margin, 6 pt below its
//     paragraph's top.
//   - libreoffice/docx ooxmlimport/groupshape-line.docx: a line from
//     75.3pt,9.6pt starts 75.3 pt right of the margin.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/O12_templates/
//     TechnologyFax_TP10067041.dotx: Word sets a box of margin-left
//     51.75pt, margin-top 156.75pt, mso-left-percent 80 and
//     mso-top-percent 200 at 34.6 and 129.6 pt from the margins, 8 and 20
//     per cent of the room between them.
func vmlPlacement(k *ooxml.Element, vs ooxml.VMLStyle, w, h float64) placement {
	p := placement{w: w, h: h, wrap: "wrapNone"}
	ml, _ := vs.Length("margin-left", pxPt)
	l, _ := vs.Length("left", pxPt)
	mt, _ := vs.Length("margin-top", pxPt)
	t, _ := vs.Length("top", pxPt)
	p.posH, p.posV = ml+l, mt+t
	if k.Local == "line" {
		x0, y0 := vmlPoint(attrOr(k, "from"))
		x1, y1 := vmlPoint(attrOr(k, "to"))
		p.posH, p.posV = p.posH+min(x0, x1), p.posV+min(y0, y1)
	}
	p.relH = vmlRel(vs["mso-position-horizontal-relative"], false)
	p.relV = vmlRel(vs["mso-position-vertical-relative"], true)
	p.pctH, p.hasPctH = vmlPercent(vs["mso-left-percent"])
	p.pctV, p.hasPctV = vmlPercent(vs["mso-top-percent"])
	if a := vs["mso-position-horizontal"]; a != "" && a != "absolute" {
		p.alignH = a
	}
	if a := vs["mso-position-vertical"]; a != "" && a != "absolute" {
		p.alignV = a
	}
	in, _ := k.AttrNS(ooxml.NSO, "allowincell")
	p.outOfCell = !ooxml.VMLTrue(in)
	p.behind = strings.HasPrefix(vs["z-index"], "-")
	if v, ok := ooxml.Int(vs["z-index"]); ok {
		if p.behind {
			v += ooxml.VMLBehind
		}
		p.z = max(0, min(v, maxZ))
	}
	p.dist = vmlWrapDistance
	for i, name := range []string{"mso-wrap-distance-top", "mso-wrap-distance-right", "mso-wrap-distance-bottom", "mso-wrap-distance-left"} {
		if v, ok := vs.Length(name, pxPt); ok {
			p.dist[i] = max(0, v)
		}
	}
	if wr := k.Child(ooxml.NSW10, "wrap"); wr != nil {
		switch attrOr(wr, "type") {
		case "square":
			p.wrap = "wrapSquare"
		case "tight":
			p.wrap = "wrapTight"
		case "through":
			p.wrap = "wrapThrough"
		case "topAndBottom":
			p.wrap = "wrapTopAndBottom"
		}
	}
	return p
}

// alignTurned aligns the VML shape n of placement p, turned by rot
// degrees, by its turned box: a shape turned by about a quarter (45 to
// 135 degrees, or 225 to 315) is aligned as its height wide and its
// width tall, its own box kept centred on the aligned one. An axis the
// shape is positioned on by its offsets keeps them.
//
// # Corpus evidence
//
//   - openxmlsdk/docx
//     v2FxTestFiles/wordprocessing/footer_header/footer_header-odd.docx:
//     Word prints a header's group of 105.1 by 274.25 points, rotation
//     90 and flipped both ways, aligned right and top on the page, as a
//     274.25 by 105.1 point drawing in the page's top right corner.
func alignTurned(p *placement, n *layout.Node, rot float64) {
	a := math.Mod(math.Abs(rot), 180)
	if a < 45 || a >= 135 || p.alignH == "" && p.alignV == "" {
		return
	}
	w, h := p.w, p.h
	st := n.Style
	if p.alignH != "" {
		p.w = h
		st.Margin[css.Left] = css.Pts(float64((h - w) / 2))
	}
	if p.alignV != "" {
		p.h = w
		st.Margin[css.Top] = css.Pts(float64((w - h) / 2))
	}
}

// vmlShape builds the VML shape k of w by h points: a group, a text box, a
// horizontal line, a picture, a text path, or a preset or custom geometry
// drawn with the shape's fill and stroke; a shape of neither geometry is left
// out, with a warning, and keeps its room in the line when inLine. A text box
// turned by its rotation turns with its text, laid out left to right whatever
// its layout-flow says.
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlexport/TextFrameRotation.docx prints the text
//     of its text box of rotation:-90 and layout-flow vertical
//     bottom-to-top reading from the bottom up, a left-to-right line
//     turned a quarter counter-clockwise, not the flow turned again.
func (d *document) vmlShape(s *story, k *ooxml.Element, vs ooxml.VMLStyle, st *css.Style, w, h float64, inLine bool, within vmlPose, depth int) *layout.Node {
	if depth > maxNesting {
		return nil
	}
	rot, flipH, flipV := vs.Transform()
	pose := vmlPose{turn: within.turn + rot, flipped: within.flipped || flipH || flipV}
	if k.Local == "group" {
		n := d.vmlGroup(s, k, st, w, h, pose, depth)
		setTransform(n.Style, rot, flipH, flipV)
		return n
	}
	ss := d.vmlShapeStyle(k, d.vmlTypeOf(k), pose.upright())
	if ls := attrOr((ooxml.VMLInherit{Shape: k, Type: d.vmlTypeOf(k)}).Child("stroke"), "linestyle"); ls != "" && ls != "single" && ss.Line != nil {
		d.warn(warn.ContentUnsupported, warn.Approximated, "a VML line of several strokes is drawn as one")
	}
	if tb := k.Child(ooxml.NSV, "textbox"); tb != nil {
		if content := tb.Child(ooxml.NSW, "txbxContent"); content != nil {
			d.resolveBlip(s.part, &ss)
			n := d.textBox(s, content, w, h, ss, vmlInsets(attrOr(tb, "inset")), attrOr(k, "alt"), depth)
			tbs := ooxml.ParseVMLStyle(attrOr(tb, "style"))
			fit := tbs["mso-fit-shape-to-text"] == "t"
			if !fit {
				keepExtent(n, h)
			} else if rot != 0 || vmlFlow(tbs) == "" {
				// A box of vertical text that fits its text keeps its
				// height, along which its lines run.
				fitToText(n)
			}
			geom := d.vmlGeometry(k)
			level := rot != 0 || vmlFlow(tbs) == ""
			drawn := geom != "" && geom != "rect" && level
			if level {
				// A text box of another shape draws it behind its text,
				// laid out in the shape's text rectangle; one of a
				// rectangle only anchors its text.
				g := &shape.Geometry{Preset: "rect"}
				if drawn {
					g = d.vmlPreset(k, geom)
				}
				d.shapeTextBox(n, g, ss, nil, w, h, vmlAnchor(vs["v-text-anchor"]), fit)
			}
			d.textBoxShadow(n, k, drawn)
			if rot != 0 {
				setTransform(n.Style, rot, false, false)
			} else {
				flow := vmlFlow(tbs)
				d.turn(n, flow)
				d.anchorVertical(n, flow, vmlAnchor(vs["v-text-anchor"]), h)
			}
			return n
		}
	}
	if n := d.vmlHorizontalRule(k, st, w, h); n != nil {
		return n
	}
	if img := k.Child(ooxml.NSV, "imagedata"); img != nil {
		n := d.picture(s, ooxml.VMLPicture(img), st, w, h, ooxml.VMLAlt(k))
		if n != nil && n.Picture != nil {
			d.resolveBlip(s.part, &ss)
			n.Picture = ooxml.Framed(n.Picture, nil, ss, 0)
		}
		if caption, ok := d.captions[k]; ok && n != nil && n.Role == "Figure" && n.Alt == "" {
			n.Alt = caption
		}
		if n != nil {
			setTransform(n.Style, rot, flipH, flipV)
		}
		return n
	}
	if k.Child(ooxml.NSV, "textpath") != nil {
		if n := d.vmlTextPath(k, st, w, h, pose.upright()); n != nil {
			setTransform(n.Style, rot, flipH, flipV)
			return n
		}
	}
	var g *shape.Geometry
	if geom := d.vmlGeometry(k); geom != "" {
		g = d.vmlPreset(k, geom)
	} else {
		g = d.vmlCustom(k)
	}
	if g == nil {
		d.warn(warn.ContentUnsupported, warn.Omitted, "a VML shape of a custom geometry is left out")
		if !inLine || w <= 0 && h <= 0 {
			return nil
		}
		return d.box(st, w, h)
	}
	d.checkGeometry(g)
	d.resolveBlip(s.part, &ss)
	if ss.Blip != nil && !ss.Blip.Tile && !vmlTrue(attrOr((ooxml.VMLInherit{Shape: k, Type: d.vmlTypeOf(k)}).Child("fill"), "rotate")) {
		// A frame fill stating no rotate stands upright in its turned
		// shape ([ooxml.VMLShapeStyle]).
		b := *ss.Blip
		b.Upright = rot
		ss.Blip = &b
	}
	n := d.vectorShape(st, g, ss, w, h)
	if col, dx, dy := d.shapeShadow(k); col != nil && n.Picture != nil {
		shadow := ooxml.ShapeStyle{Fill: col}
		drawn := n.Picture.Vector
		n.Picture.Vector = func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
			moved := r
			moved.X, moved.Y = r.X+dx, r.Y+dy
			return append(shadow.Paint(ctx, g, moved), drawn(ctx, r)...)
		}
	}
	setTransform(n.Style, rot, flipH, flipV)
	return n
}

// vmlPose is how a VML shape stands on the page: the turns of the shape and
// of its groups added up, in degrees clockwise, and whether any of them is
// flipped.
type vmlPose struct {
	turn    float64
	flipped bool
}

// upright returns the turn a fill that stays upright does not follow: none
// for a flipped shape, whose fill turns and flips with it.
func (p vmlPose) upright() float64 {
	if p.flipped {
		return 0
	}
	return p.turn
}

// arcSize returns the adjustment of the DrawingML roundRect preset that
// rounds the corners of the v:roundrect k as its arcsize does (Part 4,
// 14.1.2.17 roundrect arcsize, 0.2 when absent): a corner's radius is
// arcsize times the shape's shorter side, as the preset's adj is in
// 1/100,000 of it (ECMA-376 Part 1, 20.1.10.56 roundRect), at most half.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlimport/n779627b.docx: Word rounds a
//     v:roundrect of arcsize 2637f (0.0402), 561.5 by 743.5 points, with
//     corners whose straight edges start 18 to 19.5 points from the
//     corner, a radius of about 22.6 points, arcsize times its shorter
//     side.
//   - probe, docx: Word rounds v:roundrect shapes of 200 by 100 points
//     with radii of 20, 10, 50 and 25 points for arcsize absent, 0.1, 50%
//     and 16384f.
func arcSize(k *ooxml.Element) float64 {
	f, ok := ooxml.VMLFraction(attrOr(k, "arcsize"))
	if !ok {
		f = 0.2
	}
	return min(f, 0.5) * 100000
}

// vmlFlow maps a v:textbox's layout-flow (MS-OI29500, 2.1.1394) onto a
// text direction: vertical reads top to bottom, or bottom to top with
// mso-layout-flow-alt bottom-to-top.
func vmlFlow(vs ooxml.VMLStyle) string {
	if !strings.HasPrefix(vs["layout-flow"], "vertical") {
		return ""
	}
	if vs["mso-layout-flow-alt"] == "bottom-to-top" {
		return "btLr"
	}
	return "tbRl"
}

// vmlAnchor maps a VML v-text-anchor (MS-OI29500, 2.1.1394) onto the
// DrawingML anchor it stands for: t, ctr or b.
func vmlAnchor(v string) string {
	switch {
	case strings.HasPrefix(v, "middle"):
		return "ctr"
	case strings.HasPrefix(v, "bottom"):
		return "b"
	}
	return "t"
}

// vmlGeometry returns the preset geometry a VML shape draws (Part 4,
// 14.1.2): its element's, else its shape type's o:spt mapped onto the
// DrawingML preset of the same shape ([ooxml.VMLPreset]), "" for a shape
// of its own path (14.1.2.19 path, or its v:path's v), which draws that
// path whatever its o:spt names, or a type without a preset.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/cloud.docx: Word prints a v:shape of
//     o:spt 100 and a path of its own, a cloud of arcs, as that cloud.
func (d *document) vmlGeometry(k *ooxml.Element) string {
	switch k.Local {
	case "rect":
		return "rect"
	case "roundrect":
		return "roundRect"
	case "oval":
		return "ellipse"
	case "line":
		return "line"
	case "shape":
	default:
		return ""
	}
	if ownPath(k) {
		return ""
	}
	spt := d.vmlType(k)
	if spt < 0 {
		return ""
	}
	p, _ := ooxml.VMLPreset(spt)
	return p
}

// vmlPreset returns the preset geometry geom of the VML shape k
// ([document.vmlGeometry]) with the adjustments k states for it: the corners
// of a v:roundrect ([arcSize]) and the bends of a connector
// ([ooxml.VMLConnectorAdjust]). Another shape's adj counts from other sides
// than its preset's: a shape that states one is drawn by the path and the
// formulas of its shape type, which read it (14.1.2.20 shapetype), and as
// the preset stands without them.
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/cover_page/covwepage4.docx,
//     v2FxTestFiles/wordprocessing/footer_header/footer_header-odd.docx: Word
//     draws the chevrons of adj 7304 with a point of two thirds of their
//     length, as the formulas of their shape type do.
//   - poi/docx integration/stress015.docx: Word draws the ribbon of adj 3366,
//     which its shape type states as 5400, with a band wider by as much.
func (d *document) vmlPreset(k *ooxml.Element, geom string) *shape.Geometry {
	if k.Local == "roundrect" {
		return &shape.Geometry{Preset: geom, Adjust: []shape.Adjust{{Name: "adj", Value: arcSize(k)}}}
	}
	typ := d.vmlTypeOf(k)
	if bends := ooxml.VMLConnectorAdjust(geom, k, typ); bends != nil {
		return &shape.Geometry{Preset: geom, Adjust: bends}
	}
	if attrOr(k, "adj") != "" && len(typ.Child(ooxml.NSV, "formulas").Kids()) > 0 {
		if g := d.vmlCustom(k); g != nil {
			return g
		}
	}
	return &shape.Geometry{Preset: geom}
}

// ownPath reports a VML shape k that spells out a path of its own.
func ownPath(k *ooxml.Element) bool {
	if v, ok := k.Attr("path"); ok && strings.TrimSpace(v) != "" {
		return true
	}
	v, _ := k.Child(ooxml.NSV, "path").Attr("v")
	return strings.TrimSpace(v) != ""
}

// vmlCustom returns the geometry a v:shape spells out with its own path
// or its shape type's, its formulas and adjustments (ECMA-376 Part 4,
// 14.1.2.19 path, 14.1.2.6 formulas), or a v:polyline with its points
// ([polylineSource]), nil for a shape of no path or one that draws a text
// path; what the path's grammar refuses is warned of.
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlexport/FDO74774.docx prints its chart markers,
//     freeforms of relative curves (v) and lines, where Word draws them;
//     ooxmlimport/ink.docx prints its ink strokes, open curves unfilled
//     by filled="f"; ooxmlimport/tdf105127.docx its freeform triangle.
func (d *document) vmlCustom(k *ooxml.Element) *shape.Geometry {
	var src shape.VMLSource
	var ok bool
	switch {
	case k.Is(ooxml.NSV, "polyline"):
		src, ok = polylineSource(k)
	case k.Is(ooxml.NSV, "shape"):
		src, ok = ooxml.VMLPath(k, d.vmlTypeOf(k))
	}
	if !ok {
		return nil
	}
	c, problems := shape.VML(limits.BudgetFrom(d.ctx), src)
	if len(problems) > 0 {
		d.warn(warn.ContentUnsupported, warn.Approximated, "a VML shape's path is drawn in part: "+strings.Join(problems, "; "))
	}
	return &shape.Geometry{Custom: c}
}

// vmlType returns the shape type number of a v:shape: its own o:spt, else
// its shape type's (Part 4, 14.1.2.20), -1 for none.
func (d *document) vmlType(k *ooxml.Element) int {
	if !k.Is(ooxml.NSV, "shape") {
		return -1
	}
	if v, has := k.AttrNS(ooxml.NSO, "spt"); has {
		if spt, ok := ooxml.Int(v); ok {
			return spt
		}
	}
	if spt, ok := d.vmlTypes[strings.TrimPrefix(attrOr(k, "type"), "#")]; ok {
		return spt
	}
	return -1
}

// shapeShadow returns the hard shadow a VML shape k casts under itself,
// a copy of its outline: [vmlShadow]'s colour, at its v:shadow's opacity
// (Part 4, 14.1.2.18 opacity, 1 by default), and offset; nil for none. A
// shadow of a type other than single, a perspective, double or embossed
// one, is left out with a warning.
//
// # Corpus evidence
//
//   - litho/docx shapes-vml: Word draws the shadow of #7f7f7f and offset
//     3pt,3pt of a dashed v:roundrect under it, 3 points right and down.
//   - openxmlsdk/docx O14ISOStrict/Graphics/AlphaMod_-_Parent_Cont_-_Enum_tree.docx:
//     Word draws a cube's shadow of opacity .5 and offset 6pt,6pt grey,
//     6 points right of and below it.
func (d *document) shapeShadow(k *ooxml.Element) (*css.Color, float64, float64) {
	c, dx, dy := vmlShadow(k)
	if c == nil {
		return nil, 0, 0
	}
	sh := k.Child(ooxml.NSV, "shadow")
	if t := attrOr(sh, "type"); t != "" && t != "single" {
		d.warn(warn.ContentUnsupported, warn.Omitted, "a VML shadow of type "+warn.Shown(t)+" is left out")
		return nil, 0, 0
	}
	col := css.Color(*c)
	if v, ok := ooxml.VMLFraction(attrOr(sh, "opacity")); ok {
		col.A = v
	}
	return &col, dx, dy
}

// textBoxShadow gives the VML text box n of shape k the shadow k casts
// ([document.shapeShadow]), a copy of its box offset under it. A text
// box whose geometry is drawn behind its text, not by its box (drawn),
// keeps no shadow, with a warning.
//
// # Corpus evidence
//
//   - probe, docx: vml-fills-shadows.docx, printed by Word for the web:
//     a 200 by 50 point v:rect text box with a v:shadow of #7f7f7f and
//     offset 4pt,4pt prints a grey band 4 points wide right of its
//     border and below it, ending 4 points past the box's right and
//     bottom edges.
func (d *document) textBoxShadow(n *layout.Node, k *ooxml.Element, drawn bool) {
	col, dx, dy := d.shapeShadow(k)
	if col == nil || n == nil || n.Style == nil {
		return
	}
	if drawn {
		d.warn(warn.ContentUnsupported, warn.Omitted, "the shadow of a VML text box of a drawn shape is left out")
		return
	}
	// The box's style is its own, as the turn after it takes it.
	n.Style.BoxShadow = []css.Shadow{{X: dx, Y: dy, Color: *col}}
}

// vmlTypeOf returns the v:shapetype a VML shape names by its type
// attribute, nil for none.
func (d *document) vmlTypeOf(k *ooxml.Element) *ooxml.Element {
	id, ok := k.Attr("type")
	if !ok {
		return nil
	}
	return d.vmlTypeElems[strings.TrimPrefix(id, "#")]
}

// vmlInsets returns the insets of a v:textbox (Part 4, 14.1.2.22 inset:
// left, top, right, bottom, 0.1 inch and 0.05 inch by default) as top,
// right, bottom, left.
func vmlInsets(s string) [4]float64 {
	in := [4]float64{3.6, 7.2, 3.6, 7.2}
	order := []css.Side{css.Left, css.Top, css.Right, css.Bottom}
	for i, part := range strings.Split(s, ",") {
		if i >= len(order) {
			break
		}
		if v, ok := ooxml.Measure(strings.TrimSuffix(strings.TrimSpace(part), "px"), pxPt); ok {
			in[order[i]] = max(0, v)
		}
	}
	return in
}

// vmlGroup builds a v:group (Part 4, 14.1.2.7) of w by h points: an
// inline block holding its shapes, each positioned and sized by its style
// in the group's coordinate space (coordorigin, coordsize: 1000 by 1000
// by default). pose is the group's own on the page.
func (d *document) vmlGroup(s *story, g *ooxml.Element, st *css.Style, w, h float64, pose vmlPose, depth int) *layout.Node {
	gs := d.inlineCopy(st)
	gs.Display = css.InlineBlock
	gs.Width, gs.Height = css.Pts(w), css.Pts(h)
	gs.Position = css.Relative
	gs.LineHeight = css.Dimension{Kind: css.Normal}
	n := &layout.Node{Kind: layout.Element, Style: gs}
	ox, oy := ooxml.VMLPair(attrOr(g, "coordorigin"), 0)
	cw, ch := ooxml.VMLPair(attrOr(g, "coordsize"), 1000)
	sx, sy := 1.0, 1.0
	if cw > 0 {
		sx = w / cw
	}
	if ch > 0 {
		sy = h / ch
	}
	d.readShapeTypes(g)
	for _, k := range g.Kids() {
		if d.err != nil {
			break
		}
		if k.Space != ooxml.NSV || k.Local == "shapetype" {
			continue
		}
		vs := ooxml.ParseVMLStyle(attrOr(k, "style"))
		if vs["visibility"] == "hidden" {
			continue
		}
		kw, kh := vmlSize(k, vs, 1)
		x, _ := vs.Length("left", 1)
		y, _ := vs.Length("top", 1)
		if k.Local == "line" {
			x0, y0 := vmlPoint(attrOr(k, "from"))
			x1, y1 := vmlPoint(attrOr(k, "to"))
			x, y = min(x0, x1)/pxPt, min(y0, y1)/pxPt
			kw, kh = kw/pxPt, kh/pxPt
		}
		kid := d.vmlShape(s, k, vs, st, kw*sx, kh*sy, false, pose, depth+1)
		if kid == nil {
			continue
		}
		kid.Style.Position = css.Absolute
		kid.Style.Left, kid.Style.Top = css.Pts((x-ox)*sx), css.Pts((y-oy)*sy)
		if kid.Style.Display == css.Inline || kid.Style.Display == css.InlineBlock {
			kid.Style.Display = css.Block
		}
		n.Children = append(n.Children, kid)
	}
	return describeGroup(n, strings.TrimSpace(attrOr(g, "alt")))
}
