package odf

import (
	"math"
	"strconv"
	"strings"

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
