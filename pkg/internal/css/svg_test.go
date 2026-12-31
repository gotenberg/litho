package css

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// svgDoc returns the styles of the drawings of a document under one author
// sheet, and the element of each id.
func svgDoc(ctx context.Context, t *testing.T, sheet, body string) (*SVGStyles, map[string]*html.Node) {
	t.Helper()
	s, err := Parse(ctx, []byte(sheet), ParseOptions{SVG: true})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]*html.Node{}
	for n := range doc.Descendants() {
		if id, ok := attr(n, "id"); ok {
			ids[id] = n
		}
	}
	r := NewResolver(Media{Width: 600, Height: 800}, []Sheet{{Sheet: s, Origin: Author}})
	return r.SVGStyles(limits.BudgetFrom(ctx), ComputeOptions{}, nil), ids
}

// last returns the value of the last declaration of property, "" for none.
func last(d SVGDeclared, property string) string {
	v := ""
	for _, x := range d.Declarations {
		if x.Property == property || x.Property == "all" {
			v = x.Value
		}
	}
	return v
}

func TestSVGStyles_CascadeAsHTML(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		sheet, elem, prop, want string
	}{
		"presentation attribute":  {"", `fill="red"`, "fill", "red"},
		"rule over the attribute": {"rect{fill:blue}", `fill="red"`, "fill", "blue"},
		"style attribute":         {"rect{fill:blue}", `style="fill:lime"`, "fill", "lime"},
		"important":               {"rect{fill:blue!important}", `style="fill:lime"`, "fill", "blue"},
		"specificity":             {"#e{fill:blue} rect{fill:red}", "", "fill", "blue"},
		"media":                   {"@media print{rect{fill:blue}} @media screen{rect{fill:red}}", "", "fill", "blue"},
		"layers":                  {"@layer a,b; @layer b{rect{fill:blue}} @layer a{rect{fill:red}}", "", "fill", "blue"},
		"supports":                {"@supports (fill:red) and (display:grid){rect{fill:blue}}", "", "fill", "blue"},
		"nesting":                 {"g{fill:red; & rect{fill:blue}}", "", "fill", "blue"},
		"var in a rule":           {":root{--c:blue} rect{fill:var(--c)}", "", "fill", "blue"},
		"var in an attribute":     {":root{--c:blue}", `fill="var(--c)"`, "fill", "blue"},
		"var in a style":          {":root{--c:blue}", `style="fill:VAR(--c)"`, "fill", "blue"},
		"var in the geometry":     {":root{--w:4}", `width="var(--w)"`, "width", "4"},
		"var fallback":            {"rect{fill:var(--no, blue)}", "", "fill", "blue"},
		"var without a value":     {"rect{fill:red;fill:var(--no)}", "", "fill", "unset"},
		"var chain":               {":root{--a:var(--b);--b:blue} rect{fill:var(--a)}", "", "fill", "blue"},
		"var cycle":               {":root{--a:var(--b);--b:var(--a)} rect{fill:var(--a)}", "", "fill", "unset"},
		"var of the parent":       {":root{--c:red} g{--c:blue} rect{fill:var(--c)}", "", "fill", "blue"},
		"registered":              {"@property --c{syntax:'<color>';inherits:false;initial-value:blue} g{--c:red} rect{fill:var(--c)}", "", "fill", "blue"},
		"attr()":                  {"rect{fill:attr(data-c type(<color>))}", `data-c="blue"`, "fill", "blue"},
		"revert":                  {"rect{fill:red;fill:revert}", `fill="red"`, "fill", ""},
		"revert-layer":            {"@layer a{rect{fill:blue}} rect{fill:red;fill:revert-layer}", "", "fill", "blue"},
		"revert-layer of a style": {"rect{fill:blue}", `style="fill:revert-layer"`, "fill", "blue"},
		"all":                     {"rect{all:unset}", `fill="red"`, "fill", "unset"},
		"all under a property":    {"rect{all:unset;fill:blue}", "", "fill", "blue"},
		"all reverted":            {"rect{fill:red;all:revert}", `fill="red"`, "fill", ""},
		"marker":                  {"rect{marker-end:none;marker:url(#m)}", "", "marker-end", `url("#m")`},
		"a property of both":      {"rect{opacity:.5}", "", "opacity", ".5"},
		"an unknown one":          {"rect{margin:1px}", "", "margin", ""},
	} {
		s, ids := svgDoc(context.Background(), t, tt.sheet, `<svg><g><rect id="e" `+tt.elem+`/></g></svg>`)
		if got := last(s.Declarations(context.Background(), ids["e"], nil, nil, nil), tt.prop); got != tt.want {
			t.Errorf("%s: %s is %q, want %q", name, tt.prop, got, tt.want)
		}
	}
}

