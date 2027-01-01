package css

import (
	"context"
	"iter"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/text/unicode/bidi"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// elemInfo caches what the structural pseudo-classes and :lang() ask of
// an element.
type elemInfo struct {
	// index and count are the 1-based position among the element
	// siblings and their number; typeIndex and typeCount the same among
	// the siblings of the same type.
	index, count         int
	typeIndex, typeCount int
	lang                 string
	langDone             bool
	// rtl is the element's directionality (HTML, 3.2.6.4), set once
	// dirDone.
	rtl, dirDone bool
}

// matcher matches selectors against elements, charging each compound test
// to a step budget shared with the rest of the cascade.
type matcher struct {
	info     map[*html.Node]*elemInfo
	docLang  string
	steps    int
	maxSteps int
	// ctx ends the matching too, checked once steps reaches check; nil for
	// none.
	ctx   context.Context
	check int
	// passed counts the rules passed over untested, which spend a step
	// every passedOverPerStep.
	passed int
	over   bool
	// has holds what each :has() found for each element it was tested
	// on: the subtree it searches is searched once. A search of under
	// keptSearch steps is made again instead, so what is held grows with the
	// work done, not with the elements times the rules; mem charges it.
	has map[hasProbe]bool
	// runs holds what the siblings of an element are asked for one after
	// the other ([siblingRun]), which mem charges, and led the element the
	// first compound of the last :has() argument to match stood for.
	runs map[siblingKey]*siblingRun
	led  *html.Node
	// forms keeps what the controls of the document's forms ask for.
	forms formAnswers
	// quirks matches class and ID selectors ASCII case-insensitively, as
	// a document in quirks mode asks (Selectors 4, 6.6 and 6.7).
	quirks bool
	// shadows holds the document's shadow trees, nil for none.
	shadows *Shadows
	// scope is the scoping root :scope names while a scoped selector is
	// matched, nil for the document's root element.
	scope *html.Node
	// top is the element a use element draws while it, or an element under
	// it, is matched: it stands in a tree of its own, without the ancestors
	// and the siblings it has in the document (SVG 2, 5.6). nil matches in
	// the document.
	top *html.Node
	// classSets holds the classes of each element whose class attribute
	// is longer than scannedClassBytes, the attribute it was read from
	// beside them; mem charges them, nil for no budget.
	classSets map[*html.Node]classSet
	mem       *limits.Budget
	// patterns keeps the pattern attributes of inputs.
	patterns patternCache
	// warns takes what the matching reports, nil for a caller that reads
	// none.
	warns *warnings
}

// classSet is the set of the words of one class attribute, lowercased in
// quirks mode.
type classSet struct {
	list  string
	words map[string]struct{}
}

// scannedClassBytes is the longest class attribute a compound test scans
// for each class it asks about. A longer one is split once into a set, so
// that a selector naming one of n classes tests an element of m classes in
// constant time, not in time growing with m: a style sheet of n rules
// against such an element costs n + m, not n × m. Anti-DoS guard, not
// spec-mandated: an element names a few classes, a utility-class element a
// few dozen in under 512 bytes, and a scan of that many is cheaper than a
// map.
const scannedClassBytes = 512

// classSetCost is what one word of a class set holds: its map entry and
// string header with the map's share of buckets.
const classSetCost = 64

// hasProbe names one :has() tested on one element, under the scoping
// root its :scope names, in the tree of top.
type hasProbe struct {
	p          *pseudoSel
	n          *html.Node
	scope, top *html.Node
}

// keptSearch is how many steps a :has() searches before its answer is kept,
// and hasProbeCost what a kept answer holds: its map entry with the map's share
// of buckets.
const (
	keptSearch   = 16
	hasProbeCost = 96
)

// triedSiblings is how many siblings before an element the subsequent-sibling
// combinator tries, the nearest first, before it asks what the siblings of the
// parent are known to match ([siblingRun]). A performance bound, not
// spec-mandated: most lists are short, and a run costs more than a few tests.
const triedSiblings = 16

// newMatcher returns a matcher of at most maxSteps steps, 0 for no bound.
func newMatcher(docLang string, maxSteps int, quirks bool, shadows *Shadows) *matcher {
	return &matcher{info: map[*html.Node]*elemInfo{}, docLang: lower(docLang), maxSteps: maxSteps, quirks: quirks, shadows: shadows}
}

// charge spends n steps, reporting false once the budget is gone.
func (m *matcher) charge(n int) bool {
	if m.over {
		return false
	}
	m.steps += n
	if m.steps >= m.check {
		m.check = m.steps + stepsPerCheck
		m.over = m.ctx != nil && m.ctx.Err() != nil
	}
	m.over = m.over || m.maxSteps > 0 && m.steps > m.maxSteps
	return !m.over
}

// passOver counts a rule passed over without a compound test, spending a
// step for every passedOverPerStep of them.
func (m *matcher) passOver() {
	m.passed++
	if m.passed%passedOverPerStep == 0 {
		m.charge(1)
	}
}

// prev returns the element sibling before n in the tree matched.
func (m *matcher) prev(n *html.Node) *html.Node {
	if n == m.top {
		return nil
	}
	return prevElement(n)
}

// place returns where n stands among its siblings in the tree matched.
func (m *matcher) place(n *html.Node) *elemInfo {
	if n == m.top {
		return &elemInfo{index: 1, count: 1, typeIndex: 1, typeCount: 1}
	}
	return m.infoOf(n)
}

// isRoot reports whether n is the root element of the tree matched. The
// top-level elements of a shadow tree are no root, their parent being the
// shadow root (CSS Scoping 1, 3.1), nor is the element a use element draws.
func (m *matcher) isRoot(n *html.Node) bool {
	return n != m.top && n.Parent != nil && n.Parent.Type == html.DocumentNode && !isShadowRoot(n.Parent)
}

func isElement(n *html.Node) bool { return n != nil && n.Type == html.ElementNode }

func parentElement(n *html.Node) *html.Node {
	if p := n.Parent; isElement(p) {
		return p
	}
	return nil
}

func prevElement(n *html.Node) *html.Node {
	for s := n.PrevSibling; s != nil; s = s.PrevSibling {
		if s.Type == html.ElementNode {
			return s
		}
	}
	return nil
}

func nextElement(n *html.Node) *html.Node {
	for s := n.NextSibling; s != nil; s = s.NextSibling {
		if s.Type == html.ElementNode {
			return s
		}
	}
	return nil
}

// attr returns the value of n's attribute name with no namespace, the
// names compared ASCII case-insensitively.
func attr(n *html.Node, name string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && eqFold(a.Key, name) {
			return a.Val, true
		}
	}
	return "", false
}

