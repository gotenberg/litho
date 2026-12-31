package svg

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestAnimate_Times checks the interval an animation is in at time zero and
// once all are over, as Chromium has it: each begins again, and has others
// begin and end again.
func TestAnimate_Times(t *testing.T) {
	const base = `<set id="b" attributeName="y" to="0" `
	for _, tt := range []struct{ name, animation, start, end string }{
		{"begun again after another", `<set attributeName="x" to="20" begin="0s;4s" dur="1s" fill="freeze"/><set attributeName="x" to="30" begin="2s" dur="1s" fill="freeze"/>`, "20", "20"},
		{"never again", `<set attributeName="x" to="20" begin="0s;4s" dur="1s" restart="never" fill="freeze"/><set attributeName="x" to="30" begin="2s" dur="1s" fill="freeze"/>`, "20", "30"},
		{"again when it is over", `<set attributeName="x" to="20" begin="0s;4s" dur="1s" restart="whenNotActive" fill="freeze"/><set attributeName="x" to="30" begin="2s" dur="1s" fill="freeze"/>`, "20", "20"},
		{"not again as it runs", `<set attributeName="x" to="20" begin="0s;4s" dur="5s" restart="whenNotActive" fill="freeze"/><set attributeName="x" to="30" begin="2s" dur="1s" fill="freeze"/>`, "20", "30"},
		{"begun last at one moment", `<set attributeName="x" to="40" begin="2s"/><set attributeName="x" to="20" begin="1s;2s"/>`, "10", "20"},
		{"in the order of time", `<set attributeName="x" to="20" begin="c.begin" fill="freeze" dur="1s"/><set id="c" attributeName="y" to="0" begin="3s;1s"/><set attributeName="x" to="30" begin="2s" dur="1s" fill="freeze"/>`, "10", "20"},

		{"an end for each begin", `<animate attributeName="x" from="0" to="80" begin="0s;2s" end="1s;4s" dur="4s" fill="freeze"/>`, "0", "40"},
		{"an end at the begin", `<animate attributeName="x" from="0" to="80" begin="1s;3s" end="1s;4s" dur="5s" fill="freeze"/>`, "10", "16"},
		{"no end left", `<animate attributeName="x" from="0" to="80" begin="0s;3s" end="1s" dur="5s" fill="freeze"/>`, "0", "16"},
		{"no end left but an event", `<animate attributeName="x" from="0" to="80" begin="0s;3s" end="1s;click" dur="5s" fill="freeze"/>`, "0", "80"},

		{"with each begin of another", `<set attributeName="x" to="20" begin="b.begin" dur="1s" fill="freeze"/><set attributeName="x" to="30" begin="2s" fill="freeze"/>` + base + `begin="0s;3s" dur="1s"/>`, "20", "20"},
		{"with the end a begin cuts", `<set attributeName="x" to="20" begin="b.end" dur="1s" fill="freeze"/><set attributeName="x" to="30" begin="10s"/>` + base + `begin="0s;3s" dur="9s"/>`, "10", "20"},
		{"once, with the end a begin cuts", `<set attributeName="x" to="20" begin="b.end" dur="1s" restart="never" fill="freeze"/><set attributeName="x" to="30" begin="5s" fill="freeze"/>` + base + `begin="0s;3s" dur="9s"/>`, "10", "30"},
		{"with the end of one not cut", `<set attributeName="x" to="20" begin="b.end" dur="1s" fill="freeze"/><set attributeName="x" to="30" begin="10s"/>` + base + `begin="0s;3s" dur="9s" restart="whenNotActive"/>`, "10", "30"},
		{"ended by the second begin of another", `<animate attributeName="x" from="0" to="80" begin="2s" end="b.begin" dur="8s" fill="freeze"/>` + base + `begin="1s;4s" dur="1s"/>`, "10", "20"},

		{"with an end another moves", `<set attributeName="x" to="20" begin="b.end" dur="1s" restart="never" fill="freeze"/><set attributeName="x" to="30" begin="5s" fill="freeze"/>` + base +
			`end="c.begin" dur="20s"/><set id="c" attributeName="y" to="0" begin="d.end"/><set id="d" attributeName="y" to="0" begin="0s;2s" dur="9s"/>`, "10", "30"},
		{"told once it has begun", `<animate attributeName="x" from="0" to="80" begin="b.begin-5s" dur="10s"/>` + base + `/>`, "10", "10"},
		{"told by one before it", base + `/><animate attributeName="x" from="0" to="80" begin="b.begin-5s" dur="10s"/>`, "10", "10"},
		{"told by one that has begun", `<animate attributeName="x" from="0" to="80" begin="b.begin+1s" dur="10s"/>` + base + `begin="-5s"/>`, "10", "10"},
		{"told once it has begun, frozen", `<animate attributeName="x" from="0" to="80" begin="b.begin-5s" dur="10s" fill="freeze"/>` + base + `/>`, "10", "80"},
		{"told once it is over", `<animate attributeName="x" from="0" to="80" begin="b.begin-5s" dur="4s" fill="freeze"/>` + base + `/>`, "10", "10"},
		{"told once it has begun, for ever", `<set attributeName="x" to="80" begin="b.begin-5s"/>` + base + `/>`, "10", "10"},
		{"told once it has begun, by an end", `<animate attributeName="x" from="0" to="80" begin="b.end-9s" dur="10s"/>` + base + `dur="4s"/>`, "10", "10"},

		{"by its own begin", `<animate id="a" attributeName="x" from="0" to="160" begin="-5s;a.begin+4s" dur="8s" fill="freeze"/>`, "20", "160"},
		{"by its own begin, once a time", `<animate id="a" attributeName="x" from="0" to="160" begin="-5s;a.begin+2s" dur="8s" fill="freeze"/>`, "60", "160"},
		{"by its own end", `<animate id="a" attributeName="x" from="0" to="80" begin="0s;a.end" dur="2s" fill="freeze"/>`, "0", "80"},
		{"by its own end, over", `<animate id="a" attributeName="x" from="0" to="80" begin="-5s;a.end" dur="2s"/>`, "10", "10"},
		{"a loop, with one that begins twice", `<set id="a" attributeName="y" to="0" begin="0s;b.end" dur="1s"/>` + base + `begin="a.end" dur="1s"/><set attributeName="x" to="20" begin="0s;4s" dur="1s" fill="freeze"/><set attributeName="x" to="30" begin="2s" fill="freeze"/>`, "20", "20"},
		{"a loop entered by its second", `<animate id="a" attributeName="x" from="30" to="40" begin="b.end" dur="1s" fill="freeze"/><animate id="b" attributeName="x" from="50" to="60" begin="0s;a.end" dur="1s" fill="freeze"/>`, "50", "40"},

		{"minutes with a sign", `<animate attributeName="x" from="0" to="80" begin="-00:30" dur="01:00"/>`, "10", "10"},
		{"longer than time", `<animate attributeName="x" from="0" to="80" begin="-1e300s" dur="1e300s" fill="freeze"/>`, "10", "10"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			src := `<text><tspan id="t" x="10">` + tt.animation + `</tspan></text>`
			for at, want := range map[css.AnimationTime]string{css.AnimationsAtStart: tt.start, css.AnimationsAtEnd: tt.end} {
				got := strings.TrimPrefix(animatedAttrs(t, src, at), "y=0 ")
				if got = strings.TrimSuffix(got, " y=0"); got == "y=0" {
					got = "x=10"
				}
				if got != "x="+want {
					t.Errorf("at %d: %q, want x=%s", at, got, want)
				}
			}
		})
	}
}

