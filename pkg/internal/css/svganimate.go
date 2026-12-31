package css

import (
	"iter"
	"math"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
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
// two keyframes the text of their values is mixed ([MixValues]) where it can be,
// and their computed values elsewhere ([SVGStep]).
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
	important := importantOf(cands)
	for i := range cands {
		d := cands[i].d
		if !animates(d) {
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
			out.move(at, k.prop, ka.decl, kb.decl, e)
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

// importantOf returns the properties package svg reads that an important
// declaration of cands sets, over any animation (CSS Cascade 5, 6.1).
func importantOf(cands []cand) map[string]bool {
	var out map[string]bool
	for i := range cands {
		d := cands[i].d
		if !d.Important || animates(d) {
			continue
		}
		if out == nil {
			out = map[string]bool{}
		}
		out[d.Property] = true
		for _, name := range svgLonghands[d.Property] {
			out[name] = true
		}
	}
	return out
}

// The namespaces of the attributes an animation element adds to the element it
// animates, no name of XML: in SVGAnimatedSpace the value of an attribute, over
// the one of the document, and in SVGStepSpace the steps of a property
// ([SVGSteps]).
const (
	SVGAnimatedSpace = " animated"
	SVGStepSpace     = " step"
)

// SVGStep is a step an animation takes to the value of a property: the sum of
// the value before it times Under and of Value times Weight, both computed. An
// animation from a to b takes two, a alone and then the one toward b; one that
// adds has an Under of 1; and one without a value at one end starts from the
// value the cascade gives (SVG Animations 2, 2.8; Web Animations 1, 5.3).
type SVGStep struct {
	Value         string
	Under, Weight float64
}

// SVGSteps returns the text the attribute of [SVGStepSpace] of a property holds
// for its steps, in order: the attributes of an element are as few as its
// properties, whatever the number of its steps.
func SVGSteps(steps []SVGStep) string {
	var b []byte
	for i, s := range steps {
		if i > 0 {
			b = append(b, 0)
		}
		b = append(strconv.AppendFloat(b, s.Under, 'g', -1, 64), ' ')
		b = append(strconv.AppendFloat(b, s.Weight, 'g', -1, 64), ' ')
		b = append(b, s.Value...)
	}
	return string(b)
}

// eachSVGStep iterates the steps of a text of [SVGSteps].
func eachSVGStep(text string) iter.Seq[SVGStep] {
	return func(yield func(SVGStep) bool) {
		for v := range strings.SplitSeq(text, "\x00") {
			var s SVGStep
			under, v, _ := strings.Cut(v, " ")
			weight, v, _ := strings.Cut(v, " ")
			s.Under, _ = strconv.ParseFloat(under, 64)
			s.Weight, _ = strconv.ParseFloat(weight, 64)
			s.Value = v
			if !yield(s) {
				return
			}
		}
	}
}

// Over returns the value of the step over the text base, in discrete steps
// where the two do not mix ([MixValues]).
func (s SVGStep) Over(base string) string {
	if s.Under == 0 && s.Weight == 1 {
		return s.Value
	}
	if v, ok := MixValues(base, s.Value, s.Under, s.Weight); ok {
		return v
	}
	if s.Takes() {
		return s.Value
	}
	return base
}

// Takes reports that a step whose values do not mix takes its own.
func (s SVGStep) Takes() bool { return s.Weight >= 0.5 }

// AddSVGStep appends s to the steps of a property, or makes one step of it and
// the last where the text of their values mixes. A step that takes nothing of
// the value before it hides the ones before.
func AddSVGStep(list []SVGStep, s SVGStep) []SVGStep {
	switch {
	case s.Under == 0 && s.Weight == 1:
		return append(list[:0], s)
	case s.Weight == 0:
		return list
	}
	if n := len(list); n > 0 {
		last := &list[n-1]
		if v, ok := MixValues(last.Value, s.Value, float64(last.Weight*s.Under), s.Weight); ok {
			*last = SVGStep{Value: v, Under: float64(last.Under * s.Under), Weight: 1}
			return list
		}
	}
	return append(list, s)
}

// SVGAnimated reports whether an animation element changes the property name of
// the element el over its declarations, those of the geometry included. The
// style sheets win over the transform and the path data it gives (SVG 2, 8.5
// and 9.3).
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 animates the width, the r and the cx an element
//     has as attributes, and draws the result over those of its style
//     attribute, but for an important one; the d of its style attribute hides
//     an animated d.
func SVGAnimated(el, name string) bool {
	return name != "transform" && name != "d" && (svgAttributes[name] || SVGGeometry(el, name))
}

// SVGMoved reports whether animation elements give the element n a value of a
// property.
func SVGMoved(n *html.Node) bool {
	return slices.ContainsFunc(n.Attr, func(a html.Attribute) bool { return a.Namespace == SVGStepSpace })
}

// addSteps appends to out the steps of the animation elements of n, whose
// declarations are cands.
func (out *svgDecls) addSteps(n *html.Node, cands []cand) {
	if !SVGMoved(n) {
		return
	}
	important := importantOf(cands)
	for _, a := range n.Attr {
		if a.Namespace != SVGStepSpace || important[a.Key] || important["all"] {
			continue
		}
		for s := range eachSVGStep(a.Val) {
			var v []token
			parts := svgLonghands[a.Key]
			if parts != nil || mayCall(s.Value) {
				v, _ = parseComponentValues(s.Value, nil)
			}
			waits := containsVar(v) || containsSubstitution(v)
			if parts == nil {
				parts = []string{a.Key}
			} else if !waits {
				s.Value = svgText(a.Key, v)
			}
			text := s.Value
			for i, part := range parts {
				if waits {
					out.wait(svgPending{v: v, declared: a.Key, part: i})
				}
				s.Value = svgPart(text, i)
				out.step(n, part, s, true)
			}
		}
	}
}

// animatedDrawing returns the element being cascaded where it is one of a drawing
// of an HTML document whose properties animation elements change, nil for any
// other. only is that of [computeState.cascade].
func (cs *computeState) animatedDrawing(only *[numProps]bool) *html.Node {
	n := cs.node
	if only != nil || cs.inPseudo || n == nil || n.Namespace != "svg" || !SVGMoved(n) {
		return nil
	}
	return n
}

// moveBox gives the cascaded values winners of the element n of a drawing of an
// HTML document the steps its animation elements take, but for the important
// ones imp tells: the box of an svg element takes them, and the HTML of a
// foreignObject inherits them.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 fades, hides and sizes the box of an inline svg
//     by the set and the animate elements it holds, over its style attribute.
//     The HTML in a foreignObject inherits the color, the font and the spacing
//     an animate or a set element gives a g around it, at the moment they are.
func (cs *computeState) moveBox(n *html.Node, winners *[numProps]any, imp *[numProps]bool, parent *Style, isRoot bool) {
	expand := func(prop, v string) []entry {
		if _, err := strconv.ParseFloat(v, 64); err == nil {
			switch prop {
			case "font-size", "letter-spacing", "word-spacing", "width", "height":
				v += "px"
			}
		}
		toks, _ := parseComponentValues(v, nil)
		list, _ := (&declCtx{quiet: true}).expand(prop, toks)
		return list
	}
	// text returns the text of the computed value of prop, and puts there the
	// value v first where it is not empty.
	text := func(prop, v string) string {
		if !cs.m.charge(int(numProps)) {
			return ""
		}
		w := *winners
		for _, e := range expand(prop, v) {
			w[e.id] = e.v
		}
		var st Style
		cs.computeInto(&st, &w, parent, isRoot)
		spacing := func(d Dimension) string {
			switch d.Kind { //nolint:exhaustive // the others keep their text
			case Normal:
				return "0pt"
			case Points:
				return strconv.FormatFloat(d.Value, 'g', 12, 64) + "pt"
			}
			return v
		}
		switch prop {
		case "letter-spacing":
			return spacing(st.LetterSpacing)
		case "word-spacing":
			return spacing(st.WordSpacing)
		case "font-weight":
			return strconv.Itoa(st.FontWeight)
		case "opacity":
			return strconv.FormatFloat(st.Opacity, 'g', 12, 64)
		case "font-size":
			return strconv.FormatFloat(st.FontSize, 'g', 12, 64) + "pt"
		case "color":
			c := st.Color
			return "rgb(" + strconv.FormatFloat(c.R*100, 'g', 12, 64) + "% " + strconv.FormatFloat(c.G*100, 'g', 12, 64) + "% " +
				strconv.FormatFloat(c.B*100, 'g', 12, 64) + "% / " + strconv.FormatFloat(c.A*100, 'g', 12, 64) + "%)"
		}
		return v
	}
	for _, a := range n.Attr {
		if a.Namespace != SVGStepSpace {
			continue
		}
		for s := range eachSVGStep(a.Val) {
			if s.Under != 0 || s.Weight != 1 {
				base := ""
				if v, ok := attr(n, a.Key); ok {
					if ids := longhandsOf(a.Key); len(ids) > 0 && winners[ids[0]] == nil {
						base = v
					}
				}
				s = SVGStep{Value: SVGStep{Value: text(a.Key, s.Value), Under: s.Under, Weight: s.Weight}.Over(text(a.Key, base))}
			}
			for _, e := range expand(a.Key, s.Value) {
				if !imp[e.id] {
					winners[e.id] = e.v
				}
			}
		}
	}
}

// wait has the declaration that comes next take the value p.
func (out *svgDecls) wait(p svgPending) {
	if out.pending == nil {
		out.pending = map[int]svgPending{}
	}
	out.pending[len(out.list)] = p
}

// step appends the step s of the property prop of n, attribute telling that an
// animation element gives it.
func (out *svgDecls) step(n *html.Node, prop string, s SVGStep, attribute bool) {
	dc := SVGDeclaration{
		Property: prop, Value: s.Value, Under: s.Under, Weight: s.Weight, Attribute: attribute,
		Geometry: n.Namespace == "svg" && SVGGeometry(n.Data, prop),
	}
	out.geometry = out.geometry || dc.Geometry
	out.list = append(out.list, dc)
}

// move appends to out the steps of prop at the eased progress e from the
// keyframe a to b, nil for the value the element has without the animation.
func (out *svgDecls) move(at svgNode, prop string, a, b *Declaration, e float64) {
	text := func(d *Declaration) string { return svgPart(d.text, svgPartOf(d, prop)) }
	add := func(d *Declaration, under, weight float64) {
		if len(d.pending) > 0 {
			out.wait(svgPending{v: d.pending, declared: d.Property, part: svgPartOf(d, prop)})
		}
		out.step(at.n, prop, SVGStep{Value: text(d), Under: under, Weight: weight}, false)
	}
	switch e {
	case 0:
		b = nil
	case 1:
		a = nil
	}
	switch {
	case a != nil && b != nil:
		if len(a.pending)+len(b.pending) == 0 {
			if v, ok := MixValues(text(a), text(b), 1-e, e); ok {
				out.step(at.n, prop, SVGStep{Value: v, Weight: 1}, false)
				return
			}
		}
		add(a, 0, 1)
		add(b, 1-e, e)
	case a != nil:
		add(a, e, 1-e)
	case b != nil:
		add(b, 1-e, e)
	}
}

// SVGStepped reports whether the property name of a drawing animates in discrete
// steps, as its definition says (Web Animations 1, 5.2).
func SVGStepped(name string) bool { return steps[name] }

// steps are the properties of a drawing that animate in discrete steps, as
// their definitions say (Web Animations 1, 5.2).
var steps = map[string]bool{
	"fill-rule": true, "clip-rule": true, "stroke-linecap": true, "stroke-linejoin": true, "visibility": true, "display": true,
	"marker-start": true, "marker-mid": true, "marker-end": true, "overflow": true, "font-family": true, "font-style": true,
	"text-anchor": true, "mask-type": true, "color-interpolation-filters": true, "paint-order": true, "vector-effect": true,
	"shape-rendering": true, "mix-blend-mode": true, "isolation": true, "transform-box": true, "text-decoration-line": true,
	"text-decoration-style": true, "dominant-baseline": true, "alignment-baseline": true, "mask": true, "background-image": true,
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
	if short := min(len(a), len(b)); max(len(a), len(b)) > 64*(short+8) {
		// They cannot hold as many numbers.
		return "", false
	}
	ca, currentA, okA := ParseColor(a)
	cb, currentB, okB := ParseColor(b)
	if okA && okB {
		if currentA || currentB {
			return "", false
		}
		mix := func(x, y float64) float64 { return min(max(float64(x*wa)+float64(y*wb), 0), 1) }
		c := Color{R: mix(ca.R, cb.R), G: mix(ca.G, cb.G), B: mix(ca.B, cb.B), A: mix(ca.A, cb.A)}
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
