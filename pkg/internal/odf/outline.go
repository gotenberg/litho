package odf

import (
	"cmp"
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Outline reads the outline of a draw:path, draw:polygon, draw:polyline or
// draw:regular-polygon (ODF 1.3, Part 3, 10.3.7, 10.3.5, 10.3.4, 10.3.6) as a
// custom geometry: svg:d or draw:points in the coordinate space svg:viewBox
// fitted to the shape's box, or the regular polygon draw:corners, draw:concave
// and draw:sharpness describe. It returns nil for one that does not parse and
// for any other shape. The outline is charged to mem.
func Outline(mem *limits.Budget, el *Element) *shape.Geometry {
	var c *shape.Custom
	switch el.Name.Local {
	case "path":
		c = PathData(mem, el.A(NSSVG, "d"), viewBoxOf(el))
	case "polygon", "polyline":
		c = Points(mem, el.A(NSDraw, "points"), viewBoxOf(el), el.Name.Local == "polygon")
	case "regular-polygon":
		// A count that does not parse reads as 0, which RegularPolygon
		// refuses; a sharpness that does not parse reads as 0, a concave
		// polygon's inner corners left on its outer circle.
		n, _ := intconv.Atoi(el.A(NSDraw, "corners"))
		sharp, _ := strconv.ParseFloat(strings.TrimSuffix(el.A(NSDraw, "sharpness"), "%"), 64)
		c = RegularPolygon(mem, n, el.A(NSDraw, "concave") == "true", sharp)
	}
	if c == nil {
		return nil
	}
	return &shape.Geometry{Custom: c}
}

// Ellipse returns the outline of a draw:ellipse or draw:circle (ODF 1.3, Part
// 3, 10.3.8 and 10.3.9): the whole ellipse, or for a draw:kind (19.188) of
// section, cut or arc the part between draw:start-angle and draw:end-angle,
// counterclockwise from three o'clock, on the circle the ellipse is a scaled
// copy of: a section closed through the center, a cut closed by its chord, an
// arc open and unfilled. The line runs clockwise, from the end angle to the
// start angle: an arc's draw:marker-start lies at its end angle. A part fills
// its own box, which [ShapeBox] gives.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf99497_CircleKind.odp's arc prints its curve alone.
//   - probe, odg, odp, odt, ods: an arc from 30 to 270 degrees prints its
//     draw:marker-start at 270 degrees and its draw:marker-end at 30.
//   - probe, odg, odp, odt, ods: a section from 90 to 90 degrees and one from 0
//     to 360 print a line from the center to the ellipse, and an arc of those
//     angles nothing.
func Ellipse(el *Element) *shape.Geometry {
	g, _ := ellipse(el)
	return g
}

// ShapeBox returns the box a drawing shape fills, its own box being box: the
// bounds of the part a draw:ellipse or draw:circle shows ([Ellipse]), box for
// any other shape. LibreOffice places and turns a part, fills it and sets its
// text by these bounds.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/shapes-hyperlink.odt prints its section from
//     311.97 to 237.53 degrees as a pie missing its lower wedge, and the
//     paragraph after it a line below the wedge's two lowest points, 7.8 points
//     above the ellipse's bottom.
//   - probe, odg, odp, odt, ods: sections, cuts and arcs of a 4 by 2.4 cm
//     ellipse print a gradient from its first color to its last, a hatch from
//     its first line and their text from its left edge across the bounds of the
//     part, upright and turned.
func ShapeBox(el *Element, box typeset.Rect) typeset.Rect {
	if !el.Is(NSDraw, "ellipse") && !el.Is(NSDraw, "circle") {
		return box
	}
	_, part := ellipse(el)
	return typeset.Rect{
		X: box.X + float64(part.X*box.Width), Y: box.Y + float64(part.Y*box.Height),
		Width: part.Width * box.Width, Height: part.Height * box.Height,
	}
}

// ellipse returns the outline of [Ellipse] and its bounds in a box of side 1.
func ellipse(el *Element) (*shape.Geometry, typeset.Rect) {
	kind := el.A(NSDraw, "kind")
	if kind != "section" && kind != "cut" && kind != "arc" {
		return &shape.Geometry{Preset: "ellipse"}, typeset.Rect{Width: 1, Height: 1}
	}
	start, _ := ParseAngle(el.A(NSDraw, "start-angle"), false)
	end, _ := ParseAngle(el.A(NSDraw, "end-angle"), false)
	lit := func(v ...float64) []shape.Arg {
		out := make([]shape.Arg, len(v))
		for i, x := range v {
			out[i] = shape.Arg{Value: x}
		}
		return out
	}
	pd := shape.PathDef{Stroke: true}
	add := func(k shape.CmdKind, v ...float64) { pd.Cmds = append(pd.Cmds, shape.Cmd{Kind: k, Args: lit(v...)}) }
	switch curved := math.Mod(end-start, 360) != 0; {
	case kind == "section":
		add(shape.CmdMove, 0.5, 0.5)
		if curved {
			add(shape.CmdAngleEllipseTo, 0.5, 0.5, 0.5, 0.5, -end, -start)
		} else {
			s, c := detmath.SincosDegrees(start)
			add(shape.CmdLine, 0.5+float64(c/2), 0.5-float64(s/2))
		}
		add(shape.CmdClose)
	case kind == "cut" && curved:
		add(shape.CmdAngleEllipse, 0.5, 0.5, 0.5, 0.5, -end, -start)
		add(shape.CmdClose)
	case curved:
		add(shape.CmdAngleEllipse, 0.5, 0.5, 0.5, 0.5, -end, -start)
		pd.Fill = shape.FillNone
	}
	c := &shape.Custom{View: &typeset.Rect{Width: 1, Height: 1}, Paths: []shape.PathDef{pd}}
	g := &shape.Geometry{Custom: c}
	var ops []typeset.PathOp
	// A handful of curves, which no budget needs to hold.
	for _, p := range shape.Paths(context.Background(), g, *c.View) {
		ops = append(ops, p.Ops...)
	}
	part, ok := typeset.OpsBounds(ops)
	if !ok {
		part = typeset.Rect{X: 0.5, Y: 0.5}
	}
	view := part
	// A side of no length scales by any factor.
	view.Width, view.Height = cmp.Or(part.Width, 1), cmp.Or(part.Height, 1)
	c.View = &view
	return g, part
}

// RoundRect returns the outline of the draw:rect el, w by h points, under its
// draw:corner-radius, at most half its shorter side, nil for square corners.
func RoundRect(el *Element, w, h float64) *shape.Geometry {
	r, ok := Length(el.A(NSDraw, "corner-radius"))
	side := min(w, h)
	if !ok || !(r > 0) || !(side > 0) {
		return nil
	}
	return &shape.Geometry{Preset: "roundRect", Adjust: []shape.Adjust{{Name: "adj", Value: math.Min(r/side, 0.5) * adjustUnit}}}
}

// adjustUnit is the unit of a preset geometry's adjust value: 100,000 for the
// whole (ECMA-376 Part 1, 20.1.10.40 ST_PositiveFixedPercentage).
const adjustUnit = 100_000

// viewBoxOf returns a shape's svg:viewBox (ODF 1.3, Part 3, 19.574), the
// coordinate space of its svg:d or draw:points. A missing one, or one of
// zero width or height, is the empty rectangle, which the geometry engine
// reads as the shape's size in 1/100 mm, LibreOffice's unit.
func viewBoxOf(el *Element) typeset.Rect {
	f := strings.FieldsFunc(el.A(NSSVG, "viewBox"), func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' || r == '\r' })
	if len(f) != 4 {
		return typeset.Rect{}
	}
	var v [4]float64
	for i, x := range f {
		n, err := strconv.ParseFloat(x, 64)
		if err != nil || !numeric.Finite(n) || math.Abs(n) > maxViewBox {
			return typeset.Rect{}
		}
		v[i] = n
	}
	if v[2] <= 0 || v[3] <= 0 {
		return typeset.Rect{X: v[0], Y: v[1]}
	}
	return typeset.Rect{X: v[0], Y: v[1], Width: v[2], Height: v[3]}
}
