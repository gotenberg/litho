package css

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// animates reports a declaration of an animation property.
func animates(d *Declaration) bool { return strings.HasPrefix(d.Property, "animation") }

// animateDrawings reports an @keyframes rule that sets a property package svg
// reads, and one that sets a property of SVG alone.
func (r *Resolver) animateDrawings() (own, alone bool) {
	for _, k := range r.keyframes {
		for i := range k.blocks {
			for j := range k.blocks[i].decls {
				d := &k.blocks[i].decls[j]
				own, alone = own || svgDeclares(d), alone || d.foreign
			}
		}
	}
	return own, alone
}

// animate appends to out what the animations that cands, the declarations of
// the element at in ascending precedence, name give the properties package svg
// reads, at the moment an HTML element takes them ([computeState.timing]). An
// important declaration of a property hides them (CSS Cascade 5, 6.1). Between
// two keyframes the text of their values is mixed ([MixValues]).
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints the animations of the shapes, the text,
//     the groups and the gradient stops of an inline SVG, of an SVG image and
//     of an SVG background at time zero, in 6 of 6 runs of 16 animations: the
//     first keyframe, a delay's fill, and the moment a negative delay names.
//     They win over the animate elements of the same property, and no
//     transition has begun.
func (s *SVGStyles) animate(at svgNode, cands []cand, out *svgDecls) {
	cs := s.cs
	if !cs.m.charge(int(numProps)) {
		return
	}
	drawn := at.n.Namespace == "svg"
	node, scope := cs.node, cs.nameScope
	cs.node = at.n
	defer func() { cs.node, cs.nameScope = node, scope }()
	var winners [numProps]any
	important := map[string]bool{}
	for i := range cands {
		d := cands[i].d
		if !animates(d) {
			if d.Important {
				important[d.Property] = true
				for _, name := range svgLonghands[d.Property] {
					important[name] = true
				}
			}
			continue
		}
		entries := d.entries
		if len(d.pending) > 0 {
			budget := maxVarTokens
			v, ok := cs.substitute(d.pending, s.varsOf(at.n).lookup, &budget)
			if ok {
				v, ok = cs.countSiblings(v)
			}
			if ok {
				entries, _ = (&declCtx{quiet: true}).expand(d.Property, v)
			}
		}
		for _, e := range entries {
			winners[e.id] = e.v
			if e.id == pAnimationName {
				cs.nameScope = cands[i].scope
			}
		}
	}
	if !cs.animates(winners[pAnimationName], initialStyle) {
		return
	}
	var st Style
	cs.computeInto(&st, &winners, initialStyle, false)
	if st.Animation == nil {
		return
	}
	for i, name := range st.Animation.Names {
		rule := cs.keyframesOf(name)
		if rule == nil {
			continue
		}
		p, before, ok := cs.timing(st.Animation, i)
		if !ok {
			continue
		}
		easing := itemOf(st.Animation.Easings, i, easeEasing)
		for _, k := range s.drawnKeyframes(rule) {
			if !drawn && !k.foreign || important[k.prop] || important["all"] {
				continue
			}
			if !cs.m.charge(1) {
				return
			}
			ka, kb, e := keyframeSegment(k.frames, p, before, &easing)
			out.move(at, k.prop, ka.decl, kb.decl, e, cs)
		}
	}
}

// drawnKeyframes are the keyframes of one property package svg reads, foreign
// where it is a property of SVG alone.
type drawnKeyframes struct {
	prop    string
	foreign bool
	frames  []keyframe
}

