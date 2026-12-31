package css

import "strings"

// MatchMedia evaluates the media query list q against m (Media Queries 4,
// 3) as an @media rule's prelude evaluates: true when any query matches,
// an empty list matching all, and a query that fails to parse, a block, a
// string or a stray semicolon included, counting as "not all" (3.2). It is
// how a document evaluates the media attribute of an element or the media
// condition of a sizes attribute (HTML Standard, 2.3.10 and 4.8.4.2.2).
func MatchMedia(q string, m Media) bool {
	l, ok := parseComponentValues(q, nil)
	return ok && evalMediaList(l, m)
}

// SizeQueries are the media queries of style sheets whose answer depends on
// the size of the viewport: width, height, aspect-ratio and orientation, their
// device- forms included (Media Queries 4, 4). It is immutable.
type SizeQueries struct{ conds []*mediaCond }

// SizeQueriesOf returns the size queries of sheets, nil for none.
func SizeQueriesOf(sheets []Sheet) *SizeQueries {
	q := &SizeQueries{}
	seen := map[*mediaCond]bool{}
	add := func(c *mediaCond) {
		for ; c != nil && !seen[c]; c = c.parent {
			seen[c] = true
			if asksSize(c.list) {
				q.conds = append(q.conds, c)
			}
		}
	}
	for _, sh := range sheets {
		if sh.Sheet == nil {
			continue
		}
		for i := range sh.Sheet.rules {
			add(sh.Sheet.rules[i].cond)
		}
		for _, p := range sh.Sheet.properties {
			add(p.cond)
		}
	}
	if len(q.conds) == 0 {
		return nil
	}
	return q
}

// Len returns how many queries q holds.
func (q *SizeQueries) Len() int { return len(q.conds) }

// Answers returns the answers to the queries of q on m, one bit each: the
// rules that apply on two media of equal answers, but for their size, are the
// same.
func (q *SizeQueries) Answers(m Media) string {
	b := make([]byte, (len(q.conds)+7)/8)
	for i, c := range q.conds {
		if evalMediaList(c.list, m) {
			b[i/8] |= 1 << (i % 8)
		}
	}
	return string(b)
}

// asksSize reports whether the media query list l names a feature of the size
// of the viewport.
func asksSize(l []token) bool {
	for i := range l {
		if l[i].typ == tIdent {
			name := lower(l[i].value)
			for _, p := range [...]string{"min-", "max-", "device-"} {
				name = strings.TrimPrefix(name, p)
			}
			switch name {
			case "width", "height", "aspect-ratio", "orientation":
				return true
			}
		}
		if asksSize(l[i].children) {
			return true
		}
	}
	return false
}
