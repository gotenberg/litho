package sheet

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// notesSheet returns a sheet of two cells with notes on B1 and A2, printed
// as print says.
func notesSheet(print PrintNotes) *Sheet {
	sh := &Sheet{
		Name: "S",
		Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "a", nil), textCell(1, "b", nil)}}, {Index: 1, Cells: []Cell{textCell(0, "c", nil)}}},
		Notes: []Note{
			{Row: 0, Column: 1, Text: "On B1."},
			{Row: 1, Column: 0, Text: "On A2,\nin two lines."},
		},
	}
	sh.Page = a4()
	sh.Page.Notes = print
	return sh
}

// TestNotes_CalcPrintsThemAtTheEnd holds the page of notes Calc prints
// after a sheet whose page style prints annotations: column by column,
// each cell's name at the left margin and its text calcNoteIndent right of
// it, a line a paragraph, calcNoteGap between two notes; nothing without.
func TestNotes_CalcPrintsThemAtTheEnd(t *testing.T) {
	t.Parallel()
	out := convert(t, newDoc(notesSheet(NotesAtEnd)), office.Options{})
	if len(out.Pages) != 2 {
		t.Fatalf("%d pages, want the sheet's and one of notes", len(out.Pages))
	}
	pg := out.Pages[1]
	a2, b1 := find(t, pg, "A2:"), find(t, pg, "B1:")
	text := find(t, pg, "On A2,")
	second := find(t, pg, "in two lines.")
	if !near(a2.x, 36, 0.01) || !near(text.x, 36+calcNoteIndent, 0.01) || !near(a2.y, text.y, 0.01) {
		t.Errorf("A2: at %.2f, its text at %.2f:\n%s", a2.x, text.x, dump(pg))
	}
	if b1.y >= second.y || !near(second.y-b1.y, calcNoteGap+(a2.y-second.y), 0.05) {
		t.Errorf("B1: at %.2f, after the line at %.2f:\n%s", b1.y, second.y, dump(pg))
	}
	if plain := convert(t, newDoc(notesSheet(NotesNone)), office.Options{}); len(plain.Pages) != 1 {
		t.Errorf("%d pages without the notes printed", len(plain.Pages))
	}
}

// TestNotes_ExcelPrintsThemAtTheEnd holds the page of notes Excel prints
// after a sheet whose page setup asks for them at the end: row by row,
// the labels Cell: and Comment: right aligned on the wider, the name and
// the text after them, a line a row, an empty line between two notes.
func TestNotes_ExcelPrintsThemAtTheEnd(t *testing.T) {
	t.Parallel()
	doc := newDoc(notesSheet(NotesAtEnd))
	doc.ExcelRules = true
	out := convert(t, doc, office.Options{})
	if len(out.Pages) != 2 {
		t.Fatalf("%d pages, want the sheet's and one of notes", len(out.Pages))
	}
	pg := out.Pages[1]
	var order []string
	for _, r := range runs(pg) {
		order = append(order, r.text)
	}
	if got := strings.Join(order, "|"); got != "Cell:|B1|Comment:|On B1.|Cell:|A2|Comment:|On A2,|in two lines." {
		t.Errorf("notes %q", got)
	}
	cell, comment, b1 := find(t, pg, "Cell:"), find(t, pg, "Comment:"), find(t, pg, "B1")
	if !near(comment.x, 36, 0.01) || !near(cell.endX, comment.endX, 0.5) || b1.x <= comment.endX {
		t.Errorf("labels end at %.2f and %.2f, the name starts at %.2f:\n%s", cell.endX, comment.endX, b1.x, dump(pg))
	}
	pitch := cell.y - comment.y
	if !near(pitch, 12.78, 0.01) || !near(comment.y-find(t, pg, "A2").y, 2*pitch, 0.01) {
		t.Errorf("lines %.2f apart:\n%s", pitch, dump(pg))
	}
}

