package recolor

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// joinedStreams returns the streams of a page holding parts and what they
// read as joined, false when that reading fails.
func joinedStreams(ctx context.Context, parts [][]byte) (reading, []pageStream, bool) {
	var joined []byte
	streams := make([]pageStream, len(parts))
	for i, part := range parts {
		streams[i].read.data = part
		joined = append(append(joined, part...), '\n')
	}
	ops, ranges, err := parseContent(ctx, joined)
	return reading{data: joined, ops: ops, ranges: ranges}, streams, err == nil
}

// checkCut fails when cutStreams gives a stream other operations or ranges
// than reading it alone does, and reports whether it cut the streams.
func checkCut(t *testing.T, parts [][]byte) bool {
	t.Helper()
	ctx := context.Background()
	whole, cut, ok := joinedStreams(ctx, parts)
	if !ok {
		return false
	}
	_, alone, _ := joinedStreams(ctx, parts)
	reads := readStreams(ctx, whole, alone)
	if !cutStreams(whole, cut) {
		return false
	}
	if !reads {
		t.Fatalf("%q are cut, and do not read alone as their parts of the whole", parts)
	}
	for i := range cut {
		if !sameOperations(cut[i].read.ops, alone[i].read.ops) {
			t.Errorf("%q: stream %d is cut as %v, and reads alone as %v", parts, i, cut[i].read.ops, alone[i].read.ops)
		}
		if !slices.Equal(cut[i].read.ranges, alone[i].read.ranges) {
			t.Errorf("%q: stream %d is cut at %v, and reads alone at %v", parts, i, cut[i].read.ranges, alone[i].read.ranges)
		}
	}
	return true
}

func TestCutStreams(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		parts string // the streams, with a "|" between two.
		cut   bool
	}{
		"one stream":                       {parts: "1 0 0 rg 0 0 1 1 re f", cut: true},
		"white space after each":           {parts: "q 1 0 0 rg \r\n|\t0 0 1 1 re\nf Q  ", cut: true},
		"no operator":                      {parts: " |\n", cut: true},
		"an empty stream":                  {parts: "q||Q", cut: true},
		"a comment before an operator":     {parts: "q|%b\nQ", cut: true},
		"a dropped token before":           {parts: "q ] n|Q", cut: true},
		"operands in one, operator after":  {parts: "1 0 0|rg"},
		"a comment last":                   {parts: "q %a|Q"},
		"a dropped token last":             {parts: "q ]|Q"},
		"a string across the two":          {parts: "BT (a|b) Tj ET"},
		"an array across the two":          {parts: "[1|2] 0 d"},
		"operands that no operator takes":  {parts: "q Q 1 2"},
		"an inline image":                  {parts: "BI /W 1 /H 1 /BPC 8 /CS /G ID a EI|q Q"},
		"an inline image across the two":   {parts: "BI /W 1 /H 1 /BPC 8 /CS /G ID a|b EI"},
		"a dictionary that is never ended": {parts: "/A << /B 1|Q"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := checkCut(t, bytes.Split([]byte(tc.parts), []byte("|"))); got != tc.cut {
				t.Errorf("cut: %t, want %t", got, tc.cut)
			}
		})
	}
}

func FuzzCutStreams(f *testing.F) {
	f.Add([]byte("q 1 0 0 rg|0 0 1 1 re f Q"))
	f.Add([]byte("1 0 0|rg % a|b\n Q"))
	f.Add([]byte("BT (a|b) Tj ET ]|<< /A [1 0 R] >>| BDC EMC"))
	f.Add([]byte("BI /W 1 ID a|EI Q|q1 .5.5 re%|)"))
	f.Fuzz(func(t *testing.T, data []byte) {
		checkCut(t, bytes.Split(data, []byte("|")))
	})
}

// spelledAlike is what [sameSpelling] returns, from the spelling alone.
func spelledAlike(a, b ast.PdfObject) bool {
	return fmt.Sprint(a) == fmt.Sprint(b)
}

