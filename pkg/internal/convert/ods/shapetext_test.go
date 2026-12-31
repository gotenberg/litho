package ods

import (
	"context"
	"fmt"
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

// TestShapeText_Automatic checks that text without a color prints white in a
// shape or a text box of a dark fill, and black in one of a light fill or none.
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
			auto: `<style:style style:name="gr" style:family="graphic"><style:graphic-properties ` + tt.fill + `/><style:text-properties ` + tt.text + `/></style:style>`,
			body: `<table:table table:name="S"><table:shapes>` + fmt.Sprintf(tt.shape, `draw:style-name="gr" svg:width="4in" svg:height="1in"`) + `</table:shapes></table:table>`,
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
