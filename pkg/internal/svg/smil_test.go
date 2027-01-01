package svg

import (
	"context"
	"fmt"
	"image"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// animatedAttrs returns the values of the attributes of the element t of an svg
// element that holds src, its id left out, once its animations are applied, and
// the steps of its properties, with a colon.
func animatedAttrs(t *testing.T, src string, at css.AnimationTime) string {
	t.Helper()
	doc, err := html.Parse(strings.NewReader("<svg>" + src + "</svg>"))
	if err != nil {
		t.Fatal(err)
	}
	// Once more changes nothing.
	Animate(t.Context(), doc, at, nil)
	Animate(t.Context(), doc, at, nil)
	var out []string
	for n := range doc.Descendants() {
		if attrOf(n, "id") != "t" {
			continue
		}
		for _, a := range n.Attr {
			switch {
			case a.Namespace == css.SVGStepSpace:
				for v := range strings.SplitSeq(a.Val, "\x00") {
					out = append(out, a.Key+":"+v)
				}
			case a.Key == motionKey:
				out = append(out, a.Key+"="+a.Val)
			case a.Key != "id":
				out = append(out, a.Key+"="+attrOf(n, a.Key))
			}
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	return strings.Join(out, " ")
}

// TestAnimate holds the values animation elements give at time zero and once
// finished (SVG Animations 2, 2), those Chromium 156 prints at once and after
// a waitDelay that lets them end.
func TestAnimate(t *testing.T) {
	t.Parallel()
	// Each animates the x of a tspan, no property, that is 10.
	for _, tt := range []struct{ name, animation, start, end string }{
		{"from to", `<animate attributeName="x" from="40" to="80" dur="1s"/>`, "40", "10"},
		{"freeze", `<animate attributeName="x" from="40" to="80" dur="1s" fill="freeze"/>`, "40", "80"},
		{"forever", `<animate attributeName="x" from="40" to="80" dur="1s" repeatCount="indefinite"/>`, "40", "80"},
		{"repeatDur forever", `<animate attributeName="x" from="40" to="80" dur="1s" repeatDur="indefinite"/>`, "40", "80"},
		{"no duration", `<animate attributeName="x" from="40" to="80"/>`, "40", "40"},
		{"a duration of zero", `<animate attributeName="x" from="40" to="80" dur="0s"/>`, "40", "40"},
		{"later", `<animate attributeName="x" from="40" to="80" begin="1s" dur="1s" fill="freeze"/>`, "10", "80"},
		{"on an event", `<animate attributeName="x" from="40" to="80" begin="click" dur="1s" fill="freeze"/>`, "10", "10"},
		{"never", `<animate attributeName="x" from="40" to="80" begin="indefinite" dur="1s" fill="freeze"/>`, "10", "10"},
		{"a begin of minutes", `<animate attributeName="x" from="40" to="80" begin="-0.5min" dur="1min"/>`, "60", "10"},
		{"a begin of milliseconds", `<animate attributeName="x" from="40" to="80" begin="-500ms" dur="00:01"/>`, "60", "10"},
		{"over before time zero", `<animate attributeName="x" from="40" to="80" begin="-2s" dur="1s" fill="freeze"/>`, "10", "10"},
		{"the first interval past time zero", `<animate attributeName="x" from="40" to="80" begin="-8s;-2s;-20s" dur="10s"/>`, "72", "10"},
		{"an end", `<animate attributeName="x" from="40" to="80" begin="-5s" end="-1s" dur="10s"/>`, "10", "10"},
		{"an end while it runs", `<animate attributeName="x" from="40" to="80" end="5s" dur="10s" fill="freeze"/>`, "40", "60"},
		{"max", `<animate attributeName="x" from="40" to="80" max="5s" dur="10s" fill="freeze"/>`, "40", "60"},
		{"repeats", `<animate attributeName="x" from="0" to="20" begin="-1.5s" dur="1s" repeatCount="3" accumulate="sum" fill="freeze"/>`, "30", "60"},
		{"repeats of a tenth", `<animate attributeName="x" from="0" to="20" dur="0.1s" repeatCount="3" fill="freeze"/>`, "0", "20"},
		{"a part of a repeat", `<animate attributeName="x" from="0" to="80" dur="0.4s" repeatCount="1.5" fill="freeze"/>`, "0", "40"},
		{"repeatDur", `<animate attributeName="x" from="0" to="80" dur="4s" repeatDur="10s" fill="freeze"/>`, "0", "40"},

		{"values", `<animate attributeName="x" from="1" values=" 50; 20 ;" dur="1s" fill="freeze"/>`, "50", "20"},
		{"no values", `<animate attributeName="x" from="40" to="80" values="" dur="1s"/>`, "10", "10"},
		{"nothing", `<animate attributeName="x" from="40" dur="1s"/>`, "10", "10"},
		{"to", `<animate attributeName="x" to="80" dur="1s" fill="freeze"/>`, "10", "80"},
		{"to, on its way", `<animate attributeName="x" to="80" begin="-.5s" dur="1s"/>`, "45", "10"},
		{"by", `<animate attributeName="x" by="30" dur="1s" fill="freeze"/>`, "10", "40"},
		{"from by", `<animate attributeName="x" from="20" by="30" dur="1s" fill="freeze"/>`, "20", "50"},
		{"additive", `<animate attributeName="x" from="20" to="50" additive="sum" dur="1s" fill="freeze"/>`, "30", "60"},
		{"keyTimes", `<animate attributeName="x" values="10;20;90" keyTimes="0;.8;1" begin="-4s" dur="10s"/>`, "15", "10"},
		{"keyTimes not valid", `<animate attributeName="x" values="10;20;90" keyTimes="0;.8" begin="-4s" dur="10s"/>`, "10", "10"},
		{"discrete", `<animate attributeName="x" values="20;50;90" calcMode="discrete" begin="-5s" dur="10s" fill="freeze"/>`, "50", "90"},
		{"discrete with keyTimes", `<animate attributeName="x" values="20;50;90" keyTimes="0;.1;.4" calcMode="discrete" begin="-3s" dur="10s"/>`, "50", "10"},
		{"spline", `<animate attributeName="x" values="0;100" calcMode="spline" keySplines="0 0 1 1" begin="-5s" dur="10s"/>`, "50", "10"},
		{"a spline out of range", `<animate attributeName="x" values="0;100" calcMode="spline" keySplines="0 0 2 1" begin="-5s" dur="10s"/>`, "10", "10"},

		{"the last one wins", `<animate attributeName="x" from="40" to="50" dur="1s"/><animate attributeName="x" from="60" to="70" dur="1s"/>`, "60", "10"},
		{"the one that begins last wins", `<set attributeName="x" to="80" begin="1s"/><set attributeName="x" to="60" begin="0.5s"/>`, "10", "80"},
		{"one on the other", `<set attributeName="x" to="60"/><animate attributeName="x" by="10" dur="1s" fill="freeze"/>`, "60", "70"},
		{"set", `<set attributeName="x" to="60"/>`, "60", "60"},
		{"another's begin", `<set attributeName="x" to="60" begin="other.begin"/><animate id="other" attributeName="y" to="0" dur="2s"/>`, "60", "60"},
		{"another's end", `<set attributeName="x" to="60" begin="other.end - 2s"/><animate id="other" attributeName="y" to="0" dur="2s"/>`, "60", "60"},
		{"another's end, later", `<set attributeName="x" to="60" begin="other.end"/><animate id="other" attributeName="y" to="0" dur="2s"/>`, "10", "60"},
		{"another that never begins", `<set attributeName="x" to="60" begin="other.end"/><animate id="other" attributeName="y" to="0" begin="click" dur="2s"/>`, "10", "10"},
		{"a loop", `<animate id="a" attributeName="x" from="30" to="40" begin="0s;b.end" dur="1s" fill="freeze"/><animate id="b" attributeName="x" from="50" to="60" begin="a.end" dur="1s" fill="freeze"/>`, "30", "60"},
		{"a loop that nothing starts", `<set id="a" attributeName="x" to="40" begin="b.begin"/><set id="b" attributeName="x" to="50" begin="a.begin"/>`, "10", "10"},
		{"a loop, the other way", `<animate id="b" attributeName="x" from="50" to="60" begin="a.begin" dur="1s" fill="freeze"/><set id="a" attributeName="x" to="40" begin="b.end;5s" dur="1s"/>`, "10", "60"},
		{"a loop from its middle", `<set id="a" attributeName="x" to="40" begin="b.end;5s" dur="1s"/><animate id="b" attributeName="x" from="50" to="60" begin="a.begin" dur="1s" fill="freeze"/>`, "10", "60"},
		{"ended by another", `<set attributeName="x" to="60" end="other.begin"/><animate id="other" attributeName="y" to="0" dur="2s"/>`, "10", "10"},
		{"ended by another, later", `<animate attributeName="x" from="40" to="80" dur="4s" fill="freeze" end="other.end"/><animate id="other" attributeName="y" to="0" dur="2s"/>`, "40", "60"},
		{"ended by one that begins later", `<set attributeName="x" to="60" end="other.begin"/><animate id="other" attributeName="y" to="0" dur="9s" begin="third.begin+2s"/><animate id="third" attributeName="y" to="0" dur="9s"/>`, "60", "10"},
		{"ended by one that never begins", `<set attributeName="x" to="60" end="other.begin"/><set id="other" attributeName="y" to="0" begin="click"/>`, "60", "60"},
		{"ended as it begins, frozen", `<set attributeName="x" to="60" end="0s" fill="freeze"/>`, "10", "10"},
		{"ended before it begins", `<set attributeName="x" to="60" end="-5s"/>`, "10", "10"},
		{"ended before it begins, or on an event", `<set attributeName="x" to="60" end="-5s;click"/>`, "60", "60"},
		{"ended before it begins, by another", `<set attributeName="x" to="60" begin="-5s" end="other.begin-9s"/><animate id="other" attributeName="y" to="0" dur="9s"/>`, "10", "10"},

		{"in another language", `<set attributeName="x" to="60" systemLanguage="xx"/>`, "10", "10"},
		{"in English", `<set attributeName="x" to="60" systemLanguage="fr, en"/>`, "60", "60"},
		{"with an extension", `<set attributeName="x" to="60" requiredExtensions="u"/>`, "10", "10"},
		{"under an element in another language", `<g systemLanguage="xx"><g><set href="#t" attributeName="x" to="60"/></g></g>`, "10", "10"},
		{"by the begin of one in another language", `<set id="other" systemLanguage="xx" attributeName="y" to="0"/><set attributeName="x" to="60" begin="other.begin"/>`, "60", "60"},

		{"a value that is not valid", `<set attributeName="x" to="bad"/>`, "10", "10"},
		{"an empty one", `<set attributeName="x" to=""/>`, "10", "10"},
		{"a list that ends badly", `<set attributeName="x" to="60 bad"/>`, "10", "10"},
		{"to one that is not valid", `<animate attributeName="x" from="60" to="bad" dur="1s"/>`, "10", "10"},
		{"one among others", `<animate attributeName="x" values="60;70;bad" dur="1s"/>`, "10", "10"},
		{"over a valid one", `<set attributeName="x" to="60"/><set attributeName="x" to="bad"/>`, "60", "60"},
		{"a spline each", `<animate attributeName="x" values="0;50;100" calcMode="spline" keySplines="0 0 1 1;0 0 1 1;" begin="-7.5s" dur="10s"/>`, "75", "10"},
		{"no splines", `<animate attributeName="x" values="0;50;100" calcMode="spline" begin="-7.5s" dur="10s"/>`, "10", "10"},
		{"the identity of an element", `<set attributeName="id" to="u"/>`, "10", "10"},
		{"a name of its own", `<set attributeName="onclick" to="u"/><set attributeName="style" to="u"/><set attributeName="xlink:href" to="u"/>`, "10", "10"},
		{"an element elsewhere", `<set href="#none" attributeName="x" to="60"/>`, "10", "10"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			src := `<text><tspan id="t" x="10">` + tt.animation + `</tspan></text>`
			for at, want := range map[css.AnimationTime]string{css.AnimationsAtStart: tt.start, css.AnimationsAtEnd: tt.end, css.AnimationsOff: "10"} {
				if got := animatedAttrs(t, src, at); got != "x="+want {
					t.Errorf("at %d: %q, want x=%s", at, got, want)
				}
			}
		})
	}
}

// TestAnimate_Attributes holds what an animation notes on its element: steps for
// a property, a value for a transform and an attribute, and nothing for what an
// animation does not set.
func TestAnimate_Attributes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, src, want string }{
		{"a property", `<rect id="t" fill="red" style="fill:blue"><set attributeName="fill" to="lime"/></rect>`, "fill:0 1 lime fill=red style=fill:blue"},
		{"two properties", `<rect id="t"><set attributeName="fill" to="lime"/><set attributeName="opacity" to=".5"/></rect>`, "fill:0 1 lime opacity:0 1 .5"},
		{"a geometry property", `<rect id="t" x="1"><set attributeName="x" to="5"/></rect>`, "x:0 1 5 x=1"},
		{"a font size", `<text id="t"><set attributeName="font-size" to="5"/></text>`, "font-size:0 1 5"},
		{"a value that closes the declaration", `<rect id="t"><set attributeName="fill" to="lime;stroke:red"/></rect>`, ""},
		{"path data", `<path id="t" d="M0 0"><set attributeName="d" to="M0 0H5"/></path>`, "d=M0 0H5"},
		{"a view box", `<svg id="t"><set attributeName="viewBox" to="0 0 5 5"/></svg>`, "viewBox=0 0 5 5"},
		{"colors", `<rect id="t"><animate attributeName="fill" from="#f00" to="blue" begin="-1s" dur="4s"/></rect>`, "fill:0 1 rgb(75% 0% 25% / 100% )"},
		{"an opacity from the initial one", `<rect id="t"><animate attributeName="opacity" to="0" begin="-1s" dur="4s"/></rect>`, "opacity:0.75 0.25 0"},
		{"set on a transform", `<rect id="t"><set attributeName="transform" to="scale(2)"/></rect>`, ""},
		{"the direction of a text", `<text id="t"><set attributeName="direction" to="rtl"/></text>`, ""},
		{"animateTransform on another attribute", `<tspan id="t"><animateTransform attributeName="x" from="1" to="2" dur="1s"/></tspan>`, ""},
		{"a transform", `<rect id="t" transform="scale(2)"><animateTransform attributeName="transform" type="translate" from="20" to="40 10" begin="-1s" dur="2s"/></rect>`, "transform=translate(30 5)"},
		{"a scale", `<rect id="t"><animateTransform attributeName="transform" type="scale" from="1" to="3 1" begin="-1s" dur="2s"/></rect>`, "transform=scale(2 1)"},
		{"a rotation to", `<rect id="t" transform="rotate(20)"><animateTransform attributeName="transform" type="rotate" to="40 10 10" begin="-1s" dur="2s"/></rect>`, "transform=rotate(30 5 5)"},
		{"a transform added", `<rect id="t" transform="scale(2)"><animateTransform attributeName="transform" type="translate" from="20" to="40" additive="sum" dur="2s"/><animateTransform attributeName="transform" type="skewX" by="9" begin="-1s" dur="2s"/></rect>`, "transform=scale(2) skewX(4.5) translate(20 0)"},
		{"no transform", `<rect id="t"><animateTransform attributeName="transform" type="matrix" from="20" to="40" dur="2s"/></rect>`, ""},
		{"by its id", `<rect id="t"/><set href=" #t" attributeName="fill" to="lime"/>`, "fill:0 1 lime"},
		{"by its xlink id", `<rect id="t"/><set xlink:href="#t" attributeName="fill" to="lime"/>`, "fill:0 1 lime"},
		{"path", `<g id="t"><animateMotion path="M10 0H50V50" begin="-1s" dur="2s"/></g>`, "motion=matrix(1 0 0 1 50 5)"},
		{"path, turned", `<g id="t"><animateMotion path="M10 0V50" rotate="auto" dur="2s"/></g>`, "motion=matrix(6.123233995736757e-17 1 -1 6.123233995736757e-17 10 0)"},
		{"path, by keyPoints", `<g id="t"><animateMotion path="M0 0H100" keyPoints="0;.2;1" keyTimes="0;.5;1" calcMode="linear" begin="-3s" dur="4s"/></g>`, "motion=matrix(1 0 0 1 60 0)"},
		{"path of one point", `<g id="t"><animateMotion path="M10 20" dur="2s"/></g>`, "motion=matrix(1 0 0 1 10 20)"},
		{"motion through values", `<g id="t"><animateMotion values="0,0;20,0;20,80" begin="-1s" dur="2s"/></g>`, "motion=matrix(1 0 0 1 20 30)"},
		{"motion through values, linear", `<g id="t"><animateMotion values="0,0;20,0;20,80" calcMode="linear" begin="-1s" dur="2s"/></g>`, "motion=matrix(1 0 0 1 20 0)"},
		{"motion to", `<g id="t"><animateMotion to="50,50" begin="-1s" dur="2s"/></g>`, "motion=matrix(1 0 0 1 25 25)"},
		{"motion through nothing", `<g id="t"><animateMotion values="1;2" dur="2s"/></g>`, ""},
		{"points that are not valid", `<polygon id="t" points="1 1 2 2"><set attributeName="points" to="0 0 5 5 x"/></polygon>`, "points=1 1 2 2"},
		{"path data that is not valid", `<path id="t" d="M0 0"><set attributeName="d" to="M0 0H5 bad"/></path>`, "d=M0 0"},
		{"a view box that is not valid", `<svg id="t" viewBox="0 0 9 9"><set attributeName="viewBox" to="0 0 5"/></svg>`, "viewBox=0 0 9 9"},
		{"a keyword that is not valid", `<linearGradient id="t" gradientUnits="userSpaceOnUse"><set attributeName="gradientUnits" to="user"/></linearGradient>`, "gradientUnits=userSpaceOnUse"},
		{"a paint that is no color", `<rect id="t"><set attributeName="fill" to="none"/></rect>`, ""},
		{"a transform that is not valid", `<rect id="t" transform="scale(2)"><animateTransform attributeName="transform" from="5" to="bad" dur="2s"/></rect>`, "transform=scale(2)"},
		{"the width of a drawing", `<svg id="t" width="9"><set attributeName="width" to="20"/></svg>`, "width:0 1 20 width=20"},
		{"sums", `<rect id="t"><animate attributeName="opacity" from=".1" to=".3" additive="sum" begin="-1s" dur="2s"/><animate attributeName="opacity" by=".4" begin="-1s" dur="2s"/></rect>`, "opacity:1 1 0.4"},
		{"a width from its attribute", `<rect id="t" width="40" style="width:60px"><animate attributeName="width" by="20" begin="-1s" dur="2s"/></rect>`, "style=width:60px width:0 1 50 width=40"},
		{"values that do not mix", `<rect id="t"><animate attributeName="stroke-width" from="2" to="1em" begin="-1s" dur="4s"/></rect>`, "stroke-width:0 1 2 stroke-width:0.75 0.25 1em"},
		{"path, by no keyPoints", `<g id="t"><animateMotion path="M0 0H100" keyPoints=";" keyTimes="0;1" begin="-3s" dur="4s"/></g>`, ""},
		{"path, by keyPoints past its end", `<g id="t"><animateMotion path="M0 0H100" keyPoints="2;1" keyTimes="0;1" dur="4s"/></g>`, ""},
		{"path, by keyPoints without times", `<g id="t"><animateMotion path="M0 0H100" keyPoints="1;0" dur="4s"/></g>`, ""},
		{"motions added", `<g id="t"><animateMotion path="M10 0" begin="-1s" dur="2s"/><animateMotion from="0,0" by="0,40" additive="sum" begin="-1s" dur="2s"/></g>`, "motion=matrix(1 0 0 1 10 20)"},
		{"motion through values, turned", `<g id="t"><animateMotion values="0,0;0,0;0,20;0,20" calcMode="discrete" rotate="auto-reverse" begin="-1s" dur="2s"/></g>`, "motion=matrix(-1.8369701987210272e-16 -1 1 -1.8369701987210272e-16 0 20)"},
		{"mpath", `<path id="p" d="M10 20H50"/><g id="t"><animateMotion path="M0 0" dur="2s"><mpath href="#p"/></animateMotion></g>`, "motion=matrix(1 0 0 1 10 20)"},
		{"mpath of an animated path", `<g id="t"><animateMotion begin="-1s" dur="2s"><mpath href="#p"/></animateMotion></g><path id="p" d="M10 20H50"><set attributeName="d" to="M10 20V100"/></path>`, "motion=matrix(1 0 0 1 10 60)"},
		{"mpath of a path on its way", `<path id="p" d="M10 20H50"><animate attributeName="d" to="M10 20H90" begin="-1s" dur="2s"/></path><g id="t"><animateMotion begin="-1s" dur="2s"><mpath href="#p"/></animateMotion></g>`, "motion=matrix(1 0 0 1 40 20)"},
		{"mpath of a path left alone", `<path id="p" d="M10 20H50"><set attributeName="d" to="bad"/></path><g id="t"><animateMotion begin="-1s" dur="2s"><mpath href="#p"/></animateMotion></g>`, "motion=matrix(1 0 0 1 30 20)"},
		{"mpath of a circle", `<circle id="p" r="5"/><g id="t"><animateMotion dur="2s"><mpath href="#p"/></animateMotion></g>`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := animatedAttrs(t, tt.src, css.AnimationsAtStart); got != tt.want {
				t.Errorf("attributes %q, want %q", got, tt.want)
			}
		})
	}
}