// classOf returns the classes of n: those an animation element gives it, if
// any, which the attribute selectors do not see (SVG 2, 6.6).
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 styles a rect whose class a set element changes
//     by the rules of the new class, and a polygon whose points one changes by
//     a rule that names the points of its attribute.
func classOf(n *html.Node) (string, bool) {
	if n.Namespace == "svg" {
		for i := range n.Attr {
			if a := &n.Attr[i]; a.Namespace == SVGAnimatedSpace && a.Key == "class" {
				return a.Val, true
			}
		}
	}
	return attr(n, "class")
}

// opsAttr returns the value of n's attribute name of EPUB's namespace.
func opsAttr(n *html.Node, name string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == OPSAttributeNamespace && eqFold(a.Key, name) {
			return a.Val, true
		}
	}
	return "", false
}

func hasAttr(n *html.Node, name string) bool {
	_, ok := attr(n, name)
	return ok
}

// isHTML reports whether n is the HTML element tag.
func isHTML(n *html.Node, tag string) bool {
	return n.Type == html.ElementNode && n.Namespace == "" && n.Data == tag
}

// infoOf returns n's cached structural data, filling it for all of n's
// siblings at once.
func (m *matcher) infoOf(n *html.Node) *elemInfo {
	if i, ok := m.info[n]; ok {
		return i
	}
	first := n
	for first.PrevSibling != nil {
		first = first.PrevSibling
	}
	var sibs []*html.Node
	byType := map[string]int{}
	for s := first; s != nil; s = s.NextSibling {
		if s.Type != html.ElementNode {
			continue
		}
		sibs = append(sibs, s)
		byType[lower(s.Data)]++
	}
	m.charge(len(sibs))
	seen := make(map[string]int, len(byType))
	infos := make([]elemInfo, len(sibs))
	for i, s := range sibs {
		t := lower(s.Data)
		seen[t]++
		infos[i] = elemInfo{index: i + 1, count: len(sibs), typeIndex: seen[t], typeCount: byType[t]}
		m.info[s] = &infos[i]
	}
	if i, ok := m.info[n]; ok {
		return i
	}
	i := &elemInfo{index: 1, count: 1, typeIndex: 1, typeCount: 1}
	m.info[n] = i
	return i
}

// langOf returns the language of n: its lang or xml:lang attribute, or
// its parent's, the host's for a top-level element of a shadow tree, or
// the document's (HTML, 3.2.6.2).
func (m *matcher) langOf(n *html.Node) string {
	if i := m.infoOf(n); i.langDone {
		return i.lang
	}
	var chain []*html.Node
	inherited := m.docLang
	for e := n; isElement(e); e = m.shadowIncludingParent(e) {
		if i := m.infoOf(e); i.langDone {
			inherited = i.lang
			break
		}
		chain = append(chain, e)
	}
	m.charge(len(chain))
	for _, e := range slices.Backward(chain) {
		lang := inherited
		if v, ok := attr(e, "xml:lang"); ok {
			lang = lower(strings.TrimSpace(v))
		} else if v, ok := attr(e, "lang"); ok {
			lang = lower(strings.TrimSpace(v))
		}
		i := m.info[e]
		i.lang, i.langDone = lang, true
		inherited = lang
	}
	return inherited
}