// drawnKeyframes returns the keyframes of rule by property, in the order it
// first sets them, found once for all the elements it animates.
func (s *SVGStyles) drawnKeyframes(rule *keyframesRule) []drawnKeyframes {
	list, ok := s.frames[rule]
	if ok {
		return list
	}
	for bi := range rule.blocks {
		for di := range rule.blocks[bi].decls {
			d := &rule.blocks[bi].decls[di]
			if !d.foreign && !svgDeclares(d) {
				continue
			}
			names := svgLonghands[d.Property]
			if names == nil {
				names = []string{d.Property}
			}
			for _, prop := range names {
				if !slices.ContainsFunc(list, func(k drawnKeyframes) bool { return k.prop == prop }) {
					list = append(list, drawnKeyframes{prop: prop, foreign: d.foreign})
				}
			}
		}
	}
	held := 0
	for i := range list {
		if !s.cs.m.charge(len(rule.blocks) + 1) {
			return nil
		}
		k := &list[i]
		k.frames = rule.keyframesOf(func(d *Declaration) bool { return svgPartOf(d, k.prop) >= 0 })
		held += cap(k.frames)
	}
	if !s.cs.mem.Take(int64(held)+1, keyframeCost, "keyframes") {
		return nil
	}
	if s.frames == nil {
		s.frames = map[*keyframesRule][]drawnKeyframes{}
	}
	s.frames[rule] = list
	return list
}

// keyframeCost is what a [keyframe] holds.
const keyframeCost = 24

// svgPartOf returns the index the longhand prop has in the text of d
// ([svgPart]), 0 where d declares prop itself, -1 where it does not.
func svgPartOf(d *Declaration, prop string) int {
	if d.isCustom || d.text == "" && len(d.pending) == 0 {
		return -1
	}
	if d.Property == prop {
		return 0
	}
	return slices.Index(svgLonghands[d.Property], prop)
}

// move appends to out the value of prop at the eased progress e from the
// keyframe a to b, nil for the value the element has without the animation.
func (out *svgDecls) move(at svgNode, prop string, a, b *Declaration, e float64, cs *computeState) {
	add := func(d *Declaration, text string) {
		dc := SVGDeclaration{Property: prop, Value: text, Geometry: at.n.Namespace == "svg" && SVGGeometry(at.n.Data, prop)}
		if len(d.pending) > 0 {
			if out.pending == nil {
				out.pending = map[int]svgPending{}
			}
			out.pending[len(out.list)] = svgPending{v: d.pending, declared: d.Property, part: svgPartOf(d, prop)}
		}
		out.geometry = out.geometry || dc.Geometry
		out.list = append(out.list, dc)
	}
	text := func(d *Declaration) (string, bool) {
		if d != nil {
			return svgPart(d.text, svgPartOf(d, prop)), len(d.pending) == 0
		}
		for i, dc := range slices.Backward(out.list) {
			if _, waits := out.pending[i]; dc.Property == prop {
				return dc.Value, !waits
			}
		}
		return SVGInitial(prop), true
	}
	near := a
	if e >= 0.5 {
		near = b
	}
	if e != 0 && e != 1 {
		ta, known := text(a)
		tb, too := text(b)
		if known && too {
			if v, ok := MixValues(ta, tb, 1-e, e); ok {
				add(&Declaration{Property: prop}, v)
				return
			}
			if !steps[prop] {
				cs.warns.add(Warning{Code: warn.CSSUnsupported, Effect: warn.Approximated, Message: "\"" + prop + "\" is animated in discrete steps: litho does not interpolate its values"})
			}
		}
	}
	if near != nil {
		v, _ := text(near)
		add(near, v)
	}
}

// steps are the properties of a drawing that animate in discrete steps, as
// their definitions say (Web Animations 1, 5.2).
var steps = map[string]bool{
	"fill-rule": true, "clip-rule": true, "stroke-linecap": true, "stroke-linejoin": true, "visibility": true, "display": true,
	"marker-start": true, "marker-mid": true, "marker-end": true, "overflow": true, "font-family": true, "font-style": true,
	"text-anchor": true, "mask-type": true, "color-interpolation-filters": true, "paint-order": true, "vector-effect": true,
	"shape-rendering": true, "mix-blend-mode": true, "isolation": true, "transform-box": true, "text-decoration-line": true,
	"text-decoration-style": true, "dominant-baseline": true, "alignment-baseline": true, "mask": true, "background-image": true,
}

// SVGInitial returns the initial value of a property of a drawing whose value
// is a number (SVG 2, 13; CSS Color 4, 3), and "" for any other.
func SVGInitial(prop string) string {
	switch prop {
	case "opacity", "fill-opacity", "stroke-opacity", "stop-opacity", "flood-opacity", "stroke-width":
		return "1"
	case "stroke-dashoffset":
		return "0"
	}
	return ""
}

