package css

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// TestMixValues checks the values that mix and those that do not.
func TestMixValues(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		a, b   string
		wa, wb float64
		want   string
	}{
		{"10", "20", 0.75, 0.25, "12.5"},
		{"10", "20", 1, 0, "10"},
		{"url(#a)", "none", 0, 1, "none"},
		{"10px", "20px", 1, 1, "30px"},
		{"0", "20px", 0.5, 0.5, "10px"},
		{"20%", "0", 0.5, 0.5, "10%"},
		{"1px", "2em", 0.5, 0.5, ""},
		{"1e1 -.5,3", "2 1.5 5", 0.5, 0.5, "6 0.5 4"},
		{"10-5", "20 5", 0.5, 0.5, "15 0"},
		{"1 2", "1 2 3", 0.5, 0.5, ""},
		{"", "0.5", 0.5, 0.5, "0.25"},
		{"none", "0.5", 0.5, 0.5, ""},
		{"none", "translate3d(10px, 0, 2px)", 0.5, 0.5, "translate3d(5px 0 1px)"},
		{"Scale(3) rotate(90deg)", "none", 0.5, 0.5, "Scale(2)rotate(45deg)"},
		{"none", "matrix(1 0 0 1 5 5)", 0.5, 0.5, ""},
		{"translate(4px)", "TRANSLATE( 2px )", 0.5, 0.5, "translate(3px)"},
		{"calc(1px + 2px)", "calc(3px + 4px)", 0.5, 0.5, "calc(2px + 3px)"},
		{"2px solid", "4px  solid", 0.5, 0.5, "3px solid"},
		{"rotate(2) scale(4)", "rotate(4)scale(2)", 0.5, 0.5, "rotate(3)scale(3)"},
		{"translate(4px)", "rotate(4deg)", 0.5, 0.5, ""},
		{"red", "lime", 0.5, 0.5, "rgb(50% 50% 0% / 100% )"},
		{"red", "transparent", 0.5, 0.5, "rgb(100% 0% 0% / 50% )"},
		{"red", "currentcolor", 0.5, 0.5, ""},
		{"red", "none", 0.5, 0.5, ""},
		{"url(#a1)", "url(#a2)", 0.5, 0.5, ""},
		{"hidden", "visible", 0.5, 0.5, ""},
		{"M0 0h10V5z", "M 2,2 H10 V7 z", 0.5, 0.5, ""},
		{"M0 0h10V5z", "M 2,2 h12 V7 z", 0.5, 0.5, "M1 1h11V6z"},
		{`path("M0 0H10")`, `path("M2 2H20")`, 0.5, 0.5, `path("M1 1H15")`},
		{"M0 0a5 5 0 0110 10", "M0 0a7 7 0 1 0 20 20", 0.75, 0.25, "M0 0a5.5 5.5 0 0 1 12.5 12.5"},
		{"M0 0a5 5 0 0110 10", "M0 0a7 7 0 1 0 20 20", 0.25, 0.75, "M0 0a6.5 6.5 0 1 0 17.5 17.5"},
		{strings.Repeat("1 ", 9000), "1", 1, 1, ""},
	} {
		got, ok := MixValues(tt.a, tt.b, tt.wa, tt.wb)
		if ok != (tt.want != "") || got != tt.want {
			t.Errorf("%.40q and %q at %v: %q, %v, want %q", tt.a, tt.b, tt.wb, got, ok, tt.want)
		}
	}
}

