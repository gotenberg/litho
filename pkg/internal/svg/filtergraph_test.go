package svg

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// graphOf returns the graph of the primitives prims on a box of 10 by 10 user
// units.
func graphOf(t testing.TB, prims string) *filterGraph {
	t.Helper()
	g, found := parse(t, `<svg><filter id="f">`+prims+`</filter></svg>`).graph(context.Background(), "f", 10, 10)
	if !found {
		t.Fatal("no filter")
	}
	return g
}

// TestStepsOf_ReadsTheLatestResult checks what each primitive reads, by the
// number of the step that draws it, and which are drawn at all.
func TestStepsOf_ReadsTheLatestResult(t *testing.T) {
	const source, alpha, nothing = "source", "alpha", "nothing"
	for name, tc := range map[string]struct {
		prims string
		want  string
	}{
		"no input":           {`<feOffset/><feOffset/>`, "source|0"},
		"a name twice":       {`<feOffset result="a"/><feOffset in="a" result="a"/><feBlend in="a" in2="a"/>`, "source|0|1 1"},
		"an unknown name":    {`<feOffset in="b"/><feOffset in="b" result="b"/>`, "source|0"},
		"a later name":       {`<feOffset/><feOffset in="b"/><feOffset result="b"/>`, "source|0|1"},
		"keywords":           {`<feBlend in="SourceAlpha" in2="BackgroundImage" result="SourceGraphic"/><feBlend in="SourceGraphic"/>`, alpha + " " + nothing + "|" + source + " 0"},
		"merge nodes":        {`<feOffset result="a"/><feOffset/><feMerge><feMergeNode in="a"/><desc/><feMergeNode/></feMerge>`, "source|0|0 1"},
		"what no one reads":  {`<feOffset result="a"/><feFlood/><feTurbulence/><feOffset in="a"/>`, "source|-|-|0"},
		"no later read":      {`<feFlood/><feOffset/><feFlood/>`, "-|-|"},
		"an unknown element": {`<feFlood/><feNothing result="a"/><feOffset in="a"/>`, "|0"},
	} {
		var got []string
		steps, _ := stepsOf(graphOf(t, tc.prims).prims)
		for _, st := range steps {
			if !st.drawn {
				got = append(got, "-")
				continue
			}
			var in []string
			for _, n := range st.in {
				switch n {
				case readsNothing:
					in = append(in, nothing)
				case readsSource:
					in = append(in, source)
				case readsAlpha:
					in = append(in, alpha)
				default:
					in = append(in, fmt.Sprint(n-firstResult))
				}
			}
			got = append(got, strings.Join(in, " "))
		}
		if s := strings.Join(got, "|"); s != tc.want {
			t.Errorf("%s: %q, want %q", name, s, tc.want)
		}
	}
}

