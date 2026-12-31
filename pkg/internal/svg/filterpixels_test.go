package svg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// filteredSquare is a drawing of 40 by 40 pixels: defs, then a square of 20 in
// its middle, black unless attrs say otherwise, through the filter of the
// primitives prims over the whole drawing, in sRGB.
func filteredSquare(prims, attrs, defs string) string {
	return `<svg width="40" height="40">` + defs + `<filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="40" height="40" color-interpolation-filters="sRGB">` +
		prims + `</filter><rect id="square" x="10" y="10" width="20" height="20" ` + attrs + ` filter="url(#f)"/></svg>`
}

// dark is black at the opacity 128/255 over white.
var dark = [3]uint8{127, 127, 127}

func TestPixelPrimitives_KnownValues(t *testing.T) {
	const (
		// 255 sin 40° = 163.9.
		sun    = `<feDistantLight azimuth="235" elevation="40"/>`
		zenith = `<feDistantLight elevation="90"/>`
		full   = `<feFlood flood-color="red" result="full"/>`
	)
	ones := func(n int) string { return strings.Repeat("1 ", n) }
	grey := [3]uint8{164, 164, 164}
	orange := [3]uint8{255, 165, 0}
	for name, tc := range map[string]struct {
		prims, attrs, defs string
		want               []probe
	}{
		"a cloud of no frequency": {prims: `<feTurbulence type="fractalNoise"/>`, want: []probe{{2, 2, [3]uint8{191, 191, 191}}, {20, 20, [3]uint8{191, 191, 191}}}},
		// Half of linearRGB is 188 of sRGB.
		"a cloud in linearRGB":       {prims: `<feTurbulence type="fractalNoise" color-interpolation-filters="linearRGB"/>`, want: []probe{{2, 2, [3]uint8{221, 221, 221}}}},
		"a cloud in its subregion":   {prims: `<feTurbulence type="fractalNoise" x="20" width="10"/>`, want: []probe{{17, 20, white}, {25, 20, [3]uint8{191, 191, 191}}, {32, 20, white}}},
		"ripples of no frequency":    {prims: `<feTurbulence baseFrequency="0"/>`, want: []probe{{20, 20, white}}},
		"a negative frequency":       {prims: `<feTurbulence type="fractalNoise" baseFrequency=".3 -1"/>`, want: []probe{{20, 20, [3]uint8{191, 191, 191}}}},
		"three frequencies are none": {prims: `<feTurbulence type="fractalNoise" baseFrequency="1 1 1"/>`, want: []probe{{20, 20, [3]uint8{191, 191, 191}}}},

		"a matt surface":           {prims: `<feDiffuseLighting>` + sun + `</feDiffuseLighting>`, want: []probe{{3, 3, grey}, {20, 20, grey}}},
		"lit in its subregion":     {prims: `<feDiffuseLighting x="15" width="10">` + sun + `</feDiffuseLighting>`, want: []probe{{12, 20, white}, {20, 20, grey}, {28, 20, white}}},
		"an attribute's light":     {prims: `<feDiffuseLighting lighting-color="orange">` + zenith + `</feDiffuseLighting>`, want: []probe{{20, 20, orange}}},
		"currentColor's light":     {prims: `<feDiffuseLighting color="orange" lighting-color="currentColor">` + zenith + `</feDiffuseLighting>`, want: []probe{{20, 20, orange}}},
		"a style sheet's light":    {prims: `<feDiffuseLighting>` + zenith + `</feDiffuseLighting>`, defs: `<style>feDiffuseLighting { lighting-color: rgb(255 165 0 / .2) }</style>`, want: []probe{{20, 20, orange}}},
		"no color is white":        {prims: `<feDiffuseLighting lighting-color="none">` + zenith + `</feDiffuseLighting>`, want: []probe{{20, 20, white}}},
		"a light in linearRGB":     {prims: `<feDiffuseLighting color-interpolation-filters="linearRGB" lighting-color="orange">` + zenith + `</feDiffuseLighting>`, want: []probe{{20, 20, orange}}},
		"no light source":          {prims: `<feDiffuseLighting/>`, want: []probe{{20, 20, white}}},
		"the first light source":   {prims: `<feDiffuseLighting><desc/>` + sun + zenith + `</feDiffuseLighting>`, want: []probe{{20, 20, grey}}},
		"a negative diffusion":     {prims: `<feDiffuseLighting diffuseConstant="-3">` + zenith + `</feDiffuseLighting>`, want: []probe{{20, 20, black}}},
		"a highlight":              {prims: `<feSpecularLighting lighting-color="#000">` + zenith + `</feSpecularLighting>`, want: []probe{{20, 20, white}}},
		"a highlight's alpha":      {prims: `<feSpecularLighting lighting-color="#800000">` + zenith + `</feSpecularLighting>`, want: []probe{{20, 20, [3]uint8{255, 127, 127}}}},
		"a negative highlight":     {prims: `<feSpecularLighting specularConstant="-1">` + zenith + `</feSpecularLighting>`, want: []probe{{20, 20, black}}},
		"a light over the middle":  {prims: `<feDiffuseLighting surfaceScale="0"><fePointLight x="20" y="20" z="10"/></feDiffuseLighting>`, want: []probe{{20, 20, [3]uint8{255, 255, 255}}, {30, 20, [3]uint8{176, 176, 176}}}},
		"a light aside a cone":     {prims: `<feDiffuseLighting surfaceScale="0"><feSpotLight x="20" y="20" z="10" pointsAtX="20" pointsAtY="20" limitingConeAngle="30"/></feDiffuseLighting>`, want: []probe{{20, 20, [3]uint8{255, 255, 255}}, {30, 20, black}}},
		"a height is the source's": {prims: `<feDiffuseLighting surfaceScale="99">` + zenith + `</feDiffuseLighting>`, want: []probe{{20, 20, white}, {5, 5, white}}},

		// Three pixels of the image are one of the drawing.
		"a kernel moves by pixels":   {prims: `<feConvolveMatrix order="31 1" kernelMatrix="` + "1 " + strings.Repeat("0 ", 30) + `"/>`, want: []probe{{6, 20, black}, {3, 20, white}, {23, 20, black}, {26, 20, white}}},
		"a kernel turned":            {prims: `<feConvolveMatrix order="1 31" kernelMatrix="` + "1 " + strings.Repeat("0 ", 30) + `"/>`, want: []probe{{20, 6, black}, {20, 26, white}}},
		"a target":                   {prims: `<feConvolveMatrix order="31 1" targetX="30" kernelMatrix="` + "1 " + strings.Repeat("0 ", 30) + `"/>`, want: []probe{{9, 20, white}, {11, 20, black}, {29, 20, black}, {31, 20, white}}},
		"weights over their sum":     {prims: `<feConvolveMatrix kernelMatrix="` + ones(9) + `" divisor="0"/>`, want: []probe{{20, 20, black}, {5, 5, white}}},
		"a divisor":                  {prims: `<feConvolveMatrix kernelMatrix="0 0 0 0 1 0 0 0 0" divisor="2"/>`, want: []probe{{20, 20, dark}}},
		"a bias is on alpha":         {prims: `<feConvolveMatrix kernelMatrix="0 0 0 0 1 0 0 0 0" bias=".5"/>`, attrs: `fill="none"`, want: []probe{{5, 5, white}}},
		"alpha preserved":            {prims: `<feConvolveMatrix kernelMatrix="0 0 0 0 1 0 0 0 0" bias="1" preserveAlpha="true"/>`, attrs: `fill="red"`, want: []probe{{20, 20, white}, {5, 5, white}}},
		"an order of 0":              {prims: `<feConvolveMatrix order="0" kernelMatrix="1"/>`, want: []probe{{20, 20, white}}},
		"an order that is no number": {prims: `<feConvolveMatrix order="-1" kernelMatrix="0 0 0 0 1 0 0 0 0"/>`, want: []probe{{20, 20, black}}},
		"a value too few":            {prims: `<feConvolveMatrix kernelMatrix="` + ones(8) + `"/>`, want: []probe{{20, 20, white}}},
		"a value too many":           {prims: `<feConvolveMatrix kernelMatrix="` + ones(10) + `"/>`, want: []probe{{20, 20, white}}},
		"a target outside":           {prims: `<feConvolveMatrix targetX="3" kernelMatrix="` + ones(9) + `"/>`, want: []probe{{20, 20, white}}},
		"too large a kernel":         {prims: `<feConvolveMatrix order="17" kernelMatrix="` + strings.Repeat("0 ", 288) + `1"/>`, attrs: `fill="red"`, want: []probe{{20, 20, red}, {8, 20, white}, {32, 20, white}}},

		"moved by a full channel":   {prims: full + `<feDisplacementMap in="SourceGraphic" in2="full" scale="10" xChannelSelector="R" yChannelSelector="A"/>`, want: []probe{{3, 3, white}, {6, 6, black}, {23, 23, black}, {26, 26, white}}},
		"moved by an empty channel": {prims: full + `<feDisplacementMap in="SourceGraphic" in2="full" scale="10" xChannelSelector="G"/>`, want: []probe{{13, 6, white}, {16, 6, black}, {33, 23, black}, {36, 23, white}}},
		"moved by no scale":         {prims: full + `<feDisplacementMap in="SourceGraphic" in2="full"/>`, attrs: `fill="red"`, want: []probe{{11, 11, red}, {8, 8, white}}},
	} {
		t.Run(name, func(t *testing.T) {
			checkProbes(t, draw(t, filteredSquare(tc.prims, tc.attrs, tc.defs), 40, 40), 2, tc.want)
		})
	}
}