// TestAnimate_Names checks which animation the begin of another names, as
// Chromium reads it.
func TestAnimate_Names(t *testing.T) {
	for _, tt := range []struct {
		id, begin string
		begins    bool
	}{
		{"b", "b.begin", true},
		{"b", " b.begin + 0s ", true},
		{"b", "b.begin -0s", true},
		{"b", "b.begin+-0s", true},
		{"b", "b.begin+00:00", false},
		{"b", "b.begin+", false},
		{"b", "b.begin+x", false},
		{"b", "b .begin", false},
		{"b", "b. begin", false},
		{"b", "b.BEGIN", false},
		{"b", "b.c.begin", false},
		{"b", `\b.begin`, true},
		{"b.c", "b.c.begin", false},
		{"b.c", `b\.c.begin`, true},
		{"b-c", "b-c.begin", false},
		{"b-c", `b\-c.begin`, false},
		{"b-c", "b-c.begin+0s", true},
		{"b+c", `b\+c.begin`, false},
		{`b\c`, `b\\c.begin`, true},
	} {
		src := `<text><tspan id="t" x="10"><set attributeName="x" to="60" begin="` + tt.begin + `"/><set href="#n" id="` + tt.id + `"/></tspan></text>`
		if got := animatedAttrs(t, src, css.AnimationsAtStart); got == "x=60" != tt.begins {
			t.Errorf("%s names %s: %q", tt.begin, tt.id, got)
		}
	}
}