// TestSVGStyles_UseTakesTheVariablesOfTheUse checks that the element a use
// draws matches the rules in the tree of what the use draws and takes the custom
// properties of the use element.
func TestSVGStyles_UseTakesTheVariablesOfTheUse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, ids := svgDoc(ctx, t, ".in{--c:red} #g #e{fill:var(--c)} .in #e{stroke:red} #u{--c:blue}", `<svg class="in"><g id="g"><rect id="e"/></g></svg><svg><use id="u"/></svg>`)
	if got := last(s.Declarations(ctx, ids["e"], nil, nil, nil), "fill"); got != "red" {
		t.Errorf("in the document fill is %q, want red", got)
	}
	used := s.Declarations(ctx, ids["e"], ids["g"], s.Under(ids["e"], ids["g"], s.Under(ids["g"], ids["g"], s.Vars(ids["u"]))), nil)
	if fill, stroke := last(used, "fill"), last(used, "stroke"); fill != "blue" || stroke != "" {
		t.Errorf("under the use fill is %q and stroke %q, want blue and none", fill, stroke)
	}
}

// TestSVGStyles_HostsDeclareSVGAlone checks that an HTML element gives a
// drawing the properties of SVG alone: the others come from its style.
func TestSVGStyles_HostsDeclareSVGAlone(t *testing.T) {
	t.Parallel()
	s, ids := svgDoc(context.Background(), t, "div{fill:blue;opacity:.5;color:red}", `<div id="d"><svg/></div>`)
	d := s.Declarations(context.Background(), ids["d"], nil, nil, nil)
	if len(d.Declarations) != 1 || d.Declarations[0].Property != "fill" {
		t.Errorf("a div declares %+v, want fill alone", d.Declarations)
	}
}

// TestSVGStyles_BoundsTheText checks that a value whose tokens share a long
// text, doubled by a chain of variables, computes as unset rather than as a
// text of gigabytes, and that what a value holds is given back.
func TestSVGStyles_BoundsTheText(t *testing.T) {
	t.Parallel()
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	var b strings.Builder
	b.WriteString(":root{--v0:'" + strings.Repeat("x", 1<<20) + "';")
	for i := range 14 {
		n := string(rune('a' + i))
		p := "0"
		if i > 0 {
			p = string(rune('a' + i - 1))
		}
		b.WriteString("--v" + n + ":var(--v" + p + ") var(--v" + p + ");")
	}
	b.WriteString("--ok:blue} rect{fill:var(--vn);stroke:var(--ok)}")
	s, ids := svgDoc(ctx, t, b.String(), `<svg><rect id="e"/></svg>`)
	before := mem.Held()
	d := s.Declarations(ctx, ids["e"], nil, nil, nil)
	if got := last(d, "fill"); got != "unset" {
		t.Errorf("fill is a text of %d bytes, want unset", len(got))
	}
	if got := last(d, "stroke"); got != "blue" {
		t.Errorf("stroke is %q, want blue", got)
	}
	if grew := mem.Held() - before; grew > 16<<20 {
		t.Errorf("the declarations hold %d bytes", grew)
	}
	if err := mem.Err(); err != nil {
		t.Error(err)
	}
}

func TestTokenText_ReadsBack(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"red":                             "red",
		"  url( #a )  none ":              `url("#a") none`,
		"url('a b\\'\"c')":                "",
		"calc(1px + -2e3%)":               "calc(1px + -2e3%)",
		"#123":                            "#123",
		`\31 a \-x -\31 `:                 "",
		`path("M0 0L1,1")`:                `path("M0 0L1,1")`,
		"a/**/b 1/**/2":                   "a b 1 2",
		"'a\\a b\\\\'":                    "",
		"rgb(1 2 3/.5),[a]{b:c;d}":        "rgb(1 2 3/.5),[a]{b:c;d}",
		"10PX 1.50em é":                   "10PX 1.50em é",
		"translate(1px,2px)rotate(90deg)": "translate(1px,2px) rotate(90deg)",
	} {
		toks, _ := parseComponentValues(in, nil)
		got := tokenText(toks)
		if want != "" && got != want {
			t.Errorf("%q reads %q, want %q", in, got, want)
		}
		if size := textSize(toks); int64(len(got)) > size {
			t.Errorf("%q: a text of %d bytes, past its bound of %d", in, len(got), size)
		}
		again, _ := parseComponentValues(got, nil)
		if a, b := significant(toks), significant(again); len(a) != len(b) {
			t.Errorf("%q reads back as %d values, want %d", got, len(b), len(a))
		} else {
			for i := range a {
				// A url() of a string is a function (CSS Syntax 3, 4.3.4).
				if a[i].typ != tURL && (a[i].typ != b[i].typ || a[i].value != b[i].value || a[i].num != b[i].num) {
					t.Errorf("%q: value %d reads back as %+v, want %+v", got, i, b[i], a[i])
				}
			}
		}
	}
}