// SVGAttribute reports whether name is a presentation attribute package svg
// reads (SVG 2, 6.6).
func SVGAttribute(name string) bool { return svgAttributes[name] }

// SplineEasing returns the output at x of the cubic Bézier easing function of
// the control points (x1, y1) and (x2, y2) (CSS Easing 2, 2.2).
func SplineEasing(x1, y1, x2, y2, x float64) float64 {
	e := Easing{Kind: EasingCubic, X1: x1, Y1: y1, X2: x2, Y2: y2}
	return e.at(x, false)
}

// MixValues returns the text of the sum of the values a times wa and b times
// wb of a property or an attribute: two colors, or two texts that differ by
// their numbers alone, a unitless zero having any unit, and none or an empty
// text being the value of no effect beside the functions of a transform or a
// number. It reports false for any other two, which animate in discrete
// steps (Web Animations 1, 5.2).
func MixValues(a, b string, wa, wb float64) (string, bool) {
	switch {
	case wa == 1 && wb == 0, a == b && wa+wb == 1:
		return a, true
	case wa == 0 && wb == 1:
		return b, true
	}
	ca, currentA, okA := ParseColor(a)
	cb, currentB, okB := ParseColor(b)
	if okA && okB {
		if currentA || currentB {
			return "", false
		}
		c := Color{R: min(ca.R+cb.R, 1), G: min(ca.G+cb.G, 1), B: min(ca.B+cb.B, 1), A: max(ca.A, cb.A)}
		if math.Abs(wa+wb-1) < 1e-9 {
			c = lerpColor(ca, cb, wb)
		}
		out := []byte("rgb(")
		for i, v := range [...]float64{c.R, c.G, c.B, c.A} {
			if i == 3 {
				out = append(out, "/ "...)
			}
			out = append(strconv.AppendFloat(out, v*100, 'g', 12, 64), "% "...)
		}
		return string(append(out, ')')), true
	}
	if short := min(len(a), len(b)); max(len(a), len(b)) > 64*(short+8) {
		// They cannot hold as many numbers.
		return "", false
	}
	pa, okA := valueParts(a)
	pb, okB := valueParts(b)
	if !okA || !okB {
		return "", false
	}
	if len(pa) == 1 && !pa[0].numeric {
		pa = pb.neutral(pa)
	}
	if len(pb) == 1 && !pb[0].numeric {
		pb = pa.neutral(pb)
	}
	if len(pa) != len(pb) {
		return "", false
	}
	out := make([]byte, 0, len(a)+len(b))
	for i := range pa {
		x, y := &pa[i], &pb[i]
		unit := x.unit
		if x.num == 0 && x.unit == "" {
			unit = y.unit
		}
		if x.text != y.text && (x.exact || !strings.EqualFold(x.text, y.text)) || x.numeric != y.numeric || unit != y.unit && (y.num != 0 || y.unit != "") {
			return "", false
		}
		out = append(out, x.text...)
		switch {
		case !x.numeric:
		case x.flag:
			v := x.num
			if wb >= wa {
				v = y.num
			}
			out = strconv.AppendFloat(out, v, 'f', 0, 64)
		default:
			out = strconv.AppendFloat(out, float64(x.num*wa)+float64(y.num*wb), 'g', 12, 64)
			out = append(out, unit...)
		}
	}
	return string(out), true
}

// valuePart is a stretch of the text of a value, its white space and commas
// made the single spaces it needs, and the number after it.
type valuePart struct {
	text    string
	num     float64
	unit    string
	numeric bool
	// exact reports path data, whose commands change with their case.
	exact bool
	// flag reports a flag of an elliptical arc (SVG 2, 9.3.8).
	flag bool
}

type valueText []valuePart