// TestSVGStyles_Animations holds what the animations of a style sheet give an
// element of a drawing, by the moment they are taken at: with a * and a +, the
// weight of a value and that of the one under it.
func TestSVGStyles_Animations(t *testing.T) {
	t.Parallel()
	const frames = `@keyframes k{from{fill:red;opacity:0;x:0}50%{fill:lime}to{fill:blue;x:40px}} @keyframes spin{to{transform:rotate(360deg)}}
		@keyframes v{from{stroke:var(--c)}to{stroke:blue}} @keyframes w{from{width:0}to{width:10px}} `
	for _, tt := range []struct {
		name, css, style string
		start, end, off  string
	}{
		{"plain", `rect{animation:k 1s;fill:black}`, "", "fill:red opacity:0 x:0", "fill:black", "fill:black"},
		{"filled", `rect{animation:k 1s forwards;fill:black;opacity:.5}`, "", "fill:red opacity:0 x:0", "fill:blue opacity:.5 x:40px", "fill:black opacity:.5"},
		{"in the style attribute", ``, `animation:k 1s forwards`, "fill:red opacity:0 x:0", "fill:blue x:40px", ""},
		{"delayed", `rect{animation:k 1s 1s;fill:black}`, "", "fill:black", "fill:black", "fill:black"},
		{"delayed and filled", `rect{animation:k 1s 1s both;fill:black}`, "", "fill:red opacity:0 x:0", "fill:blue x:40px", "fill:black"},
		{"on its way", `rect{animation:k 1s linear -.75s;fill:black}`, "", "fill:rgb(0% 50% 50% / 100% ) opacity:0*0.25+0.75 x:30px", "fill:black", "fill:black"},
		{"on its way from nothing", `rect{animation:spin 1s linear -.25s}`, "", "transform:rotate(360deg)*0.25+0.75", "", ""},
		{"important", `rect{animation:k 1s;fill:black!important}`, "", "fill:black opacity:0 x:0", "fill:black", "fill:black"},
		{"var() in the timing", `rect{--i:3;animation:spin 1s linear calc(var(--i)*-.25s)}`, "", "transform:rotate(360deg)*0.75+0.25", "", ""},
		{"var() in a keyframe", `rect{--c:lime;animation:v 1s}`, "", "stroke:lime", "", ""},
		{"two", `rect{animation:k 1s,w 1s}`, "", "fill:red opacity:0 x:0 width:0", "", ""},
		{"no keyframes", `rect{animation:none 1s;fill:black}`, "", "fill:black", "fill:black", "fill:black"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc, err := html.Parse(strings.NewReader(`<svg><rect style="` + tt.style + `"/></svg>`))
			if err != nil {
				t.Fatal(err)
			}
			sheet, err := Parse(context.Background(), []byte(frames+tt.css), ParseOptions{SVG: true})
			if err != nil {
				t.Fatal(err)
			}
			for at, want := range map[AnimationTime]string{AnimationsAtStart: tt.start, AnimationsAtEnd: tt.end, AnimationsOff: tt.off} {
				s := NewResolver(Media{}, []Sheet{{Sheet: sheet, Origin: Author}}).SVGStyles(nil, ComputeOptions{AnimationTime: at}, nil)
				last := map[string]string{}
				var order []string
				for n := range doc.Descendants() {
					if n.Data != "rect" {
						continue
					}
					for _, d := range s.Declarations(context.Background(), n, nil, nil, nil).Declarations {
						if last[d.Property] == "" {
							order = append(order, d.Property)
						}
						if last[d.Property] = d.Value; d.Under != 0 {
							last[d.Property] += fmt.Sprintf("*%g+%g", d.Weight, d.Under)
						}
					}
				}
				var got []string
				for _, p := range []string{"fill", "stroke", "opacity", "x", "width", "transform"} {
					if last[p] != "" {
						got = append(got, fmt.Sprintf("%s:%s", p, last[p]))
					}
				}
				if s := strings.Join(got, " "); s != want || len(order) != len(got) {
					t.Errorf("at %d: %q of %q, want %q", at, s, order, want)
				}
			}
		})
	}
}

// TestSVGStyles_AnimationsShareKeyframes checks that the keyframes of a rule
// are read once for all the elements it animates.
func TestSVGStyles_AnimationsShareKeyframes(t *testing.T) {
	t.Parallel()
	const elements, animations, keyframes = 200, 50, 5000
	var css strings.Builder
	css.WriteString("@keyframes k{")
	for i := range keyframes {
		fmt.Fprintf(&css, "%g%%{x:%dpx}", float64(i)*100/keyframes, i)
	}
	css.WriteString("}rect{animation:k 9s linear -4.5s" + strings.Repeat(",k 9s linear -4.5s", animations-1) + "}")
	sheet, err := Parse(context.Background(), []byte(css.String()), ParseOptions{SVG: true})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := html.Parse(strings.NewReader("<svg>" + strings.Repeat("<rect/>", elements) + "</svg>"))
	if err != nil {
		t.Fatal(err)
	}
	s := NewResolver(Media{}, []Sheet{{Sheet: sheet, Origin: Author}}).SVGStyles(nil, ComputeOptions{}, nil)
	for n := range doc.Descendants() {
		if n.Data != "rect" {
			continue
		}
		list := s.Declarations(context.Background(), n, nil, nil, nil).Declarations
		if len(list) == 0 || list[len(list)-1].Value != "2500px" {
			t.Fatalf("declarations %v, want x: 2500px", list)
		}
	}
	if most := elements*(animations+2*int(numProps)) + 10*keyframes; s.cs.m.steps > most {
		t.Errorf("%d steps, want at most %d", s.cs.m.steps, most)
	}
}

// TestKeyframesOf_Offsets checks the order of the keyframes of a property, the
// last one of an offset, and those a rule leaves out.
func TestKeyframesOf_Offsets(t *testing.T) {
	t.Parallel()
	sheet, err := Parse(context.Background(), []byte(`@keyframes k{70%{width:1px}20%,70%{width:2px}20%{width:3px}40%{height:4px}20%{height:5px}}`), ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ offset, points float64 }{{0, -1}, {0.2, 2.25}, {0.7, 1.5}, {1, -1}}
	got := sheet.keyframes[0].propertyKeyframes(pWidth, "")
	if len(got) != len(want) {
		t.Fatalf("%d keyframes, want %d", len(got), len(want))
	}
	for i, k := range got {
		points := -1.0
		if k.decl != nil {
			points = k.decl.entries[0].v.(dimSpec).l.u[0]
		}
		if k.offset != want[i].offset || points != want[i].points {
			t.Errorf("keyframe %d is %gpt at %g, want %gpt at %g", i, points, k.offset, want[i].points, want[i].offset)
		}
	}
}
