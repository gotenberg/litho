package svg

import (
	"cmp"
	"container/heap"
	"context"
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
// an event has not begun. One under an element whose conditional attributes
// fail gives nothing.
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
func Animate(ctx context.Context, root *html.Node, at css.AnimationTime, mem *limits.Budget) {
	if at == css.AnimationsOff {
		return
	}
	a := &animator{ctx: ctx, atEnd: at == css.AnimationsAtEnd, root: root, mem: mem}
	for n := range root.Descendants() {
		if n.Namespace == "svg" && len(n.Attr) > 0 && animationElements[n.Data] {
			a.list = append(a.list, &animation{n: n})
		}
	}
	if len(a.list) == 0 || !a.take(int64(len(a.list)), animationCost) {
		return
	}
	a.schedule()
	a.apply()
	mem.Release(a.held)
	for _, an := range a.list {
		an.n.Attr = nil
	}
}

// take charges what the animations hold until [Animate] returns.
func (a *animator) take(count, cost int64) bool {
	if a.ctx.Err() != nil || !a.mem.Take(count, cost, "SVG animations") {
		return false
	}
	a.held += count * cost
	return true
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
	n     *html.Node
	index int // its place among the others
	// begin and end are those of its interval, infinite before they are
	// known, and active is the longest it lasts.
	begin, end, active float64
	// simple is its simple duration, infinite for one that is indefinite.
	simple float64
	// after is the last of its static ends that time zero has passed.
	after float64
	// ends are those the other animations gave it, and waits how many more
	// may; open reports an end that is not known, as that of an event.
	ends       []float64
	waits      int
	open       bool
	begun      bool
	ended      bool
	bounded    bool // an end it states ends it
	restricted bool // it states an end
	follows    bool // it waits for another animation
	never      bool
	followers  []follower
}

// follower is an animation that begins, or ends, with the begin or the end of
// another.
type follower struct {
	*animation

	ends, atEnd bool
	shift       float64
}

// followerCost is what the memory budget is charged for a [follower], with the
// moment it brings and the event that comes of it.
const followerCost = 80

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
	events events
	// around is the element [animator.drawn] was asked for last, and passed
	// its answer.
	around *html.Node
	passed bool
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

// apply sets the attributes the animations of a change.
func (a *animator) apply() {
	// Those that begin later take precedence, then those that come later
	// (SVG Animations 2, 2.10).
	order := slices.Clone(a.list)
	slices.SortStableFunc(order, func(x, y *animation) int { return cmp.Compare(x.begin, y.begin) })
	values := map[targetKey][]byte{}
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

// schedule finds the interval of every animation: the first that ends after
// time zero (SVG Animations 2, 2.3). It walks their begins and their ends in
// the order of time, so that those that begin or end by one another do in any
// order of the document, each once.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 ends a set by the begin of another animation,
//     at time zero too. A begin and an end of an interval that time zero has
//     passed bring nothing. An animation whose ends are all before its begin
//     does not run, and one that waits for an end that may never come does.
func (a *animator) schedule() {
	for i, an := range a.list {
		if i%1024 == 1023 && a.ctx.Err() != nil {
			return
		}
		if !a.read(an) {
			return
		}
	}
	for i, an := range a.list {
		an.index = i
		switch {
		case math.IsInf(an.begin, 1):
		case !an.follows && len(an.followers) == 0:
			a.start(an)
		default:
			a.events = append(a.events, event{at: an.begin, animation: an})
		}
	}
	heap.Init(&a.events)
	for i := 0; len(a.events) > 0; i++ {
		if i%1024 == 1023 && a.ctx.Err() != nil {
			break
		}
		e := heap.Pop(&a.events).(event) //nolint:forcetypeassert,errcheck // events holds nothing else
		an := e.animation
		switch {
		case e.ends && !an.ended && e.at == an.end:
			an.ended = true
		case !e.ends && !an.begun && e.at == an.begin && !an.never:
			a.start(an)
		default:
			continue
		}
		for _, f := range an.followers {
			if f.atEnd == e.ends && !an.never {
				a.follow(f, e.at+f.shift)
			}
		}
	}
	for _, an := range a.list {
		an.never = an.never || !an.begun || an.restricted && !an.bounded && !an.open && an.waits == 0
	}
	a.events = nil
}

// start begins the interval of an, which the first end after it closes.
func (a *animator) start(an *animation) {
	an.begun, an.end = true, an.begin+an.active
	consider := func(t float64) {
		if t >= an.begin {
			an.bounded, an.end = true, min(an.end, t)
		}
	}
	for v := range strings.SplitSeq(attrOf(an.n, "end"), ";") {
		if t, ok := offset(v); ok {
			consider(t)
		}
	}
	for _, t := range an.ends {
		consider(t)
	}
	if an.restricted && !an.bounded && !an.open && an.waits == 0 {
		an.never = true
		return
	}
	if len(an.followers) > 0 && !math.IsInf(an.end, 1) {
		heap.Push(&a.events, event{at: an.end, ends: true, animation: an})
	}
}

// follow gives f the moment t.
func (a *animator) follow(f follower, t float64) {
	an := f.animation
	switch {
	case f.ends:
		an.waits--
		if !an.begun {
			an.ends = append(an.ends, t)
		} else if t >= an.begin {
			if an.bounded = true; !an.ended && t < an.end {
				an.end = t
				heap.Push(&a.events, event{at: t, ends: true, animation: an})
			}
		}
	case !an.begun && t > max(-an.active, an.after) && t < an.begin:
		an.begin = t
		heap.Push(&a.events, event{at: t, animation: an})
	}
}

// read reads the timing of an, its begin the first its offsets give, and has it
// follow the animations it names. It reports false when the budget refuses.
func (a *animator) read(an *animation) bool {
	an.begin, an.end, an.simple, an.after = math.Inf(1), math.Inf(1), math.Inf(1), math.Inf(-1)
	if d, ok := clock(attrOf(an.n, "dur")); ok && d > 0 {
		an.simple = d
	}
	an.active = an.simple
	count, counted := attrOK(an.n, "repeatCount")
	repeat, timed := attrOK(an.n, "repeatDur")
	if count = strings.TrimSpace(count); count == "indefinite" {
		an.active = math.Inf(1)
	} else if n, ok := parseNumber(count); ok && n > 0 {
		an.active *= n
	}
	if timed {
		if d, ok := clock(repeat); ok && d > 0 {
			if !counted {
				an.active = d
			}
			an.active = min(an.active, d)
		} else if !counted {
			an.active = math.Inf(1)
		}
	}
	if d, ok := clock(attrOf(an.n, "max")); ok && d > 0 {
		an.active = min(an.active, d)
	}
	follow := func(v string, ends bool) (found, ok bool) {
		base, f, found := a.syncBase(v)
		if !found {
			return false, true
		}
		if f.animation, f.ends = an, ends; !a.take(1, followerCost) {
			return true, false
		}
		base.followers, an.follows = append(base.followers, f), true
		return true, true
	}
	if v, ok := attrOK(an.n, "end"); ok {
		an.restricted = true
		for v := range strings.SplitSeq(v, ";") {
			if t, ok := offset(v); ok {
				if t <= 0 {
					an.after = max(an.after, t)
				}
				continue
			}
			found, ok := follow(v, true)
			if !ok {
				return false
			}
			if found {
				an.waits++
			} else {
				an.open = true
			}
		}
	}
	begins, ok := attrOK(an.n, "begin")
	if !ok {
		begins = "0"
	}
	for v := range strings.SplitSeq(begins, ";") {
		if t, ok := offset(v); ok {
			if t > max(-an.active, an.after) {
				an.begin = min(an.begin, t)
			}
		} else if _, ok := follow(v, false); !ok {
			return false
		}
	}
	return true
}

// event is a moment an animation begins or ends at.
type event struct {
	at   float64
	ends bool
	*animation
}

// events are a heap of the events to come, the first in time and then in the
// document at its top.
type events []event

func (e events) Len() int { return len(e) }

func (e events) Less(i, j int) bool {
	return cmp.Or(cmp.Compare(e[i].at, e[j].at), cmp.Compare(e[i].index, e[j].index)) < 0
}

func (e events) Swap(i, j int) { e[i], e[j] = e[j], e[i] }

// Push and Pop are those of [heap.Interface].
func (e *events) Push(x any) { *e = append(*e, x.(event)) } //nolint:forcetypeassert,errcheck // events holds nothing else

func (e *events) Pop() any {
	last := len(*e) - 1
	x := (*e)[last]
	(*e)[last] = event{}
	*e = (*e)[:last]
	return x
}

// syncBase parses a moment that names another animation, id.begin or id.end,
// with an offset (SVG Animations 2, 2.4.4).
func (a *animator) syncBase(v string) (base *animation, f follower, ok bool) {
	v = strings.TrimSpace(v)
	i := strings.LastIndex(v, ".begin")
	if j := strings.LastIndex(v, ".end"); j > i {
		i, f.atEnd = j, true
	}
	if i <= 0 {
		return nil, f, false
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(v[i:], ".begin"), ".end")
	if rest = strings.TrimSpace(rest); rest != "" {
		if f.shift, ok = offset(rest); !ok || rest[0] != '+' && rest[0] != '-' {
			return nil, f, false
		}
	}
	if a.byNode == nil {
		a.byNode = make(map[*html.Node]*animation, len(a.list))
		for _, an := range a.list {
			a.byNode[an.n] = an
		}
	}
	base = a.byNode[a.byID(v[:i])]
	return base, f, base != nil
}

// progress returns the progress of an in its simple duration and the
// repetitions before it, false where it has no effect (SVG Animations 2, 2.6
// and 2.7).
func (a *animator) progress(an *animation) (p, iteration float64, ok bool) {
	t := -an.begin
	if an.never || t < 0 && !a.atEnd {
		return 0, 0, false
	}
	duration := an.end - an.begin
	if duration <= 0 {
		return 0, 0, false
	}
	ended := a.atEnd || t >= duration
	switch {
	case !ended:
	case math.IsInf(duration, 1):
		if t = 0; !math.IsInf(an.simple, 1) {
			return 1, 0, true
		}
	default:
		if attrOf(an.n, "fill") != "freeze" {
			return 0, 0, false
		}
		t = duration
	}
	if math.IsInf(an.simple, 1) {
		return 0, 0, true
	}
	p = t / an.simple
	if whole := math.Round(p); ended && math.Abs(p-whole) < 1e-9 {
		p = whole
	}
	iteration = math.Floor(p)
	p -= iteration
	if p == 0 && ended && iteration > 0 {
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
	v, ok := parseNumber(s)
	return v * unit, ok && !isWSP(s[len(s)-1]) && numeric.Finite(v)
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
