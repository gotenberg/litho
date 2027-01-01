package css

import (
	"io"
	"regexp"
	"regexp/syntax"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxPatternBytes is the longest pattern attribute read: 8,192 bytes, where those of
// pages have a few dozen and one for every mail address of RFC 822 has 6,400. Anti-DoS
// guard, not spec-mandated.
const maxPatternBytes = 1 << 13

// maxPatternSize is the most instructions a pattern has once its counts are written out,
// a{3} being aaa: 8,192, which each character of a value may run through. Anti-DoS guard,
// not spec-mandated.
const maxPatternSize = 1 << 13

// keptPatternBytes is what the patterns kept for the inputs to come cost together, 4 MiB,
// or the last of them alone. A performance bound.
const keptPatternBytes = 4 << 20

// maxPatternWork is the most steps the patterns of a tree take together, to read them and
// to run values through them: 1<<26, half a second. Those of a page take some hundreds of
// thousands. Anti-DoS guard, not spec-mandated.
const maxPatternWork = 1 << 26

// What a pattern takes, in bytes. While it is read and compiled that is patternByteCost
// for a byte of its text, patternClassCost for a class of Unicode the text names and
// patternCompileCost for an instruction; then patternCost, patternInstCost for an
// instruction and patternRuneCost for an end of a range of characters.
//
// # Corpus evidence
//
//   - probe, go: with Go 1.27, 4,000 times a? takes 1.7 MB to read and 1.4 MB more to
//     compile, 212 bytes a byte of text and 170 an instruction, and is kept in 0.8 MB,
//     100 bytes an instruction; 2,000 times \pL takes 41 MB to read, of which 16 MB are
//     kept, 6 bytes for each end of a range.
const (
	patternByteCost    = 400
	patternClassCost   = 24 << 10
	patternCompileCost = 512
	patternCost        = 1 << 10
	patternInstCost    = 128
	patternRuneCost    = 8
)

// What reading a pattern takes, in steps of some ten nanoseconds: patternSteps, and
// patternByteSteps for a byte of its text, patternClassSteps for a class of Unicode the
// text names, patternFoldSteps for a range of characters of a text that ignores case, and
// patternInstSteps for an instruction.
//
// # Corpus evidence
//
//   - probe, go: with Go 1.27, 4,000 times a? takes 1.2 ms to read and 2 ms more to
//     compile; \pL takes 4 to 10 µs and \p{Lu} 40 µs where case is ignored; there
//     [B-\x{1E943}] takes 1.7 ms, for its characters are looked at one by one.
const (
	patternSteps      = 512
	patternByteSteps  = 16
	patternClassSteps = 8 << 10
	patternFoldSteps  = 192 << 10
	patternInstSteps  = 32
)

// ignoresCase finds a group of a pattern that ignores case.
var ignoresCase = regexp.MustCompile(`\(\?[a-zA-Z-]*i`)

// inputPattern is a pattern attribute that was read. re is nil for one that asks nothing
// of a value: it is past a limit, or a JavaScript regular expression Go's syntax does not
// have.
type inputPattern struct {
	re *regexp.Regexp
	// size is its instructions, and cost what it is charged while it is kept.
	size int
	cost int64
}

// patternCache keeps the pattern attributes read last, by their text, and what they are
// charged together. work is the steps all patterns took.
type patternCache struct {
	byText map[string]*inputPattern
	bytes  int64
	work   int
}

// matchesPattern reports whether v matches the pattern attribute p (HTML Standard,
// 4.10.5.3.6), which one that asks nothing does, and any once the patterns took
// maxPatternWork.
func (m *matcher) matchesPattern(p, v string) bool {
	if m.patterns.work > maxPatternWork {
		return true
	}
	pattern := m.patternOf(p)
	if pattern == nil || pattern.re == nil {
		return true
	}
	// Each character may run through all the instructions.
	r := &valueReader{Reader: strings.NewReader(v), m: m, steps: pattern.size}
	return pattern.re.MatchReader(r) || r.ended
}

// patternWork spends n steps on patterns, and reports whether they may go on.
func (m *matcher) patternWork(n int) bool {
	if m.patterns.work += n; m.patterns.work > maxPatternWork {
		m.warnPatterns("the patterns of inputs are past the work limit and the others were ignored")
		return false
	}
	return m.charge(n)
}

// patternOf returns the pattern attribute p, read once for the inputs that share it. It
// returns nil once the matching ended.
func (m *matcher) patternOf(p string) *inputPattern {
	if kept := m.patterns.byText[p]; kept != nil {
		return kept
	}
	pattern := m.readPattern(p)
	if pattern == nil {
		return nil
	}
	if m.patterns.bytes+pattern.cost > keptPatternBytes {
		m.releasePatterns()
	}
	if !m.takePattern(pattern.cost) {
		return nil
	}
	if m.patterns.byText == nil {
		m.patterns.byText = map[string]*inputPattern{}
	}
	m.patterns.byText[p] = pattern
	m.patterns.bytes += pattern.cost
	return pattern
}

// takePattern charges n bytes, and ends the matching when they are refused.
func (m *matcher) takePattern(n int64) bool {
	ok := m.mem.Take(1, n, "the patterns of inputs")
	m.over = m.over || !ok
	return ok
}

// releasePatterns forgets the patterns kept, and gives back what they are charged.
func (m *matcher) releasePatterns() {
	m.mem.Release(m.patterns.bytes)
	m.patterns.byText, m.patterns.bytes = nil, 0
}

// readPattern compiles the pattern attribute p, once what that takes is charged, and nil
// when the matching or the work on patterns ends first. What it takes is given back once
// it is compiled.
func (m *matcher) readPattern(p string) *inputPattern {
	out := &inputPattern{cost: patternCost + int64(len(p))}
	if len(p) > maxPatternBytes {
		m.warnPatterns(pastPatternSize)
		return out
	}
	taken := int64(0)
	defer func() { m.mem.Release(taken) }()
	take := func(bytes, steps int) bool {
		if !m.patternWork(steps) || !m.takePattern(int64(bytes)) {
			return false
		}
		taken += int64(bytes)
		return true
	}
	classes := strings.Count(p, `\p`) + strings.Count(p, `\P`)
	steps := patternSteps + len(p)*patternByteSteps + classes*patternClassSteps
	if ignoresCase.MatchString(p) {
		steps += strings.Count(p, "-") * patternFoldSteps
	}
	if !take(len(p)*patternByteCost+classes*patternClassCost, steps) {
		return nil
	}
	// The empty group keeps regexp from making a program of one pass, which has its own
	// copy of the ranges of each instruction and takes the square of their number.
	expr := "()^(?:" + p + ")$"
	tree, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return out
	}
	size := writtenOut(tree)
	if size > maxPatternSize {
		m.warnPatterns(pastPatternSize)
		return out
	}
	kept := size*patternInstCost + runesOf(tree)*patternRuneCost
	if !take(size*patternCompileCost+kept, size*patternInstSteps) {
		return nil
	}
	if out.re, err = regexp.Compile(expr); err != nil {
		return out
	}
	out.size = size
	out.cost += int64(kept)
	return out
}

