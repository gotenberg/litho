package svg

import (
	"cmp"
	"context"
	"iter"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Animate notes on the elements under root what their animation elements give
// them (SVG Animations 2) at the moment at names, beside their own attributes,
// which the selectors keep reading: the value of an attribute in
// [css.SVGAnimatedSpace], which [attrOK] reads first, and the steps of a
// property in [css.SVGStepSpace], which the cascade takes over the declarations
// of the element ([css.SVGAnimated]). It replaces what an earlier call noted.
// mem is charged for the values.
//
// An animation applies while it runs, and after its end where its fill freezes
// it. AnimationsAtStart takes the document at time zero, an animation that
// begins later giving nothing. AnimationsAtEnd takes each animation finished,
// one that never ends at the end of its first repetition, those that begin one
// another for ever at the end of their first round; one that waits for an event
// has not begun. One with a value that is not valid, or under an
// element whose conditional attributes fail, gives nothing.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints animate, set, animateTransform and
//     animateMotion at time zero in an SVG image and an SVG background, in 6
//     of 6 runs, and in an inline SVG at the moment it prints the page: 2 to
//     17 ms after time zero on a page of 60 drawings, 0.9 s on a page whose
//     script and layout take a second. A drawing at time zero is that of the
//     first two, and of the CSS animations of all three.
//   - probe, html: of 87 animations, Chromium takes those whose begin is an
//     offset or the begin or the end of another; it ignores a begin it cannot
//     parse, keyTimes that do not match the values, animate on a transform
//     and an xlink:href, and it ends an animation without fill.
//   - probe, html: of 81 animations with a value it cannot parse, Chromium
//     keeps the value the element has, for a list of points, of lengths or of
//     path data with an error at its end too.
func Animate(ctx context.Context, root *html.Node, at css.AnimationTime, mem *limits.Budget) {
	a := &animator{ctx: ctx, atEnd: at == css.AnimationsAtEnd, root: root, mem: mem}
	for n := range root.Descendants() {
		if n.Namespace != "svg" || len(n.Attr) == 0 {
			continue
		}
		if slices.ContainsFunc(n.Attr, noted) {
			n.Attr = slices.DeleteFunc(slices.Clone(n.Attr), noted)
		}
		if at != css.AnimationsOff && animationElements[n.Data] {
			a.list = append(a.list, &animation{n: n})
		}
	}
	if len(a.list) == 0 || !a.take(int64(len(a.list)), animationCost) {
		return
	}
	if a.schedule() {
		a.apply()
	}
	mem.Release(a.held)
}

// noted reports an attribute [Animate] adds.
func noted(a html.Attribute) bool {
	return a.Namespace == css.SVGAnimatedSpace || a.Namespace == css.SVGStepSpace
}

// take charges what the animations hold until [Animate] returns.
func (a *animator) take(count, cost int64) bool {
	if a.ctx.Err() != nil || !a.mem.Take(count, cost, "SVG animations") {
		return false
	}
	a.held += count * cost
	return true
}

// animationElements are the elements that animate another.
var animationElements = map[string]bool{"animate": true, "set": true, "animateTransform": true, "animateMotion": true}

// motionKey is the key of the attribute of [css.SVGAnimatedSpace] that holds the
// matrix an animateMotion moves its element by.
const motionKey = "motion"

// motionOf returns the matrix an animateMotion moves n by, outside of every
// transform of its own (SVG Animations 2, 3.5), the identity for none.
func motionOf(n *html.Node) typeset.Matrix {
	if v := attrNS(n, css.SVGAnimatedSpace, motionKey); v != "" {
		m, _ := parseTransform(v) // written by apply
		return m
	}
	return identity
}

// animator applies the animation elements of a tree.
type animator struct {
	ctx context.Context //nolint:containedctx // it lives as long as the call
	mem *limits.Budget
	// held is what it holds, which it gives back at its end.
	held  int64
	atEnd bool
	root  *html.Node
	list  []*animation
	// ids holds the first element of each id, byNode the animation of each
	// animation element, and paths the path data met; nil until asked for.
	ids    map[string]*html.Node
	byNode map[*html.Node]*animation
	paths  map[*html.Node]*textPath
	// values are what the animations met so far give their targets.
	values map[targetKey]*animatedValue
	// around is the element [animator.drawn] was asked for last, and passed
	// its answer; checked is a style the values are tried on.
	around  *html.Node
	passed  bool
	checked *style
}

// byID returns the first element of the tree whose id is id, nil for none.
func (a *animator) byID(id string) *html.Node {
	if a.ids == nil {
		a.ids = map[string]*html.Node{}
		for n := range a.root.Descendants() {
			if id, ok := attrOK(n, "id"); ok && a.ids[id] == nil {
				a.ids[id] = n
			}
		}
	}
	return a.ids[id]
}

// drawn reports whether the conditional attributes of an animation element and
// of those around it let it apply.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 applies no animation of a systemLanguage or a
//     requiredExtensions that fails, its own or that of a g around it, though
//     another begins with it; it applies one in a g of display: none.
func (a *animator) drawn(n *html.Node) bool {
	if !passes(n) {
		return false
	}
	if n.Parent != a.around {
		a.around, a.passed = n.Parent, true
		for p := n.Parent; p != nil && a.passed; p = p.Parent {
			a.passed = p.Namespace != "svg" || passes(p)
		}
	}
	return a.passed
}

// targetKey is an attribute of an element that animations set.
type targetKey struct {
	n    *html.Node
	name string
}

// animatedValue is what the animations met so far give a target: the steps of
// a property, the value of an attribute, whose functions after the first are
// in more, or the matrix of a motion.
type animatedValue struct {
	steps  []css.SVGStep
	value  string
	more   []string
	motion typeset.Matrix
}

// apply notes what the animations of a give the elements.
func (a *animator) apply() {
	// Those that begin later take precedence, then those that come later
	// (SVG Animations 2, 2.10). The motions follow the paths the others leave.
	order := slices.Clone(a.list)
	moves := func(an *animation) int {
		if an.n.Data == "animateMotion" {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(order, func(x, y *animation) int {
		return cmp.Or(moves(x)-moves(y), cmp.Compare(x.taken.begin, y.taken.begin))
	})
	values := map[targetKey]*animatedValue{}
	a.values = values
	var keys []targetKey
	for _, an := range order {
		p, iteration, ok := a.progress(an)
		if !ok || !a.drawn(an.n) {
			continue
		}
		target := an.n.Parent
		if v := href(an.n); v != "" {
			id, local := strings.CutPrefix(strings.TrimSpace(v), "#")
			if target = nil; local {
				target = a.byID(id)
			}
		}
		if target == nil || target.Namespace != "svg" || animationElements[target.Data] {
			continue
		}
		key := targetKey{n: target, name: strings.TrimSpace(attrOf(an.n, "attributeName"))}
		if an.n.Data == "animateMotion" {
			key.name = motionKey
		} else if !animatable(an.n.Data, key.name) {
			continue
		}
		v := values[key]
		met := v != nil
		if !met {
			v = &animatedValue{motion: identity}
		}
		switch {
		case key.name == motionKey:
			ok = a.moveBy(an.n, v, p, iteration)
		case an.n.Data == "animateTransform":
			ok = a.transformBy(an.n, key, v, met, p, iteration)
		default:
			ok = a.stepBy(an.n, key, v, met, p, iteration)
		}
		if a.ctx.Err() != nil || a.mem.Err() != nil {
			return
		}
		if ok && !met {
			keys, values[key] = append(keys, key), v
		}
	}
	lists := map[*html.Node][]html.Attribute{}
	for _, k := range keys {
		v := values[k]
		add := func(space, value string) {
			if a.mem.Take(int64(len(value))+1, 1, "SVG animations") {
				lists[k.n] = append(lists[k.n], html.Attribute{Namespace: space, Key: k.name, Val: value})
			}
		}
		switch {
		case k.name == motionKey:
			add(css.SVGAnimatedSpace, matrixText(v.motion))
		case css.SVGAnimated(k.n.Data, k.name):
			add(css.SVGStepSpace, css.SVGSteps(v.steps))
		default:
			if len(v.more) > 0 {
				v.value += " " + strings.Join(v.more, " ")
			}
			add(css.SVGAnimatedSpace, v.value)
			if k.n.Data == "svg" && (k.name == "width" || k.name == "height") {
				// Its box takes them over its declarations.
				add(css.SVGStepSpace, css.SVGSteps([]css.SVGStep{{Weight: 1, Value: v.value}}))
			}
		}
	}
	for n, list := range lists {
		// A copy of the tree may share the list n has.
		n.Attr = append(slices.Clip(n.Attr), list...)
	}
}

// animatable reports whether the animation element el sets the attribute name.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 sets no transform-origin, no writing-mode and
//     no direction by a set element.
func animatable(el, name string) bool {
	switch name {
	case "transform", "gradientTransform", "patternTransform":
		return el == "animateTransform"
	case "direction", "transform-origin", "writing-mode":
		return false
	}
	return el != "animateTransform" && (animated[name] || css.SVGAttribute(name))
}

// animated are the attributes that are no property an animation sets (SVG 2,
// the attribute index): those package svg reads.
var animated = func() map[string]bool {
	set := map[string]bool{}
	for name := range strings.FieldsSeq(`
		amplitude azimuth baseFrequency bias class clipPathUnits cx cy d diffuseConstant divisor dx dy edgeMode
		elevation exponent filterUnits fr fx fy gradientUnits height href in in2 intercept k1 k2 k3 k4 kernelMatrix
		lengthAdjust limitingConeAngle markerHeight markerUnits markerWidth maskContentUnits maskUnits mode numOctaves
		offset operator order orient pathLength patternContentUnits patternUnits points pointsAtX pointsAtY pointsAtZ
		preserveAlpha preserveAspectRatio primitiveUnits r radius refX refY result rotate rx ry scale seed slope
		specularConstant specularExponent spreadMethod startOffset stdDeviation stitchTiles surfaceScale tableValues
		targetX targetY textLength type values viewBox width x x1 x2 xChannelSelector y y1 y2 yChannelSelector z`) {
		set[name] = true
	}
	return set
}()

// stepBy gives v the steps of the animate or set element n, an animation of the
// attribute key, false where it gives none.
func (a *animator) stepBy(n *html.Node, key targetKey, v *animatedValue, met bool, p, iteration float64) bool {
	property, valid := css.SVGAnimated(key.n.Data, key.name), a.validator(key)
	var kept [4]css.SVGStep
	steps := kept[:0]
	if n.Data == "set" {
		to, ok := attrOK(n, "to")
		if to = strings.TrimSpace(to); !ok || !valid(to) {
			return false
		}
		steps = append(steps, css.SVGStep{Weight: 1, Value: to})
	} else {
		list, mode, i, local, ok := frameOf(n, p)
		if !ok {
			return false
		}
		from, to := list.pair(i)
		stepped := css.SVGStepped(key.name) || key.name == "baseline-shift"
		if stepped && mode == sumOfBy {
			return false
		}
		for _, v := range list.each() {
			if !valid(strings.TrimSpace(v)) {
				return false
			}
		}
		sum := mode == sumOfBy || attrOf(n, "additive") == "sum" && mode != wholeTo && !stepped
		under, weight := 0.0, 1.0
		switch {
		case stepped && mode == wholeTo:
			local = math.Floor(local + 0.5)
		case stepped && local >= 0.5:
			from, local = to, 0
		case stepped:
			local = 0
		case sum:
			under, weight = 1, 1-local
		}
		switch mode {
		case wholeTo:
			// To a value from the one the element has, and none at its start.
			if local == 0 {
				return false
			}
			steps = append(steps, css.SVGStep{Under: 1 - local, Weight: local, Value: to})
		case sumOfBy:
			steps = append(steps, css.SVGStep{Under: 1, Weight: local, Value: to})
		case fromPlusBy:
			steps = append(steps, css.SVGStep{Under: under, Weight: 1, Value: from})
			if !stepped {
				steps = append(steps, css.SVGStep{Under: 1, Weight: local, Value: to})
			}
		case listed:
			steps = append(steps, css.SVGStep{Under: under, Weight: weight, Value: from})
			if local > 0 {
				under = 1
				if !sum {
					under = 1 - local
				}
				steps = append(steps, css.SVGStep{Under: under, Weight: local, Value: to})
			}
		}
		if iteration > 0 && mode != wholeTo && !stepped && attrOf(n, "accumulate") == "sum" {
			ends := []string{list.at(list.n - 1)}
			if mode == fromPlusBy {
				ends = append(ends, from)
			}
			for _, v := range ends {
				if _, ok := css.MixValues(v, v, 1, 1); ok && valid(v) {
					steps = append(steps, css.SVGStep{Under: 1, Weight: iteration, Value: v})
				}
			}
		}
	}
	for i, s := range steps {
		if !a.take(int64(len(s.Value))+stepCost, 1) {
			return false
		}
		if !property {
			if !met && i == 0 {
				v.value = strings.TrimSpace(attrOf(key.n, key.name))
			}
			v.value = s.Over(v.value)
			continue
		}
		if !met && i == 0 && s.Under != 0 && css.SVGGeometry(key.n.Data, key.name) {
			// The attribute is the base, whatever the style sheets say.
			if base := strings.TrimSpace(attrOf(key.n, key.name)); valid(base) && base != "" {
				v.steps = css.AddSVGStep(v.steps, css.SVGStep{Weight: 1, Value: base})
			}
		}
		v.steps = css.AddSVGStep(v.steps, s)
	}
	return true
}

// stepCost is what the memory budget is charged for a [css.SVGStep] and the
// attribute that notes it.
const stepCost = 128

// valueMode says what the values of an animation element are (SVG Animations 2,
// 2.8).
type valueMode uint8

const (
	// listed are those of values, or from and to.
	listed valueMode = iota
	// wholeTo is a to without from: from the value the element has.
	wholeTo
	// fromPlusBy are from and what by adds to it.
	fromPlusBy
	// sumOfBy is a by without from: it adds to the value the element has.
	sumOfBy
)

// valueList are the values of an animation element, which are read where they
// stand: at one moment two of them count.
type valueList struct {
	// text holds n values apart by semicolons, or the from and the to there
	// are of n values when values is false.
	text, from, to string
	n              int
	values         bool
}

// valuesOf returns the values of an animation element: those of values, else
// from and to, or by.
func valuesOf(n *html.Node) (valueList, valueMode) {
	if v, ok := attrOK(n, "values"); ok {
		list := valueList{text: v, n: strings.Count(v, ";") + 1, values: true}
		if strings.TrimSpace(v[strings.LastIndexByte(v, ';')+1:]) == "" {
			list.n--
		}
		return list, listed
	}
	from, starts := attrOK(n, "from")
	to, ends := attrOK(n, "to")
	by, adds := attrOK(n, "by")
	from, to, by = strings.TrimSpace(from), strings.TrimSpace(to), strings.TrimSpace(by)
	switch {
	case starts && ends:
		return valueList{from: from, to: to, n: 2}, listed
	case ends:
		return valueList{from: to, to: to, n: 1}, wholeTo
	case starts && adds:
		return valueList{from: from, to: by, n: 2}, fromPlusBy
	case adds:
		return valueList{from: by, to: by, n: 1}, sumOfBy
	}
	return valueList{}, listed
}

// at returns the value of index i.
func (l valueList) at(i int) string {
	v, _ := l.pair(i)
	return v
}

// pair returns the value of index i and the one that follows it, itself where
// none does.
func (l valueList) pair(i int) (string, string) {
	if !l.values {
		if i == 0 {
			return l.from, l.to
		}
		return l.to, l.to
	}
	rest := l.text
	for range i {
		rest = rest[strings.IndexByte(rest, ';')+1:]
	}
	v, rest, _ := strings.Cut(rest, ";")
	v = strings.TrimSpace(v)
	if i+1 >= l.n {
		return v, v
	}
	next, _, _ := strings.Cut(rest, ";")
	return v, strings.TrimSpace(next)
}

// typed are the properties whose animated values are of the type of the
// property alone, a color, a number, a length or a list of lengths: any other
// takes what a style sheet may give it.
var typed = map[string]string{
	"fill": "color", "stroke": "color", "color": "color", "stop-color": "color", "flood-color": "color", "lighting-color": "color",
	"opacity": "number", "fill-opacity": "number", "stroke-opacity": "number", "stop-opacity": "number", "flood-opacity": "number",
	"stroke-miterlimit": "number",
	"font-size":         "length", "letter-spacing": "length", "word-spacing": "length", "stroke-width": "length", "stroke-dashoffset": "length",
	"stroke-dasharray": "lengths",
}

// validator returns the function that reports whether a text is a value the
// attribute key takes.
//
// # Corpus evidence
//
//   - probe, html: of 170 values a set element gives a property, Chromium 156
//     takes for a color one that states it, currentColor and inherit, and no
//     var(), no other keyword, no system color, no color-mix(), no light-dark()
//     and no relative color, for a number a plain one and inherit, for a length
//     one, a math function, a var() and inherit, and for a list of them no
//     keyword, whether a style sheet or an attribute gives the element its own.
//     A visibility and a font-family take a var() and any keyword.
func (a *animator) validator(key targetKey) func(v string) bool {
	length := func(v string) bool {
		_, ok := parseCSSLength(v)
		return ok && v != "" || css.SVGSubstitutes(v)
	}
	switch {
	case !css.SVGAnimated(key.n.Data, key.name):
		return a.attributeValidator(key.name)
	case css.SVGGeometry(key.n.Data, key.name):
		return length
	}
	kind := typed[key.name]
	if a.checked == nil {
		a.checked = initialStyle(Context{})
	}
	return func(v string) bool {
		if kind != "" && kind != "lengths" && strings.EqualFold(v, "inherit") {
			return true
		}
		switch kind {
		case "color":
			return css.StatesColor(v)
		case "number":
			_, ok := parseNumber(v)
			return ok
		case "length":
			return length(v)
		case "lengths":
			n := 0
			for v := range strings.FieldsFuncSeq(v, func(r rune) bool { return strings.ContainsRune(", \t\n\f\r", r) }) {
				if n++; !length(v) {
					return false
				}
			}
			return n > 0
		}
		return css.SVGSubstitutes(v) || v != "" && a.checked.apply(css.SVGDeclaration{Property: key.name, Value: v, Attribute: true}, nil)
	}
}

// attributeKeywords are the values of the attributes that take a keyword, and
// free the attributes that take any text.
var attributeKeywords, free = func() (map[string]string, map[string]bool) {
	units := " userSpaceOnUse objectBoundingBox "
	return map[string]string{
		"clipPathUnits": units, "maskUnits": units, "maskContentUnits": units, "gradientUnits": units, "patternUnits": units,
		"patternContentUnits": units, "filterUnits": units, "primitiveUnits": units, "markerUnits": " userSpaceOnUse strokeWidth ",
		"spreadMethod": " pad reflect repeat ", "lengthAdjust": " spacing spacingAndGlyphs ", "edgeMode": " duplicate wrap none ",
		"operator":      " over in out atop xor lighter arithmetic erode dilate ",
		"type":          " matrix saturate hueRotate luminanceToAlpha identity table discrete linear gamma fractalNoise turbulence ",
		"preserveAlpha": " true false ", "stitchTiles": " stitch noStitch ", "xChannelSelector": " R G B A ", "yChannelSelector": " R G B A ",
	}, map[string]bool{
		"href": true, "class": true, "in": true, "in2": true, "result": true, "mode": true, "orient": true,
	}
}()

// attributeValidator is [animator.validator] for an attribute that is no
// property: a list of numbers or of lengths, unless its name says otherwise.
func (a *animator) attributeValidator(name string) func(v string) bool {
	if words := attributeKeywords[name]; words != "" {
		return func(v string) bool { return v != "" && strings.Contains(words, " "+v+" ") }
	}
	if free[name] {
		return func(string) bool { return true }
	}
	switch name {
	case "preserveAspectRatio":
		return func(v string) bool { return parseAspect(v) != defaultAspect || strings.Contains(v, "xMidYMid") }
	case "d":
		return func(v string) bool {
			held := int64(0)
			_, ok := parsePath(v, func(n int) bool {
				held += int64(n) * segmentCost
				return a.mem.Take(int64(n), segmentCost, "SVG animations")
			})
			a.mem.Release(held)
			return ok
		}
	}
	return func(v string) bool {
		sc := scanner{s: v}
		n := 0
		for ; !sc.done(); n++ {
			if _, ok := sc.number(); !ok {
				return false
			}
			for sc.i < len(sc.s) && (sc.s[sc.i] == '%' || sc.s[sc.i]|0x20 >= 'a' && sc.s[sc.i]|0x20 <= 'z') {
				sc.i++
			}
			sc.skipSep()
		}
		return n > 0 && (name != "viewBox" || n == 4)
	}
}

// frameOf returns the values of an animation element, the index of the one it
// has passed at the progress p, and the eased progress from it to the next,
// false when it has none or its timing is not valid.
func frameOf(n *html.Node, p float64) (list valueList, mode valueMode, i int, local float64, ok bool) {
	if list, mode = valuesOf(n); list.n == 0 {
		return list, mode, 0, 0, false
	}
	count := list.n
	if mode != listed {
		count = 2
	}
	i, local, ok = segmentOf(n, count, p)
	if mode != listed && i == 1 {
		i, local = 0, 1
	}
	return list, mode, i, local, ok
}

// segmentOf returns the index of the value an animation element of n values has
// passed at the progress p, and the eased progress from it to the next (SVG
// Animations 2, 2.8.3), false when its keyTimes or keySplines are not valid. The
// values of calcMode paced are taken evenly spaced.
func segmentOf(el *html.Node, n int, p float64) (i int, local float64, ok bool) {
	mode := strings.TrimSpace(attrOf(el, "calcMode"))
	discrete := mode == "discrete"
	from, to := 0.0, 0.0
	if v := attrOf(el, "keyTimes"); mode != "paced" && strings.TrimSpace(v) != "" {
		count, last := 0, 0.0
		for t, ok := range keyNumbers(v) {
			if !ok || t < last || t > 1 || count == 0 && t != 0 {
				return 0, 0, false
			}
			switch {
			case t <= p && (discrete || count < n-1):
				i, from, to = count, t, t
			case count == i+1:
				to = t
			}
			last = t
			count++
		}
		if count != n || !discrete && last != 1 {
			return 0, 0, false
		}
	} else {
		steps := float64(max(n-1, 1))
		if discrete {
			steps = float64(n)
		}
		i = sort.Search(n, func(i int) bool { return float64(i)/steps > p }) - 1
		if !discrete {
			i = max(min(i, n-2), 0)
		}
		from, to = float64(i)/steps, float64(i+1)/steps
	}
	if discrete || n == 1 {
		return i, 0, true
	}
	if to > from {
		local = min((p-from)/(to-from), 1)
	}
	if mode == "spline" {
		splines := strings.TrimRight(strings.TrimSpace(attrOf(el, "keySplines")), ";")
		if strings.Count(splines, ";") != n-2 {
			return 0, 0, false
		}
		s, _ := valueList{text: splines, n: n - 1, values: true}.pair(i)
		var c [4]float64
		if count, ok := numbersInto(c[:], s); !ok || count != 4 || slices.Min(c[:]) < 0 || slices.Max(c[:]) > 1 {
			return 0, 0, false
		}
		local = css.SplineEasing(c[0], c[1], c[2], c[3], local)
	}
	return i, local, true
}

// keyNumbers iterates the numbers of a list apart by semicolons, one of which
// may end it, false for one that is none.
func keyNumbers(s string) iter.Seq2[float64, bool] {
	return func(yield func(float64, bool) bool) {
		for rest, more := strings.TrimSuffix(strings.TrimSpace(s), ";"), true; more; {
			var v string
			v, rest, more = strings.Cut(rest, ";")
			if n, ok := parseNumber(v); !yield(n, ok) || !ok {
				return
			}
		}
	}
}

// numbersInto reads into out the numbers of a list apart by commas or white
// space, and returns how many there are, false where it is not valid or holds
// more.
func numbersInto(out []float64, s string) (int, bool) {
	sc := scanner{s: s}
	sc.skipWSP()
	n := 0
	for ; !sc.done(); n++ {
		v, ok := sc.number()
		if !ok || n == len(out) {
			return n, false
		}
		out[n] = v
		sc.skipSep()
	}
	return n, true
}

// transformBy gives v the transform function of the animateTransform n, false
// where it gives none.
func (a *animator) transformBy(n *html.Node, key targetKey, v *animatedValue, met bool, p, iteration float64) bool {
	kind := cmp.Or(strings.TrimSpace(attrOf(n, "type")), "translate")
	list, mode, i, local, ok := frameOf(n, p)
	if !ok {
		return false
	}
	from, to := list.pair(i)
	from, known := transformOfKind(kind, from)
	to, too := transformOfKind(kind, to)
	if !known || !too {
		return false
	}
	base := v.value
	if !met {
		base = strings.TrimSpace(attrOf(key.n, key.name))
	}
	sum := mode == sumOfBy || attrOf(n, "additive") == "sum"
	var value string
	switch mode {
	case wholeTo:
		// To a function from the one the element has, and none at its start.
		if local == 0 {
			return false
		}
		sum = false
		args, same := strings.CutPrefix(base, kind+"(")
		if args, ok = strings.CutSuffix(args, ")"); same && ok && len(args) <= chargeStep && len(v.more) == 0 {
			from, same = transformOfKind(kind, args)
		}
		if !same {
			if base != "" || len(v.more) > 0 {
				if local < 0.5 {
					return false
				}
				value = to
				break
			}
			from = ""
		}
		value, _ = css.MixValues(from, to, 1-local, local)
	case sumOfBy:
		value, _ = css.MixValues(to, to, 0, local)
	case fromPlusBy:
		value, _ = css.MixValues(from, to, 1, local)
	case listed:
		value, _ = css.MixValues(from, to, 1-local, local)
	}
	if iteration > 0 && mode != wholeTo && attrOf(n, "accumulate") == "sum" {
		last, ok := transformOfKind(kind, list.at(list.n-1))
		if ok && mode == fromPlusBy {
			last, _ = css.MixValues(from, last, 1, 1)
		}
		if w, mixed := css.MixValues(value, last, 1, iteration); ok && mixed {
			value = w
		}
	}
	if !a.take(int64(len(value))+stepCost, 1) {
		return false
	}
	switch {
	case !sum:
		v.value, v.more = value, nil
	case !met && base == "":
		v.value = value
	default:
		v.value, v.more = base, append(v.more, value)
	}
	return true
}

// transformOfKind returns the transform function kind of the arguments v, those
// it leaves out filled in: two values that state different ones mix. None are
// those of no effect. It reports false for a number of them kind does not take.
func transformOfKind(kind, v string) (string, bool) {
	var args [3]float64
	n, ok := numbersInto(args[:], v)
	if !ok {
		return "", false
	}
	switch {
	case (kind == "translate" || kind == "scale") && n == 2, kind == "rotate" && n == 3, (kind == "skewX" || kind == "skewY") && n < 2:
	case kind == "translate" && n < 2:
		v += " 0"
	case kind == "scale" && n == 1:
		v += " " + v
	case kind == "scale" && n == 0:
		v = "1 1"
	case kind == "rotate" && n < 2:
		v += " 0 0"
	default:
		return "", false
	}
	switch {
	case n > 0 || kind == "scale":
	case kind == "translate" || kind == "rotate":
		v = "0" + v
	default:
		v = "0"
	}
	return kind + "(" + v + ")", true
}

// moveBy moves v along the animateMotion n, false where it does not.
func (a *animator) moveBy(n *html.Node, v *animatedValue, p, iteration float64) bool {
	m, ok := a.motion(n, p, iteration)
	if !ok {
		return false
	}
	if attrOf(n, "additive") == "sum" {
		m = m.Then(v.motion)
	}
	v.motion = m
	return true
}

// matrixText returns the transform function of m.
func matrixText(m typeset.Matrix) string {
	out := []byte("matrix(")
	for i, v := range [...]float64{m.A, m.B, m.C, m.D, m.E, m.F} {
		if i > 0 {
			out = append(out, ' ')
		}
		out = strconv.AppendFloat(out, v, 'g', -1, 64)
	}
	return string(append(out, ')'))
}

// motion returns the matrix the animateMotion n moves its element by at the
// progress p of the repetition iteration, false for none: along the path of its
// mpath, of its path attribute or through its values, at a steady speed unless
// its calcMode or its keyPoints say otherwise (SVG Animations 2, 3.5).
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 moves an element so along an mpath naming a
//     path, whose path data it takes as they are animated and whose transform
//     it ignores, and not along a circle. It turns it with rotate auto and
//     auto-reverse, and not with a number. It counts the lengths of all
//     subpaths, and reads keyPoints in any calcMode, with a keyTimes for each,
//     and does not move the element by others.
//   - probe, html: 5 of 24 prints at once of a path whose data an animate
//     moves show the element on the path as written, a frame late, and none of
//     12 where a set gives the data.
func (a *animator) motion(n *html.Node, p, iteration float64) (typeset.Matrix, bool) {
	points, keyed := attrOK(n, "keyPoints")
	d, count := p, 0
	if keyed {
		for v, ok := range keyNumbers(points) {
			if !ok || v < 0 || v > 1 {
				return typeset.Matrix{}, false
			}
			count++
		}
		i, local, ok := segmentOf(n, count, p)
		if !ok || strings.TrimSpace(attrOf(n, "keyTimes")) == "" {
			return typeset.Matrix{}, false
		}
		at := 0
		for v := range keyNumbers(points) {
			if at == i {
				d = v
			} else if at == i+1 && local > 0 {
				d = float64(d*(1-local)) + float64(v*local)
			}
			at++
		}
	}
	var place motionPlace
	tp, along := a.motionPath(n)
	switch {
	case tp != nil:
		place.at, place.end = tp.segs[0].a, tp.segs[len(tp.segs)-1].b
		if tp.length > 0 {
			place.at, place.angle, _ = tp.at(min(max(d, 0), 1) * tp.length)
		}
	case along:
		var ok bool
		if place, ok = placeAlong(n, p, d, keyed); !ok {
			return typeset.Matrix{}, false
		}
	default:
		return typeset.Matrix{}, false
	}
	pt, angle := place.at, place.angle
	if iteration > 0 && attrOf(n, "accumulate") == "sum" {
		pt.X, pt.Y = pt.X+float64(iteration*place.end.X), pt.Y+float64(iteration*place.end.Y)
	}
	m := typeset.Translate(pt.X, pt.Y)
	switch turn := strings.TrimSpace(attrOf(n, "rotate")); turn {
	case "auto-reverse":
		angle += math.Pi
		fallthrough
	case "auto":
		sin, cos := detmath.Sincos(angle)
		m = typeset.Matrix{A: cos, B: sin, C: -sin, D: cos}.Then(m)
	}
	return m, true
}

// motionPlace is a place along the values of an animateMotion, the direction
// they take there and their last.
type motionPlace struct {
	at, end typeset.Point
	angle   float64
}

// placeAlong returns the place the values of the animateMotion n have at the
// progress p, d being the part of their length passed where keyed, and where the
// speed is steady. It reads the values twice, and keeps none.
func placeAlong(n *html.Node, p, d float64, keyed bool) (motionPlace, bool) {
	list, mode := valuesOf(n)
	if mode == wholeTo || mode == sumOfBy {
		list = valueList{from: "0,0", to: list.to, n: 2}
	}
	i, local := -1, 0.0
	if calc := strings.TrimSpace(attrOf(n, "calcMode")); !keyed && calc != "" && calc != "paced" {
		var ok bool
		if i, local, ok = segmentOf(n, list.n, p); !ok {
			return motionPlace{}, false
		}
	}
	// walk calls f with each segment and the length before it.
	walk := func(f func(k int, s pathSegment) bool) bool {
		var last typeset.Point
		length := 0.0
		for k, v := range list.each() {
			var xy [2]float64
			if count, ok := numbersInto(xy[:], v); !ok || count != 2 {
				return false
			}
			pt := typeset.Point{X: xy[0], Y: xy[1]}
			if k == 1 && mode == fromPlusBy {
				pt.X, pt.Y = pt.X+last.X, pt.Y+last.Y
			}
			if k == 0 {
				last = pt
			}
			s := pathSegment{a: last, b: pt, at: length, len: detmath.Hypot(pt.X-last.X, pt.Y-last.Y)}
			if !f(k, s) {
				return true
			}
			last, length = pt, length+s.len
		}
		return true
	}
	var place motionPlace
	length, target := 0.0, 0.0
	if ok := list.n > 0 && walk(func(k int, s pathSegment) bool {
		length, place.end = s.at+s.len, s.b
		if k == 0 {
			place.at = s.a
		}
		if k == i {
			target = length
		} else if k == i+1 && local > 0 {
			target = float64(target*(1-local)) + float64(length*local)
		}
		return true
	}); !ok || !numeric.Finite(length) {
		return motionPlace{}, false
	}
	if length == 0 {
		return place, true
	}
	if i < 0 {
		target = min(max(d, 0), 1) * length
	}
	walk(func(_ int, s pathSegment) bool {
		if s.len == 0 {
			return true
		}
		t := min((target-s.at)/s.len, 1)
		place.at = typeset.Point{X: s.a.X + float64(t*(s.b.X-s.a.X)), Y: s.a.Y + float64(t*(s.b.Y-s.a.Y))}
		place.angle = detmath.Atan2(s.b.Y-s.a.Y, s.b.X-s.a.X)
		return s.at+s.len < target
	})
	return place, true
}

// each iterates the values.
func (l valueList) each() iter.Seq2[int, string] {
	return func(yield func(int, string) bool) {
		if !l.values {
			_ = yield(0, l.from) && l.n > 1 && yield(1, l.to)
			return
		}
		rest := l.text
		for i := range l.n {
			var v string
			v, rest, _ = strings.Cut(rest, ";")
			if !yield(i, v) {
				return
			}
		}
	}
}

// motionPath returns the path of the animateMotion n, nil for none; along
// reports that its values are the path.
func (a *animator) motionPath(n *html.Node) (tp *textPath, along bool) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || c.Data != "mpath" {
			continue
		}
		id, _ := strings.CutPrefix(strings.TrimSpace(href(c)), "#")
		el := a.byID(id)
		if el == nil || el.Data != "path" {
			return nil, false
		}
		tp, met := a.paths[el]
		if !met {
			if a.paths == nil {
				a.paths = map[*html.Node]*textPath{}
			}
			d := attrOf(el, "d")
			if v := a.values[targetKey{el, "d"}]; v != nil {
				d = v.value
			}
			tp = a.path(d)
			a.paths[el] = tp
		}
		return tp, false
	}
	if d, ok := attrOK(n, "path"); ok {
		return a.path(d), false
	}
	return nil, true
}

// line adds the straight segment from a to b to the path.
func (tp *textPath) line(a, b typeset.Point) {
	l := detmath.Hypot(b.X-a.X, b.Y-a.Y)
	tp.segs = append(tp.segs, pathSegment{a: a, b: b, at: tp.length, len: l})
	tp.length += l
}

// path returns the path of the path data d, nil for one that draws nothing.
func (a *animator) path(d string) *textPath {
	room := func(n int) bool { return a.take(int64(n), segmentCost) }
	ops, _ := parsePath(d, room) // what precedes an error is a path
	tp := &textPath{}
	if tp.flatten(ops, room); !numeric.Finite(tp.length) {
		return nil
	}
	if len(tp.segs) == 0 {
		if len(ops) == 0 {
			return nil
		}
		tp.line(ops[0].P[0], ops[0].P[0])
	}
	return tp
}