// valueParts splits the text of a value. It reports false for one that quotes
// or names something else, whose digits are no numbers. Path data, and that of
// path(), has a letter before its numbers and no unit after them.
func valueParts(s string) (valueText, bool) {
	s = strings.TrimSpace(s)
	inner, path := strings.CutPrefix(s, "path(\"")
	if path {
		if inner, path = strings.CutSuffix(inner, "\")"); !path {
			return nil, false
		}
		out, ok := valueParts(inner)
		if ok = ok && len(out) > 0; ok {
			out[0].text = "path(\"" + out[0].text
			out = append(out, valuePart{text: "\")"})
		}
		return out, ok
	}
	if strings.ContainsAny(s, "\"'#\\") || strings.Contains(lower(s), "url(") {
		return nil, false
	}
	path = len(s) > 1 && s[0]|0x20 == 'm' && !isLetter(s[1])
	var out valueText
	var text []byte
	var command byte
	arg, gap := 0, false
	// join adds the space the text needs before c.
	join := func(c byte) {
		var last byte
		if n := len(text); n > 0 {
			last = text[n-1]
		}
		switch {
		case last == 0:
			gap = len(out) > 0 && c != '(' && c != ')' && (!path || !isLetter(c))
		case path, last == '(', c == '(', c == ')', last == ')' && isLetter(c):
			gap = false
		case isLetter(last) && c >= '0' && c <= '9':
			gap = true
		}
		if gap {
			text = append(text, ' ')
		}
		gap = false
	}
	number := func(p valuePart) {
		join('0')
		p.text, p.numeric, p.exact = string(text), true, path
		out = append(out, p)
		text = text[:0]
		arg++
	}
	for i := 0; i < len(s); {
		c := s[i]
		n := numberAt(s[i:])
		switch {
		case c <= ' ' || c == ',':
			gap = true
			i++
		case path && command|0x20 == 'a' && arg%7 > 2 && arg%7 < 5 && (c == '0' || c == '1'):
			number(valuePart{num: float64(c - '0'), flag: true})
			i++
		case n > 0:
			v, err := strconv.ParseFloat(s[i:i+n], 64)
			if err != nil {
				return nil, false
			}
			i += n
			start := i
			for !path && i < len(s) && (isLetter(s[i]) || s[i] == '%') {
				i++
			}
			number(valuePart{num: v, unit: lower(s[start:i])})
		case path || !isLetter(c) && c != '-' && c != '_':
			join(c)
			text = append(text, c)
			command, arg = c, 0
			i++
		default:
			join(c)
			start := i
			for i < len(s) && (isLetter(s[i]) || s[i] == '-' || s[i] == '_' || s[i] >= '0' && s[i] <= '9') {
				i++
			}
			text = append(text, s[start:i]...)
		}
	}
	if len(text) > 0 || len(out) == 0 {
		out = append(out, valuePart{text: string(text)})
	}
	return out, true
}

// neutral returns none, a value without a number, as the value of no effect
// that has the form of v: the same transform functions of 0, or of 1 for a
// scale, or the number 0. It returns none where v has none.
func (v valueText) neutral(none valueText) valueText {
	if t := none[0].text; t != "" && t != "none" || len(v) == 0 || !v[0].numeric {
		return none
	}
	out := slices.Clone(v)
	var one bool
	for i := range out {
		if f := lower(out[i].text); strings.Contains(f, "(") {
			if one = strings.Contains(f, "scale"); strings.Contains(f, "matrix") {
				return none
			}
		}
		if out[i].num = 0; one && out[i].numeric {
			out[i].num = 1
		}
	}
	if none[0].text != "" && !strings.Contains(v[0].text, "(") {
		return none
	}
	return out
}

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// numberAt returns the length of the number s starts with (SVG 2, 4.2; CSS
// Syntax 3, 4.3.12), 0 for none.
func numberAt(s string) int {
	digits := func(i int) int {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i
	}
	i := 0
	if s != "" && (s[0] == '+' || s[0] == '-') {
		i++
	}
	end := digits(i)
	n := end - i
	if end+1 < len(s) && s[end] == '.' && s[end+1] >= '0' && s[end+1] <= '9' {
		i = end + 1
		end = digits(i)
		n += end - i
	}
	if n == 0 {
		return 0
	}
	if e := end + 1; end < len(s) && s[end]|0x20 == 'e' {
		if e < len(s) && (s[e] == '+' || s[e] == '-') {
			e++
		}
		if last := digits(e); last > e {
			return last
		}
	}
	return end
}