// pastPatternSize is the warning for a pattern past maxPatternBytes or maxPatternSize.
const pastPatternSize = "the pattern of an input is past the size limit and was ignored"

// warnPatterns tells that patterns are past a limit.
func (m *matcher) warnPatterns(message string) {
	if m.warns != nil {
		m.warns.add(Warning{Code: warn.LimitReached, Effect: warn.Approximated, Message: message})
	}
}

// writtenOut returns how many instructions re has once its counts are written out, to a
// few. Go's syntax nests counts to a product of a thousand and expressions to a depth of a
// thousand, so that it stays below 2^31.
func writtenOut(re *syntax.Regexp) int {
	size := 0
	for _, sub := range re.Sub {
		size += writtenOut(sub)
	}
	switch re.Op { //nolint:exhaustive // the others are one instruction
	case syntax.OpLiteral:
		return max(len(re.Rune), 1)
	case syntax.OpConcat:
		return max(size, 1)
	case syntax.OpAlternate:
		return size + len(re.Sub) - 1
	case syntax.OpCapture:
		return size + 2
	case syntax.OpRepeat:
		// One more instruction skips each copy that may be missing, or goes back.
		skips := re.Max - re.Min
		if re.Max < 0 {
			skips = 1
		}
		return size*max(re.Min, re.Max, 1) + skips
	}
	return size + 1
}

// runesOf returns the ends of the ranges of characters re names.
func runesOf(re *syntax.Regexp) int {
	n := len(re.Rune)
	for _, sub := range re.Sub {
		n += runesOf(sub)
	}
	return n
}

// valueReader reads a value for a pattern, for so many steps a character, until the
// matching or the work on patterns ends.
type valueReader struct {
	*strings.Reader
	m     *matcher
	steps int
	ended bool
}

// ReadRune implements [io.RuneReader].
func (r *valueReader) ReadRune() (rune, int, error) {
	if !r.m.patternWork(r.steps) {
		r.ended = true
		return 0, 0, io.EOF
	}
	return r.Reader.ReadRune()
}
