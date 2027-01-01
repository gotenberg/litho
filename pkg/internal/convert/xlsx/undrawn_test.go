package xlsx

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestRead_GradientStopsAreWarnedOf checks that a shape whose gradient holds
// more stops than are drawn is warned of.
func TestRead_GradientStopsAreWarnedOf(t *testing.T) {
	t.Parallel()
	var gs strings.Builder
	for i := range 1500 {
		gs.WriteString(`<a:gs pos="` + strconv.Itoa(i*66) + `"><a:srgbClr val="` + []string{"FF0000", "00FF00"}[i%2] + `"/></a:gs>`)
	}
	files := partFiles(t)
	files["xl/drawings/drawing1.xml"] = `<xdr:wsDr ` + drawingNS + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="127000" cy="127000"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="3" name="G"/></xdr:nvSpPr>` +
		`<xdr:spPr><a:prstGeom prst="rect"/><a:gradFill><a:gsLst>` + gs.String() + `</a:gsLst></a:gradFill></xdr:spPr></xdr:sp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`
	_, warnings := readBytes(t, zipFiles(t, files))
	if !hasWarning(warnings, "a gradient of more than 1024 stops") {
		t.Errorf("warnings %v, want one for the stops left out", warnings)
	}
}

// TestRead_GroupMembersLost checks that the members of a group that draw
// nothing are warned of: ink, and a member of no place.
func TestRead_GroupMembersLost(t *testing.T) {
	t.Parallel()
	files := partFiles(t)
	files["xl/drawings/drawing1.xml"] = `<xdr:wsDr ` + drawingNS + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="127000" cy="127000"/><xdr:grpSp><xdr:nvGrpSpPr><xdr:cNvPr id="9" name="G"/></xdr:nvGrpSpPr>` +
		`<xdr:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="254000" cy="127000"/></a:xfrm></xdr:grpSpPr><xdr:contentPart r:id="rIdInk"/>` +
		`<xdr:sp><xdr:nvSpPr><xdr:cNvPr id="3" name="A"/></xdr:nvSpPr><xdr:spPr><a:prstGeom prst="rect"/></xdr:spPr></xdr:sp></xdr:grpSp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`
	_, warnings := readBytes(t, zipFiles(t, files))
	for _, want := range []string{"ink drawn on a sheet is left out", "gives it no place in the group"} {
		if !hasWarning(warnings, want) {
			t.Errorf("warnings %v, want %q", warnings, want)
		}
	}
}

// TestShapeText_NotLaidOut checks that a drawing's text the fonts cannot
// lay out is warned of once.
func TestShapeText_NotLaidOut(t *testing.T) {
	t.Parallel()
	files := partFiles(t)
	files["xl/drawings/drawing1.xml"] = `<xdr:wsDr ` + drawingNS + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="127000" cy="127000"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="3" name="T"/></xdr:nvSpPr>` +
		`<xdr:spPr><a:prstGeom prst="rect"/></xdr:spPr><xdr:txBody><a:bodyPr/><a:p><a:r><a:rPr sz="1100"/><a:t>Hello</a:t></a:r></a:p></xdr:txBody></xdr:sp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`
	ctx, late := withLateWarnings(context.Background())
	_, _, err := load(ctx, bytes.NewReader(zipFiles(t, files)), testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := late.take(); len(got) != 0 {
		t.Fatalf("warnings %v for text that lays out", got)
	}
	st := &shapeText{paras: []shapePara{{size: -1}}}
	st.layout(ctx, testFonts(t), typeset.Rect{Width: 100, Height: 100}, [4]float64{}, sheet.EveryLine)
	if got := late.take(); len(got) != 1 || got[0].Code != warn.TextNotLaidOut {
		t.Errorf("warnings %v, want one for the text not laid out", got)
	}
}

// TestNotes_BoxDrawsTheRunsStyle checks that the box of a note draws a run
// in its italics and its color, and that an underline is warned of.
func TestNotes_BoxDrawsTheRunsStyle(t *testing.T) {
	t.Parallel()
	files := mustUnzip(t, noteWorkbook(t, "asDisplayed"))
	files["xl/comments1.xml"] = strings.Replace(files["xl/comments1.xml"], `<b/><sz val="9"/>`, `<i/><u/><color rgb="FFFF0000"/><sz val="9"/>`, 1)
	doc, warnings := readBytes(t, zipFiles(t, files))
	red := false
	for _, f := range doc.Sheets[0].Drawings[1].Picture.Vector(t.Context(), typeset.Rect{Width: 140, Height: 50}) {
		if tx, ok := f.(*typeset.Text); ok && tx.Color == (typeset.Color{R: 1, A: 1}) {
			red = true
		}
	}
	if !red || !hasWarning(warnings, "of a note's box are not drawn") {
		t.Errorf("red run %v, warnings %v, want the run's color and one warning", red, warnings)
	}
}

// TestControls_ItemOfAnotherSheet checks that a drop-down whose list lies on
// another sheet is warned of: its selected item is not read there.
func TestControls_ItemOfAnotherSheet(t *testing.T) {
	t.Parallel()
	vml := `<v:shape><x:ClientData ObjectType="Drop"><x:Anchor>1, 0, 2, 0, 3, 0, 4, 0</x:Anchor><x:FmlaRange>Lists!$A$1:$A$2</x:FmlaRange><x:Sel>2</x:Sel></x:ClientData></v:shape>`
	_, warnings := readBytes(t, zipFiles(t, controlFiles(vml)))
	if !hasWarning(warnings, "the selected item of a drop-down is left out") {
		t.Errorf("warnings %v, want one for the item", warnings)
	}
	_, warnings = readBytes(t, zipFiles(t, controlFiles(strings.Replace(vml, "Lists!", "", 1))))
	if len(warnings) != 0 {
		t.Errorf("warnings %v for a list of the sheet, want none", warnings)
	}
}

// TestControl_ScrollPlace checks where the thumb of a scroll bar stands, at
// the start for a range or a value that is no finite number.
func TestControl_ScrollPlace(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		lo, hi, v string
		want      float64
	}{{"0", "10", "5", 0.5}, {"0", "10", "50", 1}, {"-Inf", "Inf", "5", 0}, {"0", "10", "NaN", 0}} {
		cd, err := ooxml.Parse(t.Context(), []byte(`<x:ClientData xmlns:x="`+nsExcelVML+`"><x:Min>`+tc.lo+`</x:Min><x:Max>`+tc.hi+`</x:Max><x:Val>`+tc.v+`</x:Val></x:ClientData>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		w := &sheetReader{r: &reader{ctx: t.Context()}, sh: &sheet.Sheet{}}
		if c := w.control(ctrlScroll, &ooxml.Element{}, cd); c.pos != tc.want {
			t.Errorf("%s to %s at %s: %v, want %v", tc.lo, tc.hi, tc.v, c.pos, tc.want)
		}
	}
}
