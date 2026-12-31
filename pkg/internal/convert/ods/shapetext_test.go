package ods

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestRead_ShapeTextAndTextBoxes locks that the text of a drawing shape
// and of a text box of the drawing layer is drawn in the shape's box: the
// shape's text at the bottom of a rectangle whose style says so, the text
// box's at its top left, in Liberation Serif at 12 points where no style
// sets a font, and that a text box whose style fills nothing paints no
// fill; each drawing holds the text it shows, which its Figure carries
// (sheet.Drawing.Text).
func TestRead_ShapeTextAndTextBoxes(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "..", "test", "integration", "testdata", "fonts", "liberation-2.1.5")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("fixture fonts not fetched (make corpus-fetch CORPUS=fonts)")
	}
	fonts, err := text.NewFonts(context.Background(), nil, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	f := flat{
		auto: `<style:style style:name="gr1" style:family="graphic"><style:graphic-properties draw:textarea-vertical-align="bottom"/></style:style>` +
			`<style:style style:name="gr2" style:family="graphic"><style:graphic-properties draw:stroke="none" draw:fill="none"/></style:style>`,
		body: `<table:table table:name="S"><table:shapes>` +
			`<draw:rect draw:name="rect" draw:style-name="gr1" svg:x="1in" svg:y="1in" svg:width="2in" svg:height="1in"><text:p>Rect text</text:p></draw:rect>` +
			`<draw:frame draw:name="box" draw:style-name="gr2" svg:x="1in" svg:y="3in" svg:width="2in" svg:height="1in"><draw:text-box><text:p>Box text</text:p></draw:text-box></draw:frame>` +
			`</table:shapes><table:table-row><table:table-cell/></table:table-row></table:table>`,
	}
	doc, w, err := Read(context.Background(), f.bytes(), fonts, office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if hasWarningAbout(w, warn.ContentUnsupported, "not drawn") {
		t.Errorf("warnings %v", w)
	}
	ds := doc.Sheets[0].Drawings
	if len(ds) != 2 {
		t.Fatalf("%d drawings, want the rectangle and the text box", len(ds))
	}
	for _, tc := range []struct {
		i    int
		want string
		fill bool
		low  bool
	}{{0, "Rect text", true, true}, {1, "Box text", false, false}} {
		d := ds[tc.i]
		if d.Text != tc.want {
			t.Errorf("drawing %d holds the text %q, want %q", tc.i, d.Text, tc.want)
		}
		frags := d.Picture.Vector(context.Background(), typeset.Rect{Width: d.Width, Height: d.Height})
		var got []string
		var y, size float64
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Text:
					var b strings.Builder
					for gi := range v.Glyphs {
						b.WriteString(v.GlyphText(gi))
					}
					got = append(got, b.String())
					y, size = v.Origin.Y, v.Size
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(frags)
		if strings.Join(got, "") != tc.want || size != 12 {
			t.Errorf("drawing %d draws %q at %v points, want %q at 12", tc.i, got, size, tc.want)
		}
		if low := y > 72-20; low != tc.low {
			t.Errorf("drawing %d's baseline at %v in its 72-point box, at the bottom %v, want %v", tc.i, y, low, tc.low)
		}
		if fill := firstFill(frags) != nil; fill != tc.fill {
			t.Errorf("drawing %d fills %v, want %v", tc.i, fill, tc.fill)
		}
	}
}

// TestShapeText_Across checks where draw:textarea-horizontal-align puts a block
// of centered lines: as wide as its widest line at the left, in the middle or
// at the right, or over the whole area.
func TestShapeText_Across(t *testing.T) {
	fonts := testFonts(t)
	for align, want := range map[string]func(x, w float64) bool{
		"left":    func(x, _ float64) bool { return x < 1 },
		"center":  func(x, w float64) bool { return x > 1 && x < w/2 },
		"right":   func(x, w float64) bool { return x > w/2 },
		"justify": func(x, w float64) bool { return x > 1 && x < w/2 },
	} {
		f := flat{
			auto: `<style:style style:name="gr" style:family="graphic"><style:graphic-properties draw:stroke="none" draw:textarea-horizontal-align="` + align + `"/></style:style>` +
				`<style:style style:name="P" style:family="paragraph"><style:paragraph-properties fo:text-align="center"/></style:style>`,
			body: `<table:table table:name="S"><table:shapes><draw:rect draw:style-name="gr" svg:x="1in" svg:y="1in" svg:width="4in" svg:height="1in"><text:p text:style-name="P">Some words</text:p><text:p text:style-name="P">x</text:p></draw:rect></table:shapes></table:table>`,
		}
		doc, _, err := Read(context.Background(), f.bytes(), fonts, office.Options{})
		if err != nil {
			t.Fatal(err)
		}
		d := doc.Sheets[0].Drawings[0]
		var xs []float64
		eachText(d.Picture.Vector(context.Background(), typeset.Rect{Width: d.Width, Height: d.Height}), func(tx *typeset.Text) { xs = append(xs, tx.Origin.X) })
		if len(xs) < 2 || !want(xs[0], d.Width) || xs[len(xs)-1] <= xs[0] {
			t.Errorf("%s: lines start at %v in %v", align, xs, d.Width)
		}
	}
}

// tenPoints is a common graphic style of 10-point text.
const tenPoints = `<style:style style:name="ten" style:family="graphic"><style:text-properties fo:font-size="10pt"/></style:style>`

// TestShapeText_RunOn checks where a line of text longer than its shape is
// wide starts: at the left, the middle or the right of a shape that runs it
// on, along a line and level in a connector; and that a caption and a custom
// shape wrap it.
func TestShapeText_RunOn(t *testing.T) {
	fonts := testFonts(t)
	const own, ends = `svg:x="2in" svg:y="1in" svg:width="0.5in" svg:height="0.5in"`, `svg:x1="3in" svg:y1="3in" svg:x2="2in" svg:y2="3in"`
	for _, tt := range []struct {
		shape, align string
		// text is the alignment of the shape's own text style.
		text  string
		lines int
		// start is where on the sheet the first line starts, at least and at
		// the most, across and downward.
		start [4]float64
	}{
		{"rect " + own, "left", "", 1, [4]float64{144, 145, 72, 100}},
		{"rect " + own, "justify", "", 1, [4]float64{144, 145, 72, 100}},
		{"rect " + own, "justify", "center", 1, [4]float64{121, 123, 72, 100}},
		{"rect " + own, "justify", "right", 1, [4]float64{99, 101, 72, 100}},
		{"rect " + own, "left", "right", 1, [4]float64{144, 145, 72, 100}},
		{"ellipse " + own, "center", "", 1, [4]float64{121, 123, 72, 100}},
		{"rect " + own, "right", "", 1, [4]float64{99, 101, 72, 100}},
		{"line " + ends, "left", "", 1, [4]float64{215, 217, 200, 216}},
		{"connector " + ends, "left", "", 1, [4]float64{143, 145, 216, 240}},
		{"caption " + own, "left", "", 3, [4]float64{144, 145, 72, 100}},
		{"custom-shape " + own, "left", "", 3, [4]float64{144, 145, 72, 100}},
	} {
		name, _, _ := strings.Cut(tt.shape, " ")
		f := flat{
			auto: `<style:style style:name="gr" style:family="graphic" style:parent-style-name="ten"><style:graphic-properties draw:textarea-horizontal-align="` + tt.align + `"/></style:style>` +
				`<style:style style:name="T" style:family="paragraph"><style:paragraph-properties fo:text-align="` + tt.text + `"/></style:style>`,
			styles: tenPoints,
			body:   `<table:table table:name="S"><table:shapes><draw:` + tt.shape + ` draw:style-name="gr" draw:text-style-name="T"><text:p>aa bb cc</text:p></draw:` + name + `></table:shapes></table:table>`,
		}
		doc, warnings, err := Read(context.Background(), f.bytes(), fonts, office.Options{})
		if err != nil || len(warnings) > 0 {
			t.Fatalf("%s: warnings %v, error %v", tt.shape, warnings, err)
		}
		d := doc.Sheets[0].Drawings[0]
		baselines := map[float64]bool{}
		var x, y float64
		var walk func([]typeset.Fragment, typeset.Matrix)
		walk = func(frags []typeset.Fragment, m typeset.Matrix) {
			for _, fr := range frags {
				switch v := fr.(type) {
				case *typeset.Text:
					if len(baselines) == 0 {
						p := m.Apply(v.Origin)
						x, y = p.X, p.Y
					}
					baselines[v.Origin.Y] = true
				case *typeset.Group:
					walk(v.Content, v.Transform.Then(m))
				}
			}
		}
		walk(d.Picture.Vector(context.Background(), typeset.Rect{X: d.X, Y: d.Y, Width: d.Width, Height: d.Height}), typeset.Translate(0, 0))
		if len(baselines) != tt.lines || x < tt.start[0] || x > tt.start[1] || y < tt.start[2] || y > tt.start[3] {
			t.Errorf("%s %s: %d lines from %.1f, %.1f", tt.shape, tt.align, len(baselines), x, y)
		}
		if y > d.Y+d.Height || d.Text != "aa bb cc" {
			t.Errorf("%s: the drawing %.1f to %.1f does not hold its text %q", tt.shape, d.Y, d.Y+d.Height, d.Text)
		}
	}
}

// TestShapeText_Losses checks that a sheet reports the shapes and text boxes
// that their text does not fit by the lines it lays out, along the room those
// take: down a shape, across one of vertical text.
func TestShapeText_Losses(t *testing.T) {
	fonts := testFonts(t)
	const sized, scaled, shrink = "a shape sized to its text", "the text scaled to fit", `draw:fit-to-size="shrink-to-fit"`
	// The three words set three lines of ten points, and one of eighty.
	for _, tt := range []struct{ shape, size, prop, mode, warning string }{
		{"rect", `svg:width="36pt" svg:height="25pt"`, shrink, "", scaled},
		{"rect", `svg:width="36pt" svg:height="31pt"`, shrink, "", ""},
		{"rect", `svg:width="90pt" svg:height="11pt"`, shrink, "", ""},
		{"rect", `svg:width="25pt" svg:height="36pt"`, shrink, "tb-rl", ""},
		{"custom-shape", `svg:width="36pt" svg:height="50pt"`, "", "", ""},
		{"custom-shape", `svg:width="36pt" svg:height="70pt"`, "", "", sized},
		{"custom-shape", `svg:width="50pt" svg:height="36pt"`, "", "tb-rl", ""},
		{"custom-shape", `svg:width="70pt" svg:height="36pt"`, "", "tb-rl", sized},
		{"custom-shape", `svg:width="25pt" svg:height="36pt"`, "", "tb-rl", sized},
		{"frame", `svg:width="36pt" svg:height="25pt"`, "", "", sized},
		{"frame", `svg:width="36pt" svg:height="31pt"`, "", "", ""},
	} {
		text := `<text:p>aa bb cc</text:p>`
		if tt.shape == "frame" {
			text = `<draw:text-box>` + text + `</draw:text-box>`
		}
		mode := ""
		if tt.mode != "" {
			mode = `<style:paragraph-properties style:writing-mode="` + tt.mode + `"/>`
		}
		_, warnings, err := Read(context.Background(), flat{
			auto:   `<style:style style:name="gr" style:family="graphic" style:parent-style-name="ten"><style:graphic-properties ` + tt.prop + `/>` + mode + `</style:style>`,
			styles: tenPoints,
			body:   `<table:table table:name="S"><table:shapes><draw:` + tt.shape + ` svg:x="2in" svg:y="1in" ` + tt.size + ` draw:style-name="gr">` + text + `</draw:` + tt.shape + `></table:shapes></table:table>`,
		}.bytes(), fonts, office.Options{})
		if err != nil || len(warnings) > 1 || (len(warnings) == 1) != (tt.warning != "") || tt.warning != "" && !hasWarningAbout(warnings, warn.ContentUnsupported, tt.warning) {
			t.Errorf("%s %s %s %s: warnings %v, %v, want %q", tt.shape, tt.size, tt.prop, tt.mode, warnings, err, tt.warning)
		}
	}
}

// TestShapeText_LinePadding checks how far under and over an unstroked line the
// padding of its text puts it: the area runs from the bottom padding over the
// line to the top one under it.
func TestShapeText_LinePadding(t *testing.T) {
	fonts := testFonts(t)
	at := func(align, padding string) float64 {
		f := flat{
			auto: `<style:style style:name="gr" style:family="graphic"><style:graphic-properties draw:stroke="none" draw:textarea-vertical-align="` + align + `" ` + padding + `/><style:text-properties fo:font-size="10pt"/></style:style>`,
			body: `<table:table table:name="S"><table:shapes><draw:line draw:style-name="gr" svg:x1="1in" svg:y1="2in" svg:x2="3in" svg:y2="2in"><text:p>x</text:p></draw:line></table:shapes></table:table>`,
		}
		doc, _, err := Read(context.Background(), f.bytes(), fonts, office.Options{})
		if err != nil || len(doc.Sheets[0].Drawings) != 1 {
			t.Fatalf("%s: error %v", align, err)
		}
		d, y := doc.Sheets[0].Drawings[0], 0.0
		var walk func([]typeset.Fragment, typeset.Matrix)
		walk = func(frags []typeset.Fragment, m typeset.Matrix) {
			for _, fr := range frags {
				switch v := fr.(type) {
				case *typeset.Text:
					y = m.Apply(v.Origin).Y
				case *typeset.Group:
					walk(v.Content, v.Transform.Then(m))
				}
			}
		}
		walk(d.Picture.Vector(context.Background(), typeset.Rect{X: d.X, Y: d.Y, Width: d.Width, Height: d.Height}), typeset.Identity)
		return y
	}
	const above, below = `fo:padding-bottom="7pt"`, `fo:padding-top="9pt"`
	for _, tt := range []struct {
		align, padding string
		want           float64
	}{
		{"top", below, 0}, {"top", above, -7}, {"bottom", below, 9}, {"bottom", above, 0}, {"middle", above + " " + below, 1},
	} {
		if got := at(tt.align, tt.padding) - at(tt.align, ""); math.Abs(got-tt.want) > 0.01 {
			t.Errorf("%s %s: moved by %.2f, want %.2f", tt.align, tt.padding, got, tt.want)
		}
	}
}

// TestShapeText_Vertical checks where the first line of turned text starts and
// which way it runs, and that its Chinese characters stand upright.
func TestShapeText_Vertical(t *testing.T) {
	fonts := testFonts(t)
	const shape = `svg:x="2in" svg:y="1in" svg:width="1in" svg:height="2in"`
	const down = `<style:paragraph-properties style:writing-mode="tb-rl"/>`
	for _, tt := range []struct {
		name, props, para string
		// at is where on the sheet the first line starts, and dir the way it
		// runs.
		at, dir typeset.Point
	}{
		{"rect", "", down, typeset.Point{X: 208, Y: 72}, typeset.Point{Y: 1}},
		{"rect", `draw:textarea-horizontal-align="left" draw:textarea-vertical-align="bottom" fo:padding-bottom="10pt"`, down, typeset.Point{X: 146, Y: 186}, typeset.Point{Y: 1}},
		{"rect", `draw:textarea-horizontal-align="center" draw:textarea-vertical-align="middle"`, down, typeset.Point{X: 177, Y: 134}, typeset.Point{Y: 1}},
		{"rect", `loext:writing-mode="bt-lr"`, "", typeset.Point{X: 144, Y: 80}, typeset.Point{X: 1}},
		{"custom-shape", `loext:writing-mode="bt-lr" draw:textarea-horizontal-align="left"`, "", typeset.Point{X: 152, Y: 216}, typeset.Point{Y: -1}},
		{"custom-shape", `style:writing-mode="tb-rl90" draw:textarea-horizontal-align="left"`, "", typeset.Point{X: 208, Y: 72}, typeset.Point{Y: 1}},
		{"custom-shape", `loext:writing-mode="bt-lr" draw:textarea-horizontal-align="left"`, `<style:paragraph-properties style:writing-mode="lr-tb"/>`, typeset.Point{X: 144, Y: 80}, typeset.Point{X: 1}},
	} {
		f := flat{
			auto:   `<style:style style:name="gr" style:family="graphic" style:parent-style-name="ten"><style:graphic-properties ` + tt.props + `/>` + tt.para + `</style:style>`,
			styles: tenPoints,
			body:   `<table:table table:name="S"><table:shapes><draw:` + tt.name + ` draw:style-name="gr" ` + shape + `><text:p>ab</text:p></draw:` + tt.name + `></table:shapes></table:table>`,
		}
		doc, _, err := Read(context.Background(), f.bytes(), fonts, office.Options{})
		if err != nil {
			t.Fatal(err)
		}
		d := doc.Sheets[0].Drawings[0]
		var at, dir typeset.Point
		var walk func([]typeset.Fragment, typeset.Matrix)
		walk = func(frags []typeset.Fragment, m typeset.Matrix) {
			for _, fr := range frags {
				switch v := fr.(type) {
				case *typeset.Text:
					at = m.Apply(v.Origin)
					end := m.Apply(typeset.Point{X: v.Origin.X + 1, Y: v.Origin.Y})
					dir = typeset.Point{X: end.X - at.X, Y: end.Y - at.Y}
				case *typeset.Group:
					walk(v.Content, v.Transform.Then(m))
				}
			}
		}
		walk(d.Picture.Vector(context.Background(), typeset.Rect{X: d.X, Y: d.Y, Width: d.Width, Height: d.Height}), typeset.Translate(0, 0))
		near := func(a, b typeset.Point) bool { return math.Abs(a.X-b.X) < 0.01 && math.Abs(a.Y-b.Y) < 0.01 }
		if !near(at, tt.at) || !near(dir, tt.dir) {
			t.Errorf("%s %s: a line from %v along %v, want %v along %v", tt.name, tt.props, at, dir, tt.at, tt.dir)
		}
	}
}

// TestShapeText_Automatic checks that text without a color prints white in a
// shape or a text box of a dark fill, and black in one of a light fill or none,
// and that the text properties of the shape's own style set nothing.
func TestShapeText_Automatic(t *testing.T) {
	fonts := testFonts(t)
	const rect, box = `<draw:rect %s><text:p>x</text:p></draw:rect>`, `<draw:frame %s><draw:text-box><text:p>x</text:p></draw:text-box></draw:frame>`
	for _, tt := range []struct {
		name, shape, fill, text string
		want                    typeset.Color
	}{
		{"dark", rect, `draw:fill-color="#202020"`, "", typeset.Color{R: 1, G: 1, B: 1, A: 1}},
		{"light", rect, `draw:fill-color="#ffff00"`, "", typeset.Color{A: 1}},
		{"default", rect, "", "", typeset.Color{A: 1}},
		{"stated", rect, `draw:fill-color="#202020"`, `fo:color="#000000"`, typeset.Color{A: 1}},
		{"stated automatic", rect, `draw:fill-color="#202020"`, `fo:color="#ff0000" style:use-window-font-color="true"`, typeset.Color{R: 1, G: 1, B: 1, A: 1}},
		{"box", box, `draw:fill="solid" draw:fill-color="#202020"`, "", typeset.Color{R: 1, G: 1, B: 1, A: 1}},
		{"box without a fill", box, `draw:fill-color="#202020"`, "", typeset.Color{A: 1}},
	} {
		f := flat{
			auto:   `<style:style style:name="gr" style:family="graphic" style:parent-style-name="named"><style:graphic-properties ` + tt.fill + `/><style:text-properties fo:color="#0000ff" fo:font-size="30pt"/></style:style>`,
			styles: `<style:style style:name="named" style:family="graphic"><style:text-properties ` + tt.text + `/></style:style>`,
			body:   `<table:table table:name="S"><table:shapes>` + fmt.Sprintf(tt.shape, `draw:style-name="gr" svg:width="4in" svg:height="1in"`) + `</table:shapes></table:table>`,
		}
		doc, _, err := Read(context.Background(), f.bytes(), fonts, office.Options{})
		if err != nil {
			t.Fatal(err)
		}
		d := doc.Sheets[0].Drawings[0]
		var got []typeset.Color
		eachText(d.Picture.Vector(context.Background(), typeset.Rect{Width: d.Width, Height: d.Height}), func(tx *typeset.Text) { got = append(got, tx.Color) })
		if len(got) != 1 || got[0] != tt.want {
			t.Errorf("%s: text in %v, want %v", tt.name, got, tt.want)
		}
	}
}

// eachText calls f with every glyph run of frags, in order.
func eachText(frags []typeset.Fragment, f func(*typeset.Text)) {
	for _, fr := range frags {
		switch v := fr.(type) {
		case *typeset.Text:
			f(v)
		case *typeset.Group:
			eachText(v.Content, f)
		}
	}
}