func TestSameSpelling(t *testing.T) {
	t.Parallel()
	values := []ast.PdfObject{
		nil, ast.PdfNull{}, ast.PdfBool(true), ast.PdfBool(false), ast.PdfInt(0), ast.PdfInt(1),
		ast.PdfReal(0), ast.PdfReal(math.Copysign(0, -1)), ast.PdfReal(1), ast.PdfReal(0.5), ast.PdfReal(math.NaN()),
		ast.PdfName("1"), ast.PdfName("A"), ast.PdfString("A"), ast.PdfString("1"),
		ast.PdfArray{}, ast.PdfArray{ast.PdfInt(1), ast.PdfReal(0)}, ast.PdfArray{ast.PdfReal(1), ast.PdfReal(0)},
		ast.PdfArray{ast.PdfInt(1), ast.PdfReal(math.Copysign(0, -1))}, ast.PdfArray{ast.PdfArray{ast.PdfName("A")}},
		ast.PdfDict{}, ast.PdfDict{"A": ast.PdfInt(1)}, ast.PdfDict{"A": ast.PdfReal(1)},
	}
	for _, a := range values {
		for _, b := range values {
			if got, want := sameSpelling(a, b), spelledAlike(a, b); got != want {
				t.Errorf("sameSpelling(%T %v, %T %v) = %t, want %t", a, a, b, b, got, want)
			}
		}
	}
}

// TestRewrite_SeveralOperatorsForOne pins the reading back of a stream in
// which one operator is replaced by several, beside operators kept and an
// inline image replaced.
func TestRewrite_SeveralOperatorsForOne(t *testing.T) {
	t.Parallel()
	_, cr := fuzzSession(t)
	in := "1 0 0 rg 0 0 1 RG /Saturation ri 0 0 1 1 re B BI /W 1 /H 1 /CS /G /BPC 8 ID \x80 EI 0 1 0 rg n"
	out, changed, err := cr.rewrite(t.Context(), []byte(in))
	if err != nil || !changed {
		t.Fatalf("changed %t, error %v", changed, err)
	}
	var got []string
	_, err = content.EachOperation(t.Context(), out, func(op content.Operation) { got = append(got, op.Operator) }, content.WholeStream())
	if err != nil {
		t.Fatal(err)
	}
	if want := "k K ri k K re B BI k n"; strings.Join(got, " ") != want {
		t.Errorf("%q reads as %q, want %q", out, got, want)
	}
}

// TestRewriteContents_ReadsAStreamOnce pins what converting a page whose
// stream sets many colours allocates: the stream is read once and its result
// once, no operator is copied or spelled to be compared, the text of a colour
// is built in one piece, and the texts are read together.
func TestRewriteContents_ReadsAStreamOnce(t *testing.T) {
	const colours = 8000
	page := strings.Repeat("1 0 0 rg 10.5 20.5 m 30.5 40.5 l S\n", colours)
	doc, pages := open(t, onePage("", page).bytes())
	ti, err := cmyk.info()
	if err != nil {
		t.Fatal(err)
	}
	s, err := newSession(doc, writer.NewObjAllocator(doc.HighestObjectNumber(t.Context())), ti, Options{Engine: naiveEngine{}}, &Report{})
	if err != nil {
		t.Fatal(err)
	}
	contents := pages[0].Dict["Contents"]
	convert := func() {
		clear(s.seen)
		changed, _, _, err := s.rewritePageContents(t.Context(), contents, nil)
		if err != nil || !changed {
			t.Fatalf("changed %t, error %v", changed, err)
		}
	}
	allocations := testing.AllocsPerRun(1, convert)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	convert()
	runtime.ReadMemStats(&after)
	// A second reading of the page's operations and operands takes more than
	// what the bound leaves. Under the race detector a pool drops buffers at
	// random, which are then made again.
	if per := (after.TotalAlloc - before.TotalAlloc) / colours; per > 1400 && !raceEnabled {
		t.Errorf("%d bytes for each colour and its path, want 1,400 at most", per)
	} else {
		t.Logf("%d bytes for each colour and its path", per)
	}
	if per := allocations / colours; per > 6 {
		t.Errorf("%.1f allocations for each colour and its path, want 6 at most", per)
	} else {
		t.Logf("%.1f allocations for each colour and its path", per)
	}
}
