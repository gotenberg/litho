package svg

import (
	"container/heap"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// The times of an animation are whole microseconds of the document's time, in
// a float64: their sums are exact, and two that are the same moment are equal.
// An infinite one is not known, or never comes.
const (
	second = 1e6
	// longest bounds a time a document states: 285 years, past which a
	// float64 skips microseconds.
	longest = 1 << 53
)

// interval is one run of an animation.
type interval struct{ begin, end float64 }

// noInterval is that of an animation that does not run.
var noInterval = interval{math.Inf(1), math.Inf(1)}

// known reports whether the interval is one.
func (iv interval) known() bool { return !math.IsInf(iv.begin, 1) }

// contains reports whether the interval runs at the moment t.
func (iv interval) contains(t float64) bool { return iv.begin <= t && t < iv.end }

// animation is an animation element and its timing.
type animation struct {
	n *html.Node
	// index is its place among the animations, and group the first of those
	// it is linked to, itself for none before it.
	index int
	group *animation

	// simple is its simple duration, infinite for one that is indefinite,
	// active the longest it runs, and restart what a begin that comes while
	// it runs does.
	simple, active float64
	restart        restartMode
	// starts and stops are the times its begin and its end state, in order.
	// open reports an end that is not known, as that of an event.
	starts, stops []float64
	open          bool
	// followers are the moments of others it brings, those of one animation
	// next to each other, in document order, the first linked of them told
	// already. bases are the animations it follows.
	followers []follower
	linked    int
	bases     []*animation

	// begins and ends are the moments it may begin and end at: those it
	// states and those others brought. changed reports one not looked at.
	begins, ends moments
	changed      bool
	// current is the interval it is in, or the next, and last the one before.
	current, last interval
	// passed is the end of the last interval that was over before anyone
	// asked for it.
	passed float64
	phase  phase
	// waits reports that it has not begun yet, telling that it is telling
	// its followers, and unheard that none of them takes what it tells.
	waits, telling, unheard bool
	// next is when it is to be looked at again, and slot its place among
	// those that wait for that.
	next float64
	slot int

	// taken is the interval the drawing shows.
	taken interval
}

// restartMode says when an animation that has begun may begin again.
type restartMode uint8

const (
	restartAlways restartMode = iota
	restartWhenNotActive
	restartNever
)

// phase is what an animation does at a moment.
type phase uint8

const (
	idle phase = iota
	running
	frozen
)

// follower is an animation that begins, or ends, with the begin or the end of
// another.
type follower struct {
	*animation

	ends, atEnd bool
	shift       float64
}

// What the memory budget is charged, until the drawing is animated, for an
// animation element, for a [follower], and for a moment one may begin or end
// at.
const (
	animationCost = 384
	followerCost  = 80
	momentCost    = 16
)

// toldPerTime is how many moments a group of linked animations brings to its
// members for each time it states, before it is taken for one that never ends.
// A chain of animations that each begin by two moments of the one before
// brings a power of two.
const toldPerTime = 16

// deepest is how many animations a change goes through at once: past it, the
// next one is looked at in its turn.
const deepest = 1000

// schedule finds the interval every animation is in, at time zero or once all
// are over (SVG Animations 2, 2.3), and reports false where the budget or the
// context ends it. Each group of animations that begin or end by one another
// goes from moment to moment by itself, each animation keeping its next.
//
// Where the animations of a group begin one another for ever, each takes from
// the others the first moment that begins it: the end of the first round is
// what is drawn, as the end of the first repetition is for one that repeats
// for ever.
//
// # Corpus evidence
//
//   - probe, html: of 42 timings sampled from 0 to 12 seconds, Chromium 156
//     draws an animation in its latest interval, over those that began
//     before: a begin that comes while it runs cuts it, unless its restart
//     says otherwise, each interval of an animation begins and ends the
//     others, and one it is told of after its begin, as for b.begin-5s, shows
//     from its end alone.
//   - probe, html: Chromium 156 ends an interval at the first end after its
//     begin, and an animation whose ends are all before does not run. One
//     whose end is that of an animation that never begins runs its duration.
func (a *animator) schedule() bool {
	for i, an := range a.list {
		an.index, an.group = i, an
	}
	for _, an := range a.list {
		if !a.read(an) {
			return false
		}
	}
	groups := make([]*animation, 0, len(a.list))
	for _, an := range a.list {
		groups = append(groups, an.first())
	}
	// Those of one group follow each other, in the order of the document.
	order := slices.Clone(a.list)
	slices.SortStableFunc(order, func(x, y *animation) int { return groups[x.index].index - groups[y.index].index })
	c := &clockwork{animator: a}
	for len(order) > 0 {
		n := 1
		for n < len(order) && groups[order[n].index] == groups[order[0].index] {
			n++
		}
		c.all, c.once = order[:n], false
		if c.run(); c.short {
			c.once = true
			c.run()
		}
		if a.ctx.Err() != nil || a.mem.Err() != nil {
			return false
		}
		order = order[n:]
	}
	return true
}

// first returns the first animation of the group of an.
func (an *animation) first() *animation {
	for an.group != an {
		an.group = an.group.group
		an = an.group
	}
	return an
}

// join makes one group of those of x and y.
func join(x, y *animation) {
	x, y = x.first(), y.first()
	if y.index < x.index {
		x, y = y, x
	}
	y.group = x
}

// read reads the timing of an, and links it to the animations it follows. It
// reports false when the budget refuses.
func (a *animator) read(an *animation) bool {
	an.simple = math.Inf(1)
	if d, ok := clock(attrOf(an.n, "dur")); ok && d > 0 {
		an.simple = d
	}
	an.active = an.simple
	count, counted := attrOK(an.n, "repeatCount")
	repeat, timed := attrOK(an.n, "repeatDur")
	if count = strings.TrimSpace(count); count == "indefinite" {
		an.active = math.Inf(1)
	} else if n, ok := parseNumber(count); ok && n > 0 {
		an.active = max(math.Round(an.active*n), 1)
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
	switch strings.TrimSpace(attrOf(an.n, "restart")) {
	case "never":
		an.restart = restartNever
	case "whenNotActive":
		an.restart = restartWhenNotActive
	}
	if v, ok := attrOK(an.n, "begin"); !ok {
		an.starts = []float64{0}
	} else if an.starts, ok = a.times(an, v, false); !ok {
		return false
	}
	if v, ok := attrOK(an.n, "end"); ok {
		if an.stops, ok = a.times(an, v, true); !ok {
			return false
		}
	}
	return true
}

// times returns the times the begin or the end v of an states, in order, and
// links an to the animations it names. It reports false when the budget
// refuses.
func (a *animator) times(an *animation, v string, ends bool) ([]float64, bool) {
	var out []float64
	for v := range strings.SplitSeq(v, ";") {
		if t, ok := offset(v); ok {
			if !a.take(1, momentCost) {
				return nil, false
			}
			out = append(out, t)
			continue
		}
		base, f, known := a.syncBase(v)
		if base == nil {
			an.open = an.open || ends && known
			continue
		}
		if f.animation, f.ends = an, ends; !a.take(1, followerCost) {
			return nil, false
		}
		base.followers = append(base.followers, f)
		if last := len(an.bases) - 1; last < 0 || an.bases[last] != base {
			an.bases = append(an.bases, base)
		}
		join(an, base)
	}
	slices.Sort(out)
	return slices.Compact(out), true
}

// syncBase parses a moment that names another animation, id.begin or id.end,
// with an offset (SVG Animations 2, 2.4.4): the animation, nil for one there is
// not. known reports a moment that is one, as that of an event is, and that
// does not come.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 takes what precedes the first + or, without
//     one, the first - for the moment, and what precedes its first dot for the
//     id, a backslash before a character making it one of the id: a-b.begin
//     names nothing, and a\-b.begin+0s the animation a-b.
func (a *animator) syncBase(v string) (base *animation, f follower, known bool) {
	sign := 1.0
	v, shift, shifted := strings.Cut(v, "+")
	if !shifted {
		sign = -1
		v, shift, shifted = strings.Cut(v, "-")
	}
	if shifted {
		t, ok := offset(shift)
		if !ok || strings.Contains(shift, ":") {
			return nil, f, false
		}
		f.shift = sign * t
	}
	v = strings.TrimSpace(v)
	id, event := make([]byte, 0, 32), ""
	for i := 0; i < len(v) && event == ""; i++ {
		switch {
		case v[i] == '.':
			event = v[i+1:]
			if event == "" {
				return nil, f, false
			}
			continue
		case v[i] == '\\' && i+1 < len(v):
			i++
		}
		id = append(id, v[i])
	}
	if event != "begin" && event != "end" {
		return nil, f, v != ""
	}
	f.atEnd = event == "end"
	if a.byNode == nil {
		a.byNode = make(map[*html.Node]*animation, len(a.list))
		for _, an := range a.list {
			a.byNode[an.n] = an
		}
	}
	return a.byNode[a.byID(string(id))], f, false
}

// clockwork goes through the moments of a group of animations.
type clockwork struct {
	*animator

	all []*animation
	// queue holds them by the moment each is to be looked at again, and now
	// is the one reached.
	queue queue
	now   float64
	// left is how many moments they may still bring one another, and short
	// reports that they had more. once has each take the first that begins
	// it alone.
	left        int
	short, once bool
	depth       int
}

// run takes the group to time zero, or to its end.
func (c *clockwork) run() {
	c.now, c.left, c.short = 0, 0, false
	c.queue = append(c.queue[:0], c.all...)
	for i, an := range c.all {
		an.begins, an.ends, an.changed = momentsOf(an.starts), momentsOf(an.stops), true
		an.current, an.last, an.passed = noInterval, noInterval, math.Inf(-1)
		an.phase, an.waits, an.telling, an.unheard, an.linked = idle, true, false, false, 0
		an.next, an.slot = math.Inf(1), i
		c.left += toldPerTime * (len(an.starts) + len(an.stops) + len(an.followers))
	}
	for i, an := range c.all {
		if i%1024 == 1023 && c.ctx.Err() != nil {
			return
		}
		c.update(an)
		an.look(-1)
		c.wait(an, an.after(-1))
		// Those before it that follow it, then those it follows.
		c.link(an, an.index)
		for _, base := range an.bases {
			if base.index < an.index {
				c.link(base, an.index)
			}
		}
	}
	until := 0.0
	if c.atEnd {
		until = math.MaxFloat64
	}
	for i := 0; c.queue[0].next <= until && !c.short; i++ {
		if i%1024 == 1023 && c.ctx.Err() != nil {
			return
		}
		an := c.queue[0]
		c.now = max(c.now, an.next)
		c.update(an)
		an.look(c.now)
		c.wait(an, an.after(c.now))
	}
	for _, an := range c.all {
		an.taken = an.shown(c.now)
	}
}

// wait has an looked at again at the moment t.
func (c *clockwork) wait(an *animation, t float64) {
	an.next = t
	heap.Fix(&c.queue, an.slot)
}

// link tells the followers of base up to the one of index last what interval
// base is in, those not told yet.
func (c *clockwork) link(base *animation, last int) {
	for base.linked < len(base.followers) && base.followers[base.linked].index <= last && !c.short {
		from := base.linked
		for f := base.followers[from].animation; base.linked < len(base.followers) && base.followers[base.linked].animation == f; {
			base.linked++
		}
		c.tell(base.followers[from:base.linked], base.current)
	}
}

// tellAll tells the followers of an of its interval.
func (c *clockwork) tellAll(an *animation) {
	if an.telling || an.unheard {
		return
	}
	iv, heard := an.current, false
	an.telling = true
	for from := 0; from < an.linked && !c.short; {
		to := from + 1
		for to < an.linked && an.followers[to].animation == an.followers[from].animation {
			to++
		}
		heard = c.tell(an.followers[from:to], iv) || heard
		from = to
	}
	an.telling, an.unheard = false, !heard && an.linked == len(an.followers)
}

// tell brings an animation the moments its links have of the interval iv of
// another, and reports whether it may take another one.
func (c *clockwork) tell(links []follower, iv interval) (heard bool) {
	an := links[0].animation
	for _, f := range links {
		if c.left--; c.left < 0 {
			c.short = true
			return true
		}
		t, list := iv.begin, &an.begins
		if f.atEnd {
			t = iv.end
		}
		if f.ends {
			list = &an.ends
		}
		t += f.shift
		if c.once && !f.ends && (an.last.known() || an.current.begin <= max(c.now, t)) {
			// It has begun, or does before.
			heard = heard || math.IsInf(t, 1)
			continue
		}
		heard = true
		if !math.IsInf(t, 1) && list.add(t) {
			an.changed = true
			if !c.take(1, momentCost) {
				c.short = true
				return true
			}
		}
	}
	switch {
	case !an.changed || an.telling:
	case c.depth == deepest:
		c.wait(an, c.now)
	default:
		c.depth++
		c.update(an)
		c.depth--
		if an.phase == running {
			an.look(c.now - 1)
		}
		// What it is now in shows from its next moment on: the one this
		// moment is, or a later one.
		if an.last.known() && an.last.end >= c.now {
			c.wait(an, an.last.end)
		} else {
			c.wait(an, an.after(c.now-1))
		}
	}
	return heard
}

// update finds the interval an is in at the moment reached, or the next.
func (c *clockwork) update(an *animation) {
	if an.changed {
		an.changed = false
		c.revise(an)
	}
	if !an.waits && an.restart == restartNever {
		return
	}
	if an.current.end > c.now && an.current.known() {
		if an.restart != restartAlways {
			return
		}
		again := an.begins.after(an.current.begin)
		if again >= an.current.end {
			return
		}
		an.current.end = again
		c.tellAll(an)
		if again > c.now {
			return
		}
	}
	from := an.passed
	switch {
	case an.waits:
	case an.current.known():
		from = max(from, an.current.end)
	case an.last.known():
		from = max(from, an.last.end)
	}
	iv := an.resolve(from, c.now)
	if iv == an.current {
		return
	}
	if an.current.known() {
		an.last = an.current
	}
	if an.current = iv; iv.known() {
		c.tellAll(an)
	}
}

// revise drops the interval of an where it has not begun, or ends it by the
// moments an now has.
func (c *clockwork) revise(an *animation) {
	switch {
	case an.current.begin > c.now:
		an.current = noInterval
	case an.current.end > c.now:
		end := an.endOf(an.current.begin)
		if math.IsNaN(end) {
			an.current = noInterval
			an.waits = an.waits || !an.last.known()
		} else if end != an.current.end {
			an.current.end = end
			c.tellAll(an)
		}
	}
}

// resolve returns the first interval of an that begins at from or later and
// ends after now.
func (an *animation) resolve(from, now float64) interval {
	for {
		iv := interval{begin: an.begins.after(from - 1)}
		if !iv.known() {
			return noInterval
		}
		if iv.end = an.endOf(iv.begin); math.IsNaN(iv.end) {
			return noInterval
		}
		if iv.end > now {
			return iv
		}
		if an.waits && iv.end > 0 {
			// It has run, though nothing saw it, and may freeze.
			an.current, an.waits = iv, false
		}
		from, an.passed = iv.end, iv.end
	}
}

// endOf returns the end of the interval that begins at begin, NaN for one that
// does not run: its ends are over.
func (an *animation) endOf(begin float64) float64 {
	end := an.ends.after(begin)
	if math.IsInf(end, 1) && len(an.ends) > 0 && !an.open {
		return math.NaN()
	}
	return min(end, begin+an.active)
}

// after returns the first moment after t an is to be looked at.
func (an *animation) after(t float64) float64 {
	next := an.begins.after(t)
	switch {
	case an.current.begin > t:
		next = min(next, an.current.begin)
	case an.current.end > t:
		next = min(next, an.current.end)
	}
	return next
}

// look finds what an does at the moment t.
func (an *animation) look(t float64) {
	switch {
	case an.current.contains(t):
		an.phase, an.waits = running, false
	case !an.waits && attrOf(an.n, "fill") == "freeze":
		an.phase = frozen
	default:
		an.phase = idle
	}
}

// shown returns the interval that says what an gives at the moment t.
func (an *animation) shown(t float64) interval {
	switch {
	case an.phase == idle:
		return noInterval
	case an.current.begin > t:
		return an.last
	}
	return an.current
}

// progress returns the progress of an in its simple duration and the
// repetitions before it, false where it has no effect (SVG Animations 2, 2.6
// and 2.7).
func (a *animator) progress(an *animation) (p, iteration float64, ok bool) {
	iv := an.taken
	if !iv.known() {
		return 0, 0, false
	}
	duration := iv.end - iv.begin
	t, ended := -iv.begin, a.atEnd || an.phase == frozen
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
	iteration = math.Floor(t / an.simple)
	rest := t - float64(iteration*an.simple)
	if rest == 0 && ended && iteration > 0 {
		return 1, iteration - 1, true
	}
	return rest / an.simple, iteration, true
}

// queue is a heap of animations, the first to be looked at, and then the first
// of the document, at its top.
type queue []*animation

func (q queue) Len() int { return len(q) }

func (q queue) Less(i, j int) bool {
	return q[i].next < q[j].next || q[i].next == q[j].next && q[i].index < q[j].index
}

func (q queue) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].slot, q[j].slot = i, j
}

