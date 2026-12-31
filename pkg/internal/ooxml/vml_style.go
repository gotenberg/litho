package ooxml

import (
	"cmp"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// vmlPixel is the size of a VML pixel in points, the weight of a stroke
// that states none (ECMA-376 Part 4, 14.1.2.19 strokeweight).
const vmlPixel = 0.75

// vmlPictureFrame is the shape type of a picture (ECMA-376 Part 4,
// 14.1.2.20, o:spt 75), as Office writes it.
var vmlPictureFrame = &Element{Space: NSV, Local: "shapetype", Attrs: attrList("filled", "f", "stroked", "f")}

// VMLShapeStyle returns the fill and stroke of a VML shape k of shape
// type typ (nil for none) (Part 4, 14.1.2.19 filled, fillcolor, stroked,
// strokecolor, strokeweight, and the v:fill and v:stroke children): a
// white fill and a black stroke of 0.75 point by default, a fill's
// opacity as its colour's alpha. What k leaves unsaid its type says
// (14.1.2.20 shapetype: a shape takes the attributes and children of the
// type it names). A picture (v:imagedata) without a type is of the
// picture frame type, which paints neither. dashes makes the array of a dash
// style that lists lengths.
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlexport/tdf135665.docx prints its two objects,
//     shapes without a type that state no fill and no stroke, with neither.
//   - libreoffice/docx: ooxmlimport/groupshape-fontname.docx prints no
//     outline and no fill for its canvas shape of type _x0000_t75, whose
//     shape type alone says filled="f" stroked="f".
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/O12_templates/BusinessCard2_TP10072670.dotx:
//     Word for the web leaves text boxes of fillcolor none, a v:fill in
//     them, unfilled over the rectangles beneath.
func VMLShapeStyle(dashes *shape.Dashes, k, typ *Element) ShapeStyle {
	if typ == nil && k.Child(NSV, "imagedata") != nil {
		typ = vmlPictureFrame
	}
	in := VMLInherit{k, typ}
	var ss ShapeStyle
	if VMLOn(in.holder("filled"), "filled") && !strings.EqualFold(strings.TrimSpace(in.attr("fillcolor")), "none") {
		c := css.Color{R: 1, G: 1, B: 1, A: 1}
		if v, ok := VMLColor(in.attr("fillcolor")); ok {
			c = v
		}
		fill := in.Child("fill")
		if fill != nil {
			if v, ok := VMLColor(attrOr(fill, "color")); ok {
				c = v
			}
			if v, ok := VMLFraction(attrOr(fill, "opacity")); ok {
				c.A = v
			}
		}
		if fill == nil || VMLOn(fill, "on") {
			ss.Fill = &c
			ss.Gradient = vmlGradient(fill, c)
			ss.Blip = vmlPictureFill(fill, c)
		}
	}
	if VMLOn(in.holder("stroked"), "stroked") {
		c := css.Color{A: 1}
		if v, ok := VMLColor(in.attr("strokecolor")); ok {
			c = v
		}
		ss.LineWidth = vmlPixel
		if v, ok := Measure(strings.TrimSuffix(in.attr("strokeweight"), "px"), 1); ok {
			ss.LineWidth = max(0, v)
		}
		stroke := in.Child("stroke")
		if stroke != nil {
			if v, ok := VMLColor(attrOr(stroke, "color")); ok {
				c = v
			}
			if v, ok := Measure(attrOr(stroke, "weight"), 1); ok {
				ss.LineWidth = max(0, v)
			}
		}
		if stroke == nil || VMLOn(stroke, "on") {
			ss.Line = &c
			vmlStroke(dashes, &ss, stroke)
		}
	}
	return ss
}

// vmlPictureFill returns the picture fill of a v:fill of type frame or
// tile (Part 4, 14.1.2.5 type, r:id or o:relid): its picture stretched
// over the shape, or tiled at its natural size, faded to the fill's
// opacity, over the fill's colour c at that opacity; nil for another type
// or a fill naming no picture. A tiled fill's colour under its picture is
// not measured and painted as a frame fill's. Its
// recolor and the picture's colours are left as they are. A frame fill
// whose rotate is off (14.1.2.5 rotate, false by default) does not turn
// with a turned shape: the Word reader stretches its picture upright
// over the bounding box of the turned shape, cut to the shape. A tiled
// fill of a turned shape and a flipped shape's picture are not measured
// and turn and flip with it.
//
// # Corpus evidence
//
//   - litho/docx shapes-vml: Word stretches the picture of a v:rect's
//     frame fill over the rectangle; the rectangle turned 30 degrees, its
//     fill stating no rotate, Word keeps the picture upright inside it.
//   - probe, docx: vml-fills-shadows.docx, printed by Word for the web: a
//     120 by 80 point v:rect turned 30 degrees, its frame fill stating no
//     rotate, prints its picture upright, 1.2 times as wide as the
//     rectangle (the 143.9 points of the turned rectangle's bounding
//     box: two shapes of the picture 60 pixels apart stand 72 points
//     apart), cut to the turned rectangle; with rotate="t" the picture
//     turns with the rectangle and fills it.
//   - openxmlsdk/docx O14ISOStrict/Graphics/AlphaMod_-_Parent_Cont_-_Enum_tree.docx:
//     Word stretches the picture of a cube's frame fill of opacity 28836f
//     over the cube's box, faded to 44 per cent, across its three faces.
//   - probe, docx: vml-fill-under.docx, printed by Word for the web: a
//     v:rect of fillcolor #ff0000 with a frame fill whose picture is
//     transparent outside an ellipse of rgb(200, 30, 30) prints red
//     around the ellipse; at opacity 32768f it prints rgb(255, 127, 127)
//     around it and the ellipse rgb(226, 77, 77), the picture at half
//     over the colour at half; over its shadow of opacity .5, grey 191,
//     rgb(223, 95, 95) and rgb(210, 61, 61), the shadow seen through
//     both.
func vmlPictureFill(fill *Element, c css.Color) *BlipFill {
	typ := attrOr(fill, "type")
	if typ != "frame" && typ != "tile" {
		return nil
	}
	id, ok := fill.AttrNS(NSR, "id")
	if !ok {
		id, _ = fill.AttrNS(NSO, "relid")
	}
	if id == "" {
		return nil
	}
	c.A = max(0, min(1, c.A))
	return &BlipFill{Embed: id, Tile: typ == "tile", ScaleX: 1, ScaleY: 1, Fade: 1 - c.A, Under: c}
}

// vmlDashes maps the named dash styles of a v:stroke (ECMA-376 Part 4,
// 19.1.2.21 dashstyle, ST_StrokeDashStyle) onto the DrawingML preset
// dashes Word draws them as (Part 1, 20.1.10.48 ST_PresetLineDashVal).
var vmlDashes = map[string]string{ // a read-only spec table, ECMA-376 Part 4, 19.1.2.21.
	"shortdash": "sysDash", "shortdot": "sysDot", "shortdashdot": "sysDashDot", "shortdashdotdot": "sysDashDotDot",
	"dot": "dot", "dash": "dash", "longdash": "lgDash", "dashdot": "dashDot", "longdashdot": "lgDashDot", "longdashdotdot": "lgDashDotDot",
}

// vmlStroke sets on ss the dashes, arrowheads, caps and joins a v:stroke
// states (ECMA-376 Part 4, 19.1.2.21 dashstyle, startarrow, endarrow and
// their widths and lengths, endcap, joinstyle), drawn as the DrawingML
// line properties they stand for: a custom dash style lists its dash and
// space lengths in line widths. A compound line style is drawn single,
// which the caller warns of.
func vmlStroke(dashes *shape.Dashes, ss *ShapeStyle, stroke *Element) {
	if stroke == nil {
		return
	}
	style := strings.ToLower(attrOr(stroke, "dashstyle"))
	ss.Dash = vmlDashes[style]
	ss.Head = vmlArrow(attrOr(stroke, "startarrow"), attrOr(stroke, "startarrowwidth"), attrOr(stroke, "startarrowlength"))
	ss.Tail = vmlArrow(attrOr(stroke, "endarrow"), attrOr(stroke, "endarrowwidth"), attrOr(stroke, "endarrowlength"))
	switch attrOr(stroke, "endcap") {
	case "round":
		ss.Cap = typeset.RoundCap
	case "square":
		ss.Cap = typeset.SquareCap
	case "flat":
		ss.Cap = typeset.ButtCap
	}
	switch attrOr(stroke, "joinstyle") {
	case "round":
		ss.Join = typeset.RoundJoin
	case "bevel":
		ss.Join = typeset.BevelJoin
	case "miter":
		ss.Join = typeset.MiterJoin
	}
	if ss.Dash == "" && style != "" {
		ss.setCustomDash(dashes, stroke)
	}
}

// vmlArrow returns the arrowhead of a v:stroke's startarrow or endarrow
// (ECMA-376 Part 4, 19.1.2.21, ST_StrokeArrowType: block, classic, oval,
// diamond, open) and its width and length (ST_StrokeArrowWidth narrow,
// medium, wide; ST_StrokeArrowLength short, medium, long), as the
// DrawingML line end it stands for (Part 1, 20.1.10.33 triangle, stealth,
// oval, diamond, arrow).
func vmlArrow(kind, width, length string) shape.Arrowhead {
	var a shape.Arrowhead
	switch kind {
	case "block":
		a.Kind = shape.ArrowTriangle
	case "classic":
		a.Kind = shape.ArrowStealth
	case "oval":
		a.Kind = shape.ArrowOval
	case "diamond":
		a.Kind = shape.ArrowDiamond
	case "open":
		a.Kind = shape.ArrowOpen
	default:
		return a
	}
	size := func(v, small, large string) shape.ArrowSize {
		switch v {
		case small:
			return shape.ArrowSmall
		case large:
			return shape.ArrowLarge
		}
		return shape.ArrowMedium
	}
	a.Width, a.Length = size(width, "narrow", "wide"), size(length, "short", "long")
	return a
}

// VMLInherit reads a VML shape's attributes and children, its shape
// type's where the shape has none (Part 4, 14.1.2.20).
type VMLInherit struct{ Shape, Type *Element }

// holder returns the element that sets the attribute name: the shape,
// else its type, else nil.
func (in VMLInherit) holder(name string) *Element {
	if _, ok := in.Shape.Attr(name); ok {
		return in.Shape
	}
	if _, ok := in.Type.Attr(name); ok {
		return in.Type
	}
	return nil
}

// attr returns the attribute name of the shape, else of its type.
func (in VMLInherit) attr(name string) string {
	return attrOr(in.holder(name), name)
}

// Child returns the VML child local of the shape, else of its type.
func (in VMLInherit) Child(local string) *Element {
	if c := in.Shape.Child(NSV, local); c != nil {
		return c
	}
	return in.Type.Child(NSV, local)
}

// vmlGradient returns the gradient of a v:fill of type gradient, linear, or
// gradientRadial, along rectangles from the point focusposition gives, the
// top left corner by default (Part 4, 14.1.2.5 type, color2, colors, angle,
// focus, focusposition; 19.2.2.12 opacity2), whose first colour is c.
//
// A linear gradient runs from the top of the shape to its bottom, turned
// counter-clockwise by the angle and scaled to the shape's box ([shape.Paint]
// Scaled). A focus f between 0 and 100% puts color2, white when missing, at f
// along that direction and c at the ends on either side of it; a negative
// angle trades their places. A negative focus is read as none. A gradient
// along rectangles reads its focus so from its point, 0, to the edges, 1,
// whatever its angle.
//
// A colors list replaces both ends: its stops run from c's place, 0, to
// color2's, 1. The opacity runs from c's to o:opacity2, opaque when absent.
// nil for another type.
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/Normalize/pict_pict.docx:
//     Word fills a diamond of fill colour white, color2 #d6e3bc and focus
//     100% from white at its top to #d6e3bc at its bottom.
//   - libreoffice/docx ooxmlexport/fdo76016.docx: Word fills an arrow of
//     fill colour #c2d69b, color2 #9bbb59 and focus 50% from #c2d69b at
//     its top to #9bbb59 at its middle and back to #c2d69b at its bottom.
//   - litho/docx shapes-wordart: Word fills the Classic WordArt of fill
//     colour #4472C4, color2 #ED7D31 and angle -90 from #ED7D31 at its
//     left edge to #4472C4 at its right.
//   - libreoffice/docx ooxmlexport/fdo78300.docx: Word fills the WordArt
//     of angle -90 and colors "0 #a603ab;13763f #0819fb;22938f
//     #1a8d48;34079f yellow;47841f #ee3f17;57672f #e81766;1 #a603ab" with
//     the stops from its right edge to its left: purple, pink and orange
//     over "Homer", yellow over "was", green, blue and purple over
//     "sleeping".
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/O12_templates/Brochure_TP10072667.dotx:
//     Word fills the rectangles of type gradientRadial, focusposition ",1"
//     and focus 100% from the fill colour at their bottom left corner to
//     color2 at their top and right edges, one without a focusposition from
//     its top left corner. Under an opacity of 0 alone the corner shows the
//     page and the edges are opaque; an o:opacity2 of 50463f shows the page
//     through the edges.
//   - litho/docx shapes-vml: Word fills an ellipse of 90 by 50 points,
//     angle -45 and focus 100%, from the fill colour at its bottom left
//     to color2 at its top right, along an axis 60.9 degrees off the
//     horizontal: a colour runs along the other diagonal of its box.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/O12_templates/CD_DVDFaceLabel_TP10169558.dotx:
//     Word fills the circles of angle -135 and focus 50% with the fill
//     colour from the bottom left to the top right, and color2 at the top
//     left and bottom right.
//   - libreoffice/docx ooxmlexport/fdo65295.docx: Word writes its gradients
//     from red to blue in DrawingML and in VML of fillcolor red, color2
//     blue and focus 100%: the direction 45 degrees clockwise from the
//     right is angle 45, 315 is 135, 225 is 225 and 135 is 315.
//   - libreoffice/docx ooxmlexport/fdo73247.docx: Word writes a gradient of
//     three stops from top to bottom, #936545 first, as a colors list
//     from 0 #936545 with no angle and a focus of 100%.
func vmlGradient(fill *Element, c css.Color) *Gradient {
	kind := attrOr(fill, "type")
	if kind != "gradient" && kind != "gradientRadial" {
		return nil
	}
	angle := vmlAngle(attrOr(fill, "angle"))
	g := &Gradient{Angle: 90 - angle, Scaled: true}
	if kind == "gradientRadial" {
		x, y, _ := strings.Cut(attrOr(fill, "focusposition"), ",")
		fx, _ := VMLFraction(x)
		fy, _ := VMLFraction(y)
		g.Rect, g.Off = true, [2]float64{2*fx - 1, 2*fy - 1}
	}
	alpha2 := 1.0
	if a, ok := fill.AttrNS(NSO, "opacity2"); ok {
		if v, ok := VMLFraction(a); ok {
			alpha2 = v
		}
	}
	ramp := vmlStops(attrOr(fill, "colors"), c.A, alpha2)
	if ramp == nil {
		c2 := css.Color{R: 1, G: 1, B: 1}
		if v, ok := VMLColor(attrOr(fill, "color2")); ok {
			c2 = v
		}
		c2.A = alpha2
		ramp = []typeset.ColorStop{{Offset: 0, Color: typeset.Color(c)}, {Offset: 1, Color: typeset.Color(c2)}}
	}
	if angle < 0 && !g.Rect {
		ramp = reversed(ramp)
	}
	// VMLFraction reads a negative focus as 0.
	f, _ := VMLFraction(attrOr(fill, "focus"))
	g.Stops, g.Sampled = shadingStops(focused(ramp, f))
	return g
}

// reversed returns the stops of a gradient read from its end.
func reversed(ramp []typeset.ColorStop) []typeset.ColorStop {
	out := make([]typeset.ColorStop, len(ramp))
	for i, st := range ramp {
		out[len(ramp)-1-i] = typeset.ColorStop{Offset: 1 - st.Offset, Color: st.Color}
	}
	return out
}

// focused returns ramp, whose stops are in order, run from the start of a
// gradient to its focus f, a fraction of its length, and back to its end.
func focused(ramp []typeset.ColorStop, f float64) []typeset.ColorStop {
	switch {
	case f <= 0:
		return reversed(ramp)
	case f >= 1:
		return ramp
	}
	out := make([]typeset.ColorStop, 0, 2*len(ramp))
	for _, st := range ramp {
		out = append(out, typeset.ColorStop{Offset: st.Offset * f, Color: st.Color})
	}
	for _, st := range reversed(ramp) {
		if st.Offset == 0 {
			continue // Its last stop stands at the focus already.
		}
		out = append(out, typeset.ColorStop{Offset: f + float64(st.Offset*(1-f)), Color: st.Color})
	}
	return out
}

// vmlStops reads the colors list of a v:fill (Part 4, 14.1.2.5 colors:
// stops separated by semicolons, each a position, a fraction or a count
// of 65536ths, then a colour) as stops at their positions, in order, in an
// opacity between alpha at position 0 and alpha2 at 1. An entry that does
// not read is left out; nil when fewer than two read.
func vmlStops(list string, alpha, alpha2 float64) []typeset.ColorStop {
	if strings.TrimSpace(list) == "" {
		return nil
	}
	var stops []typeset.ColorStop
	for entry := range strings.SplitSeq(list, ";") {
		pos, col, ok := strings.Cut(strings.TrimSpace(entry), " ")
		if !ok {
			continue
		}
		at, okP := VMLFraction(pos)
		c, okC := VMLColor(strings.TrimSpace(col))
		if !okP || !okC {
			continue
		}
		stops = append(stops, typeset.ColorStop{Offset: at, Color: typeset.Color{R: c.R, G: c.G, B: c.B, A: alpha + float64(at*(alpha2-alpha))}})
	}
	if len(stops) < 2 {
		return nil
	}
	slices.SortStableFunc(stops, func(a, b typeset.ColorStop) int { return cmp.Compare(a.Offset, b.Offset) })
	return stops
}

// VMLOn reads the VML boolean attribute name of e ([VMLTrue]).
func VMLOn(e *Element, name string) bool { return VMLTrue(attrOr(e, name)) }

// VMLTrue reads a VML boolean value (Part 4, 14.1.2.19 ST_TrueFalse: t,
// true, f, false), true when empty.
func VMLTrue(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "f", "false", "0", "off":
		return false
	}
	return true
}
