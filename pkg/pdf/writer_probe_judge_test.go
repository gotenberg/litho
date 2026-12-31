package pdf

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// textPagesPDF is a document of one Letter page per content, drawing it in
// Helvetica, or in Courier as F2.
func textPagesPDF(contents ...string) []byte {
	const fixed = 4
	kids := make([]string, len(contents))
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Courier >>",
	}
	for i, c := range contents {
		kids[i] = fmt.Sprintf("%d 0 R", fixed+1+2*i)
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R "+
				"/Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> >>", fixed+2+2*i),
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(c), c))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids))
	return buildPDF(objs)
}

// TestIntegritySnapJudge_ReadsThePagesOfWhiteTextAgain judges a sample of a
// document with one page of white text: the result is the sample a judged
// probe takes of every page, and the counts of the pages without white text
// are the ones the first sample holds, not read again.
func TestIntegritySnapJudge_ReadsThePagesOfWhiteTextAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := openLimited(t, textPagesPDF(
		"BT /F1 12 Tf 72 700 Td (black) Tj ET\n",
		"0 0 0.5 rg 50 690 400 30 re f\nBT 1 g /F1 14 Tf 60 700 Td (HEADING) Tj ET\nBT 1 g /F1 12 Tf 60 600 Td (GHOSTED) Tj ET\n",
		"/Artifact BMC BT /F1 12 Tf 72 700 Td (rule) Tj ET EMC\nBT /F1 12 Tf 72 500 Td (more) Tj ET\n",
	), models.Limits{})
	unjudged, err := probeIntegrityText(ctx, r, probeMode{tree: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := []bool{false, true, false}; !reflect.DeepEqual(unjudged.pageUnjudged, want) {
		t.Fatalf("pages of white text %v, want %v", unjudged.pageUnjudged, want)
	}
	want, err := probeIntegrityText(ctx, r, probeMode{tree: true, judged: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := unjudged.judge(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("judged sample %+v, a judged probe gives %+v", got, want)
	}

	// A count no reading gives tells a page read again from one kept.
	const mark = 1000
	for i := range unjudged.pageText {
		unjudged.pageText[i] = mark
	}
	got, err = unjudged.judge(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{mark, len("HEADING"), mark}; !reflect.DeepEqual(got.pageText, want) {
		t.Errorf("pages count %v characters judged, want %v: only the page of white text is read again", got.pageText, want)
	}
}