// TestStyle_Animated holds the values an animation gives the properties of an
// element, over those its style sheets, its attributes and its parent give it,
// halfway for those that change, as Chromium 156 prints them.
func TestStyle_Animated(t *testing.T) {
	t.Parallel()
	const half = ` begin="-5s" dur="10s"/>`
	for _, tt := range []struct{ name, prop, src, want string }{
		{"by, over a style", "font-size", `<text id="t" style="font-size:20px"><animate attributeName="font-size" by="10"` + half, "25px"},
		{"by, at its start", "font-size", `<text id="t" style="font-size:20px"><animate attributeName="font-size" by="10" dur="9s"/>`, "20px"},
		{"by, over a parent", "font-size", `<g font-size="20"><text id="t"><animate attributeName="font-size" by="10"` + half, "25px"},
		{"em", "font-size", `<g font-size="20"><text id="t"><animate attributeName="font-size" values="1em;60px"` + half, "40px"},
		{"to, over a rule", "opacity", `<style>rect{opacity:.2}</style><rect id="t"><animate attributeName="opacity" to="1"` + half, "0.6"},
		{"a sum past the most", "opacity", `<rect id="t" opacity=".9"><animate attributeName="opacity" by="1"` + half, "1"},
		{"a sum below the least", "stroke-width", `<rect id="t" stroke-width="2"><animate attributeName="stroke-width" by="-9"` + half, "2px"},
		{"less", "stroke-width", `<rect id="t" stroke-width="5"><animate attributeName="stroke-width" by="-4"` + half, "3px"},
		{"a fade", "opacity", `<rect id="t" opacity=".8"><animate attributeName="opacity" by="-.5"` + half, "0.55"},
		{"more than all", "opacity", `<rect id="t" opacity=".1"><animate attributeName="opacity" by="1.6"` + half, "0.9"},
		{"a color over a parent", "fill", `<g fill="#200060"><rect id="t"><animate attributeName="fill" by="#400000"` + half, "rgb(25.0980392156% 0% 37.6470588235% / 100%)"},
		{"from no color", "fill", `<rect id="t" fill="none"><animate attributeName="fill" to="#f00"` + half, "rgb(50% 0% 0% / 100%)"},
		{"currentColor", "fill", `<rect id="t" color="#00f"><animate attributeName="fill" values="currentColor;#f00"` + half, "rgb(50% 0% 50% / 100%)"},
		{"currentColor, animated", "fill", `<rect id="t"><animate attributeName="fill" values="currentColor;#f00"/><set attributeName="color" to="#00f"/>`, "rgb(0% 0% 100% / 100%)"},
		{"inherit", "fill", `<g fill="#00f"><rect id="t" fill="lime"><set attributeName="fill" to="inherit"/>`, "rgb(0% 0% 100% / 100%)"},
		{"em of the element", "stroke-width", `<rect id="t" font-size="20"><animate attributeName="stroke-width" values="4;1em"` + half, "12px"},
		{"important", "font-size", `<text id="t" style="font-size:20px!important"><set attributeName="font-size" to="40"/>`, "20px"},
		{"var()", "stroke-width", `<rect id="t" style="--w:12px"><set attributeName="stroke-width" to="var(--w)"/>`, "12px"},
		{"var() for a color", "fill", `<rect id="t" style="--c:red;fill:#00f"><set attributeName="fill" to="var(--c)"/>`, "rgb(0% 0% 100% / 100%)"},
		{"a mix of colors", "fill", `<rect id="t" style="--c:red;fill:#00f"><set attributeName="fill" to="color-mix(in srgb, red, lime)"/>`, "rgb(0% 0% 100% / 100%)"},
		{"a color by the scheme", "fill", `<rect id="t" style="--c:red;fill:#00f"><set attributeName="fill" to="light-dark(red, lime)"/>`, "rgb(0% 0% 100% / 100%)"},
		{"a color from another", "fill", `<rect id="t" style="--c:red;fill:#00f"><set attributeName="fill" to="rgb(from red 0 0 0)"/>`, "rgb(0% 0% 100% / 100%)"},
		{"a system color", "fill", `<rect id="t" style="--c:red;fill:#00f"><set attributeName="fill" to="CanvasText"/>`, "rgb(0% 0% 100% / 100%)"},
		{"the initial color", "fill", `<rect id="t" style="--c:red;fill:#00f"><set attributeName="fill" to="initial"/>`, "rgb(0% 0% 100% / 100%)"},
		{"none for a color", "fill", `<rect id="t" style="--c:red;fill:#00f"><set attributeName="fill" to="none"/>`, "rgb(0% 0% 100% / 100%)"},
		{"a color of a function", "fill", `<rect id="t"><set attributeName="fill" to="hsl(calc(200 + 40) 100% 50%)"/>`, "rgb(0% 0% 100% / 100%)"},
		{"var() for the color of an attribute", "fill", `<rect id="t" style="--c:red" fill="#00f"><animate attributeName="fill" values="red;var(--c)"/>`, "rgb(0% 0% 100% / 100%)"},
		{"var() for a number", "opacity", `<rect id="t" style="--c:.2" opacity=".5"><set attributeName="opacity" to="var(--c)"/>`, "0.5"},
		{"a number computed", "fill-opacity", `<rect id="t" fill-opacity=".5"><set attributeName="fill-opacity" to="calc(.1 + .1)"/>`, "0.5"},
		{"a percentage for a number", "opacity", `<rect id="t" opacity=".5"><set attributeName="opacity" to="20%"/>`, "0.5"},
		{"a length computed", "stroke-width", `<rect id="t"><set attributeName="stroke-width" to="calc(2px + 3px)"/>`, "5px"},
		{"a keyword for a length", "font-size", `<text id="t" font-size="20"><set attributeName="font-size" to="larger"/>`, "20px"},
		{"inherit for a number", "opacity", `<g opacity=".3"><rect id="t"><set attributeName="opacity" to="inherit"/>`, "0.3"},
		{"a list", "stroke-dasharray", `<rect id="t"><set attributeName="stroke-dasharray" to="1,2 3px"/>`, "1px 2px 3px"},
		{"a keyword for a list", "stroke-dasharray", `<rect id="t" stroke-dasharray="4"><set attributeName="stroke-dasharray" to="inherit"/>`, "4px"},
		{"the size before the lengths", "stroke-width", `<rect id="t" font-size="10"><animate attributeName="stroke-width" values="4;1em"` + half + `<set attributeName="font-size" to="20"/>`, "12px"},
		{"an animated class around", "fill", `<style>.b rect{fill:#00f}</style><g class="a"><set attributeName="class" to="b"/><rect id="t">`, "rgb(0% 0% 100% / 100%)"},
		{"not valid", "opacity", `<rect id="t" opacity=".5"><set attributeName="opacity" to="none"/>`, "0.5"},
		{"a rule on its way from a parent", "font-size", `<style>@keyframes k{to{font-size:40px}} text{animation:k 10s linear -5s}</style><g font-size="20"><text id="t">`, "30px"},
		{"a rule on its way to a parent", "font-size", `<style>@keyframes k{from{font-size:40px}} text{animation:k 10s linear -2.5s}</style><g font-size="20"><text id="t">`, "35px"},
		{"a rule on its way from an attribute", "opacity", `<style>@keyframes k{to{opacity:1}} rect{animation:k 10s linear -5s}</style><rect id="t" opacity=".2">`, "0.6"},
		{"a rule from currentColor", "fill", `<style>@keyframes k{from{fill:currentColor}to{fill:#f00}} rect{animation:k 10s linear -5s}</style><rect id="t" color="#00f">`, "rgb(50% 0% 50% / 100%)"},
		{"a rule from inherit", "stroke", `<style>@keyframes k{from{stroke:inherit}to{stroke:#f00}} rect{animation:k 10s linear -5s}</style><g stroke="#00f"><rect id="t">`, "rgb(50% 0% 50% / 100%)"},
		{"a rule over an animate element", "fill", `<style>@keyframes k{to{fill:#f00}} rect{animation:k 10s linear -5s}</style><rect id="t"><set attributeName="fill" to="#00f"/>`, "rgb(50% 0% 50% / 100%)"},
		{"what the selectors see", "fill", `<style>polygon[points="1 1 2 2"]:not([style]){fill:#00f}</style><polygon id="t" points="1 1 2 2"><set attributeName="points" to="0 0"/><set attributeName="opacity" to="1"/>`, "rgb(0% 0% 100% / 100%)"},
		{"an animated class", "fill", `<style>.b{fill:#00f}</style><rect id="t" class="a"><set attributeName="class" to="b"/>`, "rgb(0% 0% 100% / 100%)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := parse(t, `<svg width="100" height="100">`+tt.src+`</svg>`)
			got, _ := d.styleOf(t.Context(), d.ids["t"]).text(tt.prop, false)
			if got != tt.want {
				t.Errorf("%s: %q, want %q", tt.prop, got, tt.want)
			}
		})
	}
}

