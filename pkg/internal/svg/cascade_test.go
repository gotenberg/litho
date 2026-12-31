package svg

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// green is the colour the cells of the tests below draw in.
var green = [3]uint8{0, 128, 0}

// TestDraw_StyledByTheCascade draws one rect of 20 by 20 pixels by each
// feature of CSS a style element or an attribute can use: it must be green at
// its middle.
func TestDraw_StyledByTheCascade(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ css, attrs string }{
		"var in a rule":           {"svg{--c:green} rect{fill:var(--c)}", ""},
		"var in an attribute":     {"svg{--c:green}", `fill="var(--c)"`},
		"var in a style":          {"svg{--c:green}", `style="fill:var(--c)"`},
		"var fallback":            {"rect{fill:var(--c, green)}", ""},
		"var invalid":             {"svg{fill:green} rect{fill:red;fill:var(--c)}", ""},
		"var of a wrong value":    {"svg{fill:green;--c:12px} rect{fill:var(--c)}", ""},
		"media":                   {"@media screen{rect{fill:green}} @media print{rect{fill:red}}", ""},
		"media of the size":       {"@media (min-width:40px){rect{fill:green}} @media (min-width:41px){rect{fill:red}}", ""},
		"layers":                  {"@layer a,b;@layer b{rect{fill:green}} @layer a{rect{fill:red}}", ""},
		"supports":                {"@supports (fill:green){rect{fill:green}}", ""},
		"nesting":                 {"svg{fill:red;& rect{fill:green}}", ""},
		"inherit":                 {"svg{fill:green} rect{fill:red;fill:inherit}", ""},
		"unset":                   {"svg{fill:green} rect{fill:unset}", `fill="red"`},
		"revert":                  {"svg{fill:green} rect{fill:revert}", `fill="red"`},
		"modern colour":           {"rect{fill:color-mix(in srgb, green, green)}", ""},
		"calc in a stroke":        {"rect{fill:none;stroke:green;stroke-width:calc(10px*2)}", ""},
		"calc in the width":       {"rect{fill:green;width:calc(10px + 20px)}", `width="1"`},
		"calc in an attribute":    {"rect{fill:green}", `width="calc(10px + 20px)"`},
		"rem of the root":         {"svg{font-size:10px} rect{fill:green;width:2rem;height:2rem}", `width="1" height="1"`},
		"viewport units":          {"rect{fill:green;width:50vw;height:50vh}", `width="1" height="1"`},
		"important":               {"rect{fill:green!important}", `style="fill:red"`},
		"registered":              {"@property --c{syntax:'*';inherits:true;initial-value:green} rect{fill:var(--c)}", ""},
		"escaped name":            {`.\31 a{fill:green}`, `class="1a"`},
		"media attribute's style": {"", `class="m"`},
	} {
		src := `<svg width="40" height="40"><style>` + tt.css + `</style><style media="screen">.m{fill:green}</style><style media="print">.m{fill:red}</style><rect x="10" y="10" ` + tt.attrs + ` width="20" height="20"/></svg>`
		if got := at(draw(t, src, 40, 40), 18, 18); !near(got, green, 2) {
			t.Errorf("%s: the rect is %v, want green", name, got)
		}
	}
}

// TestDraw_AllResetsTheGeometry checks that all: unset takes the size a rect
// has from its attributes away, as in Chromium.
func TestDraw_AllResetsTheGeometry(t *testing.T) {
	t.Parallel()
	img := draw(t, `<svg width="40" height="40"><rect style="all:unset" width="40" height="40"/></svg>`, 40, 40)
	checkProbes(t, img, 2, []probe{{20, 20, white}})
}

// TestDraw_LengthsComputeWhereDeclared checks that a stroke width in em is of
// the font size of the element that declares it, not of the one that inherits
// it.
func TestDraw_LengthsComputeWhereDeclared(t *testing.T) {
	t.Parallel()
	img := draw(t, `<svg width="40" height="40"><g font-size="10" stroke="lime" stroke-width="1em"><path d="M0 20H40" font-size="30"/></g></svg>`, 40, 40)
	checkProbes(t, img, 2, []probe{{20, 17, lime}, {20, 23, lime}, {20, 10, white}, {20, 30, white}})
}

