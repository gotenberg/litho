package pdf

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_SlidesOfSeveralSizes checks the pages of a presentation whose
// slides are of three sizes: each slide on a page of its own, the notes and
// handout pages of the size their masters name, every page of the paper asked
// for, turned to each slide when asked, and one page of the first slide's size
// for a show of no slide.
func TestConvert_SlidesOfSeveralSizes(t *testing.T) {
	t.Parallel()
	mm := func(v float64) float64 { return v * 72 / 25.4 }
	source := func(hidden bool) string {
		style := ""
		if hidden {
			style = ` draw:style-name="hidden"`
		}
		var layouts, masters, pages strings.Builder
		for i, s := range [][2]string{{"28cm", "15.75cm"}, {"14.8cm", "21cm"}, {"30cm", "10cm"}} {
			layouts.WriteString(pageLayout(fmt.Sprint("PM", i), s[0], s[1], ""))
			fmt.Fprintf(&masters, `<style:master-page style:name="M%d" style:page-layout-name="PM%d"><presentation:notes style:page-layout-name="PN"><draw:page-thumbnail presentation:class="page" svg:x="3cm" svg:y="2cm" svg:width="15cm" svg:height="11cm"/></presentation:notes></style:master-page>`, i, i)
			fmt.Fprintf(&pages, `<draw:page draw:name="S%d" draw:master-page-name="M%d"%s><draw:frame svg:x="1cm" svg:y="1cm" svg:width="8cm" svg:height="3cm"><draw:text-box><text:p>S%d</text:p></draw:text-box></draw:frame></draw:page>`, i, i, style, i)
		}
		return flatODF("presentation",
			layouts.String()+pageLayout("PN", "21cm", "29.7cm", "")+
				`<style:style style:name="hidden" style:family="drawing-page"><style:drawing-page-properties presentation:visibility="hidden"/></style:style>`,
			`<style:handout-master style:page-layout-name="PN"/>`+masters.String(),
			`<office:presentation>`+pages.String()+`</office:presentation>`)
	}
	a, b, c := [2]float64{mm(280), mm(157.5)}, [2]float64{mm(148), mm(210)}, [2]float64{mm(300), mm(100)}
	a4, turned := [2]float64{a4W, a4H}, [2]float64{a4H, a4W}
	letter := [2]float64{612, 792}
	fonts := WithConvertFontDirs(convertFontDir(t))
	for _, tc := range []struct {
		name   string
		hidden bool
		opts   []PresentationOption
		want   [][2]float64
	}{
		{name: "slides", want: [][2]float64{a, b, c}},
		{name: "no slide", hidden: true, want: [][2]float64{a}},
		{name: "notes after the slides", opts: []PresentationOption{WithNotes(models.NotesAfterSlides)}, want: [][2]float64{a, b, c, a4, a4, a4}},
		{name: "notes alone", opts: []PresentationOption{WithNotes(models.NotesOnly)}, want: [][2]float64{a4, a4, a4}},
		{name: "handouts", opts: []PresentationOption{WithHandouts(2)}, want: [][2]float64{a4, a4}},
		{name: "handouts turned", opts: []PresentationOption{WithHandouts(6), WithOrientation(models.OrientationLandscape)}, want: [][2]float64{turned}},
		{name: "paper", opts: []PresentationOption{WithPaper(models.PaperLetter)}, want: [][2]float64{letter, letter, letter}},
		{name: "paper turned to each slide", opts: []PresentationOption{WithPaper(models.PaperA4), WithOrientation(models.OrientationPerPage)}, want: [][2]float64{turned, a4, turned}},
		{name: "portrait", opts: []PresentationOption{WithOrientation(models.OrientationPortrait)}, want: [][2]float64{{a[1], a[0]}, b, {c[1], c[0]}}},
	} {
		ctx := context.Background()
		var out bytes.Buffer
		if _, err := FromODP(strings.NewReader(source(tc.hidden)), append(tc.opts, fonts)...).WriteTo(ctx, &out); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		r, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		n, err := r.PageCount(ctx)
		if err != nil || n != len(tc.want) {
			t.Errorf("%s: %d pages, %v; want %d", tc.name, n, err, len(tc.want))
			n = 0
		}
		for i := range n {
			p, err := r.Page(ctx, i+1)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			checkSizes(t, fmt.Sprintf("%s: page %d", tc.name, i+1), [][2]float64{{p.Width, p.Height}}, 1, tc.want[i][0], tc.want[i][1])
		}
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	}
}
