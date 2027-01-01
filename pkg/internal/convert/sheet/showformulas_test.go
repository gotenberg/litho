package sheet

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/models"
)

// endingContext is a context that is done once it was asked left times.
type endingContext struct {
	context.Context //nolint:containedctx // the one it stands for
	left            int
}

func (c *endingContext) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return c.Context.Err()
}

// showing returns a document whose sheet shows n times the formula f.
func showing(n int, f string) *Document {
	doc := shownBook()
	for range n {
		doc.Sheets[0].Formulas = append(doc.Sheets[0].Formulas, ShownFormula{Text: f})
	}
	return doc
}

// TestBuilder_ShowFormulasCancelled checks that the formulas a sheet shows stop
// at the end of the context: by their length, and not by their number alone.
func TestBuilder_ShowFormulasCancelled(t *testing.T) {
	t.Parallel()
	const formulas = 400
	doc := showing(formulas, strings.Repeat("[1]!a+", MaxFormulaLen/6-1)+"1")
	held := func(left int) (int64, error) {
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
		defer done()
		b := newBuilder(&endingContext{Context: ctx, left: left}, doc, nil, office.Options{})
		_, err := b.showFormulas(doc, []bool{true, false})
		return mem.Held(), err
	}
	all, err := held(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	if stopped, err := held(1); !errors.Is(err, context.Canceled) || stopped > all/5 {
		t.Errorf("%v with %d of the %d bytes of the texts written", err, stopped, all)
	}
}

// TestBuilder_ShowFormulasOfManySheets checks that a name of a sheet is found
// without a look at every other, and that the long formula of a name of the
// book is not read for each of them.
func TestBuilder_ShowFormulasOfManySheets(t *testing.T) {
	t.Parallel()
	doc := showing(200, strings.Repeat("Zz!N+", MaxFormulaLen/5-1)+"1")
	doc.Names = append(doc.Names, DefinedName{Name: "N", Sheet: -1, Formula: strings.Repeat("1+", 2<<20)})
	for i := range 4000 {
		name := "Another" + strconv.Itoa(i)
		doc.Sheets = append(doc.Sheets, &Sheet{Name: name})
		doc.Sheets[0].Formulas = append(doc.Sheets[0].Formulas, ShownFormula{Text: name + "!N"})
	}
	start := time.Now()
	if _, err := newBuilder(t.Context(), doc, nil, office.Options{}).showFormulas(doc, append([]bool{true}, make([]bool, len(doc.Sheets))...)); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > testlimit.Duration(3*time.Second) {
		t.Errorf("the formulas of a book of 4,000 sheets take %v", d)
	}
}

// TestFormulaWriter_SheetIndex checks that a name finds the sheet that the
// computation of formulas finds, whatever the case of either.
func TestFormulaWriter_SheetIndex(t *testing.T) {
	t.Parallel()
	names := []string{"Data", "", "DATA", "data2", "Kilo", "Kilo", "Σίσυφος", "straße", "STRAẞE", "strasse", "ſo", "a\xff", "I", "İ"}
	doc := &Document{Sheets: []*Sheet{nil}}
	for _, n := range names {
		doc.Sheets = append(doc.Sheets, &Sheet{Name: n})
	}
	w := &formulaWriter{e: newFormulaEval(t.Context(), doc)}
	for _, n := range append(names, "dAtA", "KILO", "σίσυφοσ", "SO", "i", "none") {
		if got, want := w.sheetIndex(n), w.e.sheetIndex(n); got != want {
			t.Errorf("the sheet %q is %d, want %d", n, got, want)
		}
	}
}
