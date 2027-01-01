package css

import (
	"context"
	"regexp/syntax"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// TestInputPattern checks what a pattern asks of a value, and that one past a limit asks
// nothing and is reported.
func TestInputPattern(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, pattern, value string
		want, ignored        bool
	}{
		{"matches", "[a-z]{2,}", "abc", true, false},
		{"does not match", "[a-z]{2,}", "a", false, false},
		{"matches a part", "b", "abc", false, false},
		{"alternatives", "a|b", "ab", false, false},
		{"a long value", "a*", strings.Repeat("a", 1<<16), true, false},
		{"a long value that does not match", "a*", strings.Repeat("a", 1<<16) + "b", false, false},
		{"many ranges", strings.Repeat("[a-z]", 500), "a", false, false},
		{"case ignored", "(?i:[a-z]{2})", "Ab", true, false},
		{"not of Go's syntax", "(?=a)b", "c", true, false},
		{"the longest", "a" + strings.Repeat("(?:)", maxPatternBytes/4-1) + "b?", "c", false, false},
		{"too long", "aaaa" + strings.Repeat("(?:)", maxPatternBytes/4-1) + "b", "c", true, true},
		{"the most instructions", "(?:a{1000}){1}" + strings.Repeat("a{1000}", maxPatternSize/1000-1) + "a{" + strconv.Itoa(maxPatternSize%1000-20) + "}", "b", false, false},
		{"too many instructions", strings.Repeat("a{1000}", maxPatternSize/1000+1), "b", true, true},
		{"counts in counts", strings.Repeat("(?:(?:a{10}){10}b){10}", 20), "b", true, true},
	} {
		ctx, budget, done := limits.WithBudget(t.Context(), models.Limits{})
		m := newMatcher("", 0, false, nil)
		m.ctx, m.mem, m.warns = ctx, budget, &warnings{}
		for range 2 {
			if got := m.matchesPattern(tt.pattern, tt.value); got != tt.want || m.over {
				t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
			}
		}
		if ws := m.warns.result(); tt.ignored != (len(ws) == 1 && ws[0].Code == warn.LimitReached) || !tt.ignored && len(ws) > 0 {
			t.Errorf("%s: warnings %v", tt.name, ws)
		}
		if held := budget.Held(); held == 0 || held != m.patterns.bytes || len(m.patterns.byText) != 1 {
			t.Errorf("%s: %d bytes held for %d patterns of %d", tt.name, held, len(m.patterns.byText), m.patterns.bytes)
		}
		m.warns = nil
		m.releasePatterns()
		m.matchesPattern(tt.pattern, tt.value)
		m.releasePatterns()
		if held := budget.Held(); held != 0 {
			t.Errorf("%s: %d bytes held once the patterns are gone", tt.name, held)
		}
		done()
	}
}

// TestInputPattern_Size compares the instructions counted before a pattern is compiled
// with those it has.
func TestInputPattern_Size(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"", "a", "abc", "a*", "a+", "a?", "(a)", "(?:ab|cd|e)", "[^a]", ".", "^$", `\pL`, "a{3}", "a{3,}", "a{0,5}", "a{2,5}", "a{1}", "a{0}",
		"(a?){100}", "(?:a{3}|b){20}", "(a|b)?", "((((a))))", "(?:a{2,4}b){3,9}", "(?i)straße{9}", `\bx\B`, `[A-Za-z0-9]{2,64}@[a-z]+\.[a-z]{2,}`,
	} {
		tree, err := syntax.Parse(src, syntax.Perl)
		if err != nil {
			t.Fatal(err)
		}
		size := writtenOut(tree)
		prog, err := syntax.Compile(tree.Simplify())
		if err != nil {
			t.Fatal(err)
		}
		// Two instructions fail and match.
		if has := len(prog.Inst) - 2; size < has || size > has+has/4+4 {
			t.Errorf("%q has %d instructions, %d counted", src, has, size)
		}
	}
}

