package svg

import (
	"math"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/matrix"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// parseTransform parses a transform list (SVG 1.1, 7.6): matrix,
// translate, scale, rotate, skewX and skewY, separated by white space or
// commas, applied left to right as nested transforms. It reports false
// for a list in error, which the caller ignores, as browsers do.
func parseTransform(s string) (typeset.Matrix, bool) {
	sc := scanner{s: s}
	m := identity
	sc.skipWSP()
	for !sc.done() {
		j := sc.i
		for j < len(sc.s) && (sc.s[j] >= 'a' && sc.s[j] <= 'z' || sc.s[j] >= 'A' && sc.s[j] <= 'Z') {
			j++
		}
		name := sc.s[sc.i:j]
		sc.i = j
		sc.skipWSP()
		if sc.peek() != '(' {
			return identity, false
		}
		sc.i++
		var args []float64
		for {
			sc.skipWSP()
			if sc.peek() == ')' {
				sc.i++
				break
			}
			v, ok := sc.number()
			if !ok || len(args) >= 6 {
				return identity, false
			}
			args = append(args, v)
			sc.skipSep()
		}
		t, ok := transformFunc(name, args)
		if !ok {
			return identity, false
		}
		m = t.Then(m)
		sc.skipSep()
	}
	return m, true
}

// transformFunc returns the matrix of one transform function (SVG 1.1,
// 7.6), false for a wrong name or argument count.
func transformFunc(name string, a []float64) (typeset.Matrix, bool) {
	rad := func(deg float64) float64 { return deg * math.Pi / 180 }
	switch name {
	case "matrix":
		if len(a) == 6 {
			return typeset.Matrix{A: a[0], B: a[1], C: a[2], D: a[3], E: a[4], F: a[5]}, true
		}
	case "translate":
		switch len(a) {
		case 1:
			return typeset.Translate(a[0], 0), true
		case 2:
			return typeset.Translate(a[0], a[1]), true
		}
	case "scale":
		switch len(a) {
		case 1:
			return scale(a[0], a[0]), true
		case 2:
			return scale(a[0], a[1]), true
		}
	case "rotate":
		if len(a) != 1 && len(a) != 3 {
			return identity, false
		}
		c, s := detmath.Cos(rad(a[0])), detmath.Sin(rad(a[0]))
		r := typeset.Matrix{A: c, B: s, C: -s, D: c}
		if len(a) == 3 {
			r = typeset.Translate(-a[1], -a[2]).Then(r).Then(typeset.Translate(a[1], a[2]))
		}
		return r, true
	case "skewX":
		if len(a) == 1 {
			return typeset.Matrix{A: 1, C: detmath.Tan(rad(a[0])), D: 1}, true
		}
	case "skewY":
		if len(a) == 1 {
			return typeset.Matrix{A: 1, B: detmath.Tan(rad(a[0])), D: 1}, true
		}
	}
	return identity, false
}

// statesTransform reports whether v, the gradientTransform or
// patternTransform of a paint server, states one. An empty list or one in
// error states none, and the server its href names gives the transform.
//
// # Corpus evidence
//
//   - resvg paint-servers/linearGradient/invalid-gradientTransform-via-href:
//     the gradient turns as its template does.
//   - probe, html: Chromium 156 turns a gradient and a pattern whose
//     transform is "invalid", and those whose transform is "", as their
//     template does.
//   - resvg paint-servers/linearGradient/empty-gradientTransform-via-href:
//     resvg leaves the gradient of an empty list unturned, against
//     Chromium.
func statesTransform(v string) bool {
	_, ok := parseTransform(v)
	return ok && strings.TrimSpace(v) != ""
}

// transforms are the transform properties of an element (CSS Transforms 1, 4
// to 6; CSS Transforms 2, 5). It is immutable.
type transforms struct {
	// attr is the matrix of a transform attribute, and stated reports one:
	// [transforms.lists] holds the transform property otherwise.
	attr   typeset.Matrix
	stated bool
	// lists are the translate, rotate, scale and transform properties, in
	// the order they multiply, nil for none.
	lists  [4]*css.Transform
	origin *css.Transform
	box    refBox
}

// refBox is the reference box transform-box names (CSS Transforms 1, 8).
type refBox uint8

const (
	viewBoxRef refBox = iota
	fillBoxRef
	strokeBoxRef
)

// refBoxes maps the values of transform-box to the box they name on an SVG
// element.
var refBoxes = map[string]refBox{
	"view-box": viewBoxRef, "fill-box": fillBoxRef, "content-box": fillBoxRef, "stroke-box": strokeBoxRef, "border-box": strokeBoxRef,
}

// transformLists maps a property to its place in [transforms.lists].
var transformLists = map[string]int{"translate": 0, "rotate": 1, "scale": 2, "transform": 3}

// with returns t with the property prop as from has it.
func (t *transforms) with(prop string, from *transforms) *transforms {
	var c, f transforms
	if t != nil {
		c = *t
	}
	if from != nil {
		f = *from
	}
	switch prop {
	case "transform-origin":
		c.origin = f.origin
	case "transform-box":
		c.box = f.box
	case "transform":
		c.attr, c.stated = f.attr, f.stated
		fallthrough
	default:
		c.lists[transformLists[prop]] = f.lists[transformLists[prop]]
	}
	if c == (transforms{}) {
		return nil
	}
	return &c
}

// applyTransform applies the declaration d of a transform property to st, and
// reports whether it is valid. The transform attribute has the syntax of SVG
// (CSS Transforms 1, 9).
func (st *style) applyTransform(d css.SVGDeclaration) bool {
	var f transforms
	switch {
	case d.Property == "transform" && d.Attribute && !d.Substituted:
		m, ok := parseTransform(d.Value)
		if !ok {
			return false
		}
		f.attr, f.stated = m, true
	case d.Property == "transform-box":
		box, ok := refBoxes[strings.ToLower(d.Value)]
		if !ok {
			return false
		}
		f.box = box
	default:
		v := d.Value
		if d.Attribute {
			// The transform-origin attribute takes numbers of user units.
			f := strings.Fields(v)
			for i, w := range f {
				if _, ok := parseNumber(w); ok {
					f[i] = w + "px"
				}
			}
			v = strings.Join(f, " ")
		}
		t, ok := css.ParseTransform(d.Property, v)
		if !ok {
			return false
		}
		if d.Property == "transform-origin" {
			f.origin = t
		} else {
			f.lists[transformLists[d.Property]] = t
		}
	}
	st.transforms = st.transforms.with(d.Property, &f)
	return true
}

// moves reports transform properties beyond the transform attribute.
func (t *transforms) moves() bool { return t != nil && t.lists != [4]*css.Transform{} }

// matrix returns the matrix of t on the reference box x, y, w, h, whose
// origin is at the fraction center of it unless t states one, all in user
// units. A plane tilted under a perspective, which tilted reports, is drawn by
// the matrix closest to where it projects.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 turns, scales and moves the shapes, the
//     groups, the nested svg, the text, the clip path, its children and the
//     gradients of an inline SVG by transform, translate, rotate and scale,
//     about 0 0 of the viewport, whatever the origin of its viewBox, and
//     about a transform-origin in view-box, fill-box and stroke-box; a
//     transform property overrides the attribute, a transform-origin applies
//     to it, and an invalid value leaves it.
func (t *transforms) matrix(units css.Units, x, y, w, h, center float64) (m typeset.Matrix, tilted bool) {
	r := typeset.Rect{X: float64(x * ptPerPx), Y: float64(y * ptPerPx), Width: float64(w * ptPerPx), Height: float64(h * ptPerPx)}
	ox, oy := r.X+float64(center*r.Width), r.Y+float64(center*r.Height)
	if t.origin != nil {
		dx, dy := t.origin.Origin(units)
		ox, oy = r.X+float64(dx.Resolve(r.Width)), r.Y+float64(dy.Resolve(r.Height))
	}
	var fns []css.TransformFunc
	flat := true
	for _, l := range t.lists {
		if l == nil {
			continue
		}
		for _, f := range l.Functions(units) {
			flat = flat && !matrix.Is3D(f)
			fns = append(fns, f)
		}
	}
	m = typeset.Translate(ox, oy)
	if flat {
		for _, f := range fns {
			m = matrix.Function(f, r).Then(m)
		}
	} else {
		full := matrix.Of2D(m)
		for _, f := range fns {
			full = matrix.Mul(full, matrix.Function3D(f, r))
		}
		full = matrix.Mul(full, matrix.Translate(-ox, -oy, 0))
		tilted = full[12] != 0 || full[13] != 0
		var ok bool
		if m, ok = matrix.Project(full, r); !ok {
			return typeset.Matrix{}, tilted
		}
		m = typeset.Translate(ox, oy).Then(m)
	}
	// Package css computes in points: only the translation has a unit.
	m.E, m.F = m.E/ptPerPx, m.F/ptPerPx
	if t.stated {
		m = t.attr.Then(m)
	}
	return typeset.Translate(-ox/ptPerPx, -oy/ptPerPx).Then(m), tilted
}

// place returns the matrix of the transforms of st, which has some, on the
// reference box b ([transforms.matrix]).
func (d *Document) place(st *style, b bbox, center float64) typeset.Matrix {
	m, tilted := st.transforms.matrix(st.lc(0, 0).css(), b.x0, b.y0, b.x1-b.x0, b.y1-b.y0, center)
	if tilted {
		d.warn(warn.ContentUnsupported, warn.Approximated, "an SVG element tilted under a perspective is drawn without its foreshortening")
	}
	return m
}

// transformOf returns the transform of the element n styled st, from its user
// space to its parent's: for a use element its x and y come before its transform
// (SVG 2, 5.6), so that what clips, masks or filters it, and its boxes, move with
// what it draws.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 moves a clip path and a mask in userSpaceOnUse
//     units, a clip-path: inset() view-box, the region of a filter and a
//     transform-origin of the fill-box by the x and the y of the use element,
//     attributes or properties.
func (r *renderer) transformOf(n *html.Node, st *style) typeset.Matrix {
	m := r.statedTransform(n, st)
	if n.Data == "use" {
		m = typeset.Translate(r.length(n, "x", st, axisX, 0), r.length(n, "y", st, axisY, 0)).Then(m)
	}
	return m.Then(motionOf(n))
}

// statedTransform returns the transform the properties of n state.
func (r *renderer) statedTransform(n *html.Node, st *style) typeset.Matrix {
	t := st.transforms
	if t == nil {
		return identity
	}
	if t.stated && t.origin == nil && !t.moves() {
		return t.attr
	}
	b := bbox{x1: r.vw, y1: r.vh, ok: true}
	if t.box != viewBoxRef {
		if b = r.bboxOf(n, st, identity, false); !b.ok {
			b = bbox{}
		}
		if t.box == strokeBoxRef && shapes[n.Data] && st.stroke.kind != paintNone {
			w := float64(max(st.strokeWidth.resolve(r.lc(st), axisDiag), 0) / 2)
			b.x0, b.y0, b.x1, b.y1 = b.x0-w, b.y0-w, b.x1+w, b.y1+w
		}
	}
	return r.d.place(st, b, 0)
}

// serverTransform returns the transform of the gradient or the pattern el:
// that of its style, else attr, the value of its gradientTransform or
// patternTransform.
func (r *renderer) serverTransform(el *html.Node, attr string) typeset.Matrix {
	if st := r.styleOf(el); st.transforms.moves() {
		return r.d.place(st, bbox{x1: r.vw, y1: r.vh}, 0)
	}
	m, _ := parseTransform(attr) // the identity when it is in error
	return m
}
