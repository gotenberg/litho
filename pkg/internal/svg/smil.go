package svg

import (
	"cmp"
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

// Animate gives the elements under root what their animation elements give them
// (SVG Animations 2) at the moment css.AnimationTime names, in their own
// attributes: a property over the ones they declare, in the style attribute,
// and the place of an animateMotion in one of its own, [motionOf]. It clears
// the animation elements, which apply once. mem is charged for the values.
//
// An animation applies while it runs, and after its end where its fill freezes
// it. AnimationsAtStart takes the document at time zero, an animation that
// begins later giving nothing. AnimationsAtEnd takes each animation finished,
// one that never ends at the end of its first repetition; one that waits for
// an event has not begun.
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
//     offset or the begin or the end of another, by the first interval that
//     ends after time zero; it ignores a begin it cannot parse, keyTimes that
//     do not match the values, animate on a transform and an xlink:href, and
//     it ends an animation without fill.
func Animate(root *html.Node, at css.AnimationTime, mem *limits.Budget) {
	if at == css.AnimationsOff {
		return
	}
	a := &animator{atEnd: at == css.AnimationsAtEnd, root: root, mem: mem}
	for n := range root.Descendants() {
		if n.Namespace == "svg" && len(n.Attr) > 0 && animationElements[n.Data] {
			a.list = append(a.list, &animation{n: n})
		}
	}
	if len(a.list) == 0 || !mem.Take(int64(len(a.list)), animationCost, "SVG animations") {
		return
	}
	a.apply()
	mem.Release(a.held)
	for _, an := range a.list {
		an.n.Attr = nil
	}
}

// animationCost is what the memory budget is charged for an animation element.
const animationCost = 256

// animationElements are the elements that animate another.
var animationElements = map[string]bool{"animate": true, "set": true, "animateTransform": true, "animateMotion": true}

// motionKey is the key of the attribute, in a namespace of litho's own, that
// holds the matrix an animateMotion moves its element by.
const motionKey = "motion"

// motionOf returns the matrix an animateMotion moves n by, outside of every
// transform of its own (SVG Animations 2, 3.5), the identity for none.
func motionOf(n *html.Node) typeset.Matrix {
	if v := attrNS(n, "litho", motionKey); v != "" {
		m, _ := parseTransform(v) // written by apply
		return m
	}
	return identity
}

// animation is an animation element and the interval it runs in, in seconds of
// the document's time.
type animation struct {
	n *html.Node
	// begin and duration are those of its interval; never reports one that
	// has none.
	begin, duration float64
	never           bool
	state           uint8 // of its interval: unknown, being read, read
	// simple is its simple duration, infinite for one that is indefinite.
	simple float64
}

// The states of [animation.state].
const (
	intervalUnknown uint8 = iota
	intervalOpen
	intervalKnown
)

// animator applies the animation elements of a tree.
type animator struct {
	mem *limits.Budget
	// held is what it holds for the paths, which it gives back at its end.
	held  int64
	atEnd bool
	root  *html.Node
	list  []*animation
	// ids holds the first element of each id, byNode the animation of each
	// animation element, and paths the path data met; nil until asked for.
	ids    map[string]*html.Node
	byNode map[*html.Node]*animation
	paths  map[*html.Node]*textPath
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

// targetKey is an attribute of an element that animations set.
type targetKey struct {
	n    *html.Node
	name string
}

// apply sets the attributes the animations of a change.
func (a *animator) apply() {
	for _, an := range a.list {
		a.interval(an, 0)
	}
	// Those that begin later take precedence, then those that come later
	// (SVG Animations 2, 2.10).
	order := slices.Clone(a.list)
	slices.SortStableFunc(order, func(x, y *animation) int { return cmp.Compare(x.begin, y.begin) })
	values := map[targetKey][]byte{}
	var keys []targetKey
	for _, an := range order {
		p, iteration, ok := a.progress(an)
		if !ok {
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
		cur, met := values[key]
		var next []byte
		if next, ok = a.value(an, key, cur, met, p, iteration); !ok {
			continue
		}
		if !a.mem.Take(int64(max(len(next)-len(cur), 0))+1, 1, "SVG animations") {
			return
		}
		if !met {
			keys = append(keys, key)
		}
		values[key] = next
	}
	styles := map[*html.Node]*strings.Builder{}
	var styled []*html.Node
	for _, k := range keys {
		v := string(values[k])
		switch {
		case k.name == motionKey:
			setAttr(k.n, "litho", motionKey, v)
		case declares(k.n, k.name):
			if strings.ContainsAny(v, ";{}!\\") || strings.Contains(v, "/*") {
				continue
			}
			b := styles[k.n]
			if b == nil {
				b = &strings.Builder{}
				b.WriteString(attrOf(k.n, "style"))
				styles[k.n], styled = b, append(styled, k.n)
			}
			b.WriteString(";" + k.name + ":" + v)
			if _, err := strconv.ParseFloat(v, 64); err == nil && (bareLengths[k.name] || css.SVGGeometry(k.n.Data, k.name)) {
				b.WriteString("px")
			}
		default:
			setAttr(k.n, "", k.name, v)
		}
	}
	for _, n := range styled {
		setAttr(n, "", "style", styles[n].String())
	}
}

// bareLengths are the properties whose attribute takes a number without a unit
// for pixels, and whose declaration does not, as those of the geometry.
var bareLengths = map[string]bool{"font-size": true, "letter-spacing": true, "word-spacing": true, "baseline-shift": true}

// declares reports whether the animation of the attribute name of n is that of
// a property, which wins over the declarations of n. Those of a transform (SVG
// 2, 8.5) and of path data, which a declaration writes otherwise, are not.
func declares(n *html.Node, name string) bool {
	return name != "transform" && name != "d" && (css.SVGAttribute(name) || css.SVGGeometry(n.Data, name))
}

// animatable reports whether the animation element el sets the attribute name.
func animatable(el, name string) bool {
	switch name {
	case "transform", "gradientTransform", "patternTransform":
		return el == "animateTransform"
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

// setAttr sets an attribute of n, in a list of its own: a copy of the tree may
// share the one n has.
func setAttr(n *html.Node, ns, key, v string) {
	list := slices.DeleteFunc(slices.Clone(n.Attr), func(a html.Attribute) bool { return a.Namespace == ns && a.Key == key })
	list = append(list, html.Attribute{Namespace: ns, Key: key, Val: v})
	n.Attr = list
}

// maxSyncChain bounds the animations that begin by one another in a chain:
// the ones past it do not begin. Anti-DoS guard, not spec-mandated.
const maxSyncChain = 1000

// interval reads the interval of an: the first that ends after time zero (SVG
// Animations 2, 2.3).
func (a *animator) interval(an *animation, depth int) {
	if an.state != intervalUnknown {
		return
	}
	an.state, an.never = intervalOpen, true
	defer func() { an.state = intervalKnown }()
	an.simple = math.Inf(1)
	if d, ok := clock(attrOf(an.n, "dur")); ok && d > 0 {
		an.simple = d
	}
	active := an.simple
	count, counted := attrOK(an.n, "repeatCount")
	repeat, timed := attrOK(an.n, "repeatDur")
	if n, err := strconv.ParseFloat(strings.TrimSpace(count), 64); counted && err == nil && n > 0 {
		active *= n
	} else if counted && strings.TrimSpace(count) == "indefinite" {
		active = math.Inf(1)
	}
	if timed {
		if d, ok := clock(repeat); ok && d > 0 {
			if !counted {
				active = d
			}
			active = min(active, d)
		} else if !counted {
			active = math.Inf(1)
		}
	}
	if d, ok := clock(attrOf(an.n, "max")); ok && d > 0 {
		active = min(active, d)
	}
	ends := []float64(nil)
	for v := range strings.SplitSeq(attrOf(an.n, "end"), ";") {
		if t, ok := offset(v); ok {
			ends = append(ends, t)
		}
	}
	consider := func(begin float64) {
		d := active
		for _, e := range ends {
			if e >= begin {
				d = min(d, e-begin)
			}
		}
		if begin+d > 0 && (an.never || begin < an.begin) {
			an.never, an.begin, an.duration = false, begin, d
		}
	}
	begins, ok := attrOK(an.n, "begin")
	if !ok {
		begins = "0"
	}
	var synced []string
	for v := range strings.SplitSeq(begins, ";") {
		if t, ok := offset(v); ok {
			consider(t)
		} else {
			synced = append(synced, v)
		}
	}
	if !an.never && an.begin <= 0 || depth == maxSyncChain {
		return
	}
	for _, v := range synced {
		if base, atEnd, shift, ok := a.syncBase(v); ok {
			if a.interval(base, depth+1); base.state == intervalKnown && !base.never {
				if atEnd {
					shift += base.duration
				}
				if t := base.begin + shift; !math.IsInf(t, 0) {
					consider(t)
				}
			}
		}
	}
}

// syncBase parses a begin that names another animation, id.begin or id.end,
// with an offset (SVG Animations 2, 2.4.4).
func (a *animator) syncBase(v string) (base *animation, atEnd bool, shift float64, ok bool) {
	v = strings.TrimSpace(v)
	i := strings.LastIndex(v, ".begin")
	if j := strings.LastIndex(v, ".end"); j > i {
		i, atEnd = j, true
	}
	if i <= 0 {
		return nil, false, 0, false
	}
	n := a.byID(v[:i])
	rest := strings.TrimPrefix(strings.TrimPrefix(v[i:], ".begin"), ".end")
	if rest = strings.TrimSpace(rest); rest != "" {
		if shift, ok = offset(rest); !ok || rest[0] != '+' && rest[0] != '-' {
			return nil, false, 0, false
		}
	}
	if a.byNode == nil {
		a.byNode = make(map[*html.Node]*animation, len(a.list))
		for _, an := range a.list {
			a.byNode[an.n] = an
		}
	}
	base = a.byNode[n]
	return base, atEnd, shift, base != nil
}

// progress returns the progress of an in its simple duration and the
// repetitions before it, false where it has no effect (SVG Animations 2, 2.6
// and 2.7).
func (a *animator) progress(an *animation) (p, iteration float64, ok bool) {
	t := -an.begin
	switch {
	case an.never || t < 0 && !a.atEnd:
		return 0, 0, false
	case a.atEnd && math.IsInf(an.duration, 1):
		if t = 0; !math.IsInf(an.simple, 1) {
			return 1, 0, true
		}
	case a.atEnd:
		if attrOf(an.n, "fill") != "freeze" {
			return 0, 0, false
		}
		t = an.duration
	}
	if math.IsInf(an.simple, 1) {
		return 0, 0, true
	}
	p = t / an.simple
	if whole := math.Round(p); a.atEnd && math.Abs(p-whole) < 1e-9 {
		p = whole
	}
	iteration = math.Floor(p)
	p -= iteration
	if p == 0 && a.atEnd && iteration > 0 {
		p, iteration = 1, iteration-1
	}
	return p, iteration, true
}

// value returns the value an gives key at the progress p of the repetition
// iteration, over cur, the one the animations before it gave where met, false
// where it gives none.
func (a *animator) value(an *animation, key targetKey, cur []byte, met bool, p, iteration float64) ([]byte, bool) {
	if an.n.Data == "set" {
		v, ok := attrOK(an.n, "to")
		return []byte(strings.TrimSpace(v)), ok
	}
	if an.n.Data == "animateMotion" {
		m, ok := a.motion(an.n, p, iteration)
		if !ok {
			return nil, false
		}
		out := []byte("matrix(")
		for i, v := range [...]float64{m.A, m.B, m.C, m.D, m.E, m.F} {
			if i > 0 {
				out = append(out, ' ')
			}
			out = strconv.AppendFloat(out, v, 'g', -1, 64)
		}
		out = append(out, ')')
		if attrOf(an.n, "additive") == "sum" {
			return append(append(cur, ' '), out...), true
		}
		return out, true
	}
	kind := ""
	if an.n.Data == "animateTransform" {
		kind = cmp.Or(strings.TrimSpace(attrOf(an.n, "type")), "translate")
		if transformArgs[kind] == 0 {
			return nil, false
		}
	}
	base := ""
	if !met {
		base = cmp.Or(strings.TrimSpace(attrOf(key.n, key.name)), css.SVGInitial(key.name))
	}
	list, sum, whole := valuesOf(an.n)
	if len(list) == 0 {
		return nil, false
	}
	if kind != "" {
		for i := range list {
			list[i] = kind + "(" + padArgs(kind, list[i]) + ")"
		}
	}
	if whole {
		// To a value from the one the element has, and none at its start. One
		// too long to mix with it stays, uncopied, for half of the way.
		if p == 0 || p < 0.5 && len(cur)+len(base) > 64*(len(list[0])+8) {
			return nil, false
		}
		if met {
			base = string(cur)
		}
		if args, ok := strings.CutPrefix(base, kind+"("); ok && kind != "" && strings.Count(args, "(") == 0 {
			base = kind + "(" + padArgs(kind, strings.TrimRight(args, ") ")) + ")"
		}
		list, sum = []string{base, list[0]}, false
	}
	v, ok := frameOf(an.n, list, p)
	if !ok {
		return nil, false
	}
	if iteration > 0 && !whole && attrOf(an.n, "accumulate") == "sum" {
		if w, ok := css.MixValues(v, list[len(list)-1], 1, iteration); ok {
			v = w
		}
	}
	switch {
	case !sum && attrOf(an.n, "additive") != "sum" || whole:
	case kind != "":
		return append(append(append(cur, base...), ' '), v...), true
	case met:
		base = string(cur)
		fallthrough
	default:
		if w, ok := css.MixValues(base, v, 1, 1); ok && base != "" {
			v = w
		}
	}
	return []byte(v), true
}

// valuesOf returns the values of an animation element: those of values, else
// from and to, or from and the sum of from and by. sum reports by without from,
// which adds to the value the element has, from nothing to by, and whole to
// without from, its one value (SVG Animations 2, 2.8).
func valuesOf(n *html.Node) (list []string, sum, whole bool) {
	if v, ok := attrOK(n, "values"); ok {
		for s := range strings.SplitSeq(v, ";") {
			list = append(list, strings.TrimSpace(s))
		}
		if list[len(list)-1] == "" {
			list = list[:len(list)-1]
		}
		return list, false, false
	}
	from, starts := attrOK(n, "from")
	to, ends := attrOK(n, "to")
	by, adds := attrOK(n, "by")
	from, to, by = strings.TrimSpace(from), strings.TrimSpace(to), strings.TrimSpace(by)
	switch {
	case starts && ends:
		return []string{from, to}, false, false
	case ends:
		return []string{to}, false, true
	case !adds:
		return nil, false, false
	case starts:
		if to, ends = css.MixValues(from, by, 1, 1); !ends {
			return nil, false, false
		}
		return []string{from, to}, false, false
	}
	zero, ok := css.MixValues(by, by, 0.5, -0.5)
	if !ok {
		return nil, false, false
	}
	return []string{zero, by}, true, false
}

// frameOf returns the value of an animation element whose values are list at
// the progress p of its simple duration, false when its keyTimes or keySplines
// are not valid.
func frameOf(n *html.Node, list []string, p float64) (string, bool) {
	i, local, ok := segmentOf(n, len(list), p)
	if !ok {
		return "", false
	}
	if i+1 < len(list) && local > 0 {
		if v, ok := css.MixValues(list[i], list[i+1], 1-local, local); ok {
			return v, true
		}
		if local >= 0.5 {
			i++
		}
	}
	return list[i], true
}

// segmentOf returns the index of the value an animation element of n values has
// passed at the progress p, and the eased progress from it to the next (SVG
// Animations 2, 2.8.3). The values of calcMode paced are taken evenly spaced.
func segmentOf(el *html.Node, n int, p float64) (i int, local float64, ok bool) {
	mode := strings.TrimSpace(attrOf(el, "calcMode"))
	times, timed := numbersOf(attrOf(el, "keyTimes"), n)
	if timed = timed && mode != "paced"; timed {
		if len(times) != n || times[0] != 0 || !slices.IsSorted(times) || times[n-1] > 1 || mode != "discrete" && times[n-1] != 1 {
			return 0, 0, false
		}
	}
	at := func(i int) float64 {
		switch {
		case timed:
			return times[i]
		case mode == "discrete":
			return float64(i) / float64(n)
		}
		return float64(i) / float64(max(n-1, 1))
	}
	i = sort.Search(n, func(i int) bool { return at(i) > p }) - 1
	if mode == "discrete" || n == 1 {
		return i, 0, true
	}
	if i = min(i, n-2); at(i+1) > at(i) {
		local = min((p-at(i))/(at(i+1)-at(i)), 1)
	}
	if mode == "spline" {
		splines := strings.Split(strings.TrimRight(strings.TrimSpace(attrOf(el, "keySplines")), ";"), ";")
		if len(splines) != n-1 {
			return 0, 0, false
		}
		c, ok := numbersOf(splines[i], 4)
		if !ok || len(c) != 4 || slices.Min(c) < 0 || slices.Max(c) > 1 {
			return 0, 0, false
		}
		local = css.SplineEasing(c[0], c[1], c[2], c[3], local)
	}
	return i, local, true
}

// numbersOf returns the numbers of a list separated by semicolons, commas or
// white space, false where it is empty, not valid or longer than limit.
func numbersOf(s string, limit int) ([]float64, bool) {
	if strings.TrimSpace(s) == "" {
		return nil, false
	}
	return parseNumberList(strings.ReplaceAll(strings.TrimRight(strings.TrimSpace(s), "; "), ";", " "), limit)
}

// transformArgs are the most arguments each type of animateTransform takes.
var transformArgs = map[string]int{"translate": 2, "scale": 2, "rotate": 3, "skewX": 1, "skewY": 1}

// padArgs returns the arguments v of the transform function kind with the ones
// it leaves out: two values that state different ones mix.
func padArgs(kind, v string) string {
	args, ok := numbersOf(v, 3)
	switch {
	case !ok:
	case kind == "translate" && len(args) == 1:
		return v + " 0"
	case kind == "scale" && len(args) == 1:
		return v + " " + v
	case kind == "rotate" && len(args) == 1:
		return v + " 0 0"
	}
	return v
}

// motion returns the matrix the animateMotion n moves its element by at the
// progress p of the repetition iteration, false for none: along the path of its
// mpath, of its path attribute or through its values, at a steady speed unless
// its calcMode or its keyPoints say otherwise (SVG Animations 2, 3.5).
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 moves an element so along an mpath naming a
//     path, whose transform it ignores, and not along a circle. It turns it
//     with rotate auto and auto-reverse, and not with a number. It counts the
//     lengths of all subpaths, and reads keyPoints in any calcMode.
func (a *animator) motion(n *html.Node, p, iteration float64) (typeset.Matrix, bool) {
	tp, stops := a.motionPath(n)
	if tp == nil {
		return typeset.Matrix{}, false
	}
	d := p
	if points, ok := numbersOf(attrOf(n, "keyPoints"), math.MaxInt); ok {
		i, local, ok := segmentOf(n, len(points), p)
		if !ok {
			return typeset.Matrix{}, false
		}
		if d = points[i]; local > 0 {
			d = float64(d*(1-local)) + float64(points[i+1]*local)
		}
	} else if mode := strings.TrimSpace(attrOf(n, "calcMode")); stops != nil && mode != "" && mode != "paced" {
		i, local, ok := segmentOf(n, len(stops), p)
		if !ok {
			return typeset.Matrix{}, false
		}
		if d = stops[i]; local > 0 {
			d = float64(d*(1-local)) + float64(stops[i+1]*local)
		}
	}
	pt, angle := tp.segs[0].a, 0.0
	if tp.length > 0 {
		pt, angle, _ = tp.at(min(max(d, 0), 1) * tp.length)
	}
	if iteration > 0 && attrOf(n, "accumulate") == "sum" {
		end := tp.segs[len(tp.segs)-1].b
		pt.X, pt.Y = pt.X+float64(iteration*end.X), pt.Y+float64(iteration*end.Y)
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

// motionPath returns the path of the animateMotion n, nil for none, and where
// it goes through values, the place of each along it, from 0 to 1.
func (a *animator) motionPath(n *html.Node) (*textPath, []float64) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || c.Data != "mpath" {
			continue
		}
		id, _ := strings.CutPrefix(strings.TrimSpace(href(c)), "#")
		el := a.byID(id)
		if el == nil || el.Data != "path" {
			return nil, nil
		}
		tp, met := a.paths[el]
		if !met {
			if a.paths == nil {
				a.paths = map[*html.Node]*textPath{}
			}
			tp = a.path(attrOf(el, "d"))
			a.paths[el] = tp
		}
		return tp, nil
	}
	if d, ok := attrOK(n, "path"); ok {
		return a.path(d), nil
	}
	list, _, whole := valuesOf(n)
	if whole {
		list = append([]string{"0,0"}, list...)
	}
	tp := &textPath{}
	var stops []float64
	var last typeset.Point
	for i, v := range list {
		xy, ok := numbersOf(v, 2)
		if !ok || len(xy) != 2 {
			return nil, nil
		}
		pt := typeset.Point{X: xy[0], Y: xy[1]}
		if i > 0 && pt != last {
			tp.line(last, pt)
		}
		last, stops = pt, append(stops, tp.length)
	}
	if len(tp.segs) == 0 {
		if len(list) == 0 {
			return nil, nil
		}
		tp.line(last, last)
	}
	for i := range stops {
		stops[i] /= max(tp.length, math.SmallestNonzeroFloat64)
	}
	return tp, stops
}

// line adds the straight segment from a to b to the path.
func (tp *textPath) line(a, b typeset.Point) {
	l := detmath.Hypot(b.X-a.X, b.Y-a.Y)
	tp.segs = append(tp.segs, pathSegment{a: a, b: b, at: tp.length, len: l})
	tp.length += l
}

// path returns the path of the path data d, nil for one that draws nothing.
func (a *animator) path(d string) *textPath {
	room := func(n int) bool {
		if !a.mem.Take(int64(n), segmentCost, "SVG animations") {
			return false
		}
		a.held += int64(n) * segmentCost
		return true
	}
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

// clock parses a clock value in seconds (SVG Animations 2, 2.4.4): a number
// with a unit or not, or minutes or hours of two digits.
func clock(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if strings.IndexByte(s, ':') == 2 {
		total := 0.0
		parts := strings.Split(s, ":")
		if len(parts) > 3 {
			return 0, false
		}
		for i, p := range parts {
			v, err := strconv.ParseFloat(p, 64)
			if err != nil || v < 0 || i < len(parts)-1 && len(p) != 2 || i > 0 && v >= 60 {
				return 0, false
			}
			total = float64(total*60) + v
		}
		return total, true
	}
	unit := 1.0
	for _, u := range [...]struct {
		name string
		s    float64
	}{{"ms", 1e-3}, {"min", 60}, {"h", 3600}, {"s", 1}} {
		if v, ok := strings.CutSuffix(s, u.name); ok {
			s, unit = v, u.s
			break
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	return v * unit, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

// offset parses a signed clock value.
func offset(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	sign := 1.0
	if v, ok := strings.CutPrefix(s, "-"); ok {
		s, sign = v, -1
	} else {
		s = strings.TrimPrefix(s, "+")
	}
	v, ok := clock(strings.TrimSpace(s))
	return sign * v, ok && !strings.HasPrefix(strings.TrimSpace(s), "-")
}