// TestDraw_TransformProperties draws a rect of 10 by 10 pixels at (10, 10)
// moved by the transform properties, about the origins CSS Transforms 1 gives
// an SVG element: its middle must be at the point given.
func TestDraw_TransformProperties(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		attrs string
		x, y  int
	}{
		"translate":                    {`style="transform:translate(40px,20px)"`, 55, 35},
		"about the viewport's origin":  {`style="transform:scale(3)"`, 45, 45},
		"a percentage of the viewport": {`style="transform:translate(50%,0)"`, 65, 15},
		"a percentage of the box":      {`style="transform:translate(300%,0);transform-box:fill-box"`, 45, 15},
		"calc() of the viewport":       {`style="transform:translate(calc(50% - 10px),min(50%,20px))"`, 55, 35},
		"calc() of the box":            {`style="translate:calc(200% + 10px);transform-box:fill-box"`, 45, 15},
		"about the center of the box":  {`style="transform:scale(3) translate(10px,0);transform-box:fill-box;transform-origin:center"`, 45, 15},
		"about a point":                {`style="transform:rotate(180deg);transform-origin:40px 30px"`, 65, 45},
		"the attribute about a point":  {`transform="rotate(180)" style="transform-origin:40px 30px"`, 65, 45},
		"the origin attribute":         {`transform="rotate(180)" transform-origin="40 30"`, 65, 45},
		"over the attribute":           {`transform="translate(70)" style="transform:translateX(30px)"`, 45, 15},
		"none over the attribute":      {`transform="translate(70)" style="transform:none"`, 15, 15},
		"invalid over the attribute":   {`transform="translate(70)" style="transform:translate(30)"`, 85, 15},
		"individual":                   {`transform="translate(10)" style="translate:40px;scale:2 1"`, 90, 15},
		"rotate":                       {`style="rotate:90deg;transform-origin:30px 30px"`, 45, 15},
		"flattened":                    {`style="transform:translateX(30px) translateZ(9px) rotateX(0deg)"`, 45, 15},
	} {
		img := draw(t, `<svg width="100" height="100"><rect x="10" y="10" width="10" height="10" fill="lime" `+tt.attrs+`/></svg>`, 100, 100)
		if got := at(img, tt.x, tt.y); !near(got, lime, 2) {
			t.Errorf("%s: (%d, %d) is %v, want lime", name, tt.x, tt.y, got)
		}
	}
}

// TestDraw_TransformedDefinitions moves what is not drawn where it sits: a
// clip path, its child, a gradient and a pattern.
func TestDraw_TransformedDefinitions(t *testing.T) {
	t.Parallel()
	for name, defs := range map[string]string{
		"clip path":  `<clipPath id="d" style="transform:translate(20px)"><rect width="20" height="40"/></clipPath><rect width="40" height="40" fill="lime" clip-path="url(#d)"/>`,
		"clip child": `<clipPath id="d"><rect width="20" height="40" style="transform:translate(20px)"/></clipPath><rect width="40" height="40" fill="lime" clip-path="url(#d)"/>`,
		"gradient":   `<linearGradient id="d" gradientUnits="userSpaceOnUse" x2="1" y2="0" style="transform:translate(20px)"><stop stop-color="white"/><stop offset="1" stop-color="lime"/></linearGradient><rect width="40" height="40" fill="url(#d)"/>`,
		"pattern":    `<pattern id="d" patternUnits="userSpaceOnUse" width="40" height="40" style="transform:translate(20px)"><rect width="20" height="40" fill="lime"/></pattern><rect width="40" height="40" fill="url(#d)"/>`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkProbes(t, draw(t, `<svg width="40" height="40">`+defs+`</svg>`, 40, 40), 2, []probe{{10, 20, white}, {30, 20, lime}})
		})
	}
}

