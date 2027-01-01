package css

import (
	"context"
	"slices"
	"strings"
	"sync"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// SVGStyles cascades the elements of the drawings of a document for package
// svg: the rules match, the origins, the layers and the specificities order
// the declarations, and var() takes its value, as for an HTML element, and
// package svg parses the values of the properties it draws with. An element
// is matched when it is asked for. It is safe for concurrent use.
type SVGStyles struct {
	mu *sync.Mutex
	cs *computeState
	// own indexes the rules that declare a property package svg reads,
	// hosts those that declare one of SVG alone, which the elements around
	// a drawing hand down to it, and custom those that declare a custom
	// property.
	own, hosts, custom selIndex
	// placed indexes the rules of own and custom whose selectors tell where
	// an element stands, which match an element a use element draws in a
	// tree of its own ([matcher.top]).
	placed selIndex
	// resets reports a custom property registered as not inherited, and file
	// that no [Computed] holds the document: what its style attributes warn
	// of is told here alone.
	resets, file bool
	// moves reports an @keyframes rule that sets a property package svg
	// reads, and movesHosts one that sets a property of SVG alone.
	moves, movesHosts bool
	// frames holds the keyframes of each rule that moved an element
	// ([SVGStyles.drawnKeyframes]).
	frames map[*keyframesRule][]drawnKeyframes
	// path holds the ancestors, the outermost first, whose features the
	// ancestor filter counts.
	path []*html.Node
	// hints and chain are the memory of [svgHints] and align, which the
	// next element takes over.
	hints []Declaration
	chain []*html.Node
	// nodes holds what the elements a use element draws declare, which it
	// may draw again, and vars the custom properties the elements met take
	// in the document.
	nodes map[svgNode]svgDecls
	vars  map[*html.Node]*SVGVars
	// declared holds the custom properties the elements met declare.
	declared map[svgNode]map[string][]token
	// texts holds the values declared under the custom properties textsOf,
	// substituted, by their first token, and textBytes what the budget
	// holds for them.
	texts     map[*token]string
	textsOf   *SVGVars
	textBytes int64
	// held counts the bytes the budget holds for the call under way.
	held int64
}

// svgNode is an element of a drawing in the tree of top, the element a use
// element draws that holds it, nil for the document.
type svgNode struct{ n, top *html.Node }

// SVGDeclaration is a declaration of an element of a drawing.
type SVGDeclaration struct {
	// Property is the lowercased name of the property, and Value its
	// value, var() substituted. A value that has none left computes as
	// unset ("unset").
	Property, Value string
	// Attribute reports a presentation attribute (SVG 2, 6.6).
	Attribute bool
	// Substituted reports a value that held var(): it computes as unset
	// when it is invalid (CSS Variables 1, 3.1).
	Substituted bool
	// Geometry reports a geometry property of the element ([SVGGeometry]).
	Geometry bool
	// Under and Weight are those of the step of an animation ([SVGStep]).
	// The steps come after the declarations, whose Weight is 0.
	Under, Weight float64
}

// SVGDeclared is what [SVGStyles.Declarations] returns.
type SVGDeclared struct {
	// Declarations are in ascending precedence: the last valid one of a
	// property wins. The slice is shared: it is not modified. A geometry
	// property is left out where its attribute alone can give its value.
	Declarations []SVGDeclaration
	// Geometry reports that Declarations, and not the attributes of the
	// element, give its geometry properties.
	Geometry bool
	// Held is what the memory budget holds for the values, which the
	// caller releases once it has read them.
	Held int64
	// Warnings tell of the values that passed a limit and, in an SVG file,
	// of the declarations its style attribute drops.
	Warnings []Warning
}

// svgDecls are the declarations the cascade of one element keeps.
type svgDecls struct {
	list []SVGDeclaration
	// pending holds the values of list that wait for the element's custom
	// properties, by their place in it, nil for none.
	pending map[int]svgPending
	// geometry is [SVGDeclared.Geometry].
	geometry bool
}

// svgPending is the value of a property that waits for the custom properties
// of its element: that of the property declared, or of its longhand of index
// part when it is a shorthand.
type svgPending struct {
	v        []token
	declared string
	part     int
}

// svgLonghands are the longhands package svg reads of each shorthand it
// knows: [SVGStyles] hands it those alone.
var svgLonghands = map[string][]string{
	"marker": {"marker-end", "marker-mid", "marker-start"},
	"font":   {"font-style", "font-weight", "font-size", "font-family"},
	// text-decoration-color is left out: it changes nothing in SVG.
	"text-decoration": {"text-decoration-line", "text-decoration-style", "text-decoration-thickness"},
}

// svgText returns the text of the value v of the property name for package
// svg: for a font or a text-decoration shorthand, those of its longhands
// ([svgPart]), "" when it is not valid.
func svgText(name string, v []token) string {
	if _, wide := wideKeyword(significant(v)); name != "font" && name != "text-decoration" || wide {
		return tokenText(v)
	}
	var texts [][]token
	var ok bool
	if c := (&declCtx{quiet: true}); name == "font" {
		var t fontTexts
		_, t, ok = readFont(significant(v), c)
		texts = t[:]
	} else {
		var t decorationTexts
		_, t, ok = readTextDecoration(significant(v), c)
		texts = t[:]
	}
	if !ok {
		return ""
	}
	var b strings.Builder
	for i, t := range texts {
		if i > 0 {
			b.WriteByte(0)
		}
		if t == nil {
			b.WriteString("initial")
			continue
		}
		b.WriteString(tokenText(t))
	}
	return b.String()
}

// svgPart returns the value of the longhand of index i in a text of [svgText]:
// they are apart by a NUL, which no text of CSS holds (CSS Syntax 3, 3.3), or
// all take the same value.
func svgPart(text string, i int) string {
	if strings.IndexByte(text, 0) < 0 {
		return text
	}
	for range i {
		_, text, _ = strings.Cut(text, "\x00")
	}
	text, _, _ = strings.Cut(text, "\x00")
	return text
}

// svgAttributes are the presentation attributes package svg reads (SVG 2,
// 6.6; CSS Masking 1, 7.1 for mask-type), which map to the property of the
// same name. mix-blend-mode and isolation have none (CSS Compositing 1, 3.2
// and 3.3).
var svgAttributes = map[string]bool{
	"fill": true, "fill-opacity": true, "fill-rule": true, "stroke": true, "stroke-width": true,
	"stroke-opacity": true, "stroke-linecap": true, "stroke-linejoin": true, "stroke-miterlimit": true,
	"stroke-dasharray": true, "stroke-dashoffset": true, "opacity": true, "visibility": true,
	"display": true, "color": true, "clip-path": true, "clip-rule": true, "stop-color": true,
	"stop-opacity": true, "mask": true, "filter": true, "marker-start": true, "marker-mid": true,
	"marker-end": true, "overflow": true, "font-family": true, "font-size": true,
	"font-weight": true, "font-style": true, "text-anchor": true, "mask-type": true,
	"flood-color": true, "flood-opacity": true, "color-interpolation-filters": true,
	"lighting-color": true, "paint-order": true, "vector-effect": true, "shape-rendering": true,
	"transform": true, "transform-origin": true, "letter-spacing": true, "word-spacing": true,
	"text-decoration": true, "dominant-baseline": true, "alignment-baseline": true, "baseline-shift": true,
	"writing-mode": true, "direction": true,
}

// svgGeometry are the geometry properties and the elements each applies to,
// whose attributes of the same name are their presentation attributes (SVG
// 2, 6.7 and 10). The x, y, width and height of an svg element stay
// attributes, as Chromium draws them, departing from SVG 2, 5.1.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (gotenberg/gotenberg:9.4.1) draws a
//     circle, an ellipse, a rect, a path, an image and a use by the cx,
//     cy, r, rx, ry, x, y, width, height and d its style sheet sets over
//     their attributes, unitless numbers, percentages and em included,
//     an important rule over the style attribute, rx auto as ry, a rect
//     of width auto not at all and d none as no path; it keeps a text's
//     x and y and a nested svg's x, y, width and height from their
//     attributes. It draws a circle whose r attribute is var(--w) and a
//     rect whose width attribute is calc(10px + 20px), and a rect of
//     all: unset not at all.
var svgGeometry = map[string][]string{
	"cx":     {"circle", "ellipse"},
	"cy":     {"circle", "ellipse"},
	"r":      {"circle"},
	"rx":     {"ellipse", "rect"},
	"ry":     {"ellipse", "rect"},
	"x":      {"rect", "image", "use", "foreignObject"},
	"y":      {"rect", "image", "use", "foreignObject"},
	"width":  {"rect", "image", "use", "foreignObject"},
	"height": {"rect", "image", "use", "foreignObject"},
	"d":      {"path"},
}

// SVGGeometry reports whether the attribute key of the element name is the
// presentation attribute of a geometry property.
func SVGGeometry(name, key string) bool { return slices.Contains(svgGeometry[key], name) }

// SVGStyles returns the styles of the drawings of a document whose styles
// computed holds, computed with opts; nil for a document without any, an SVG
// file. mem is charged for what it keeps. The sheets of r are parsed with
// [ParseOptions.SVG].
func (r *Resolver) SVGStyles(mem *limits.Budget, opts ComputeOptions, computed *Computed) *SVGStyles {
	s := &SVGStyles{file: computed == nil, mu: new(sync.Mutex), nodes: map[svgNode]svgDecls{}, vars: map[*html.Node]*SVGVars{}, declared: map[svgNode]map[string][]token{}}
	opts.Hints = func(n *html.Node) []Declaration {
		s.hints = svgHints(n, s.hints[:0])
		return s.hints
	}
	cs := &computeState{
		r: r, opts: opts, m: newMatcher(opts.Lang, 0, opts.Mode == Quirks, opts.Shadows), mem: mem, anc: &ancestorFilter{},
		stamp: make([]int, len(r.rules)), spec: make([]uint32, len(r.rules)), prox: make([]int32, len(r.rules)), svg: true,
	}
	cs.m.mem, cs.m.warns = mem, &cs.warns
	if computed != nil {
		// Container queries read the styles of the ancestors.
		cs.out = computed.styles
	}
	s.cs = cs
	s.moves, s.movesHosts = r.animateDrawings()
	if opts.AnimationTime == AnimationsOff {
		s.moves, s.movesHosts = false, false
	}
	for _, reg := range r.registered {
		s.resets = s.resets || !reg.inherits
	}
	own, hosts, custom := make([]bool, len(r.rules)), make([]bool, len(r.rules)), make([]bool, len(r.rules))
	for i := range r.rules {
		decls := r.rules[i].rule.decls
		for k := range decls {
			own[i] = own[i] || svgDeclares(&decls[k]) || s.moves && animates(&decls[k])
			hosts[i] = hosts[i] || decls[k].foreign || s.movesHosts && animates(&decls[k])
			custom[i] = custom[i] || decls[k].isCustom
		}
	}
	r.elems.each(func(ref selRef) {
		if own[ref.rule] {
			s.own.add(ref)
		}
		if hosts[ref.rule] {
			s.hosts.add(ref)
		}
		if custom[ref.rule] {
			s.custom.add(ref)
		}
		if (own[ref.rule] || custom[ref.rule]) && (r.rules[ref.rule].rule.scope != nil || ref.sel.placed()) {
			s.placed.add(ref)
		}
	})
	return s
}

// placed reports whether s can match an element in one tree and not in
// another: it has a combinator or a pseudo-class.
func (s *complexSel) placed() bool {
	return len(s.parts) > 1 || len(s.parts[0].pseudos) > 0
}

// at returns the element n in the tree of top, in the document where no rule
// and no step tells the two apart.
func (s *SVGStyles) at(n, top *html.Node) svgNode {
	if top != nil && (SVGMoved(n) || s.placed.names(n) || s.cs.opts.Shadows != nil && !s.placed.empty()) {
		return svgNode{n, top}
	}
	return svgNode{n: n}
}

// each calls f with every selector of the index, those of one bucket in the
// order they were added.
func (x *selIndex) each(f func(selRef)) {
	for _, m := range []map[string][]selRef{x.byID, x.byClass, x.byAttr, x.byTag} {
		for _, refs := range m {
			for _, ref := range refs {
				f(ref)
			}
		}
	}
	for _, ref := range x.universal {
		f(ref)
	}
}

// svgDeclares reports whether package svg reads the declaration d.
func svgDeclares(d *Declaration) bool {
	return d.text != "" || len(d.pending) > 0 && svgReads(d.Property)
}

// svgHints appends to out the presentation attributes of the element n, which rank
// as presentational hints do (SVG 2, 6.6: in the author origin, of
// specificity 0, before the style sheets).
func svgHints(n *html.Node, out []Declaration) []Declaration {
	if n.Namespace != "svg" {
		return out
	}
	for _, a := range n.Attr {
		if a.Namespace != "" && a.Namespace != SVGAnimatedSpace || !svgAttributes[a.Key] && !SVGGeometry(n.Data, a.Key) {
			continue
		}
		d := Declaration{Property: a.Key, text: a.Val}
		if _, shorthand := svgLonghands[a.Key]; shorthand && !WideKeyword(a.Val) && !mayCall(a.Val) {
			v, _ := parseComponentValues(a.Val, nil)
			d.text = svgText(a.Key, v)
		}
		if mayCall(a.Val) {
			if v, ok := parseComponentValues(a.Val, nil); ok && (containsVar(v) || containsSubstitution(v)) {
				if !declarationValue(v) {
					continue
				}
				d.text, d.pending = "", v
			}
		}
		out = append(out, d)
	}
	return out
}

// SVGSubstitutes reports whether the value v of an attribute can hold a
// function that takes its value from the element, as var().
func SVGSubstitutes(v string) bool { return mayCall(v) }

// mayCall reports whether v can hold a function that takes its value from the
// element, which few attributes do: only those are read as tokens.
func mayCall(v string) bool {
	for i := strings.IndexByte(v, '('); i >= 0; {
		for _, name := range [...]string{"var", "env", "attr", "if", "sibling-index", "sibling-count"} {
			if i >= len(name) && eqFold(v[i-len(name):i], name) {
				return true
			}
		}
		next := strings.IndexByte(v[i+1:], '(')
		if next < 0 {
			return false
		}
		i += 1 + next
	}
	return false
}

// Parent returns the element n inherits from: its parent, the slot it is
// assigned to, or the host of its shadow tree (CSS Scoping 1, 2.3).
func (s *SVGStyles) Parent(n *html.Node) *html.Node {
	if slot := s.cs.opts.Shadows.Slot(n); slot != nil {
		return slot
	}
	return s.cs.m.shadowIncludingParent(n)
}

// Declares reports whether the element n, which is no element of a drawing,
// can declare a property of SVG alone, which a drawing inside it inherits.
func (s *SVGStyles) Declares(n *html.Node) bool {
	return s.mayDeclare(n, &s.hosts)
}

// mayDeclare reports whether a rule of the index x, or a style attribute, can
// give the element n a declaration.
func (s *SVGStyles) mayDeclare(n *html.Node, x *selIndex) bool {
	if _, styled := attr(n, "style"); styled {
		return true
	}
	// The rules of a shadow tree reach elements they do not name.
	return s.cs.opts.Shadows != nil && !x.empty() || x.names(n)
}

// Declarations returns what the element n declares of the properties package
// svg reads: every property for an element of a drawing, those of SVG alone
// for any other. vars are its custom properties, nil for those it takes in
// the document. top is the element a use element draws that n is, or is under,
// nil for an element drawn where it stands: the selectors match n in the tree
// of top alone (SVG 2, 5.6), and the steps of its animation elements are left
// to the element in the document. The declarations are appended to buf where nothing
// keeps them.
func (s *SVGStyles) Declarations(ctx context.Context, n, top *html.Node, vars *SVGVars, buf []SVGDeclaration) SVGDeclared {
	if list, ok := s.attributesAlone(n, buf); ok {
		return SVGDeclared{Declarations: list}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cs := s.cs
	cs.m.ctx, cs.m.over = ctx, false
	s.held = 0
	at := s.at(n, top)
	kept, again := s.nodes[at]
	if !again {
		if vars != nil {
			buf = nil
		}
		kept = s.cascade(at, buf)
		if vars != nil && cs.mem.Take(int64(len(kept.list))+1, svgDeclCost, "SVG styles") {
			s.nodes[at] = kept
		}
	}
	out := SVGDeclared{Declarations: kept.list, Geometry: kept.geometry}
	if len(kept.pending) > 0 {
		if vars != nil {
			out.Declarations = slices.Clone(kept.list)
		} else {
			vars = s.varsOf(n)
		}
	}
	for i := range out.Declarations {
		if len(kept.pending) == 0 {
			break
		}
		pending, ok := kept.pending[i]
		if !ok {
			continue
		}
		d := &out.Declarations[i]
		d.Value = "unset"
		if v, ok := s.substituted(svgNode{n, top}, pending, vars, !d.Attribute); ok {
			d.Value, d.Substituted = svgPart(v, pending.part), true
		}
	}
	out.Held, s.held = s.held, 0
	out.Warnings = cs.warns.result()
	cs.warns = warnings{}
	return out
}

// attributesAlone appends to buf the declarations of the element n of a
// drawing where its presentation attributes alone give them: no rule can
// match it, and it has no style attribute. Most shapes of a drawing are so.
func (s *SVGStyles) attributesAlone(n *html.Node, buf []SVGDeclaration) ([]SVGDeclaration, bool) {
	if n.Namespace != "svg" || s.cs.opts.Shadows != nil || s.own.names(n) {
		return nil, false
	}
	for i := range n.Attr {
		a := &n.Attr[i]
		switch {
		case a.Namespace == SVGStepSpace:
			return nil, false
		case a.Namespace != "" && a.Namespace != SVGAnimatedSpace:
			continue
		case a.Key == "style":
			return nil, false
		}
		drawn := svgAttributes[a.Key]
		if !drawn && !SVGGeometry(n.Data, a.Key) {
			continue
		}
		if _, shorthand := svgLonghands[a.Key]; shorthand || mayCall(a.Val) || WideKeyword(a.Val) {
			return nil, false
		}
		if drawn {
			buf = append(buf, SVGDeclaration{Property: a.Key, Value: a.Val, Attribute: true})
		}
	}
	return buf, true
}

// names reports whether the index x holds a selector under a name of the
// element n: no other can match it.
func (x *selIndex) names(n *html.Node) bool {
	if x.broad || len(x.universal) > 0 && parentElement(n) == nil || len(x.byTag[lower(n.Data)]) > 0 {
		return true
	}
	if len(x.byID) > 0 {
		if id, ok := attr(n, "id"); ok && len(x.byID[lower(id)]) > 0 {
			return true
		}
	}
	if len(x.byClass) > 0 {
		if cl, ok := classOf(n); ok {
			for c := range asciiFields(cl) {
				if len(x.byClass[lower(c)]) > 0 {
					return true
				}
			}
		}
	}
	if len(x.byAttr) > 0 {
		for i := range n.Attr {
			if len(x.byAttr[lower(n.Attr[i].Key)]) > 0 {
				return true
			}
		}
	}
	return false
}

// substituted returns the text of the value pending on the element at once its
// functions are substituted, false when it is invalid. again reports a value
// that other elements may declare.
func (s *SVGStyles) substituted(at svgNode, pending svgPending, vars *SVGVars, again bool) (string, bool) {
	cs := s.cs
	if again = again && vars.shared; again {
		if s.textsOf != vars {
			s.forgetTexts()
			s.textsOf = vars
		}
		if text, ok := s.texts[&pending.v[0]]; ok {
			return text, text != ""
		}
	}
	cs.ofNode = false
	node, top := cs.node, cs.m.top
	cs.node, cs.m.top = at.n, at.top
	defer func() { cs.node, cs.m.top = node, top }()
	budget := maxVarTokens
	v, ok := cs.substitute(pending.v, vars.lookup, &budget)
	if ok {
		v, ok = cs.countSiblings(v)
	}
	if !ok {
		return "", false
	}
	size := textSize(v)
	if size > maxSubstitutedText || !cs.mem.Take(1, size, "values of custom properties") {
		return "", false
	}
	text := svgText(pending.declared, v)
	if text == "" && len(significant(v)) > 0 {
		cs.warns.add(invalidSubstitution(pending.declared))
	}
	held := size + varEntryCost
	if again && !cs.ofNode && !cs.m.over && s.textBytes+held <= maxExpandedBytes && cs.mem.Take(1, varEntryCost, "values of custom properties") {
		if s.texts == nil {
			s.texts = map[*token]string{}
		}
		s.texts[&pending.v[0]] = text
		s.textBytes += held
	} else {
		s.held += size
	}
	return text, text != ""
}

// forgetTexts gives back what [SVGStyles.substituted] keeps.
func (s *SVGStyles) forgetTexts() {
	s.cs.mem.Release(s.textBytes)
	s.textBytes = 0
	clear(s.texts)
}

// maxSubstitutedText caps the text of a value after substitution: 2 MiB, past
// which the value is invalid, as in Chromium (kMaxVariableBytes). Tokens
// share the text they repeat, which their text would copy.
const maxSubstitutedText = 2 << 20

// svgDeclCost is what the memory budget is charged for a declaration an
// element of a drawing keeps.
const svgDeclCost = 128

// cascade returns the declarations of the element at that take part in its
// style, appended to buf in ascending precedence: those a CSS-wide keyword or a
// value holding var() overrides are left out, a revert and a revert-layer with what they roll
// back (CSS Cascade 5, 7.3).
func (s *SVGStyles) cascade(at svgNode, buf []SVGDeclaration) svgDecls {
	n := at.n
	drawn := n.Namespace == "svg"
	x := &s.hosts
	if drawn {
		x = &s.own
	}
	if !drawn && !s.mayDeclare(n, x) {
		return svgDecls{}
	}
	moves := s.movesHosts || drawn && s.moves
	cands := s.cands(at, x, func(d *Declaration) bool {
		return d.foreign || drawn && svgDeclares(d) || moves && animates(d)
	})
	moved := cands
	if moves {
		cands = slices.DeleteFunc(slices.Clone(cands), func(c cand) bool { return animates(c.d) })
	}
	var below map[string]svgFloor
	var all svgFloor
	out := svgDecls{list: slices.Grow(buf, len(cands))}
	keep := func(c *cand, name string, part int) {
		if below[name].hides(c) || all.hides(c) {
			return
		}
		next, closes := floorOf(c)
		switch {
		case !closes:
		case name == "all":
			all = next
		default:
			if below == nil {
				below = map[string]svgFloor{}
			}
			below[name] = next
		}
		attribute, geometry := c.layer == -attachedRank, drawn && SVGGeometry(n.Data, name)
		if (geometry || name == "all") && (closes || !attribute) {
			out.geometry = true
		}
		if next.revert || next.revertLayer {
			return
		}
		if len(c.d.pending) > 0 {
			if out.pending == nil {
				out.pending = map[int]svgPending{}
			}
			out.pending[len(out.list)] = svgPending{v: c.d.pending, declared: c.d.Property, part: part}
		}
		out.list = append(out.list, SVGDeclaration{Property: name, Value: svgPart(c.d.text, part), Attribute: attribute, Geometry: geometry})
	}
	// The nearest declarations come first: the floors hide the ones below.
	for i := range slices.Backward(cands) {
		c := &cands[i]
		longhands := svgLonghands[c.d.Property]
		for part, name := range longhands {
			keep(c, name, part)
		}
		if longhands == nil {
			keep(c, c.d.Property, 0)
		}
	}
	slices.Reverse(out.list)
	if len(out.pending) > 0 {
		turned := make(map[int]svgPending, len(out.pending))
		for i, v := range out.pending {
			turned[len(out.list)-1-i] = v
		}
		out.pending = turned
	}
	if drawn {
		if at.top == nil {
			out.addSteps(n, moved)
		}
	}
	if len(moved) > len(cands) {
		s.animate(at, moved, &out)
	}
	return out
}

// svgFloor is what a declaration leaves of the ones below it.
type svgFloor struct {
	// closed hides every declaration below.
	closed bool
	// revert hides those of the origin of rank and above, revertLayer
	// those of the layer too.
	revert, revertLayer bool
	origin              Origin
	rank, layer         int
}

// hides reports whether the floor leaves the declaration c out.
func (f svgFloor) hides(c *cand) bool {
	switch {
	case f.revert:
		return originOf(c.rank) >= f.origin
	case f.revertLayer:
		return c.rank == f.rank && c.layer == f.layer
	}
	return f.closed
}

// floorOf returns the floor the declaration c lays, false when the ones below
// it still count, in case its value is invalid.
func floorOf(c *cand) (svgFloor, bool) {
	if len(c.d.pending) > 0 {
		return svgFloor{closed: true}, true
	}
	switch lower(c.d.text) {
	case "inherit", "initial", "unset":
		return svgFloor{closed: true}, true
	case "revert":
		return svgFloor{revert: true, origin: originOf(c.rank)}, true
	case "revert-layer":
		return svgFloor{revertLayer: true, rank: c.rank, layer: c.layer}, true
	}
	return svgFloor{}, false
}

// cands returns the declarations of the element at that want accepts, matched
// through the index x, in ascending precedence.
func (s *SVGStyles) cands(at svgNode, x *selIndex, want func(*Declaration) bool) []cand {
	cs := s.cs
	// The filter counts the ancestors in the document, those in the tree of
	// top among them.
	s.align(at.n)
	cs.elem++
	top := cs.m.top
	cs.m.top = at.top
	defer func() { cs.m.top = top }()
	cands := slices.DeleteFunc(cs.elementCands(at.n, x), func(c cand) bool {
		if s.file {
			for _, w := range c.d.warns {
				cs.warns.add(w)
			}
		}
		return !want(c.d)
	})
	sortCands(cands)
	return cands
}

// align fills the ancestor filter with the ancestors of n, from the ones it
// holds: a drawing asks for its elements one after the other.
func (s *SVGStyles) align(n *html.Node) {
	p, last := parentElement(n), len(s.path)-1
	switch {
	case p != nil && last >= 0 && s.path[last] == p:
	case p != nil && last >= 0 && s.path[last] == parentElement(p):
		s.cs.anc.push(p)
		s.path = append(s.path, p)
	default:
		chain := s.chain[:0]
		for a := p; a != nil; a = parentElement(a) {
			chain = append(chain, a)
		}
		slices.Reverse(chain)
		same := 0
		for same < len(chain) && same < len(s.path) && chain[same] == s.path[same] {
			same++
		}
		for range s.path[same:] {
			s.cs.anc.pop()
		}
		for _, a := range chain[same:] {
			s.cs.anc.push(a)
		}
		s.path, s.chain = chain, s.path
	}
	s.cs.m.charge(1 + len(s.path)/passedOverPerStep)
}

// SVGVars are the custom properties of an element of a drawing, resolved as
// they are asked for. An element that a use element draws takes those of the
// use element (SVG 2, 5.6).
type SVGVars struct {
	s  *SVGStyles
	at svgNode
	up *SVGVars
	// shared reports the custom properties n takes in the document, which
	// are kept as long as the styles.
	shared bool
	props  *customProps
	// taken holds the ones asked for that n does not declare.
	taken map[string]customValue
}

// customValue is the value of a custom property, ok false for the
// guaranteed-invalid value.
type customValue struct {
	v  []token
	ok bool
}

// DrawUnder makes the elements s styles drawable under those of by, the
// styles of another document: the two are guarded as one from then on. It is
// called before either styles an element of s.
func (s *SVGStyles) DrawUnder(by *SVGStyles) { s.mu = by.mu }

// Vars returns the custom properties the element n takes in the document.
func (s *SVGStyles) Vars(n *html.Node) *SVGVars {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.varsOf(n)
}

func (s *SVGStyles) varsOf(n *html.Node) *SVGVars {
	v := s.vars[n]
	if v == nil {
		if p := s.Parent(n); p != nil {
			v = s.varsOf(p).of(svgNode{n: n})
		}
		if v == nil {
			v = &SVGVars{s: s, at: svgNode{n: n}, shared: true}
		}
		s.vars[n] = v
	}
	return v
}

// of returns v where they are the custom properties of the element at under it
// too, nil where they are not: at declares none, and none is registered as not
// inherited, or v holds no declaration such a one hides.
func (v *SVGVars) of(at svgNode) *SVGVars {
	if s := v.s; len(s.customOf(at)) == 0 && (!s.resets || len(s.customOf(v.at)) == 0) {
		return v
	}
	return nil
}

// Under returns the custom properties of the element n, drawn in the tree of
// top, as [SVGStyles.Declarations] has it, under an element that has those of
// up, of these styles or of those they are drawn under ([SVGStyles.DrawUnder]).
func (s *SVGStyles) Under(n, top *html.Node, up *SVGVars) *SVGVars {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.at(n, top)
	if up.s == s {
		if same := up.of(at); same != nil {
			return same
		}
	} else if !s.resets && len(s.customOf(at)) == 0 {
		return up
	}
	return &SVGVars{s: s, at: at, up: up}
}

// lookup returns the value of the custom property name.
func (v *SVGVars) lookup(name string) ([]token, bool) {
	if v == nil {
		return nil, false
	}
	s, cs := v.s, v.s.cs
	if v.props == nil {
		declared := s.customOf(v.at)
		if v.shared {
			if p := s.Parent(v.at.n); p != nil {
				v.up = s.varsOf(p)
			}
		}
		v.props = &customProps{cs: cs, declared: declared, base: v.undeclared, parent: v.up.lookup, out: map[string][]token{}, state: map[string]uint8{}}
	}
	if _, ok := v.props.declared[name]; !ok {
		return v.undeclared(name)
	}
	node, top, bytes := cs.node, cs.m.top, cs.varBytes
	cs.node, cs.m.top, cs.varBytes = v.at.n, v.at.top, 0
	out, ok := v.props.get(name, 0)
	if !v.shared {
		s.held += cs.varBytes
	}
	cs.node, cs.m.top, cs.varBytes = node, top, bytes
	return out, ok
}

// undeclared returns the value of a custom property the element does not
// declare: its parent's, or the initial value of a registered one (CSS
// Properties and Values API 1, 2.4).
func (v *SVGVars) undeclared(name string) ([]token, bool) {
	if t, ok := v.taken[name]; ok {
		return t.v, t.ok
	}
	cs := v.s.cs
	reg := cs.r.registered[name]
	var t customValue
	if reg == nil || reg.inherits {
		t.v, t.ok = v.up.lookup(name)
	}
	if reg != nil && !t.ok {
		t.v, t.ok = reg.initial, reg.initial != nil
	}
	if !cs.m.charge(1) || !cs.mem.Take(1, varEntryCost, "custom properties") {
		return nil, false
	}
	if !v.shared {
		v.s.held += varEntryCost
	}
	if v.taken == nil {
		v.taken = map[string]customValue{}
	}
	v.taken[name] = t
	return t.v, t.ok
}

// customOf returns the custom properties the element at declares.
func (s *SVGStyles) customOf(at svgNode) map[string][]token {
	if !s.mayDeclare(at.n, &s.custom) {
		return nil
	}
	if kept, ok := s.declared[at]; ok {
		return kept
	}
	s.declared[at] = nil
	cands := s.cands(at, &s.custom, func(d *Declaration) bool { return d.isCustom })
	if len(cands) == 0 || !s.cs.mem.Take(int64(len(cands)), varEntryCost, "custom properties") {
		return nil
	}
	out := make(map[string][]token, len(cands))
	for i := range cands {
		out[cands[i].d.Property] = cands[i].d.custom
	}
	s.declared[at] = out
	return out
}