// TestPixelPrimitives_WorkOnThePage checks that a kernel weighs the pixels of
// the page and not user units: 15 pixels are five pixels of the page whatever
// the view box scales by.
func TestPixelPrimitives_WorkOnThePage(t *testing.T) {
	for _, k := range []float64{0.1, 1, 10} {
		src := fmt.Sprintf(`<svg width="40" height="40" viewBox="0 0 %[1]v %[1]v"><filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="%[1]v" height="%[1]v">
			<feConvolveMatrix order="31 1" kernelMatrix="1 %[4]s"/></filter><rect x="%[2]v" y="%[2]v" width="%[3]v" height="%[3]v" filter="url(#f)"/></svg>`,
			40/k, 10/k, 20/k, strings.Repeat("0 ", 30))
		checkProbes(t, draw(t, src, 40, 40), 2, []probe{{6, 20, black}, {3, 20, white}, {23, 20, black}, {26, 20, white}})
	}
}

func TestPixelPrimitives_BoundingBoxUnits(t *testing.T) {
	// The box is 20 by 20 at (10, 10): a light at (.5, .5, .5) is 10 pixels over
	// the middle, and a scale of .5 is 10 pixels.
	for prims, want := range map[string][]probe{
		`<feDiffuseLighting surfaceScale="0"><fePointLight x=".5" y=".5" z=".5"/></feDiffuseLighting>`: {{20, 20, white}, {29, 20, [3]uint8{184, 184, 184}}},
		`<feFlood result="n"/><feDisplacementMap in="SourceGraphic" in2="n" scale=".5"/>`:              {{3, 13, white}, {6, 13, white}, {11, 13, black}, {23, 23, black}, {26, 23, white}},
		`<feImage href="#mark" x=".25" y=".5"/>`:                                                       {{16, 21, lime}, {12, 21, white}, {16, 18, white}},
	} {
		src := `<svg width="40" height="40"><defs><rect id="mark" width="4" height="4" fill="lime"/></defs>
			<filter id="f" x="0" y="0" width="1" height="1" primitiveUnits="objectBoundingBox" color-interpolation-filters="sRGB">` + prims + `</filter>
			<rect x="10" y="10" width="20" height="20" filter="url(#f)"/></svg>`
		checkProbes(t, draw(t, src, 40, 40), 2, want)
	}
}