// matches reports whether the element n matches s, ignoring a
// pseudo-element s targets.
func (m *matcher) matches(s *complexSel, n *html.Node) bool {
	return m.matchFrom(s, len(s.parts)-1, n, false) == matched
}

// matchesHost reports whether host, the host of the shadow tree s comes
// from, matches s as the featureless element it is to the selectors of
// that tree (CSS Scoping 1, 3.1.1 and 3.2.1).
func (m *matcher) matchesHost(s *complexSel, host *html.Node) bool {
	return m.matchFrom(s, len(s.parts)-1, host, true) == matched
}

// outcome is how the match of the left part of a selector ended, n standing for
// one of its compounds. A failure says which other elements it rules out, so
// that a combinator that may try many elements stops where none can match: the
// work then grows with the compounds times the elements around n, not with their
// combinations.
type outcome uint8

const (
	matched outcome = iota
	// failsHere rules out n alone.
	failsHere
	// failsSiblings rules out the siblings before n too.
	failsSiblings
	// failsAll rules out every element that has no other ancestors than n's.
	failsAll
)

// matchFrom matches parts[:i+1] of s right to left, n standing for
// parts[i] (Selectors 4, 16); featureless marks n as the host of the
// shadow tree the selector comes from.
func (m *matcher) matchFrom(s *complexSel, i int, n *html.Node, featureless bool) outcome {
	if featureless {
		if !m.featurelessCompound(&s.parts[i], n) {
			return failsHere
		}
	} else if !m.compound(&s.parts[i], n) {
		return failsHere
	}
	if i == 0 {
		return matched
	}
	switch s.combs[i-1] {
	case '>':
		p, pf := m.parentOf(n, featureless)
		if p == nil {
			return failsAll
		}
		return m.matchFrom(s, i-1, p, pf).ofChild()
	case '+':
		if featureless {
			return failsHere
		}
		p := m.prev(n)
		if p == nil {
			return failsHere
		}
		return m.matchFrom(s, i-1, p, false)
	case '~':
		if featureless {
			return failsHere
		}
		tried := 0
		for p := m.prev(n); p != nil && !m.over; p = prevElement(p) {
			if tried == triedSiblings {
				if m.siblingBefore(s, i-1, n, nil) {
					return matched
				}
				return failsSiblings
			}
			if o := m.matchFrom(s, i-1, p, false); o != failsHere {
				return o
			}
			tried++
		}
		return failsSiblings
	default:
		p, pf := m.parentOf(n, featureless)
		for p != nil && !m.over {
			if o := m.matchFrom(s, i-1, p, pf); o == matched || o == failsAll {
				return o
			}
			p, pf = m.parentOf(p, pf)
		}
		return failsAll
	}
}

// ofChild returns the outcome for an element whose parent's is o: its siblings
// share the parent.
func (o outcome) ofChild() outcome {
	if o == failsHere {
		return failsSiblings
	}
	return o
}

// parentOf returns the parent the combinators reach from n in its tree:
// its parent element, or for a top-level element of a shadow tree the
// tree's host, featureless; the host has none in its shadow tree's
// context.
func (m *matcher) parentOf(n *html.Node, featureless bool) (*html.Node, bool) {
	if featureless || n == m.top {
		return nil, false
	}
	if p := parentElement(n); p != nil {
		return p, false
	}
	if h := m.shadows.Host(n.Parent); h != nil {
		return h, true
	}
	return nil, false
}

func (m *matcher) anyMatches(list []*complexSel, n *html.Node) bool {
	for _, s := range list {
		if s.pseudoElement == "" && m.matches(s, n) {
			return true
		}
	}
	return false
}

// featurelessCompound matches the compound c against the featureless
// host n: it matches only a compound of the pseudo-classes that may
// match a featureless element, :host, :host() and :host-context(), and
// :is(), :where(), :not() and :has() over them, holding at least one of
// the first three (Selectors 4, 3.6.4, featureless elements; CSS Scoping
// 1, 3.2.1).
func (m *matcher) featurelessCompound(c *compound, n *html.Node) bool {
	if !m.charge(1) || !featurelessCapable(c) || !holdsHost(c) {
		return false
	}
	for i := range c.pseudos {
		p := &c.pseudos[i]
		switch p.kind { //nolint:exhaustive // featurelessCapable leaves no other kind
		case psHost, psHostContext:
			if !m.hostPseudo(p, n) {
				return false
			}
		case psScope:
			// The host is the scoping root of an @scope rule of its
			// shadow tree without a prelude (CSS Cascade 6, 2.5.1).
			if m.scope != n {
				return false
			}
		case psIs, psWhere:
			if !m.anyMatchesHost(p.args, n) {
				return false
			}
		case psNot:
			if m.anyMatchesHost(p.args, n) {
				return false
			}
		case psHas:
			// The host's descendants in its shadow tree's context are the
			// shadow tree's elements.
			if r := m.shadows.Root(n); r == nil || !m.hasMatch(p, r) {
				return false
			}
		}
	}
	return true
}

