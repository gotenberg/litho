package svg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

func FuzzParse(f *testing.F) {
	f.Add([]byte(`<svg width="100" height="100" viewBox="0 0 10 10"><style>.a{fill:red}</style><defs><linearGradient id="g"><stop offset="0" stop-color="red"/><stop offset="1"/></linearGradient><clipPath id="c"><circle r="5"/></clipPath></defs><g opacity=".5" transform="rotate(10)"><rect class="a" width="5" height="5" rx="1" clip-path="url(#c)"/><use href="#g"/><path d="M0 0A5 5 0 1 1 9 9z" fill="url(#g)" stroke="blue" stroke-dasharray="1 2"/><text x="1 2" y="3">Hi<tspan dx="1">there</tspan></text></g></svg>`))
	f.Add([]byte(`<svg width="10" height="1`))
	f.Add([]byte(`<svg width="100" height="100"><defs><marker id="m" markerWidth="4" markerHeight="4" orient="1e307rad"><foreignObject width="4" height="4"/></marker>` +
		`<path id="p" d="M0 0H90" pathLength="5e-324"/><pattern id="t" width="1e-7" height="1e-7" patternUnits="userSpaceOnUse"><rect width="1" height="1"/></pattern></defs>` +
		`<path d="M0 0L5 5L9 0" stroke="black" marker-mid="url(#m)" fill="url(#t)"/><clipPath id="c"><text><textPath href="#p">X</textPath></text></clipPath><rect width="9" height="9" clip-path="url(#c)"/></svg>`))
	f.Add([]byte(`<svg><use id="a" href="#b"/><use id="b" href="#a"/><symbol id="s" viewBox="0 0 0 0"/><use href="#s"/></svg>`))
	f.Add([]byte(`<s:svg xmlns:s="http://www.w3.org/2000/svg"><s:linearGradient id="g"><s:stop/><s:stop offset="1" stop-color="red"/></s:linearGradient><s:clipPath id="h"><s:rect width="5" height="9"/></s:clipPath><s:clipPath id="c"><s:text x="1" y="8" font-family="Ahem" font-size="8">X</s:text><s:rect width="9" height="3" clip-rule="evenodd" clip-path="url(#h)"/></s:clipPath><s:rect width="9" height="9" opacity=".5" stroke="url(#g)" clip-path="url(#c)"/><s:text y="9" stroke="blue">Y</s:text></s:svg>`))
	f.Add([]byte(`<svg width="99" height="99" font-family="Ahem"><path id="p" d="M0 0H1"/><g text-decoration="underline wavy" letter-spacing="1e30"><text y="9" font-size="1e-4" textLength="1e30" lengthAdjust="spacingAndGlyphs">ab<tspan textLength="5" dominant-baseline="hanging">cd</tspan></text>` +
		`<text rotate="1e300 -9 1e-300" textLength="1e30" style="text-decoration:overline dotted 1e30px"><textPath href="#p">abc</textPath>É</text></g></svg>`))
	f.Add([]byte(`<svg width="99" height="99"><filter id="f" x="-9" width="1e9" primitiveUnits="objectBoundingBox"><feTurbulence baseFrequency="1e300 .1" numOctaves="1e9" seed="-1e30" stitchTiles="stitch" result="n"/><feImage href="#r" x="1e-9"/><feDisplacementMap in2="n" scale="1e300" xChannelSelector="R"/><feConvolveMatrix order="3 2" kernelMatrix="1 1e300 -1 0 2 1e-300" divisor="1e-300" bias="9" edgeMode="wrap"/>` +
		`<feSpecularLighting surfaceScale="-1e300" specularExponent="1e9"><feSpotLight z="1e300" limitingConeAngle="-90"/></feSpecularLighting></filter><rect id="r" width="9" height="9" filter="url(#f)"/></svg>`))
	fonts := ahem(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
		defer done()
		d, err := Parse(ctx, data, Options{Fonts: fonts})
		if err != nil {
			return
		}
		_ = d.Size()
		frags := d.Draw(ctx, typeset.Rect{X: 1, Y: 2, Width: 30, Height: 40})
		doc := &typeset.Document{Pages: []*typeset.Page{{Width: 50, Height: 50, Content: frags}}}
		if err := doc.Validate(t.Context()); err != nil {
			t.Fatalf("invalid drawing: %v", err)
		}
	})
}

func FuzzExpandEntities(f *testing.F) {
	valid := `<?xml version="1.0"?><!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "svg11.dtd" [
	<!ENTITY ns_svg "http://www.w3.org/2000/svg"><!-- a > ] --><?pi ] > ?>
	<!ENTITY % pe "<!ENTITY c '&#35;00a000'>"> %pe; <!ENTITY ext SYSTEM "x"><!ATTLIST rect fill CDATA "x>y">
	<!ENTITY box "<rect fill='&c;' id=&quot;&ext;&quot;/>&#60;">
]><svg xmlns="&ns_svg;"><g fill="&c;">&box;<![CDATA[&box;]]></g></svg>`
	f.Add([]byte(valid))
	f.Add([]byte(valid[:len(valid)/2]))
	f.Fuzz(func(t *testing.T, data []byte) {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 16 << 20})
		defer done()
		out, held, err := expandEntities(ctx, data)
		if mem.Held() != held {
			t.Fatalf("%d bytes held, %d returned", mem.Held(), held)
		}
		if err != nil {
			if !errors.Is(err, limits.ErrMemoryBudget) && !errors.Is(err, ErrEntityNesting) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		if _, _, ok := doctypeStart(data); !ok && !bytes.Equal(out, data) {
			t.Fatalf("a file without an internal subset changed")
		}
	})
}