// TestNotes_ExcelKeepsAnAddressWhole holds that Excel breaks a note's text
// at its spaces and not after a solidus: a web address that does not fit
// after the words before it moves whole to the next line.
func TestNotes_ExcelKeepsAnAddressWhole(t *testing.T) {
	t.Parallel()
	const url = "https://go.example.com/fwlink/?linkid=870924"
	sh := notesSheet(NotesAtEnd)
	sh.Notes = []Note{{Row: 0, Column: 1, Text: strings.Repeat("words ", 12) + url}}
	doc := newDoc(sh)
	doc.ExcelRules = true
	out := convert(t, doc, office.Options{})
	if len(out.Pages) != 2 {
		t.Fatalf("%d pages, want the sheet's and one of notes", len(out.Pages))
	}
	pg := out.Pages[1]
	addr := find(t, pg, url)
	if words := find(t, pg, strings.Repeat("words ", 12)); addr.y >= words.y {
		t.Errorf("the address is not on the line after the words:\n%s", dump(pg))
	}
}

// notesTree returns a builder of a sheet of n notes of one word under ctx and
// the function that makes their tree, in the order of Excel or of Calc.
func notesTree(ctx context.Context, t *testing.T, excel bool, n int) (*builder, func() (*layout.Node, error)) {
	t.Helper()
	sh := notesSheet(NotesAtEnd)
	sh.Notes = make([]Note, n)
	for i := range sh.Notes {
		sh.Notes[i] = Note{Row: i, Text: "note"}
	}
	doc := newDoc(sh)
	doc.ExcelRules = excel
	b := newBuilder(ctx, doc, pinnedFonts(t), office.Options{})
	// The plan of a sheet builds the tree of the notes it prints.
	sh.Page.Notes = NotesNone
	sp := b.planOf(t, 0, sh)
	return b, func() (*layout.Node, error) {
		if excel {
			return b.excelNotes(sp, sh.Notes)
		}
		return b.calcNotes(sh.Notes)
	}
}

// TestNotes_TreeHeldWithinTheBudget checks that the tree of many notes holds no
// more than the budget is charged for it, which is given back to the layout, and
// that a budget without room for it refuses it before its nodes are built.
func TestNotes_TreeHeldWithinTheBudget(t *testing.T) {
	const n = 20_000
	for name, excel := range map[string]bool{"Excel": true, "Calc": false} {
		var before, after runtime.MemStats
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
		_, build := notesTree(ctx, t, excel, n)
		runtime.GC()
		runtime.ReadMemStats(&before)
		root, err := build()
		if err != nil {
			t.Fatal(err)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		charged := int64(len(root.Children)) * noteLineCost
		if held := int64(after.HeapAlloc) - int64(before.HeapAlloc); held > charged+1<<20 && !raceEnabled { //nolint:gosec // a heap is far below 2^63 bytes
			t.Errorf("%s: %d notes hold %d bytes, %d charged", name, n, held, charged)
		}
		if mem.Held() >= charged {
			t.Errorf("%s: %d bytes charged once the tree is built, of %d", name, mem.Held(), charged)
		}
		runtime.KeepAlive(root)
		done()

		ctx, _, done = limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 16 << 20})
		b, build := notesTree(ctx, t, excel, n)
		runtime.ReadMemStats(&before)
		_, err = build()
		runtime.ReadMemStats(&after)
		if !errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("%s: %d notes under 16 MiB: %v", name, n, err)
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > 4<<20 && !raceEnabled {
			t.Errorf("%s: %d notes refused after %d bytes", name, n, got)
		}
		runtime.KeepAlive(b)
		done()
	}
}

// TestNotes_TreeStopsOnCancel checks that the tree of notes stops with its
// context, soon after it ends.
func TestNotes_TreeStopsOnCancel(t *testing.T) {
	t.Parallel()
	for name, excel := range map[string]bool{"Excel": true, "Calc": false} {
		ctx, cancel := context.WithCancel(t.Context())
		b, build := notesTree(ctx, t, excel, 3*notesPerCheck)
		built := 0
		if _, err := b.noteTree(b.doc.Sheets[0].Notes, 1, func(int, Note) []*layout.Node { built++; cancel(); return nil }); !errors.Is(err, context.Canceled) || built > notesPerCheck {
			t.Errorf("%s: %d notes built after the context ended: %v", name, built, err)
		}
		if _, err := build(); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: notes of a cancelled context: %v", name, err)
		}
	}
}