// TestInputPattern_Memory compares what patterns keep in memory with what they are
// charged.
//
//nolint:paralleltest // it measures the heap
func TestInputPattern_Memory(t *testing.T) {
	heap := func() int64 {
		var s runtime.MemStats
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&s)
		return int64(s.HeapAlloc) //nolint:gosec // far below the limit
	}
	for name, src := range map[string]string{
		"instructions": strings.Repeat("a?", 4000), "counts": strings.Repeat("(?:ab?c){300}", 3), "classes": strings.Repeat(`\pL`, 2000),
		"a class many times": `\pL{900}`, "a class more times": `\pL{1000}\pL{1000}`, "captures": strings.Repeat("(", 400) + "a" + strings.Repeat(")", 400), "small": "[a-z]{2,8}",
	} {
		used := heap()
		m := newMatcher("", 0, false, nil)
		for range 4 {
			m.matchesPattern(src, "x")
		}
		used = heap() - used
		if cost := m.patterns.bytes; used > cost+cost/4+64<<10 || cost > 4*used+64<<10 {
			t.Errorf("%s: %d bytes in use, %d charged", name, used, cost)
		}
		runtime.KeepAlive(m)
	}
}

// TestInputPattern_Reading finds the least memory patterns are read in, which is what
// reading them takes.
func TestInputPattern_Reading(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		src string
		mb  int
	}{
		"text": {strings.Repeat("(?:)", maxPatternBytes/5), 3}, "instructions": {strings.Repeat("a{1000}", 8), 5},
		"classes": {strings.Repeat(`\pL`, 2000), 72}, "negated classes": {strings.Repeat(`\PL`, 2000), 72},
	} {
		least := sort.Search(200, func(room int) bool {
			ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: int64(room)<<20 + 1})
			defer done()
			m := newMatcher("", 0, false, nil)
			m.ctx, m.mem = ctx, limits.BudgetFrom(ctx)
			m.matchesPattern(tt.src, "a")
			return !m.over
		})
		if least < tt.mb || least > tt.mb+tt.mb/8+1 {
			t.Errorf("%s: read in %d MB, want %d", name, least, tt.mb)
		}
	}
}

// TestInputPattern_Kept reads a pattern once for the inputs that share it, and keeps the
// last ones only.
func TestInputPattern_Kept(t *testing.T) {
	t.Parallel()
	m := newMatcher("", 0, false, nil)
	src := strings.Repeat("a?", 2000)
	m.matchesPattern(src, "a")
	first := m.steps
	m.matchesPattern(src, "a")
	if again := m.steps - first; again*10 > first {
		t.Errorf("%d steps, and %d for the same pattern", first, again)
	}
	most := int64(0)
	for i := range 40 {
		m.matchesPattern(src+strconv.Itoa(i), "a")
		if m.patterns.byText[src+strconv.Itoa(i)] == nil {
			t.Fatal("the last pattern is not kept")
		}
		most = max(most, m.patterns.bytes)
		sum := int64(0)
		for _, p := range m.patterns.byText {
			sum += p.cost
		}
		if sum != m.patterns.bytes {
			t.Fatalf("patterns of %d bytes, %d charged", sum, m.patterns.bytes)
		}
	}
	if most > keptPatternBytes || most < keptPatternBytes/2 {
		t.Errorf("%d bytes kept, want %d at most", most, keptPatternBytes)
	}
}

// TestInputPattern_Work ignores patterns once they took the most steps, and says so once:
// those read, and those a value is run through.
func TestInputPattern_Work(t *testing.T) {
	t.Parallel()
	const left = maxPatternWork / 8
	for _, tt := range []struct {
		name, pattern string
		value         string
		// count is how many of them the work left allows.
		count int
	}{
		{"small", "b", "a", left / patternSteps},
		{"long", strings.Repeat("(?:)", maxPatternBytes/5) + "b", "a", left / (patternByteSteps * maxPatternBytes / 5 * 4)},
		{"classes", strings.Repeat(`\pL`, 1000) + strings.Repeat(`\PL`, 1000), "a", left / (2000 * patternClassSteps)},
		{"ranges without case", "(?i:" + strings.Repeat("[a-z]", 100) + ")", "a", left / (100 * patternFoldSteps)},
		{"instructions", strings.Repeat("a{1000}", 8), "b", left / (8000 * patternInstSteps)},
		{"values", "a{1000}b*", strings.Repeat("a", 1000) + strings.Repeat("b", 2000) + "a", left / (3000 * 1000)},
	} {
		m := newMatcher("", 0, false, nil)
		m.warns, m.patterns.work = &warnings{}, maxPatternWork-left
		if m.matchesPattern("b", "a") {
			t.Errorf("%s: the first pattern is ignored", tt.name)
		}
		ignored := 0
		for i := range tt.count + 2 {
			switch ok := m.matchesPattern(tt.pattern+strconv.Itoa(i), tt.value); {
			case ok:
				ignored++
			case m.patterns.work > maxPatternWork:
				t.Fatalf("%s: pattern %d asks for a value past the limit", tt.name, i)
			}
		}
		if ignored == 0 || ignored > tt.count/2+2 {
			t.Errorf("%s: %d of %d patterns are ignored", tt.name, ignored, tt.count+2)
		}
		if ws := m.warns.result(); len(ws) != 1 || ws[0].Code != warn.LimitReached {
			t.Errorf("%s: warnings %v", tt.name, ws)
		}
		spent := m.patterns.work
		for range 2 {
			if !m.matchesPattern("b", "a") || m.patterns.work != spent {
				t.Errorf("%s: the first pattern is still read", tt.name)
			}
			m.releasePatterns()
		}
	}
}