func FuzzPath(f *testing.F) {
	f.Add("M10 20 L30 40 H5 V7 C1 2 3 4 5 6 S1 2 3 4 Q1 2 3 4 T5 6 A5 5 30 1 0 9 9 Z")
	f.Add("m1.5.5-3e2 2 a1 1 0 01")
	f.Fuzz(func(t *testing.T, d string) {
		ops, _ := parsePath(d, nil)
		for _, op := range ops {
			for _, p := range op.P {
				if !numeric.Finite(p.X) || !numeric.Finite(p.Y) {
					t.Fatalf("non-finite point %v", p)
				}
			}
		}
	})
}

func FuzzParseOutlineFont(f *testing.F) {
	data, err := os.ReadFile(filepath.Join("..", "layout", "testdata", "Ahem.ttf"))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data)
	f.Add(data[:len(data)/2])
	f.Fuzz(func(t *testing.T, data []byte) {
		font, err := parseOutlineFont(data)
		if err != nil {
			if !errors.Is(err, errNoOutlines) {
				t.Fatalf("error %v does not wrap errNoOutlines", err)
			}
			return
		}
		// A glyph that does not decode is an error runOutline skips: the
		// target asks only that reading it neither panics nor hangs.
		for gid := range 4 {
			_, _, _ = font.glyph(context.Background(), gid)
		}
	})
}

// FuzzAnimate animates a drawing of random animation elements, whose timing
// refers to one another, at both moments, and draws it: whatever the seed, it
// ends, soon.
func FuzzAnimate(f *testing.F) {
	for seed := range uint64(200) {
		f.Add(seed)
	}
	words := func(s string) []string { return strings.Split(s, "|") }
	elements := words("animate|animate|set|animateTransform|animateMotion")
	values := map[string][]string{
		"attributeName": words("x|y|width|r|d|points|fill|opacity|font-size|stroke-dasharray|transform|viewBox|display|class|stroke-width|href|rotate|gradientUnits||bad"),
		"type":          words("translate|scale|rotate|skewX|bad"), "calcMode": words("linear|discrete|paced|spline|bad"),
		"additive": words("sum|replace"), "accumulate": words("sum|none"), "fill": words("freeze|remove"), "rotate": words("auto|auto-reverse|30"),
		"keyTimes": words("0;1|0;.5;1|;|0;0;0|1;0|0;.5;|bad"), "keyPoints": words("0;1|;|1;0;1||1e999|-1;2|.5"),
		"keySplines": words("0 0 1 1|0 0 1 1;1 0 0 1|;|2 0 0 1"), "systemLanguage": words("en|xx"), "path": words("M0 0H9V9|M1 1|bad|M0 0L1e308 1e308L-1e308 0"),
	}
	texts := words("0|1|10|-5|1e308|-1e308|5em|50%|red|currentColor|inherit|none|bad||0 0|0 0 9 9|1,2|M0 0H9|M0 0a5 5 0 0 1 9 9|url(#e1)|calc(1px + 2%)|var(--x)|30 5 5|#f008|0 0 9 9 9")
	times := words("0|1s|-5s|2.5s|1e300s|-1e300s|indefinite|click|e0.begin|e1.end|e2.begin-3s|e3.end+1s|e4.begin|bad||00:01|-0")
	f.Fuzz(func(t *testing.T, seed uint64) {
		rng := rand.New(rand.NewPCG(seed, 1)) //nolint:gosec // a repeatable test
		pick := func(list []string) string { return list[rng.IntN(len(list))] }
		join := func(list []string) string {
			out := pick(list)
			for rng.IntN(2) == 0 {
				out += ";" + pick(list)
			}
			return out
		}
		var b strings.Builder
		b.WriteString(`<svg width="50" height="50"><style>@keyframes k{to{opacity:0;width:9px;fill:red}} rect{animation:k 9s -3s}</style>`)
		for i, shape := range words(`rect width="9" height="9"|path d="M0 0H9"|polygon points="0 0 9 9"|text style="font-size:9px"|g`) {
			fmt.Fprintf(&b, `<%s id="s%d">`, shape, i)
			for range 1 + rng.IntN(4) {
				el := pick(elements)
				fmt.Fprintf(&b, `<%s id="e%d" attributeName="%s"`, el, rng.IntN(6), pick(values["attributeName"]))
				for i, name := range words("values|from|to|by|repeatCount|begin|end|dur|repeatDur|max") {
					if rng.IntN(3) == 0 {
						list := texts
						if i > 4 {
							list = times
						}
						fmt.Fprintf(&b, ` %s="%s"`, name, join(list))
					}
				}
				for _, name := range slices.Sorted(maps.Keys(values)) {
					if list := values[name]; name != "attributeName" && rng.IntN(4) == 0 {
						fmt.Fprintf(&b, ` %s="%s"`, name, pick(list))
					}
				}
				if rng.IntN(3) == 0 {
					fmt.Fprintf(&b, ` href="#s%d"`, rng.IntN(5))
				}
				b.WriteString("/>")
			}
			name, _, _ := strings.Cut(shape, " ")
			fmt.Fprintf(&b, "</%s>", name)
		}
		b.WriteString("</svg>")
		start := time.Now()
		for _, at := range [...]css.AnimationTime{css.AnimationsAtStart, css.AnimationsAtEnd} {
			d, err := Parse(t.Context(), []byte(b.String()), Options{Animation: at})
			if err != nil {
				t.Fatalf("%v: %s", err, b.String())
			}
			d.Draw(t.Context(), typeset.Rect{Width: 50, Height: 50})
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%v: %s", d, b.String())
		}
	})
}