// TestFeImage_Elements draws elements of the drawing at the corner of the
// subregion.
func TestFeImage_Elements(t *testing.T) {
	const mark = `<defs fill="lime"><rect id="mark" width="8" height="8"/><g id="moved" transform="translate(20 20)"><use href="#mark"/></g><symbol id="s"><rect width="40" height="40"/></symbol></defs>`
	for name, tc := range map[string]struct {
		prims string
		want  []probe
	}{
		"at the corner of the region":    {`<feImage href="#mark"/>`, []probe{{4, 4, lime}, {12, 4, white}, {20, 20, white}}},
		"at the corner of the subregion": {`<feImage xlink:href="#mark" x="10" y="20"/>`, []probe{{14, 24, lime}, {8, 24, white}, {14, 18, white}, {20, 24, white}}},
		"cut to the subregion":           {`<feImage href="#mark" width="4"/>`, []probe{{2, 4, lime}, {6, 4, white}}},
		"under its own transform":        {`<feImage href="#moved"/>`, []probe{{4, 4, white}, {24, 24, lime}}},
		"a symbol":                       {`<feImage href="#s"/>`, []probe{{20, 20, white}}},
		"nothing":                        {`<feImage href="#none"/>`, []probe{{20, 20, white}}},
		"no reference":                   {`<feImage/>`, []probe{{20, 20, white}}},
		"what is filtered":               {`<feImage href="#square"/>`, []probe{{20, 20, white}}},
		"as an input":                    {`<feImage href="#mark" x="16" y="16" result="i"/><feMerge><feMergeNode in="SourceGraphic"/><feMergeNode in="i"/></feMerge>`, []probe{{12, 12, black}, {20, 20, lime}, {27, 27, black}}},
	} {
		t.Run(name, func(t *testing.T) {
			checkProbes(t, draw(t, filteredSquare(tc.prims, `xmlns:xlink="http://www.w3.org/1999/xlink"`, mark), 40, 40), 2, tc.want)
		})
	}
}

