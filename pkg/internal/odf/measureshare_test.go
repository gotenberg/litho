package odf

import (
	"context"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestMeasureString_CollapsesWhiteSpace checks that a line break in the
// file between the elements of a dimension line's paragraph is a space, none
// at the paragraph's start: laid out as written it breaks the value off the
// line.
func TestMeasureString_CollapsesWhiteSpace(t *testing.T) {
	el, p := measureOf(t, "<draw:measure svg:x1=\"0in\"><text:p>\n  <text:measure text:kind=\"value\">1</text:measure>\n\tabout\n</text:p></draw:measure>", ``)
	if got := measureString(nil, el, p, CalcMeasure, "25.4"); got != "25.4 about " {
		t.Errorf("text %q, want %q", got, "25.4 about ")
	}
}

// TestLayMeasure_BoundsHoldTheMarkersPointsAlone checks that a marker whose
// view box starts away from the origin does not widen the box of the
// dimension line it ends: a path operation carries three points, whatever
// it reads of them.
func TestLayMeasure_BoundsHoldTheMarkersPointsAlone(t *testing.T) {
	const line = `<draw:measure svg:x1="1in" svg:y1="1in" svg:x2="5in" svg:y2="1in"/>`
	bounds := func(d string) typeset.Rect {
		el, p := measureOf(t, line, `draw:marker-start="A" draw:marker-start-width="0.2in"`)
		got, ok := LayMeasure(context.Background(), el, p, &DrawStyles{Markers: map[string]*Marker{"A": {D: d}}}, CalcMeasure, MeasureText{}, nil)
		if !ok {
			t.Fatal("no dimension line")
		}
		return got.Bounds
	}
	near := bounds("M10 0L0 30h20z")
	if far := bounds("M1010 1000L1000 1030h20z"); math.Abs(far.X-near.X)+math.Abs(far.Y-near.Y)+math.Abs(far.Width-near.Width)+math.Abs(far.Height-near.Height) > 1e-9 {
		t.Errorf("box %v, want the %v of the same marker at the origin", far, near)
	}
}

// TestDataStyles_ElapsedMinutesAndDenominators checks the codes of a time
// style that counts minutes past the hour and of fractions of a denominator
// of three digits.
func TestDataStyles_ElapsedMinutesAndDenominators(t *testing.T) {
	const minutes = `<number:minutes number:style="long"/><number:text>:</number:text><number:seconds number:style="long"/>`
	doc := `<office:document ` + ns + ` xmlns:number="urn:oasis:names:tc:opendocument:xmlns:datastyle:1.0"><office:styles>` +
		`<number:time-style style:name="T1" number:truncate-on-overflow="false">` + minutes + `</number:time-style>` +
		`<number:time-style style:name="T2">` + minutes + `</number:time-style>` +
		`<number:time-style style:name="T3" number:truncate-on-overflow="false"><number:seconds/></number:time-style>` +
		`<number:number-style style:name="F1"><number:fraction number:min-integer-digits="1" number:min-numerator-digits="2" number:denominator-value="100"/></number:number-style>` +
		`<number:number-style style:name="F2"><number:fraction number:min-integer-digits="1" number:min-numerator-digits="1" number:max-denominator-value="999"/></number:number-style>` +
		`</office:styles></office:document>`
	p, err := Open(context.Background(), []byte(doc), Options{})
	if err != nil {
		t.Fatal(err)
	}
	ds := NewDataStyles(p)
	for name, want := range map[string]string{"T1": "[mm]:ss", "T2": "mm:ss", "T3": "[s]", "F1": "0 ??/100", "F2": "0 ?/???"} {
		if got := ds.Code(ScopeContent, name); got != want {
			t.Errorf("%s = %s, want %s", name, got, want)
		}
	}
}