// TestDraw_UseInheritsFromTheUse checks SVG 2, 5.6: the element
// a use draws matches no rule by what is around it where it is declared or
// drawn, and it inherits the properties and
// the custom properties of the use element, a chain of them included.
func TestDraw_UseInheritsFromTheUse(t *testing.T) {
	t.Parallel()
	img := draw(t, `<svg width="60" height="20"><style>.m{fill:lime} .d .m{fill:red} .u .m{fill:red} .v{fill:var(--c)} #u2{--c:blue} #u3{--c:lime}</style>
		<defs class="d" fill="red" style="--c:red"><rect id="a" class="m" width="20" height="20"/><rect id="b" class="v" width="20" height="20"/><use id="c" href="#b"/></defs>
		<g class="u"><use href="#a"/><use id="u2" href="#b" x="20"/><use id="u3" href="#c" x="40"/></g></svg>`, 60, 20)
	checkProbes(t, img, 2, []probe{{10, 10, lime}, {30, 10, blue}, {50, 10, lime}})
}

// TestDraw_WarnsOfWhatItDoesNotDraw checks that a property the renderer reads
// but does not draw, and a value that var() makes invalid, are reported.
func TestDraw_WarnsOfWhatItDoesNotDraw(t *testing.T) {
	t.Parallel()
	for attrs, want := range map[string]string{
		`style="writing-mode:vertical-rl"`:                        `"writing-mode"`,
		`style="clip-path:circle(10px)"`:                          "",
		`style="--c:1px;fill:var(--c)"`:                           "invalid after substitution",
		`style="transform:perspective(50px) rotateY(40deg)"`:      "foreshortening",
		`letter-spacing="normal" style="text-decoration:inherit"`: "",
	} {
		ws := parse(t, `<svg width="40" height="40"><text y="20" `+attrs+`>a</text></svg>`).Warnings()
		if want == "" {
			if len(ws) != 0 {
				t.Errorf("%s: warnings %+v, want none", attrs, ws)
			}
			continue
		}
		if len(ws) != 1 || !strings.Contains(ws[0].Message, want) || ws[0].Effect != warn.Approximated {
			t.Errorf("%s: warnings %+v, want one of %s", attrs, ws, want)
		}
	}
}

// TestParse_BoundsTheCustomProperties checks that uses of uses whose elements
// take a value doubled along a chain of custom properties end at a limit or
// draw, within the budget.
func TestParse_BoundsTheCustomProperties(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	var b strings.Builder
	b.WriteString(`<svg width="10" height="10"><style>svg{--a0:red red red red}`)
	for i := range 30 {
		n, p := strings.Repeat("a", i+2), strings.Repeat("a", i+1)
		if i == 0 {
			p = "a0"
		}
		b.WriteString("*{--" + n + ":var(--" + p + ") var(--" + p + ")}")
	}
	b.WriteString(`rect{fill:var(--` + strings.Repeat("a", 31) + `)}</style><defs><g id="g0"><rect width="1" height="1"/></g>`)
	for i := range 20 {
		ref := `<use href="#g` + strings.Repeat("x", i) + `0"/>`
		if i == 0 {
			ref = `<use href="#g0"/>`
		}
		b.WriteString(`<g id="g` + strings.Repeat("x", i+1) + `0">` + ref + ref + `</g>`)
	}
	b.WriteString(`</defs><use href="#g` + strings.Repeat("x", 20) + `0"/></svg>`)
	_, err := Parse(ctx, []byte(b.String()), Options{})
	if err != nil && !errors.Is(err, limits.ErrMemoryBudget) {
		t.Fatal(err)
	}
	if peak := mem.Peak(); peak > 64<<20 {
		t.Errorf("a peak of %d bytes", peak)
	}
}