// TestFeImage_Pictures loads a picture through [Options.Image], as an image
// element does, once for the elements that share it, and fits it as one.
func TestFeImage_Pictures(t *testing.T) {
	asked := map[string]int{}
	opts := Options{Fonts: ahem(t), Image: func(_ context.Context, ref string) (*Picture, error) {
		asked[ref]++
		if ref != "wide.png" {
			return nil, errors.New("no such picture")
		}
		return &Picture{Width: 20, Height: 10, Draw: func(_ context.Context, box typeset.Rect) []typeset.Fragment {
			return []typeset.Fragment{&typeset.Path{Ops: typeset.RectOps(box), Fill: &typeset.Fill{Color: typeset.Color{G: 1, A: 1}}}}
		}}, nil
	}}
	for prims, want := range map[string][]probe{
		// 40 by 20 in the middle of the region.
		`<feImage href="wide.png"/>`:                                                                            {{20, 20, lime}, {2, 12, lime}, {20, 8, white}, {20, 32, white}},
		`<feImage href=" wide.png " preserveAspectRatio="none"/>`:                                               {{2, 2, lime}, {38, 38, lime}},
		`<feImage href="wide.png" preserveAspectRatio="xMidYMin"/>`:                                             {{20, 2, lime}, {20, 22, white}},
		`<feImage href="wide.png" x="10" y="10" width="20" height="20"/>`:                                       {{20, 20, lime}, {20, 12, white}, {8, 20, white}, {32, 20, white}},
		`<feImage href="missing.png"/>`:                                                                         {{20, 20, white}},
		`<feImage href="wide.png" width="0"/>`:                                                                  {{20, 20, white}},
		`<feImage href="wide.png" result="a"/><feImage href="wide.png" y="30" preserveAspectRatio="xMidYMin"/>`: {{20, 35, lime}, {20, 20, white}},
	} {
		clear(asked)
		d, err := Parse(context.Background(), []byte(filteredSquare(prims, "", "")), opts)
		if err != nil {
			t.Fatal(err)
		}
		checkProbes(t, drawDoc(t, d, 40, 40), 2, want)
		for ref, n := range asked {
			if n != 1 {
				t.Errorf("%s: asked %d times for %q", prims, n, ref)
			}
		}
		missing := strings.Contains(prims, "missing")
		if ws := d.Warnings(); missing != (len(ws) == 1 && ws[0].Code == warn.PictureUnreadable && strings.Contains(ws[0].Message, "an image of a filter")) {
			t.Errorf("%s: warnings %+v", prims, ws)
		}
	}
}