// TestInputPattern_Stop ends the reading of patterns and of values with the context, and
// with the budget.
func TestInputPattern_Stop(t *testing.T) {
	t.Parallel()
	ended := func() context.Context {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		return ctx
	}()
	// So many of each take more steps than there are between two looks at the context.
	for _, tt := range []struct {
		name  string
		count int
		ask   func(m *matcher, i int)
	}{
		{"bytes", 200, func(m *matcher, i int) { m.matchesPattern(strconv.Itoa(i)+strings.Repeat("(?=)", 100), "") }},
		{"classes", 500, func(m *matcher, i int) { m.matchesPattern(strconv.Itoa(i)+`(?=\pL\PL\pL\PL`, "") }},
		{"instructions", 40, func(m *matcher, i int) { m.matchesPattern("a{1000}"+strconv.Itoa(i), "") }},
		{"values", 1, func(m *matcher, _ int) {
			m.matchesPattern("a{1000}b*", strings.Repeat("a", 1000)+strings.Repeat("b", 1000))
		}},
	} {
		m := newMatcher("", 0, false, nil)
		m.ctx, m.check = ended, stepsPerCheck
		for i := range tt.count {
			tt.ask(m, i)
		}
		if !m.over {
			t.Errorf("%s: %d steps, and the matching goes on", tt.name, m.steps)
		}
	}
	// The bytes are refused at each of the places that ask for them.
	places := map[int]bool{}
	for room := int64(1 << 10); room < 1<<20; room += 8 << 10 {
		ctx, budget, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: room})
		m := newMatcher("", 0, false, nil)
		m.ctx, m.mem = ctx, budget
		m.matchesPattern("(?:a?){200}"+strings.Repeat("b", 100), "a")
		if m.over != (budget.Err() != nil) {
			t.Errorf("%d bytes: the matching ended is %v, the budget says %v", room, m.over, budget.Err())
		}
		if held := budget.Held(); held != m.patterns.bytes {
			t.Errorf("%d bytes: %d held, %d for patterns", room, held, m.patterns.bytes)
		}
		places[m.steps] = true
		done()
	}
	if len(places) < 3 {
		t.Errorf("the steps at which the budget refuses are %v, want 3 at least", places)
	}
}

// TestCompute_InputPattern matches the patterns of a page, and reports one past a limit.
func TestCompute_InputPattern(t *testing.T) {
	t.Parallel()
	doc := parseHTML(t, "<input id=a pattern=a value=b><input id=b pattern=b value=b><input id=c value=b pattern='"+strings.Repeat("a{1000}", 9)+"'>")
	if got, _ := matchedIDs(t, doc, "input:invalid"); !slices.Equal(got, []string{"a"}) {
		t.Errorf("%v is invalid", got)
	}
	computed, err := NewResolver(a4, []Sheet{{Sheet: mustParse(t, "input:invalid { color: red }")}}).Compute(t.Context(), doc, ComputeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ws := computed.Warnings(); len(ws) != 1 || ws[0].Code != warn.LimitReached {
		t.Errorf("warnings %v", ws)
	}
}
