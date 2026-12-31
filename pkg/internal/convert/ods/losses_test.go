package ods

import (
	"bytes"
	"context"
	"encoding/xml"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// framed returns a sheet whose cell A1 holds a frame of the content inner,
// an inch wide and half as high, in the style gr.
func framed(props, inner string) []byte {
	return flat{
		auto: `<style:style style:name="gr" style:family="graphic"><style:graphic-properties ` + props + `/></style:style>`,
		body: table("S", `<table:table-row><table:table-cell><draw:frame draw:style-name="gr" svg:width="1in" svg:height="0.5in">`+inner+`</draw:frame></table:table-cell></table:table-row>`),
	}.bytes()
}

// TestRead_FramesLostAreWarnedOf checks that a frame drawn as the
// replacement picture of what it holds, or not drawn, is warned of.
func TestRead_FramesLostAreWarnedOf(t *testing.T) {
	const image = `<draw:image xlink:href="Pictures/none.png"/>`
	for _, tc := range []struct {
		name, inner string
		effect      warn.Effect
		want        string
	}{
		{"object", `<draw:object xlink:href="./Object 1"/>` + image, warn.Approximated, "embedded objects other than charts are drawn as their replacement picture"},
		{"object alone", `<draw:object xlink:href="./Object 1"/>`, warn.Omitted, "an embedded object without a picture of it is left out"},
		{"OLE object", `<draw:object-ole/>` + image, warn.Approximated, "embedded OLE objects are drawn as their replacement picture"},
		{"video", `<draw:plugin/>` + image, warn.Approximated, "audio and video are drawn as their replacement picture"},
		{"video alone", `<draw:plugin/>`, warn.Omitted, "audio and video without a replacement picture are not drawn"},
		{"floating frame", `<draw:floating-frame/>`, warn.Omitted, "a floating-frame in a frame is not drawn"},
		{"text over a picture", `<draw:image xlink:href="Pictures/none.png"><text:p>Over</text:p></draw:image>`, warn.Omitted, "the text over a picture is not drawn"},
	} {
		_, w := read(t, framed("", tc.inner))
		found := false
		for _, x := range w {
			found = found || x.Code == warn.ContentUnsupported && x.Effect == tc.effect && x.Message == tc.want
		}
		if !found {
			t.Errorf("%s: warnings %+v, want %q", tc.name, w, tc.want)
		}
	}
}

// TestRead_ShadowsAreWarnedOf checks that the shadow a style gives a drawing
// is warned of, and one it hides is not.
func TestRead_ShadowsAreWarnedOf(t *testing.T) {
	for shadow, want := range map[string]bool{"visible": true, "hidden": false} {
		_, w := read(t, framed(`draw:shadow="`+shadow+`"`, `<draw:text-box><text:p>Text</text:p></draw:text-box>`))
		if got := hasWarningAbout(w, warn.ContentUnsupported, "shadows"); got != want {
			t.Errorf("%s: warnings %+v, want one for the shadow: %v", shadow, w, want)
		}
	}
}

// TestRead_NoteInLists checks that a note holds the paragraphs of its lists.
func TestRead_NoteInLists(t *testing.T) {
	doc, _ := read(t, flat{body: table("S", `<table:table-row><table:table-cell><office:annotation><text:p>To do</text:p><text:list><text:list-item><text:p>One</text:p></text:list-item><text:list-item><text:p>Two</text:p></text:list-item></text:list></office:annotation></table:table-cell></table:table-row>`)}.bytes())
	if n := doc.Sheets[0].Notes; len(n) != 1 || n[0].Text != "To do\nOne\nTwo" {
		t.Errorf("notes %+v, want the three paragraphs", n)
	}
}

// TestRead_ShapeTextInLists checks that a text box shows the paragraphs of
// its lists and its headings, in order.
func TestRead_ShapeTextInLists(t *testing.T) {
	fonts := testFonts(t)
	data := framed("", `<draw:text-box><text:h>Plan</text:h><text:list><text:list-item><text:p>One</text:p><text:list><text:list-item><text:p>Two</text:p></text:list-item></text:list></text:list-item></text:list><text:p>End</text:p></draw:text-box>`)
	doc, w, err := Read(context.Background(), data, fonts, office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if ds := doc.Sheets[0].Drawings; len(ds) != 1 || strings.Join(strings.Fields(ds[0].Text), " ") != "Plan One Two End" {
		t.Fatalf("drawings %+v, want the text of the four paragraphs", ds)
	}
	if !hasWarningAbout(w, warn.ContentUnsupported, "bullets and numbers") {
		t.Errorf("warnings %+v, want one for the bullets", w)
	}
}

// TestRead_PictureStyle checks that a picture is cut to its fo:clip and
// mirrored as its graphic style says.
func TestRead_PictureStyle(t *testing.T) {
	pkg, err := odf.Open(context.Background(), framed(`fo:clip="rect(0in, 0.25in, 0in, 0.25in)" style:mirror="horizontal"`, ""), odf.Options{})
	if err != nil {
		t.Fatal(err)
	}
	r := newReader(context.Background(), pkg, nil)
	el := odf.Section(pkg.Content, "body").Child(odf.NSOffice, "spreadsheet")
	for _, k := range []string{"table", "table-row", "table-cell"} {
		el = el.Child(odf.NSTable, k)
	}
	el = el.Child(odf.NSDraw, "frame")
	pic := &layout.Picture{Width: 72, Height: 36, Source: &typeset.ImageSource{}}
	got := r.styledPicture(el, pic)
	if !near(got.Width, 36) || !near(got.Height, 36) {
		t.Fatalf("picture %v by %v points, want the half left by the clip", got.Width, got.Height)
	}
	frags := got.Vector(t.Context(), typeset.Rect{X: 10, Y: 20, Width: 72, Height: 36})
	mirror, ok := frags[0].(*typeset.Group)
	if !ok || mirror.Transform.A != -1 || !near(mirror.Transform.E, 92) {
		t.Fatalf("fragment %+v, want a group mirrored about the box's middle", frags[0])
	}
	clip, ok := mirror.Content[0].(*typeset.Group)
	if !ok || clip.Clip == nil {
		t.Fatalf("fragment %+v, want a clipped group", mirror.Content[0])
	}
	if im, ok := clip.Content[0].(*typeset.Image); !ok || !near(im.Rect.X, -26) || !near(im.Rect.Width, 144) {
		t.Errorf("image %+v, want the whole picture twice as wide, a quarter of it left of the box", clip.Content[0])
	}
	if same := r.styledPicture(&odf.Element{}, pic); same != pic {
		t.Errorf("a picture without a style is redrawn")
	}
}

// TestRead_CellsPastTheSheet checks that text past the last column of a sheet
// is warned of, and empty cells there are not.
func TestRead_CellsPastTheSheet(t *testing.T) {
	row := func(last string) []byte {
		return flat{body: table("S", `<table:table-row><table:table-cell table:number-columns-repeated="16384"/>`+last+`</table:table-row>`)}.bytes()
	}
	if _, w := read(t, row(`<table:table-cell office:value-type="string"><text:p>lost</text:p></table:table-cell>`)); !hasWarningAbout(w, warn.ContentUnsupported, "column XFD") {
		t.Errorf("warnings %+v, want one for the cell past the last column", w)
	}
	if _, w := read(t, row(`<table:table-cell/>`)); len(w) != 0 {
		t.Errorf("warnings %+v for an empty cell, want none", w)
	}
	rows := func(last string) []byte {
		return flat{body: table("S", `<table:table-row table:number-rows-repeated="1048576"><table:table-cell/></table:table-row><table:table-row><table:table-cell>`+last+`</table:table-cell></table:table-row>`)}.bytes()
	}
	if _, w := read(t, rows(`<text:p>lost</text:p>`)); !hasWarningAbout(w, warn.ContentUnsupported, "past row 1048576") {
		t.Errorf("warnings %+v, want one for the row past the last", w)
	}
}

// TestRead_NamesOfFormulas checks that the names of a document and of a
// table are given to the formulas, and that one relative to a cell other than
// A1 is not.
func TestRead_NamesOfFormulas(t *testing.T) {
	doc, w := read(t, flat{body: `<table:table table:name="S"><table:table-row><table:table-cell/></table:table-row>` +
		`<table:named-expressions><table:named-expression table:name="Twice" table:base-cell-address="$S.$C$3" table:expression="of:=[$S.$A$1]*2"/></table:named-expressions></table:table>` +
		`<table:named-expressions><table:named-range table:name="Rates" table:base-cell-address="$S.$A$1" table:cell-range-address="$S.$B$1:.$B$3"/>` +
		`<table:named-expression table:name="Left" table:base-cell-address="$S.$C$3" table:expression="of:=[.B3]"/></table:named-expressions>`}.bytes())
	want := []sheet.DefinedName{{Name: "Twice", Sheet: 0, Formula: "=[$S.$A$1]*2"}, {Name: "Rates", Sheet: -1, Formula: "[$S.$B$1:.$B$3]"}}
	if len(doc.Names) != 2 || doc.Names[0] != want[0] || doc.Names[1] != want[1] {
		t.Errorf("names %+v, want %+v", doc.Names, want)
	}
	if !hasWarningAbout(w, warn.ContentUnsupported, "relative to another cell") {
		t.Errorf("warnings %+v, want one for the name read from C3", w)
	}
}

// TestConvert_FormulaOverANamedRange checks that a cell whose formula reads
// a named range prints the result of the cells as they are.
func TestConvert_FormulaOverANamedRange(t *testing.T) {
	texts := pageTexts(t, flat{body: table("S", `<table:table-row><table:table-cell office:value-type="float" office:value="3"><text:p>3</text:p></table:table-cell>`+
		`<table:table-cell table:formula="of:=SUM(Rates)*2" office:value-type="float" office:value="1"><text:p>1</text:p></table:table-cell></table:table-row>`) +
		`<table:named-expressions><table:named-range table:name="Rates" table:base-cell-address="$S.$A$1" table:cell-range-address="$S.$A$1"/></table:named-expressions>`}.bytes())
	if !strings.Contains(texts, "6") {
		t.Errorf("page text %q, want the 6 the formula computes", texts)
	}
}

// TestShapeText_NotLaidOut checks that a paragraph no font lays out is
// reported, and one that lays out is not.
func TestShapeText_NotLaidOut(t *testing.T) {
	fonts := testFonts(t)
	st := &shapeText{late: &lateText{}, paras: []shapePara{{size: 10, runs: []text.Run{{Text: "Hello", Style: text.Style{Size: 10, Families: []string{"Ahem"}, Color: typeset.Color{A: 1}}}}}}}
	if out := st.draw(t.Context(), fonts, typeset.Rect{Width: 100, Height: 20}, wholeDrawing()); len(out) != 1 || len(st.late.warnings()) != 0 {
		t.Errorf("%d fragments, warnings %v, want one run and no warning", len(out), st.late.warnings())
	}
	st.paras = []shapePara{{size: -1}}
	st.draw(t.Context(), fonts, typeset.Rect{Width: 100, Height: 20}, wholeDrawing())
	if w := st.late.warnings(); len(w) != 1 || w[0].Code != warn.TextNotLaidOut {
		t.Errorf("warnings %v, want one for the text not laid out", w)
	}
}

// testFonts returns an index of the font committed for the layout tests.
func testFonts(t *testing.T) *text.Fonts {
	t.Helper()
	fonts, err := text.NewFonts(context.Background(), nil, []string{filepath.Join("..", "..", "layout", "testdata")})
	if err != nil {
		t.Fatal(err)
	}
	return fonts
}

// pageTexts converts data and returns the text of its pages.
func pageTexts(t *testing.T, data []byte) string {
	t.Helper()
	out, err := Convert(context.Background(), bytes.NewReader(data), testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Text:
				for i := range v.Glyphs {
					b.WriteString(v.GlyphText(i))
				}
				b.WriteByte(' ')
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	for _, p := range out.Pages {
		walk(p.Content)
	}
	return b.String()
}

// TestRead_PictureKeepsItsColors checks that a picture whose style changes its
// colors and that does not decode is warned of.
func TestRead_PictureKeepsItsColors(t *testing.T) {
	pkg, err := odf.Open(context.Background(), framed(`draw:color-mode="greyscale"`, ""), odf.Options{})
	if err != nil {
		t.Fatal(err)
	}
	r := newReader(context.Background(), pkg, nil)
	el := &odf.Element{Attr: []xml.Attr{{Name: xml.Name{Space: odf.NSDraw, Local: "style-name"}, Value: "gr"}}}
	r.styledPicture(el, &layout.Picture{Width: 2, Height: 2, Source: &typeset.ImageSource{Width: 2, Height: 2, JPEG: []byte("no picture")}})
	if !hasWarning(r.warnings, warn.PictureUnreadable) {
		t.Errorf("warnings %+v, want one for the picture", r.warnings)
	}
}