// TestStyled_FontShorthand holds the font shorthand of an SVG element (CSS
// Fonts 4, 2.7): it sets the longhands the drawing reads and resets those it
// does not state, through the cascade, and a value that is not valid sets
// none.
func TestStyled_FontShorthand(t *testing.T) {
	t.Parallel()
	const sheet = `<style>.c{font:700 15px 'A B',serif} .late{font-size:9px} g{--f:italic 16px V,W;--bad:12px;font:italic 300 10px G}</style>`
	type font struct {
		families string
		size     float64
		weight   int
		italic   bool
	}
	group := font{"G", 10, 300, true}
	for _, tt := range []struct {
		attrs string
		want  font
		warns string
	}{
		{`style="font: italic bold 16px/1.2 'A B', serif"`, font{"A B|serif", 16, 700, true}, ""},
		{`style="font: 1.5em/2 A"`, font{"A", 15, 400, false}, ""},
		{`style="font: small-caps condensed calc(1em + 2px) A"`, font{"A", 12, 400, false}, ""},
		{`style="font: caption"`, font{"sans-serif", 16, 400, false}, ""},
		{`class="c" font-size="6" font-weight="100"`, font{"A B|serif", 15, 700, false}, ""},
		{`class="c late"`, font{"A B|serif", 9, 700, false}, ""},
		{`style="font-weight: 900; font: 12px A"`, font{"A", 12, 400, false}, ""},
		{`style="font: 12px A; font-weight: 900"`, font{"A", 12, 900, false}, ""},
		{`style="font: bolder 12px A !important; font: 14px B"`, font{"A", 12, 400, false}, ""},
		{`style="font: var(--f)"`, font{"V|W", 16, 400, true}, ""},
		{`style="font: var(--none)" class="c"`, group, ""},
		{`style="font: var(--bad)" class="c"`, group, `a var() value for "font" is invalid after substitution`},
		{`style="font: inherit" class="c"`, group, ""},
		{`style="font: initial"`, font{"", 16, 400, false}, ""},
		{`style="font: revert-layer" class="c"`, font{"A B|serif", 15, 700, false}, ""},
		{`style="font: large nothing 3" class="c"`, font{"A B|serif", 15, 700, false}, `invalid value for "font" was ignored`},
		{`font="12px A"`, group, ""},
	} {
		d := parse(t, `<svg>`+sheet+`<g><text id="t" `+tt.attrs+`>x</text></g></svg>`)
		st := d.styleOf(context.Background(), elementByID(d.root, "t"))
		got := font{strings.Join(st.families, "|"), st.fontSize, st.weight, st.italic}
		if got != tt.want {
			t.Errorf("%s: %+v, want %+v", tt.attrs, got, tt.want)
		}
		if ws := d.Warnings(); tt.warns == "" && len(ws) != 0 || tt.warns != "" && (len(ws) != 1 || !strings.Contains(ws[0].Message, tt.warns)) {
			t.Errorf("%s: warnings %+v, want %q", tt.attrs, ws, tt.warns)
		}
	}
}

// TestStyled_InvalidCSSWarns checks that a drawing that is a document of its
// own warns once of what its style elements and style attributes hold that is
// not valid or not known, as a style sheet of HTML does.
func TestStyled_InvalidCSSWarns(t *testing.T) {
	t.Parallel()
	const invalid, unknown, selector = `css-invalid invalid value for "font" was ignored`, `css-unsupported property "foo" is not supported and was ignored`, `css-unsupported a rule with the selector :foo was ignored`
	for _, tt := range []struct {
		sheet, attrs string
		want         []string
	}{
		{"", `style="font:12px A;fill:red;margin:1px"`, nil},
		{"", `style="font:nope"`, []string{invalid}},
		{"", `style="foo:1;fill:red"`, []string{unknown}},
		{"", `font-family=";" font-size="nope"`, nil},
		{"", `style="clip-path:star(5)"`, []string{`css-invalid invalid value for "clip-path" was ignored`}},
		{"rect{font:nope;foo:1}", "", []string{invalid, unknown}},
		{".none{font:nope}", "", []string{invalid}},
		{"rect:foo{fill:red}", "", []string{selector}},
		{"rect{font:nope}", `style="font:nope"`, []string{invalid}},
		{"rect{--a:b}", `style="font:nope;fill:var(--a, red)"`, []string{`css-invalid a var() value for "fill" is invalid after substitution; the property computes as unset`, invalid}},
	} {
		d := parse(t, `<svg width="9" height="9"><style>`+tt.sheet+`</style><rect width="9" height="9" `+tt.attrs+`/><rect width="9" height="9" `+tt.attrs+`/></svg>`)
		eachShownIn(d, func(typeset.Fragment, typeset.Matrix, bool) {})
		var got []string
		for _, w := range d.Warnings() {
			got = append(got, w.Code.String()+" "+w.Message)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s, %s: warnings %q, want %q", tt.sheet, tt.attrs, got, tt.want)
		}
	}
}
