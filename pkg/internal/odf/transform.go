package odf

import (
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxTransformNumber bounds the magnitude of a number of a draw:transform
// read. Anti-DoS guard, not spec-mandated: a billion is far past any angle,
// scale or length a page shows, and keeps the transform of the few
// operations a shape takes finite.
const maxTransformNumber = 1e9

// ParseTransform parses a draw:transform (ODF 1.4, Part 3, 19.228): a list
// of rotate, scale, translate, skewX, skewY and matrix operations, applied
// in the order they are listed, as LibreOffice applies them. A rotate or
// skew angle is in radians, as ODF 1.4 states and LibreOffice writes and
// reads it (ODF 1.3 said degrees), counterclockwise on the page; translate
// and the matrix's translation are ODF lengths, read by length, [Length] or
// [FarLength]. A positive skew angle leans a shape's top to the right of its
// bottom on the page. It returns the composed transform and whether it parsed
// to finite numbers.
//
// # Corpus evidence
//
//   - probe, odp: skewX (0.5) on a 4 cm square moves its bottom edge tan
//     0.5 times its height, 2.2 cm, left of its top edge in the pinned
//     LibreOffice's Impress, whose drawing layer Calc shares.
func ParseTransform(s string, length func(string) (float64, bool)) (typeset.Matrix, bool) {
	m := typeset.Identity
	rest := strings.TrimSpace(s)
	for rest != "" {
		open := strings.IndexByte(rest, '(')
		end := strings.IndexByte(rest, ')')
		if open <= 0 || end < open {
			return m, false
		}
		name := strings.TrimSpace(rest[:open])
		args := strings.FieldsFunc(rest[open+1:end], func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' })
		rest = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rest[end+1:]), ","))
		num := func(i int, dimension bool) (float64, bool) {
			if i >= len(args) {
				return 0, false
			}
			if dimension {
				if v, ok := length(args[i]); ok {
					return v, true
				}
			}
			v, err := strconv.ParseFloat(args[i], 64)
			if err != nil || !numeric.Finite(v) || math.Abs(v) > maxTransformNumber {
				return 0, false
			}
			return v, true
		}
		var op typeset.Matrix
		switch name {
		case "rotate":
			a, ok := num(0, false)
			if !ok {
				return m, false
			}
			sin, cos := detmath.Sincos(a)
			op = typeset.Matrix{A: cos, B: -sin, C: sin, D: cos}
		case "translate":
			x, ok := num(0, true)
			if !ok {
				return m, false
			}
			y, _ := num(1, true)
			op = typeset.Translate(x, y)
		case "scale":
			x, ok := num(0, false)
			if !ok {
				return m, false
			}
			y, okY := num(1, false)
			if !okY {
				y = x
			}
			op = typeset.Matrix{A: x, D: y}
		case "skewX", "skewY":
			a, ok := num(0, false)
			if !ok {
				return m, false
			}
			// A positive angle leans a shape's top right of its bottom on
			// the page, y pointing down, as the counterclockwise rotate
			// turns it.
			if name == "skewX" {
				op = typeset.Matrix{A: 1, C: -detmath.Tan(a), D: 1}
			} else {
				op = typeset.Matrix{A: 1, B: -detmath.Tan(a), D: 1}
			}
		case "matrix":
			var v [6]float64
			for i := range v {
				x, ok := num(i, i >= 4)
				if !ok {
					return m, false
				}
				v[i] = x
			}
			op = typeset.Matrix{A: v[0], B: v[1], C: v[2], D: v[3], E: v[4], F: v[5]}
		default:
			return m, false
		}
		m = m.Then(op)
		if !numeric.Finite(m.A + m.B + m.C + m.D + m.E + m.F) {
			return typeset.Identity, false
		}
	}
	return m, true
}