// Push and Pop are those of [heap.Interface]: a queue keeps its length.
func (queue) Push(any) {}

func (queue) Pop() any { return nil }

// moments are times in order, each once, in stretches of at most
// [stretchTimes]: one more moves no more than that.
type moments [][]float64

// stretchTimes is the most times a stretch of [moments] holds.
const stretchTimes = 512

// momentsOf returns the moments of the times list, in order, which it does not
// change.
func momentsOf(list []float64) moments {
	if len(list) == 0 {
		return nil
	}
	return slices.Collect(slices.Chunk(list, stretchTimes))
}

// after returns the first moment after t, infinite for none.
func (m moments) after(t float64) float64 {
	i := sort.Search(len(m), func(i int) bool { return m[i][len(m[i])-1] > t })
	if i == len(m) {
		return math.Inf(1)
	}
	return m[i][sort.Search(len(m[i]), func(j int) bool { return m[i][j] > t })]
}

// add adds the moment t, and reports whether it is a new one.
func (m *moments) add(t float64) bool {
	list := *m
	if len(list) == 0 {
		*m = moments{{t}}
		return true
	}
	i := min(sort.Search(len(list), func(i int) bool { return list[i][len(list[i])-1] >= t }), len(list)-1)
	j, met := slices.BinarySearch(list[i], t)
	if met {
		return false
	}
	// The times of a document fill theirs: a longer one is a copy.
	list[i] = slices.Insert(list[i], j, t)
	if half := stretchTimes / 2; len(list[i]) > stretchTimes {
		rest := slices.Clone(list[i][half:])
		list[i] = list[i][:half]
		*m = slices.Insert(list, i+1, rest)
	}
	return true
}

// clock parses a clock value in microseconds (SVG Animations 2, 2.4.4): a
// number with a unit or not, or minutes or hours of two digits.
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
		return math.Round(total * second), true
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
	if !ok || isWSP(s[len(s)-1]) || !numeric.Finite(v) {
		return 0, false
	}
	return max(min(math.Round(v*unit*second), longest), -longest), true
}

// offset parses a signed clock value. Chromium 156 reads no sign before minutes
// or hours of two digits.
func offset(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	sign, signed := 1.0, true
	if v, ok := strings.CutPrefix(s, "-"); ok {
		s, sign = v, -1
	} else {
		s, signed = strings.CutPrefix(s, "+")
	}
	s = strings.TrimSpace(s)
	v, ok := clock(s)
	return sign * v, ok && !strings.HasPrefix(s, "-") && (!signed || !strings.Contains(s, ":"))
}