// TestParse_KeepsSVGOnRequest checks that a document without drawings pays
// nothing for the properties of SVG.
func TestParse_KeepsSVGOnRequest(t *testing.T) {
	t.Parallel()
	counts := map[bool]int{}
	for _, on := range []bool{false, true} {
		s, err := Parse(context.Background(), []byte("a{fill:red;color:blue}"), ParseOptions{SVG: on})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range s.rules[0].decls {
			if d.text != "" || d.foreign {
				counts[on]++
			}
		}
	}
	if want := map[bool]int{true: 2}; !maps.Equal(counts, want) {
		t.Errorf("declarations kept for SVG: %v, want %v", counts, want)
	}
}

// TestSVGAttributes_AreKnownProperties checks that an HTML style sheet that
// holds a property of a presentation attribute warns of nothing: the cascade
// of HTML elements reads it too, or lists it as a property of SVG.
func TestSVGAttributes_AreKnownProperties(t *testing.T) {
	t.Parallel()
	for n := range svgAttributes {
		if !svgReads(n) {
			t.Errorf("%s: a style sheet does not hand it to package svg", n)
		}
		s, err := Parse(context.Background(), []byte("rect { "+n+": inherit }"), ParseOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range s.Warnings() {
			t.Errorf("%s: %s", n, w.Message)
		}
	}
}

// TestSVGStyles_AttributesAlone checks that an element no rule can match
// declares what it does where a rule that matches nothing is tested on it.
func TestSVGStyles_AttributesAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, attrs := range []string{
		"", `fill="red" stroke="blue"`, `fill="red" x="1" width="2"`, `fill="inherit"`, `fill="revert" stroke="red"`, `width="inherit"`,
		`fill="env(no, red)"`, `class="a b" id="e2" fill="red"`, `style="fill:red" fill="blue"`, `transform="scale(2)" margin="1"`,
	} {
		body := `<svg><rect ` + attrs + `/><rect id="e" ` + attrs + `/></svg>`
		alone, ids := svgDoc(ctx, t, ".c{fill:lime} :root{fill:lime;--c:red}", body)
		got := alone.Declarations(ctx, ids["e"], nil, nil, nil)
		tested, ids := svgDoc(ctx, t, ".c{fill:lime} [no]{fill:lime}", body)
		want := tested.Declarations(ctx, ids["e"], nil, nil, nil)
		plain := func(d SVGDeclaration) bool { return d.Geometry && !want.Geometry }
		if g, w := slices.DeleteFunc(got.Declarations, plain), slices.DeleteFunc(want.Declarations, plain); !slices.Equal(g, w) || got.Geometry != want.Geometry {
			t.Errorf("%s: %+v, geometry %v, want %+v, geometry %v", attrs, g, got.Geometry, w, want.Geometry)
		}
	}
	s, ids := svgDoc(ctx, t, ".c{fill:lime} :root{fill:lime}", `<svg><rect id="e" fill="red"/><rect id="f" class="C c"/></svg>`)
	if _, ok := s.attributesAlone(ids["e"], nil); !ok {
		t.Error("a rect no rule names is matched against them")
	}
	if _, ok := s.attributesAlone(ids["f"], nil); ok {
		t.Error("a rect a rule names is not matched against it")
	}
}

// TestSVGVars_SharedByElements checks that elements that declare no custom
// property take those of the element above that does, and that a property
// registered as not inherited still stops at each of them.
func TestSVGVars_SharedByElements(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const body = `<svg id="s"><g id="g"><g id="h"><rect id="e"/></g></g></svg>`
	s, ids := svgDoc(ctx, t, "#g{--c:red} rect{fill:var(--c)}", body)
	if s.Vars(ids["e"]) != s.Vars(ids["g"]) || s.Vars(ids["g"]) == s.Vars(ids["s"]) {
		t.Error("the custom properties of an element are not those of the nearest one that declares some")
	}
	s, ids = svgDoc(ctx, t, "@property --c{syntax:'*';inherits:false;initial-value:blue} #g{--c:red} g,rect{fill:var(--c)}", body)
	for id, want := range map[string]string{"g": "red", "h": "blue", "e": "blue"} {
		if got := last(s.Declarations(ctx, ids[id], nil, nil, nil), "fill"); got != want {
			t.Errorf("fill of %s is %q, want %s", id, got, want)
		}
	}
	if s.Vars(ids["e"]) != s.Vars(ids["h"]) {
		t.Error("two elements under one that declares none do not share")
	}
}