// TestGeometry_Animated holds the geometry an animation gives an element: from
// its attribute, over its style, but for an important declaration.
func TestGeometry_Animated(t *testing.T) {
	t.Parallel()
	const half = ` begin="-5s" dur="10s"/>`
	for _, tt := range []struct{ name, src, key, want string }{
		{"over a style", `<rect id="t" width="40" style="width:60px"><animate attributeName="width" by="20"` + half, "width", "50"},
		{"important", `<rect id="t" style="width:60px!important"><set attributeName="width" to="20"/>`, "width", "60px"},
		{"a length and a percentage", `<rect id="t"><animate attributeName="width" values="50%;20"` + half, "width", "calc(50%*0.5 + 20px*0.5)"},
		{"from nothing", `<rect id="t"><animate attributeName="x" to="20"` + half, "x", "10px"},
		{"path data under a style", `<path id="t" d="M0 0" style="d:path('M1 1')"><set attributeName="d" to="M2 2"/>`, "d", "M1 1"},
		{"a rule from the attribute", `<style>@keyframes k{to{width:80px}} rect{animation:k 10s linear -5s}</style><rect id="t" width="40">`, "width", "60px"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := parse(t, `<svg width="100" height="100">`+tt.src+`</svg>`)
			n := d.ids["t"]
			if got := geometryOf(n, d.styleOf(t.Context(), n), tt.key); got != tt.want {
				t.Errorf("%s: %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

// TestDraw_Animated checks that a drawing shows its animations: a motion
// outside of the element's transform, over the shapes of its box, and the
// style sheet's.
func TestDraw_Animated(t *testing.T) {
	t.Parallel()
	img := draw(t, `<svg width="80" height="20"><style>
			@keyframes in{from{fill:blue}to{fill:red}} .k{animation:in 5s}
			@keyframes by{to{transform:translateX(40px)}} .m{animation:by 2s linear -1s}</style>
		<rect width="10" height="10" fill="lime" style="transform:scale(2)"><animateMotion path="M20 0H50" dur="3s"/></rect>
		<rect x="40" width="20" height="20" class="k" fill="red"><set attributeName="fill" to="red"/></rect>
		<g class="m"><rect x="40" width="20" height="20" fill="lime"/></g></svg>`, 80, 20)
	checkProbes(t, img, 2, []probe{{10, 10, white}, {30, 10, lime}, {50, 10, blue}, {70, 10, lime}})
}

// TestDraw_AnimatedCopies checks what use elements draw of an animated shape: the
// values its animation elements give it where it stands, an em of each copy's
// own font, and the CSS animations of each copy.
func TestDraw_AnimatedCopies(t *testing.T) {
	t.Parallel()
	const slow = ` dur="90000s"/>`
	teal := [3]uint8{0, 128, 128}
	for _, tt := range []struct {
		name, shape, use string
		at               image.Point
		want             [3]uint8
	}{
		{"currentColor", `<g color="teal"><rect id="a" width="10" height="10"><animate attributeName="fill" values="currentColor;red"` + slow + `</rect></g>`, `color="lime"`, image.Pt(5, 5), teal},
		{"inherit", `<g fill="teal"><rect id="a" width="10" height="10"><set attributeName="fill" to="inherit"/></rect></g>`, `fill="lime"`, image.Pt(5, 5), teal},
		{"a sum over what it inherits", `<rect id="a" width="10" height="10"><animate attributeName="fill" values="teal;red" additive="sum"` + slow + `</rect>`, `fill="lime"`, image.Pt(5, 5), teal},
		{"a color of its own", `<g color="teal"><rect id="a" width="10" height="10" fill="currentColor"/></g>`, `color="lime"`, image.Pt(5, 5), lime},
		{"a width in em", `<rect id="a" width="1" height="10" fill="lime"><set attributeName="width" to="2em"/></rect>`, `font-size="15"`, image.Pt(28, 5), lime},
		{"a stroke in em", `<path id="a" d="M0 10H40" stroke="lime"><set attributeName="stroke-width" to="1em"/></path>`, `font-size="30"`, image.Pt(5, 0), lime},
		{"a shape as another", `</defs><g color="teal"><rect width="10" height="10"><set attributeName="fill" to="currentColor"/></rect><rect id="a" width="10" height="10"><set attributeName="fill" to="currentColor"/></rect></g><defs>`, `color="lime"`, image.Pt(5, 5), teal},
		{"a CSS animation", `<style>@keyframes k{from{fill:currentColor}to{fill:red}}</style><rect id="a" width="10" height="10" style="animation:k 90000s"><set attributeName="fill" to="red"/></rect>`, `color="lime"`, image.Pt(5, 5), lime},
		{"a CSS animation over the elements", `<style>@keyframes k{to{fill:lime}}</style><rect id="a" width="10" height="10" style="animation:k 90000s linear -45000s"><set attributeName="fill" to="blue"/></rect>`, ``, image.Pt(5, 5), teal},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			img := draw(t, `<svg width="40" height="20"><defs>`+tt.shape+`</defs><use href="#a" `+tt.use+`/></svg>`, 40, 20)
			checkProbes(t, img, 2, []probe{{tt.at.X, tt.at.Y, tt.want}})
		})
	}
}

// TestDraw_CopiesOfManySteps checks a shape of many steps that many use elements
// draw: they share the steps of its animation elements, and those of its CSS
// animations, which each runs, count as the elements it repeats.
func TestDraw_CopiesOfManySteps(t *testing.T) {
	t.Parallel()
	const n = 3000
	for name, tt := range map[string]struct {
		style, steps string
		fits         bool
	}{
		"animation elements": {"", strings.Repeat(`<animate attributeName="fill" values="currentColor;black" additive="sum" dur="9s"/>`, n), true},
		"CSS animations":     {"animation:k 9s" + strings.Repeat(",k 9s", n), "", false},
	} {
		var uses strings.Builder
		for i := range n {
			fmt.Fprintf(&uses, `<use href="#a" stroke-width="%d"/>`, i)
		}
		ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 256 << 20})
		_, err := Parse(ctx, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><style>@keyframes k{from{fill:teal}}</style><defs><rect id="a" width="10" height="10" style="`+
			tt.style+`">`+tt.steps+`</rect></defs>`+uses.String()+`</svg>`), Options{})
		if err == nil {
			err = context.Cause(ctx)
		}
		if (err == nil) != tt.fits {
			t.Errorf("%s: %v", name, err)
		}
		done()
	}
}