// parsed returns the tree of an svg element that holds src.
func parsed(t *testing.T, src string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader("<svg>" + src + "</svg>"))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// TestAnimate_LongChain checks that a chain past [deepest] is followed to its
// end, in both orders.
func TestAnimate_LongChain(t *testing.T) {
	const n = 3 * deepest
	var forth, back strings.Builder
	fmt.Fprintf(&back, `<set attributeName="x" to="60" begin="s%d.begin"/>`, n)
	for i := range n + 1 {
		begin := func(i int) string {
			if i == 0 {
				return "0s"
			}
			return fmt.Sprintf("s%d.begin", i-1)
		}
		fmt.Fprintf(&forth, `<set id="s%d" attributeName="y" to="0" begin="%s"/>`, i, begin(i))
		fmt.Fprintf(&back, `<set id="s%d" attributeName="y" to="0" begin="%s"/>`, n-i, begin(n-i))
	}
	fmt.Fprintf(&forth, `<set attributeName="x" to="60" begin="s%d.begin"/>`, n)
	for name, src := range map[string]string{"forth": forth.String(), "back": back.String()} {
		for _, at := range []css.AnimationTime{css.AnimationsAtStart, css.AnimationsAtEnd} {
			if got := animatedAttrs(t, `<text><tspan id="t" x="10">`+src+`</tspan></text>`, at); !strings.Contains(got, "x=60") {
				t.Errorf("%s at %d: %q", name, at, got)
			}
		}
	}
}

// TestAnimate_TimesEnd checks that animations that begin others many times over
// end, in proportion to the source.
func TestAnimate_TimesEnd(t *testing.T) {
	const n = 8000
	each := func(n int, f string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, f, i)
		}
		return b.String()
	}
	for name, src := range map[string]string{
		"twice as many each time": `<set id="a0" attributeName="x" to="1"/>` + each(n, `<set id="a%[1]d" attributeName="x" to="1" dur=".1s" begin="a%[1]d.end;b%[1]d.begin;b%[1]d.end+1s"/><set id="b%[1]d" attributeName="x" to="1" dur=".2s" begin="a%[1]d.begin;a%[1]d.end+1s"/>`),
		"many of many":            `<set id="a" attributeName="x" to="1" begin="` + each(n, "%d;") + `"/>` + each(n, `<set attributeName="x" to="%d" begin="a.begin"/>`),
		"many between others":     `<set id="a" attributeName="x" to="1" begin="` + each(5*n, ".%06d;") + `"/><set attributeName="x" to="1" begin="a.begin;a.begin+999999;` + each(5*n, "1%05d;") + `"/>`,
		"many over":               `<set id="a" attributeName="x" to="1" begin="` + each(5*n, "%d;") + `"/><set attributeName="x" to="1" dur=".5s" begin="a.begin+999999;` + each(5*n, "-%d;") + `"/>`,
	} {
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
		doc, start := parsed(t, "<rect>"+src+"</rect>"), time.Now()
		Animate(ctx, doc, css.AnimationsAtEnd, mem)
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: %v", name, d)
		}
		if ctx.Err() != nil {
			t.Errorf("%s: refused: %v", name, context.Cause(ctx))
		}
		done()
	}
}