// runGraph runs g over a square of a gradient, and returns the pixels it draws
// and the most memory it held.
func runGraph(t testing.TB, g *filterGraph, side int) ([]uint8, int64) {
	t.Helper()
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	src, err := effect.New(ctx, effect.RGBA, side, side, effect.Grid{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	for i := range src.Pix {
		src.Pix[i] = uint8(min(i*7%251, 255*(i%4/3)+i*7%251))
	}
	for i := 0; i < len(src.Pix); i += 4 {
		a := src.Pix[i+3]
		src.Pix[i], src.Pix[i+1], src.Pix[i+2] = min(src.Pix[i], a), min(src.Pix[i+1], a), min(src.Pix[i+2], a)
	}
	before := bytes.Clone(src.Pix)
	out, err := g.run(ctx, src, float64(side)/12, g.x, g.y)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(src.Pix, before) {
		t.Error("the filter draws into its source")
	}
	pix := bytes.Clone(out.Pix)
	out.Release()
	src.Release()
	if held := mem.Held(); held != 0 {
		t.Errorf("%d bytes held after the filter", held)
	}
	return pix, mem.Peak()
}

// graphBytes returns the primitives data names, four bytes each: a primitive,
// what it reads and the name of its result, from names that repeat, that are
// keywords, or that nothing has.
func graphBytes(data []byte) string {
	kinds := []string{
		`feOffset dx="1" %s`, `feFlood flood-color="#8060a0" flood-opacity=".6" %s`, `feBlend mode="multiply" %s`, `feComposite operator="xor" %s`,
		`feMerge %s`, `feColorMatrix type="hueRotate" values="40" %s`, `feTile %s`, `feDropShadow dx="1" stdDeviation=".3" %s`,
		`feMorphology operator="dilate" radius="1" %s`, `feTurbulence baseFrequency=".3" %s`, `feDisplacementMap scale="3" %s`, `feConvolveMatrix order="2" kernelMatrix="1 2 3 -1" %s`,
		`feDiffuseLighting %s`, `feGaussianBlur stdDeviation=".4" %s`, `feConvolveMatrix order="300" kernelMatrix="1" %s`, `feComponentTransfer %s`,
	}
	names := []string{"", "a", "b", "c", "nowhere", "SourceGraphic", "SourceAlpha", "BackgroundImage", "a", "b", "c", "", "", "a", "b", "c"}
	var b strings.Builder
	for ; len(data) >= 4; data = data[4:] {
		in, in2 := names[data[1]%16], names[data[2]%16]
		attrs := fmt.Sprintf(`in="%s" in2="%s" result="%s"`, in, in2, names[data[3]%16%4])
		if data[3]&16 != 0 {
			attrs += ` color-interpolation-filters="sRGB"`
		}
		if data[3]&32 != 0 {
			attrs += ` x="2" width="5"`
		}
		tag := fmt.Sprintf(kinds[data[0]%16], attrs)
		el, _, _ := strings.Cut(tag, " ")
		body := ""
		switch el {
		case "feMerge":
			body = fmt.Sprintf(`<feMergeNode in="%s"/><feMergeNode in="%s"/><feMergeNode/>`, in, in2)
		case "feDiffuseLighting":
			body = `<feDistantLight elevation="40"/>`
		}
		b.WriteString("<" + tag + ">" + body + "</" + el + ">")
	}
	return b.String()
}

// checkGraph compares what a graph draws with what it draws when every result is
// drawn, copied for each primitive that changes it, and kept to the end.
func checkGraph(t testing.TB, prims string) {
	t.Helper()
	got, peak := runGraph(t, graphOf(t, prims), 12)
	all := graphOf(t, prims)
	for i := range all.steps {
		all.steps[i].drawn = true
	}
	for i := range all.last {
		all.last[i] = math.MaxInt
	}
	want, most := runGraph(t, all, 12)
	if !bytes.Equal(got, want) {
		t.Errorf("%s: not the pixels of a filter that keeps every result", prims)
	}
	if peak > most {
		t.Errorf("%s: %d bytes at most, %d when every result is kept", prims, peak, most)
	}
}

func FuzzFilterGraph(f *testing.F) {
	rnd := rand.New(rand.NewPCG(3, 4))
	for range 400 {
		data := make([]byte, 4*(1+rnd.IntN(9)))
		for i := range data {
			data[i] = byte(rnd.Uint32())
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) { checkGraph(t, graphBytes(data[:min(len(data), 60)])) })
}

// TestFilterGraph_HoldsWhatIsStillRead checks that a long filter holds no more
// images than a short one: each goes with the last primitive that reads it.
func TestFilterGraph_HoldsWhatIsStillRead(t *testing.T) {
	for name, link := range map[string]string{
		"in place": `<feOffset dx="1"/>`,
		"noise":    `<feTurbulence baseFrequency=".1"/><feBlend in2="n" result="n"/>`,
		"kernels":  `<feConvolveMatrix order="2" kernelMatrix="1 0 0 1"/>`,
		"merges":   `<feMerge><feMergeNode/><feMergeNode in="SourceGraphic"/></feMerge>`,
	} {
		_, short := runGraph(t, graphOf(t, strings.Repeat(link, 3)), 60)
		_, long := runGraph(t, graphOf(t, strings.Repeat(link, 60)), 60)
		if long != short {
			t.Errorf("%s: 60 links hold %d bytes at most, 3 hold %d", name, long, short)
		}
	}
	// A merge holds one of the copies its nodes need, however many there are.
	merge := func(nodes int) string {
		return `<feMerge>` + strings.Repeat(`<feMergeNode in="SourceGraphic"/>`, nodes) + `</feMerge>`
	}
	_, few := runGraph(t, graphOf(t, merge(2)), 60)
	if _, many := runGraph(t, graphOf(t, merge(50)), 60); many != few {
		t.Errorf("50 merge nodes hold %d bytes at most, 2 hold %d", many, few)
	}
}