// TestAnimate_Ends checks that animations of hostile numbers end: many on one
// element, a chain and a loop of begins, one path for many motions, and long
// lists of values, each time in proportion to the source.
func TestAnimate_Ends(t *testing.T) {
	const n = 20000
	repeat := func(f string) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(strings.NewReplacer("%d", strconv.Itoa(i), "%n", strconv.Itoa(i+1)).Replace(f))
		}
		return b.String()
	}
	list := strings.Repeat("1 2 3;", 10*n)
	for name, src := range map[string]string{
		"one element":             `<rect>` + repeat(`<animateTransform attributeName="transform" type="rotate" from="%d" to="9" additive="sum" dur="1s"/>`) + `</rect>`,
		"sums on a long one":      `<polygon points="` + list + `">` + repeat(`<animate attributeName="points" from="%d" to="9" additive="sum" dur="1s"/>`) + `</polygon>`,
		"to from a long one":      `<polygon points="` + list + `">` + repeat(`<animate attributeName="points" to="%d" begin="-1s" dur="9s"/>`) + `</polygon>`,
		"a chain":                 `<rect>` + repeat(`<set id="s%d" attributeName="x" begin="s%n.begin" to="1"/>`) + `</rect>`,
		"a loop":                  `<rect>` + repeat(`<set id="s%d" attributeName="x" begin="s%d.end;s%n.end;s0.begin" to="1"/>`) + `</rect>`,
		"one path":                `<path id="p" d="M0 0` + strings.Repeat("h9v9", n) + `"/><rect>` + repeat(`<animateMotion dur="%ds"><mpath href="#p"/></animateMotion>`) + `</rect>`,
		"begins and ends":         `<rect><set attributeName="x" to="1" begin="` + strings.Repeat("0;1;2;3;4;5;6;7;8;", n) + `0" end="` + strings.Repeat("0;1;2;3;4;5;6;7;8;", n) + `0"/></rect>`,
		"not valid on a long one": `<polygon><set begin="-20s" attributeName="points" to="` + strings.Repeat("1 ", 200*n) + `"/>` + repeat(`<animate attributeName="points" to="1" keyTimes="1" begin="-5s" dur="9s"/>`) + `</polygon>`,
		"values":                  `<rect><animate attributeName="x" values="` + list + `" dur="9s" begin="-1s"/></rect>`,
	} {
		t.Run(name, func(t *testing.T) {
			ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
			defer done()
			doc, err := html.Parse(strings.NewReader("<svg>" + src + "</svg>"))
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			Animate(ctx, doc, css.AnimationsAtStart, mem)
			if d := time.Since(start); d > 3*time.Second && !raceEnabled {
				t.Errorf("%v", d)
			}
			if ctx.Err() != nil {
				t.Errorf("refused: %v", context.Cause(ctx))
			}
		})
	}
	// A path past the memory a conversion may take ends it.
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer done()
	doc, err := html.Parse(strings.NewReader(`<svg><g><animateMotion dur="1s" path="M0 0` + strings.Repeat("h9v9", n) + `"/></g></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	if Animate(ctx, doc, css.AnimationsAtStart, mem); ctx.Err() == nil {
		t.Error("a path of 40,000 segments fits in 1 MiB")
	}
}

// TestAnimate_HoldsNoList checks that the values of an animation are read where
// they stand, and that a conversion that stops stops it.
func TestAnimate_HoldsNoList(t *testing.T) {
	list := strings.Repeat("0,0;", 1<<20)
	for name, src := range map[string]string{
		"transform": `<rect><animateTransform attributeName="transform" values="` + strings.Repeat(";", 4<<20) + `" dur="9s"/></rect>`,
		"motion":    `<rect><animateMotion values="` + list + `" dur="9s"/></rect>`,
		"keyPoints": `<rect><animateMotion path="M0 0H9" keyPoints="` + strings.Repeat("0;", 2<<20) + `" keyTimes="` + strings.Repeat("0;", 2<<20) + `" calcMode="discrete" dur="9s"/></rect>`,
	} {
		doc, err := html.Parse(strings.NewReader("<svg>" + src + "</svg>"))
		if err != nil {
			t.Fatal(err)
		}
		if n := testing.AllocsPerRun(1, func() { Animate(t.Context(), doc, css.AnimationsAtStart, nil) }); n > 1000 {
			t.Errorf("%s: %v allocations", name, n)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	doc, err := html.Parse(strings.NewReader(`<svg><rect id="t"><set attributeName="x" to="1"/></rect></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	Animate(ctx, doc, css.AnimationsAtStart, nil)
	for n := range doc.Descendants() {
		if slices.ContainsFunc(n.Attr, noted) {
			t.Error("a conversion that ended goes on")
		}
	}
}