// TestAnimate_Charges checks that what the animations hold counts against the
// memory a conversion may take: the moments they follow and bring, and the
// steps they take.
func TestAnimate_Charges(t *testing.T) {
	const n = 1000
	for name, tt := range map[string]struct {
		src  string
		most int64
	}{
		"followers": {`<rect><set id="a" attributeName="x" to="1"/><set attributeName="x" to="1" begin="` + strings.Repeat("a.begin;", n) + `"/></rect>`, n * followerCost},
		"moments":   {`<rect><set id="a" attributeName="x" to="1" begin="` + strings.Repeat("1;", n) + `"/></rect>`, n * momentCost},
		"brought": {`<rect><set id="a" attributeName="x" to="1" begin="` + func() string {
			var b strings.Builder
			for i := range n {
				fmt.Fprintf(&b, "%d;", i)
			}
			return b.String()
		}() + `"/><set attributeName="x" to="1" begin="a.begin"/></rect>`, 3 * n * momentCost / 2},
		"steps": {`<rect>` + strings.Repeat(`<animate attributeName="x" from="1" by="1" accumulate="sum" begin="-3s" dur="2s" repeatCount="2"/>`, n) + `</rect>`, n * (animationCost + 3*stepCost)},
	} {
		for most, fits := range map[int64]bool{tt.most: false, 1 << 30: true} {
			ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: most})
			at := css.AnimationsAtStart
			if name == "brought" {
				at = css.AnimationsAtEnd
			}
			Animate(ctx, parsed(t, tt.src), at, mem)
			if ctx.Err() == nil != fits {
				t.Errorf("%s in %d bytes: %v", name, most, context.Cause(ctx))
			}
			done()
		}
	}
}

// asked counts how often its error is asked for.
type asked struct {
	context.Context //nolint:containedctx // it is one

	times int
}

func (a *asked) Err() error {
	a.times++
	return a.Context.Err()
}

// TestAnimate_AsksToStop checks that timing many animations, or one that begins
// many times, looks at the end of the conversion as it goes.
func TestAnimate_AsksToStop(t *testing.T) {
	const n = 50 * 1024
	asks := func(src string, at css.AnimationTime) int {
		ctx := &asked{Context: t.Context()}
		Animate(ctx, parsed(t, src), at, nil)
		return ctx.times
	}
	var begins strings.Builder
	for i := range n {
		fmt.Fprintf(&begins, "%d;", i)
	}
	// They target nothing, which leaves the timing alone.
	if got := asks(strings.Repeat(`<set href="#n"/>`, n), css.AnimationsAtStart); got < n {
		t.Errorf("%d animations: asked %d times", n, got)
	}
	once := `<set href="#n" begin="` + begins.String() + `"/>`
	if got := asks(once, css.AnimationsAtEnd) - asks(once, css.AnimationsAtStart); got < 49 {
		t.Errorf("%d intervals: asked %d times", n, got)
	}
}

// TestMoments checks that the moments are in order, each once, over many
// stretches.
func TestMoments(t *testing.T) {
	var m moments
	const n = 5 * stretchTimes
	for i := range n {
		at := float64(i * 7919 % n)
		if !m.add(at) || m.add(at) {
			t.Fatalf("%v is not new, or new twice", at)
		}
	}
	list := slices.Concat(m...)
	if len(list) != n || !slices.IsSorted(list) {
		t.Fatalf("%d moments, in order: %v", len(list), slices.IsSorted(list))
	}
	if long := slices.IndexFunc(m, func(s []float64) bool { return len(s) > stretchTimes }); long >= 0 {
		t.Errorf("a stretch of %d moments", len(m[long]))
	}
	for i := -1; i < n-1; i++ {
		if got := m.after(float64(i)); got != float64(i+1) {
			t.Fatalf("after %d comes %v", i, got)
		}
	}
	own := []float64{1, 3}
	if m = momentsOf(own); !m.add(2) || own[1] != 3 {
		t.Errorf("a moment more changes the list: %v", own)
	}
}
