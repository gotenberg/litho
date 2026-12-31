package odf

import (
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// Paint returns the paint that fills a box with the draw:gradient g as
// LibreOffice draws it, its colours alpha opaque:
//
//   - a linear gradient runs along draw:angle from the start colour, which
//     fills the draw:border share of its length first, to the end colour;
//   - an axial one runs from the end colour at both edges, which fills the
//     border, to the start colour in the middle;
//   - a radial one runs along circles from the end colour at draw:cx and
//     draw:cy to the start colour half the box's diagonal away, which
//     fills the border;
//   - an ellipsoid one runs along the ellipses of the box's proportions,
//     the outermost of the size of the one through its corners, with the
//     colours of a radial one.
//
// A square gradient is drawn as a radial one, a rectangular one and an
// ellipsoid one that draw:angle turns as an upright ellipsoid one: near then
// says so, the message of a warning, and is empty otherwise.
//
// # Corpus evidence
//
//   - probe, odt, ods, odp: LibreOffice prints the same circles in the 7 by
//     3.5 cm shape of a radial gradient in the three formats, and ellipses
//     in the one of an ellipsoid gradient.
func (g *Gradient) Paint(alpha float64) (p shape.Paint, near string) {
	in := g.Stops
	if in == nil {
		in = []GradientStop{{Offset: 0, Color: g.Start}, {Offset: 1, Color: g.End}}
	}
	stops := make([]typeset.ColorStop, len(in))
	for i, s := range in {
		stops[i] = typeset.ColorStop{Offset: s.Offset, Color: typeset.Color(s.Color.CSS())}
		stops[i].Color.A = alpha
	}
	p, near = g.lay(stops)
	p.Page = shape.PageFitShape
	return p, near
}

// Fade returns the paint that fills a box with the color c as opaque at each
// point as the opacity gradient g says, laid as [Gradient.Paint] lays a
// gradient's colors, and its warning. The border of a radial one counts twice,
// from the edge and then, of what is left, from the center, which stays as
// opaque as the end so far.
//
// # Corpus evidence
//
//   - probe, odg, odp, odt, ods: a radial draw:opacity from 10% to 100% prints
//     opaque up to 0.16 of its radius and at 10% from 0.8 on under a
//     draw:border of 20%, 0.24 and 0.4 under 60%; an ellipsoid, square,
//     rectangular, linear or axial one, and a radial draw:gradient, prints its
//     border once.
//   - libreoffice/odg: MCGR_OldToNew_opacity.odg prints that disc in the middle
//     of its circle.
func (g *Gradient) Fade(c typeset.Color) (p shape.Paint, near string) {
	stops := make([]typeset.ColorStop, len(g.Fades))
	for i, s := range g.Fades {
		stops[i] = typeset.ColorStop{Offset: s.Offset, Color: c}
		stops[i].Color.A *= s.Opacity
		if g.Style == "radial" {
			stops[i].Offset *= 1 - g.Border
		}
	}
	p, near = g.lay(stops)
	p.Page = shape.PageFitOutline
	return p, near
}

// lay returns the paint of the stops of g, at least one, by their offsets
// from its start to its end, over the box it fills ([Gradient.Paint]).
func (g *Gradient) lay(stops []typeset.ColorStop) (p shape.Paint, near string) {
	p.Kind = shape.PaintGradient
	b := g.Border
	add := func(at float64, s typeset.ColorStop) {
		p.Stops = append(p.Stops, typeset.ColorStop{Offset: at, Color: s.Color})
	}
	first, last := stops[0], stops[len(stops)-1]
	switch g.Style {
	case "axial":
		// Half the axis from an edge, the end, to the middle, the start.
		p.Stops = make([]typeset.ColorStop, 0, 2*len(stops)+1)
		p.Angle = axisAngle(g.Angle)
		at := func(s typeset.ColorStop) float64 { return float64((b + float64((1-b)*(1-s.Offset))) / 2) }
		if b > 0 {
			add(0, last)
		}
		for _, s := range slices.Backward(stops) {
			add(at(s), s)
		}
		for _, s := range stops[1:] {
			add(1-at(s), s)
		}
		if b > 0 {
			add(1, last)
		}
	case "radial", "ellipsoid", "square", "rectangular":
		p.Stops = make([]typeset.ColorStop, 0, len(stops)+1)
		p.Radial = true
		if p.Circle = g.Style == "radial" || g.Style == "square"; p.Circle {
			dx, dy := g.CX-0.5, g.CY-0.5
			p.Tile = [4]float64{dx, dy, -dx, -dy}
		} else {
			p.Off = [2]float64{2*g.CX - 1, 2*g.CY - 1}
		}
		switch {
		case g.Style == "square":
			near = "square gradients are drawn radial"
		case g.Style == "rectangular":
			near = "rectangular gradients are drawn ellipsoid"
		case g.Style == "ellipsoid" && math.Mod(g.Angle, 180) != 0:
			near = "turned ellipsoid gradients are drawn upright"
		}
		for _, s := range slices.Backward(stops) {
			add((1-b)*(1-s.Offset), s)
		}
		if b > 0 {
			add(1, first)
		}
	default:
		p.Stops = make([]typeset.ColorStop, 0, len(stops)+1)
		p.Angle = axisAngle(g.Angle)
		if g.Style != "linear" {
			near = warn.Shown(g.Style) + " gradients are drawn linear"
		}
		if b > 0 {
			add(0, first)
		}
		for _, s := range stops {
			add(b+float64((1-b)*s.Offset), s)
		}
	}
	return p, near
}

// Opacity returns how opaque the graphic properties p make a fill (ODF 1.3,
// Part 3, 20.152 draw:opacity, 20.153 draw:opacity-name, and the
// draw:transparency of older documents): flat all over, or, for a
// draw:opacity-name gradient, flat 1 and fade that gradient. A draw:opacity
// under 100% has the last word, whichever style states it.
//
// # Corpus evidence
//
//   - probe, odg, odp, odt, ods: a rectangle of a draw:opacity-name prints
//     flat under a draw:opacity of 0%, 30% and 99%, and its gradient under one
//     of 100% or a draw:transparency of 40%. In Draw, Impress and Calc it does
//     so too when the parent style states either.
func (d *DrawStyles) Opacity(p Props) (flat float64, fade *Gradient) {
	if v, ok := Percent(p.Get("draw:opacity")); ok && v < 1 {
		return numeric.Unit(v), nil
	}
	g := d.Opacities[p.Get("draw:opacity-name")]
	if g == nil {
		if v, ok := Percent(p.Get("draw:transparency")); ok && !p.Has("draw:opacity") {
			return numeric.Unit(1 - v), nil
		}
		return 1, nil
	}
	first := g.Fades[0].Opacity
	if !slices.ContainsFunc(g.Fades, func(s FadeStop) bool { return s.Opacity != first }) {
		return first, nil
	}
	return 1, g
}

// axisAngle converts a draw:angle, counterclockwise from a gradient running
// top to bottom (ODF 1.3, Part 3, 19.112), into one clockwise from a gradient
// running left to right, in [0, 360).
func axisAngle(a float64) float64 {
	v := math.Mod(90-a, 360)
	if v < 0 {
		v += 360
	}
	return v
}