// anyMatchesHost reports whether the featureless host n matches one of
// the selectors of list.
func (m *matcher) anyMatchesHost(list []*complexSel, n *html.Node) bool {
	for _, s := range list {
		if s.pseudoElement == "" && m.matchFrom(s, len(s.parts)-1, n, true) == matched {
			return true
		}
	}
	return false
}

// featurelessCapable reports whether the compound c may match a
// featureless element: no type, ID, class or attribute selector, and only
// the pseudo-classes [matcher.featurelessCompound] lists, a :not() whose
// every argument ends in such a compound.
func featurelessCapable(c *compound) bool {
	if c.void() || c.typed || c.tag != "" || len(c.ids)+len(c.classes)+len(c.attrs) > 0 || len(c.pseudos) == 0 {
		return false
	}
	for i := range c.pseudos {
		p := &c.pseudos[i]
		switch p.kind { //nolint:exhaustive // every other pseudo-class needs features
		case psHost, psHostContext, psScope, psIs, psWhere, psHas:
		case psNot:
			for _, s := range p.args {
				if !featurelessCapable(&s.parts[len(s.parts)-1]) {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}

// holdsHost reports whether the compound c holds :host, :host(),
// :host-context() or :scope, which an @scope rule of the host's shadow
// tree may make the host, itself or in the last compound of an argument
// of its :is(), :where() or :not(), at any depth.
func holdsHost(c *compound) bool {
	for i := range c.pseudos {
		p := &c.pseudos[i]
		switch p.kind { //nolint:exhaustive // the other pseudo-classes hold no :host
		case psHost, psHostContext, psScope:
			return true
		case psIs, psWhere, psNot:
			for _, s := range p.args {
				if holdsHost(&s.parts[len(s.parts)-1]) {
					return true
				}
			}
		}
	}
	return false
}

// hostPseudo matches :host, :host() or :host-context() against the
// featureless host n (CSS Scoping 1, 3.2.1): :host() when n matches its
// compound, :host-context() when n or one of its shadow-including
// ancestors does.
func (m *matcher) hostPseudo(p *pseudoSel, n *html.Node) bool {
	if p.kind == psHost {
		return p.args == nil || m.anyMatches(p.args, n)
	}
	for e := n; e != nil && !m.over; e = m.shadowIncludingParent(e) {
		if m.anyMatches(p.args, e) {
			return true
		}
	}
	return false
}

// shadowIncludingParent returns the parent element of n, or the host of
// the shadow tree n is a top-level element of (DOM Standard, 4.2.2).
func (m *matcher) shadowIncludingParent(n *html.Node) *html.Node {
	if p := parentElement(n); p != nil {
		return p
	}
	return m.shadows.Host(n.Parent)
}

// compound matches one compound selector.
func (m *matcher) compound(c *compound, n *html.Node) bool {
	if !m.charge(1) || c.void() || !c.ns.holds(n) {
		return false
	}
	// Names compare ASCII case-insensitively (Selectors 4, 5.1 and HTML,
	// 4.16.2), a foreign element's too: the selector's names are
	// lowercased when it parses, and SVG names such as foreignObject keep
	// their case in the tree.
	if c.tag != "" && !eqFold(n.Data, c.tag) {
		return false
	}
	for _, id := range c.ids {
		if v, ok := attr(n, "id"); !ok || v != id && (!m.quirks || !eqFold(v, id)) {
			return false
		}
	}
	if len(c.classes) > 0 {
		v, ok := classOf(n)
		if !ok {
			return false
		}
		for _, want := range c.classes {
			if !m.hasClass(n, v, want) {
				return false
			}
		}
	}
	for i := range c.attrs {
		if !matchAttr(&c.attrs[i], n) {
			return false
		}
	}
	for i := range c.pseudos {
		if !m.pseudo(&c.pseudos[i], n) {
			return false
		}
	}
	return true
}

// caseInsensitiveAttrs are the HTML attributes whose values selectors
// compare ASCII case-insensitively in an HTML document (HTML, 4.16.2).
var caseInsensitiveAttrs = map[string]bool{
	"accept": true, "accept-charset": true, "align": true, "alink": true, "axis": true,
	"bgcolor": true, "charset": true, "checked": true, "clear": true, "codetype": true,
	"color": true, "compact": true, "declare": true, "defer": true, "dir": true,
	"direction": true, "disabled": true, "enctype": true, "face": true, "frame": true,
	"hreflang": true, "http-equiv": true, "lang": true, "language": true, "link": true,
	"media": true, "method": true, "multiple": true, "nohref": true, "noresize": true,
	"noshade": true, "nowrap": true, "readonly": true, "rel": true, "rev": true,
	"rules": true, "scope": true, "scrolling": true, "selected": true, "shape": true,
	"target": true, "text": true, "type": true, "valign": true, "valuetype": true,
	"vlink": true,
}

// matchAttr matches an attribute selector (Selectors 4, 6).
func matchAttr(a *attrSel, n *html.Node) bool {
	v, ok := attr(n, a.name)
	if a.ops {
		v, ok = opsAttr(n, a.name)
	}
	if !ok {
		return false
	}
	want := a.value
	fold := a.fold || n.Namespace == "" && !a.ops && caseInsensitiveAttrs[a.name]
	if fold {
		v, want = lower(v), lower(want)
	}
	switch a.op {
	case attrExists:
		return true
	case attrEquals:
		return v == want
	case attrIncludes:
		if want == "" || strings.ContainsAny(want, asciiWhitespace) {
			return false
		}
		for w := range asciiFields(v) {
			if w == want {
				return true
			}
		}
		return false
	case attrDash:
		return v == want || strings.HasPrefix(v, want+"-")
	case attrPrefix:
		return want != "" && strings.HasPrefix(v, want)
	case attrSuffix:
		return want != "" && strings.HasSuffix(v, want)
	case attrSubstring:
		return want != "" && strings.Contains(v, want)
	}
	return false
}

// formElements are the elements :disabled and :enabled apply to (HTML,
// 4.16.3).
var formElements = map[string]bool{
	"button": true, "input": true, "select": true, "textarea": true,
	"optgroup": true, "option": true, "fieldset": true,
}

// disabled reports whether n is a disabled form element (HTML, 4.10.18.5),
// counting a disabled ancestor fieldset outside its first legend and a
// disabled parent optgroup.
func disabled(n *html.Node) bool {
	if hasAttr(n, "disabled") {
		return true
	}
	if isHTML(n, "option") {
		if p := parentElement(n); p != nil && isHTML(p, "optgroup") && hasAttr(p, "disabled") {
			return true
		}
	}
	child := n
	for p := parentElement(n); p != nil; p = parentElement(p) {
		if isHTML(p, "fieldset") && hasAttr(p, "disabled") {
			// Only a legend may be the first one.
			if !isHTML(child, "legend") {
				return true
			}
			first := p.FirstChild
			for !isHTML(first, "legend") {
				first = first.NextSibling
			}
			if first != child {
				return true
			}
		}
		child = p
	}
	return false
}

// pseudo matches a pseudo-class (Selectors 4, 4 to 15).
func (m *matcher) pseudo(p *pseudoSel, n *html.Node) bool {
	switch p.kind { //nolint:exhaustive // psNever and the rest match nothing
	case psScope:
		if m.scope != nil {
			return n == m.scope
		}
		return m.isRoot(n)
	case psRoot:
		return m.isRoot(n)
	case psFirstChild:
		return m.place(n).index == 1
	case psLastChild:
		i := m.place(n)
		return i.index == i.count
	case psOnlyChild:
		return m.place(n).count == 1
	case psFirstOfType:
		return m.place(n).typeIndex == 1
	case psLastOfType:
		i := m.place(n)
		return i.typeIndex == i.typeCount
	case psOnlyOfType:
		return m.place(n).typeCount == 1
	case psNthChild, psNthLastChild:
		if p.of != nil {
			return m.nthOf(p, n)
		}
		i := m.place(n)
		idx := i.index
		if p.kind == psNthLastChild {
			idx = i.count - i.index + 1
		}
		return nthMatches(p.a, p.b, idx)
	case psNthOfType:
		return nthMatches(p.a, p.b, m.place(n).typeIndex)
	case psNthLastOfType:
		i := m.place(n)
		return nthMatches(p.a, p.b, i.typeCount-i.typeIndex+1)
	case psEmpty:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode || c.Type == html.TextNode {
				return false
			}
		}
		return true
	case psNot:
		return !m.anyMatches(p.args, n)
	case psIs, psWhere:
		return m.anyMatches(p.args, n)
	case psLink:
		return n.Namespace == "" && (n.Data == "a" || n.Data == "area" || n.Data == "link") && hasAttr(n, "href")
	case psLang:
		// A range matches the language it names and its subtags, as
		// CSS 2.1, 5.11.4 and Chromium match it: Selectors 4, 7.2's
		// extended filtering, wildcards included, is not Chromium's.
		lang := m.langOf(n)
		for _, r := range p.langs {
			if lang == r || strings.HasPrefix(lang, r+"-") {
				return true
			}
		}
		return false
	case psChecked:
		if isHTML(n, "input") {
			t, _ := attr(n, "type")
			t = lower(t)
			return (t == "checkbox" || t == "radio") && hasAttr(n, "checked")
		}
		return isHTML(n, "option") && hasAttr(n, "selected")
	case psDisabled:
		return n.Namespace == "" && formElements[n.Data] && disabled(n)
	case psEnabled:
		return n.Namespace == "" && formElements[n.Data] && !disabled(n)
	case psAlways:
		return true
	case psDefined:
		// An HTML element of a valid custom element name, or with an is
		// attribute, is created undefined, and only a definition, which
		// a script registers, upgrades it (HTML Standard, 4.13.4, the
		// create an element steps; 4.16.3): litho runs no script.
		if n.Namespace != "" {
			return true
		}
		if hasAttr(n, "is") {
			return false
		}
		return !ValidCustomElementName(n.Data)
	case psHas:
		return m.hasMatch(p, n)
	case psDir:
		return p.a < 2 && m.rtlOf(n) == (p.a == 1)
	case psRequired, psOptional, psReadOnly, psReadWrite, psPlaceholderShown, psDefault,
		psIndeterminate, psValid, psInvalid, psInRange, psOutOfRange, psOpen:
		return m.formState(p.kind, n)
	}
	return false
}

// hasMatch matches :has() (Selectors 4, 4.5): some element in the relation
// its relative selector starts with to n, a descendant, a child, the next
// sibling or a following sibling, matches it. The elements searched are
// those the relation reaches and their descendants, each tested once per
// :has() and n; the cascade's step budget bounds the rest, a selector
// that searches past it failing the cascade.
func (m *matcher) hasMatch(p *pseudoSel, n *html.Node) bool {
	k := hasProbe{p, n, m.scope, m.top}
	if v, ok := m.has[k]; ok {
		return v
	}
	found, start := false, m.steps
	for _, s := range p.args {
		if found || m.over {
			break
		}
		found = m.hasRelative(s, n)
	}
	if m.steps-start < keptSearch {
		return found
	}
	if !m.mem.Take(1, hasProbeCost, "what :has() found") {
		m.over = true
		return found
	}
	if m.has == nil {
		m.has = map[hasProbe]bool{}
	}
	m.has[k] = found
	return found
}

// hasRelative reports whether some element matches the relative selector s for
// the anchor n.
func (m *matcher) hasRelative(s *complexSel, n *html.Node) bool {
	if n == m.top && (s.lead == '+' || s.lead == '~') {
		return false
	}
	switch s.lead {
	case '+':
		// One element can stand for the first compound, and what follows it
		// is relative to that element.
		c := nextElement(n)
		return c != nil && m.compound(&s.parts[0], c) && (s.rest == nil || m.hasRelative(s.rest, c))
	case '~':
		return m.hasLater(s, n)
	}
	return m.hasUnder(s, n.FirstChild, n, 0)
}

// hasUnder reports whether the element c, a sibling after it or, where the
// relative selector s reaches deeper, a descendant of one of them matches s
// for the anchor, depth being how far below the anchor they sit.
func (m *matcher) hasUnder(s *complexSel, c, anchor *html.Node, depth int) bool {
	last := len(s.parts) - 1
	deeper := (last > 0 || s.lead == ' ') && depth < maxHasDepth
	for seen := 1; c != nil && !m.over; c = c.NextSibling {
		if c.Type != html.ElementNode {
			// Text costs a step now and then, for the answer to be kept.
			if seen++; seen%passedOverPerStep == 0 {
				m.charge(1)
			}
			continue
		}
		if m.matchRel(s, last, c, anchor) == matched || deeper && m.hasUnder(s, c.FirstChild, anchor, depth+1) {
			return true
		}
	}
	return false
}

// maxHasDepth is the deepest :has() searches below its anchor, and the text
// that sets an auto directionality is searched: the depth no document reaches.
const maxHasDepth = limits.MaxWalkDepth

// matchRel matches parts[:i+1] of the relative selector s right to left,
// n standing for parts[i], its leftmost compound in the relation s.lead
// to anchor.
func (m *matcher) matchRel(s *complexSel, i int, n, anchor *html.Node) outcome {
	if !m.compound(&s.parts[i], n) || i == 0 && !leads(s.lead, n, anchor) {
		return failsHere
	}
	if i == 0 {
		m.led = n
		return matched
	}
	// A sibling search stops at the anchor: the first compound stands for an
	// element after it or under it.
	switch s.combs[i-1] {
	case '>':
		p := parentElement(n)
		if p == nil || p == anchor {
			return failsAll
		}
		return m.matchRel(s, i-1, p, anchor).ofChild()
	case '+':
		p := prevElement(n)
		if p == nil || p == anchor {
			return failsHere
		}
		return m.matchRel(s, i-1, p, anchor)
	case '~':
		tried := 0
		for p := prevElement(n); p != nil && p != anchor && !m.over; p = prevElement(p) {
			if tried == triedSiblings {
				switch {
				case !m.siblingBefore(s, i-1, n, anchor):
					return failsSiblings
				case s.lead != '~':
					return matched
				}
				// hasLater asks for the nearest one ([matcher.led]).
			}
			if o := m.matchRel(s, i-1, p, anchor); o != failsHere {
				return o
			}
			tried++
		}
		return failsSiblings
	default:
		for p := parentElement(n); p != nil && p != anchor && !m.over; p = parentElement(p) {
			if o := m.matchRel(s, i-1, p, anchor); o == matched || o == failsAll {
				return o
			}
		}
		return failsAll
	}
}

// leads reports whether n is in the relation lead to anchor: its child, an
// element after it, or a descendant.
func leads(lead byte, n, anchor *html.Node) bool {
	switch lead {
	case '>':
		return n.Parent == anchor
	case '~':
		// The search starts after the anchor and never goes back past it.
		return n != anchor && n.Parent == anchor.Parent
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if p == anchor {
			return true
		}
	}
	return false
}

// rtlOf reports whether the directionality of n is rtl (HTML, 3.2.6.4): its
// dir attribute's, ltr or rtl, the direction of its first strong
// character for auto, else its parent's, the host's for a top-level
// element of a shadow tree; the root's is ltr.
func (m *matcher) rtlOf(n *html.Node) bool {
	if i := m.infoOf(n); i.dirDone {
		return i.rtl
	}
	var chain []*html.Node
	inherited := false
	for e := n; isElement(e); e = m.shadowIncludingParent(e) {
		if i := m.infoOf(e); i.dirDone {
			inherited = i.rtl
			break
		}
		chain = append(chain, e)
	}
	m.charge(len(chain))
	for _, e := range slices.Backward(chain) {
		rtl := inherited
		v, ok := attr(e, "dir")
		switch v = lower(strings.TrimSpace(v)); {
		case ok && v == "ltr":
			rtl = false
		case ok && v == "rtl":
			rtl = true
		case ok && v == "auto" || isHTML(e, "bdi") && !ok:
			rtl = m.autoRTL(e)
		}
		i := m.info[e]
		i.rtl, i.dirDone = rtl, true
		inherited = rtl
	}
	return inherited
}

// autoRTL reports whether the first character of bidi class L, R or AL in
// the text of e, past the descendants that set their own direction and
// those whose text does not count, is R or AL (HTML, 3.2.6.4, the auto
// directionality); false when there is none.
func (m *matcher) autoRTL(e *html.Node) bool {
	rtl, _ := m.strongIn(e, 0)
	return rtl
}

// strongIn returns whether the first strong character under e, at depth
// below the element auto directionality is found for, is right to left,
// and whether there is one.
func (m *matcher) strongIn(e *html.Node, depth int) (rtl, found bool) {
	if depth >= maxHasDepth {
		return false, false
	}
	for c := e.FirstChild; c != nil; c = c.NextSibling {
		if !m.charge(1) {
			return false, false
		}
		switch c.Type { //nolint:exhaustive // comments and the rest hold no text
		case html.TextNode:
			for _, r := range c.Data {
				props, _ := bidi.LookupRune(r)
				switch props.Class() { //nolint:exhaustive // the other classes are weak or neutral
				case bidi.L:
					return false, true
				case bidi.R, bidi.AL:
					return true, true
				}
			}
		case html.ElementNode:
			if c.Namespace != "" || hasAttr(c, "dir") || c.Data == "bdi" || c.Data == "script" || c.Data == "style" || c.Data == "textarea" {
				continue
			}
			if rtl, ok := m.strongIn(c, depth+1); ok {
				return rtl, true
			}
		}
	}
	return false, false
}

// asciiWhitespace separates the words of a class list or of an attribute
// value ~= reads (HTML, 2.3.8; Selectors 4, 6.3).
const asciiWhitespace = " \t\n\f\r"

// asciiFields iterates the words of s split on ASCII whitespace: a
// no-break space stays inside a word.
func asciiFields(s string) iter.Seq[string] {
	return strings.FieldsFuncSeq(s, func(r rune) bool { return strings.ContainsRune(asciiWhitespace, r) })
}

// hasClass reports whether list, the class attribute of n, holds want,
// ASCII case-insensitively in quirks mode, as [hasWord] does. A list past
// scannedClassBytes is split into a set on its first test.
func (m *matcher) hasClass(n *html.Node, list, want string) bool {
	if len(list) <= scannedClassBytes {
		return hasWord(list, want, m.quirks)
	}
	set, ok := m.classSets[n]
	if !ok || set.list != list {
		set = classSet{list: list, words: map[string]struct{}{}}
		for w := range asciiFields(list) {
			if m.quirks {
				w = lower(w)
			}
			set.words[w] = struct{}{}
		}
		m.mem.Take(int64(len(set.words)), classSetCost, "class sets")
		if m.classSets == nil {
			m.classSets = map[*html.Node]classSet{}
		}
		m.classSets[n] = set
	}
	if m.quirks {
		want = lower(want)
	}
	_, ok = set.words[want]
	return ok
}

// hasWord reports whether the whitespace-separated list holds word,
// without splitting it, ASCII case-insensitively when fold is set.
func hasWord(list, word string, fold bool) bool {
	for len(list) > 0 {
		i := 0
		for i < len(list) && isASCIIWS(list[i]) {
			i++
		}
		j := i
		for j < len(list) && !isASCIIWS(list[j]) {
			j++
		}
		if j > i && (list[i:j] == word || fold && eqFold(list[i:j], word)) {
			return true
		}
		list = list[j:]
	}
	return false
}

// ancestorFilter is a counting Bloom filter of the tag, id and class
// features of the ancestors of the element being styled, so a selector
// needing an ancestor feature none has is rejected without walking the
// tree, as browsers do. A false positive only sends a selector on to the
// full match.
type ancestorFilter struct {
	counts [1 << bloomBits]uint32
	// features holds the feature hashes of the ancestors in the order they
	// were pushed, and starts where those of each begin.
	features []uint64
	starts   []int
}

// bloomBits is the width of a slot index of [ancestorFilter]: a feature
// hash gives two indexes, its low bloomBits bits and the next ones.
const (
	bloomBits = 12
	bloomMask = 1<<bloomBits - 1
)

// fnvOffset64 and fnvPrime64 are the 64-bit FNV-1a offset basis and
// prime.
const (
	fnvOffset64 = 0xcbf29ce484222325
	fnvPrime64  = 0x100000001b3
)

// featureHash hashes a feature: kind is 't', '#' or '.'.
func featureHash(kind byte, s string) uint64 {
	h := uint64(fnvOffset64)
	h = (h ^ uint64(kind)) * fnvPrime64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			// ASCII lowercase, as an ID or a class of a document in quirks
			// mode matches: the filter only rules candidates out.
			c += 'a' - 'A'
		}
		h = (h ^ uint64(c)) * fnvPrime64
	}
	return h
}

// appendFeatures appends the feature hashes of n to out.
func appendFeatures(out []uint64, n *html.Node) []uint64 {
	out = append(out, featureHash('t', lower(n.Data)))
	if id, ok := attr(n, "id"); ok {
		out = append(out, featureHash('#', id))
	}
	if cl, ok := classOf(n); ok {
		for c := range asciiFields(cl) {
			out = append(out, featureHash('.', c))
		}
	}
	return out
}

// push adds the element n.
func (f *ancestorFilter) push(n *html.Node) {
	start := len(f.features)
	f.starts = append(f.starts, start)
	f.features = appendFeatures(f.features, n)
	for _, h := range f.features[start:] {
		f.counts[h&bloomMask]++
		f.counts[h>>bloomBits&bloomMask]++
	}
}

// pop removes the element pushed last.
func (f *ancestorFilter) pop() {
	last := len(f.starts) - 1
	start := f.starts[last]
	for _, h := range f.features[start:] {
		f.counts[h&bloomMask]--
		f.counts[h>>bloomBits&bloomMask]--
	}
	f.features, f.starts = f.features[:start], f.starts[:last]
}

// admits reports whether every feature in need may be present.
func (f *ancestorFilter) admits(need []uint64) bool {
	for _, h := range need {
		if f.counts[h&bloomMask] == 0 || f.counts[h>>bloomBits&bloomMask] == 0 {
			return false
		}
	}
	return true
}

// ancestorFeatures returns the features some ancestor of the subject must
// have for s to match: those of every compound joined to its right by a
// descendant or child combinator (Selectors 4, 15).
func ancestorFeatures(s *complexSel) []uint64 {
	var out []uint64
	for i := 0; i < len(s.parts)-1; i++ {
		if c := s.combs[i]; c != ' ' && c != '>' {
			continue
		}
		p := &s.parts[i]
		if p.void() {
			continue
		}
		if p.tag != "" {
			out = append(out, featureHash('t', p.tag))
		}
		for _, id := range p.ids {
			out = append(out, featureHash('#', id))
		}
		for _, c := range p.classes {
			out = append(out, featureHash('.', c))
		}
	}
	return out
}