func TestPixelPrimitives_SameBytesOnEveryArchitecture(t *testing.T) {
	d := parse(t, `<svg width="80" height="60"><defs><circle id="c" cx="20" cy="20" r="9" fill="teal"/></defs>
		<filter id="f" x="-10%" y="-10%" width="120%" height="120%">
		<feTurbulence type="fractalNoise" baseFrequency=".07 .11" numOctaves="3" seed="4" stitchTiles="stitch" result="n"/>
		<feImage href="#c" result="i"/>
		<feDisplacementMap in="SourceGraphic" in2="n" scale="9" xChannelSelector="R" yChannelSelector="G" result="d"/>
		<feGaussianBlur in="SourceAlpha" stdDeviation="2"/>
		<feSpecularLighting surfaceScale="4" specularExponent="17" lighting-color="gold"><feSpotLight x="10" y="5" z="40" pointsAtX="40" pointsAtY="30" limitingConeAngle="35"/></feSpecularLighting>
		<feConvolveMatrix order="3" kernelMatrix="0 -1 0 -1 5.5 -1 0 -1 0" edgeMode="none"/>
		<feMerge><feMergeNode in="d"/><feMergeNode in="i"/><feMergeNode/></feMerge>
		</filter><circle cx="40" cy="30" r="22" fill="orange" stroke="navy" stroke-width="3" filter="url(#f)"/></svg>`)
	got := images(t, d, 80, 60)
	want := []string{"168x168 319d9ea257be8d2e"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("filter images:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestPixelPrimitives_Hostile draws filters that ask for more work than a page
// may take, or for none that shows: each ends, most of them at once.
func TestPixelPrimitives_Hostile(t *testing.T) {
	big := func(prims string) string {
		return `<svg width="3000" height="3000"><filter id="f" x="0" y="0" width="1" height="1">` + prims + `</filter><rect width="3000" height="3000" filter="url(#f)"/></svg>`
	}
	// Each filter draws the element before twice, and that one's filter.
	var nest strings.Builder
	nest.WriteString(`<svg width="40" height="40"><rect id="e0" width="4" height="4"/>`)
	for i := 1; i < 30; i++ {
		fmt.Fprintf(&nest, `<filter id="f%[1]d"><feImage href="#e%[2]d" result="a"/><feImage href="#e%[2]d"/><feBlend in2="a"/></filter><rect id="e%[1]d" width="4" height="4" filter="url(#f%[1]d)"/>`, i, i-1)
	}
	nest.WriteString(`</svg>`)
	const coarser = "lower resolution"
	for name, tc := range map[string]struct {
		src, want string
	}{
		"octaves without number":     {filteredSquare(`<feTurbulence baseFrequency="1e30" numOctaves="1e9"/>`, "", ""), ""},
		"a large kernel":             {big(`<feConvolveMatrix order="1000" kernelMatrix="1"/>`), coarser},
		"many kernels":               {big(strings.Repeat(`<feConvolveMatrix order="16" kernelMatrix="`+strings.Repeat("1 ", 256)+`"/>`, 200)), "drawn unfiltered"},
		"much noise":                 {big(strings.Repeat(`<feTurbulence baseFrequency=".1" numOctaves="9"/><feBlend in2="n" result="n"/>`, 200)), "drawn unfiltered"},
		"many lights":                {big(strings.Repeat(`<feDiffuseLighting><fePointLight/></feDiffuseLighting>`, 1000)), "drawn unfiltered"},
		"many moves":                 {big(strings.Repeat(`<feDisplacementMap scale="1e30"/>`, 2000)), "drawn unfiltered"},
		"images of images":           {nest.String(), ""},
		"an image of all around it":  {`<svg width="40" height="40"><g id="g"><filter id="f"><feImage href="#g"/></filter><rect width="9" height="9" filter="url(#f)"/></g></svg>`, ""},
		"two images of each other":   {`<svg width="40" height="40"><filter id="f"><feImage href="#b"/></filter><filter id="g"><feImage href="#a"/></filter><rect id="a" width="9" height="9" filter="url(#f)"/><rect id="b" width="9" height="9" filter="url(#g)"/></svg>`, ""},
		"an image of its own filter": {`<svg width="40" height="40"><filter id="f"><feImage href="#f"/></filter><rect width="9" height="9" filter="url(#f)"/></svg>`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
			defer done()
			start := time.Now()
			d, err := Parse(ctx, []byte(tc.src), Options{})
			if err != nil {
				t.Fatal(err)
			}
			side := d.Size().Width
			d.Draw(ctx, typeset.Rect{Width: side, Height: side})
			if err := mem.Err(); err != nil {
				t.Errorf("the budget gives %v", err)
			}
			got := ""
			for _, w := range d.Warnings() {
				got += w.Message
			}
			if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Errorf("warnings %q, want %q", got, tc.want)
			}
			t.Logf("%s %v", name, time.Since(start))
		})
	}
}

// TestFeImage_DrawsWhatIsOutsideTheView checks that the filter of an element an
// feImage draws keeps what the view does not show, which the filter around the
// image moves in.
func TestFeImage_DrawsWhatIsOutsideTheView(t *testing.T) {
	img := draw(t, `<svg width="60" height="60"><filter id="k"><feConvolveMatrix order="1" kernelMatrix="1"/></filter>
		<defs><g id="g" filter="url(#k)"><rect x="10" width="40" height="40" fill="lime"/></g></defs>
		<filter id="f" filterUnits="userSpaceOnUse" x="-60" y="0" width="120" height="60"><feImage href="#g"/><feOffset dx="60"/></filter>
		<rect width="9" height="9" filter="url(#f)"/></svg>`, 60, 60)
	checkProbes(t, img, 2, []probe{{12, 20, [3]uint8{0, 255, 0}}, {48, 20, [3]uint8{0, 255, 0}}, {5, 20, white}, {55, 20, white}})
}

// TestFeImage_CountsAsElements checks that the images of filters, each written
// and read back, count in the memory budget past those the source pays for.
func TestFeImage_CountsAsElements(t *testing.T) {
	// Uses draw the same few elements again and again.
	src := `<svg width="9" height="9"><filter id="f"><feImage href="#none"/></filter><g id="a">` + strings.Repeat(`<rect width="1" height="1" filter="url(#f)"/>`, 100) + `</g>` +
		strings.Repeat(`<use href="#a"/>`, 100) + `</svg>`
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 16 << 20})
	defer done()
	d, err := Parse(ctx, []byte(src), Options{})
	if err != nil {
		t.Fatal(err)
	}
	d.Draw(ctx, typeset.Rect{Width: 9, Height: 9})
	if !errors.Is(mem.Err(), limits.ErrMemoryBudget) {
		t.Errorf("10,000 images give %v, want the budget refused", mem.Err())
	}
}
