package css

import "golang.org/x/net/html"

// siblingKey names one question about the element children of a parent that
// the match asks of one child after the other: whether a sibling before it
// matches the selector sel up to its compound at, how many match the "of S"
// list of the pseudo-class nth, or whether what follows it matches the
// relative selector sel, at being then followers. scope is the scoping root
// :scope names in the selector, top the one of the [matcher], and anchor the element a relative selector is
// matched for, nil for any other.
type siblingKey struct {
	sel                        *complexSel
	nth                        *pseudoSel
	at                         int
	parent, scope, top, anchor *html.Node
}

// followers is the [siblingKey.at] of a question about what follows a child.
const followers = -1

// siblingRun is what the questions of one [siblingKey] have found so far.
// Each child then looks at the siblings no other has looked at, so that the
// questions of n children cost n tests together, not n for each.
type siblingRun struct {
	// last is the last sibling tested and index its position, 0 for none.
	last  *html.Node
	index int
	// first is the position of the first sibling that matches, 0 for none
	// up to last.
	first int
	// matching counts the siblings up to last that match, and count those
	// of the whole parent.
	matching, count int
	// yes is the greatest position a relative selector is known to match
	// before, and no the least one it is known to fail from, 0 for none.
	yes, no int
}

// siblingRunCost is what the memory budget is charged for a run: its map entry
// with the map's share of buckets.
const siblingRunCost = 256

// run returns the run of k, a new one for a first question, and nil once the
// budget refused it, which ends the matching.
func (m *matcher) run(k siblingKey) *siblingRun {
	if r := m.runs[k]; r != nil {
		return r
	}
	if !m.mem.Take(1, siblingRunCost, "what the siblings of an element match") {
		m.over = true
		return nil
	}
	if m.runs == nil {
		m.runs = map[siblingKey]*siblingRun{}
	}
	r := &siblingRun{}
	m.runs[k] = r
	return r
}

// next returns the element sibling the run tests next, nil past the last one.
func (r *siblingRun) next(of *html.Node) *html.Node {
	s := of.Parent.FirstChild
	if r.last != nil {
		s = r.last.NextSibling
	}
	for s != nil && s.Type != html.ElementNode {
		s = s.NextSibling
	}
	return s
}

// siblingBefore reports whether a sibling before n matches parts[:i+1] of s,
// as the subsequent-sibling combinator asks (Selectors 4, 15.4), relative to
// anchor when s is an argument of :has(), nil otherwise.
func (m *matcher) siblingBefore(s *complexSel, i int, n, anchor *html.Node) bool {
	r := m.run(siblingKey{sel: s, at: i, parent: n.Parent, scope: m.scope, top: m.top, anchor: anchor})
	if r == nil {
		return false
	}
	if r.last == nil && anchor != nil && anchor.Parent == n.Parent {
		// A relative selector reaches nothing before its anchor.
		r.last, r.index = anchor, m.infoOf(anchor).index
	}
	index := m.infoOf(n).index
	for r.first == 0 && r.index < index-1 && !m.over {
		p := r.next(n)
		if p == nil {
			break
		}
		r.last = p
		r.index++
		var o outcome
		if anchor != nil {
			o = m.matchRel(s, i, p, anchor)
		} else {
			o = m.matchFrom(s, i, p, false)
		}
		if o == matched {
			r.first = r.index
		}
	}
	return r.first != 0 && r.first < index
}

// nthOf matches :nth-child(An+B of S) and :nth-last-child(An+B of S): the
// index counts the siblings that match S (Selectors 4, 14.3.1).
func (m *matcher) nthOf(p *pseudoSel, n *html.Node) bool {
	if !m.anyMatches(p.of, n) {
		return false
	}
	if n.Parent == nil || n == m.top {
		return nthMatches(p.a, p.b, 1)
	}
	r := m.run(siblingKey{nth: p, parent: n.Parent, scope: m.scope, top: m.top})
	if r == nil {
		return false
	}
	index := m.infoOf(n).index
	if index < r.index {
		// n sits before a sibling asked about: the count starts again.
		r.last, r.index, r.matching = nil, 0, 0
	}
	for r.index < index && !m.over {
		s := r.next(n)
		if s == nil {
			break
		}
		r.last = s
		r.index++
		if m.anyMatches(p.of, s) {
			r.matching++
		}
	}
	at := r.matching
	if p.kind == psNthLastChild {
		if r.count == 0 {
			r.count = r.matching
			for s := n.NextSibling; s != nil && !m.over; s = s.NextSibling {
				if s.Type == html.ElementNode && m.anyMatches(p.of, s) {
					r.count++
				}
			}
		}
		at = r.count - at + 1
	}
	return nthMatches(p.a, p.b, at)
}

// hasLater reports whether an element that follows n among its siblings, or a
// descendant of one, matches the relative selector s for the anchor n, whose
// first compound stands for a sibling after n. What follows a sibling follows
// those before it too: an argument that fails from n fails from every sibling
// after n, and one that holds at a sibling holds from every one before it.
func (m *matcher) hasLater(s *complexSel, n *html.Node) bool {
	if n.Parent == nil {
		return false
	}
	r := m.run(siblingKey{sel: s, at: followers, parent: n.Parent, scope: m.scope, top: m.top})
	if r == nil {
		return false
	}
	index := m.infoOf(n).index
	if index < r.yes {
		return true
	}
	if r.no != 0 && index >= r.no {
		return false
	}
	last := len(s.parts) - 1
	for c := n.NextSibling; c != nil && !m.over; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		if m.matchRel(s, last, c, n) == matched || last > 0 && m.hasUnder(s, c.FirstChild, n, 1) {
			r.yes = max(r.yes, m.infoOf(m.led).index)
			return true
		}
	}
	if !m.over {
		r.no = index
	}
	return false
}
