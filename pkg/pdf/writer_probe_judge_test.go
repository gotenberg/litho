package pdf

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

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

// TestProbeIntegrityText_ReadsAPageOnceWithoutArtifacts samples pages for
// both readings of a tagged document: the reading a reader of the structure is
// given costs a second extraction only where the page draws an artifact that
// reader skips, and equals that extraction either way.
func TestProbeIntegrityText_ReadsAPageOnceWithoutArtifacts(t *testing.T) {
	ctx := context.Background()
	text := func(s string) string { return "BT /F1 12 Tf 72 700 Td (" + s + ") Tj ET\n" }
	for name, tc := range map[string]struct {
		content string
		twice   bool
	}{
		"no artifact":             {text("body"), false},
		"pagination":              {"/Artifact <</Type /Pagination>> BDC " + text("1") + "EMC " + text("body"), false},
		"an artifact of a rule":   {"/Artifact BMC 0 0 10 10 re f EMC " + text("body"), false},
		"text":                    {"/Artifact BMC " + text("rule") + "EMC " + text("body"), true},
		"text in a nested span":   {"/Artifact BMC /Span BMC " + text("rule") + "EMC EMC " + text("body"), true},
		"pagination in layout":    {"/Artifact <</Type /Layout>> BDC /Artifact <</Type /Pagination>> BDC " + text("1") + "EMC EMC " + text("body"), true},
		"a font chosen":           {"/Artifact BMC BT /F1 12 Tf ET EMC BT 72 700 Td (body) Tj ET\n", true},
		"a font chosen before":    {"/F2 9 Tf q /F1 12 Tf " + "/Artifact BMC Q 0 g EMC BT 72 700 Td (body) Tj ET\n", true},
		"a move of the text line": {"/F1 12 Tf 72 700 Td /Artifact BMC 0 -20 Td EMC (body) Tj\n", false},
		// An /ActualText or an /Alt puts the characters drawn in its
		// sequence in order and adds none, so one over nothing drawn reads
		// as nothing in either reading.
		"an /ActualText alone":                {"/Artifact BMC /Span <</ActualText (rule)>> BDC EMC EMC " + text("body"), false},
		"an /ActualText on an empty artifact": {"/Artifact <</ActualText (rule)>> BDC EMC " + text("body"), false},
		"an /Alt on an artifact of a rule":    {"/Artifact <</Alt (rule)>> BDC 0 0 10 10 re f EMC " + text("body"), false},
		"an /ActualText in an artifact":       {"/Artifact BMC /Span <</ActualText (rule)>> BDC " + text("elur") + "EMC EMC " + text("body"), true},
		"an /ActualText on an artifact":       {"/Artifact <</ActualText (rule)>> BDC " + text("elur") + "EMC " + text("body"), true},
		"an /ActualText over an artifact":     {"/Span <</ActualText (body)>> BDC /Artifact BMC " + text("rule") + "EMC " + text("ydob") + "EMC\n", true},
		"an /ActualText over an empty one":    {"/Span <</ActualText (body)>> BDC /Artifact BMC EMC " + text("ydob") + "EMC\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			r := openLimited(t, textPagesPDF(tc.content), models.Limits{})
			snap, err := probeIntegrityText(ctx, r, probeMode{tree: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, read := range []struct {
				opt  ExtractTextOption
				got  int
				name string
			}{{WithArtifacts(), snap.pageText[0], "every artifact"}, {withPaginationArtifacts(), snap.pageTree[0], "pagination artifacts"}} {
				want, err := r.ExtractText(ctx, 1, read.opt)
				if err != nil {
					t.Fatal(err)
				}
				if read.got != utf8.RuneCountInString(want) {
					t.Errorf("%d characters with %s, the page reads %q", read.got, read.name, want)
				}
			}
			told := false
			if _, err := r.ExtractText(ctx, 1, WithArtifacts(), withArtifactsTold(&told)); err != nil {
				t.Fatal(err)
			}
			if told != tc.twice {
				t.Errorf("the page draws an artifact a reader of the structure skips: %t, want %t", told, tc.twice)
			}
			// The two readings share the parse, so a second one shows in what
			// the extraction allocates.
			allocs := func(tree bool) float64 {
				return testing.AllocsPerRun(5, func() { samplePage(ctx, r, 1, probeMode{tree: tree}, r.parsePageOperations) })
			}
			if one, both := allocs(false), allocs(true); (both > one+1) != tc.twice {
				t.Errorf("%.0f allocations for one reading, %.0f for both, want a second extraction: %t", one, both, tc.twice)
			}
		})
	}
}
