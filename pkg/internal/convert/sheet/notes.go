package sheet

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// PrintNotes is where a sheet prints the notes of its cells.
type PrintNotes uint8

const (
	// NotesNone prints no note, the default of both formats (ECMA-376
	// Part 1, 18.18.5 ST_CellComments none; ODF 1.3 Part 3, 20.325
	// style:print without annotations).
	NotesNone PrintNotes = iota
	// NotesAtEnd prints the notes on pages of their own after the sheet's
	// pages (ST_CellComments atEnd; style:print with annotations, the only
	// way Calc prints them).
	NotesAtEnd
	// NotesAsDisplayed prints the notes the sheet shows where they show
	// (ST_CellComments asDisplayed).
	NotesAsDisplayed
)

// Note is the note of a cell (ECMA-376 Part 1, 18.7.3 comment; ODF 1.3
// Part 3, 14.1 office:annotation in a table cell).
type Note struct {
	// Row and Column are the cell's 0-based indexes.
	Row, Column int
	// Text is the note's text as the application prints it, its
	// paragraphs parted by line feeds: a workbook's note with the author's
	// name its application writes into the text.
	Text string
	// Shown marks a note the sheet shows beside its cell (ECMA-376 Part 4,
	// 14.4.2.97 x:Visible; ODF office:display).
	Shown bool
	// Comment is the note as its annotation writes it, with its author,
	// date and thread, nil when the conversion writes no annotation
	// ([pageBuilder.commentMarks]).
	Comment *typeset.Comment
}

// ChargeNote charges mem for the note of a cell as it is read, text its
// text, held until the document is written.
func ChargeNote(mem *limits.Budget, text string) error {
	return mem.Charge(noteCost+2*int64(len(text)), "notes")
}

// noteCost is what a note holds beside its text: the note, its comment and
// its place in the sheet.
const noteCost = 512

// The measures of the pages of notes Calc prints at the end of a sheet
// (ScPrintFunc::PrintNotes): the cell's name and a colon at the left
// margin, the text from a fixed offset, in the default cell font, the
// notes apart by a fixed gap, column by column.
//
// # Corpus evidence
//
//   - probe, ods: style:print with annotations prints, on pages after the
//     sheet's, under its header and above its footer, "A2:" then "B1:",
//     each name at the 2 cm left margin and its text 47.8 points right of
//     it in Liberation Sans 10 points, a note's lines 11.15 points apart,
//     the next note 10 points below the last line of the one before, a
//     long note wrapped at the right margin, the author left out; the
//     shown and the hidden notes alike, none of them drawn on the sheet's
//     own pages. Without annotations in style:print no note prints.
const (
	calcNoteIndent = 47.8
	calcNoteGap    = 10
)

// notePages lays out the notes of the sheet of sp on pages of the sheet's
// paper and margins, which follow its pages of cells, when its page setup prints
// them at the end: as Excel prints a workbook's under its rules
// ([builder.excelNotes]), else as Calc prints them.
func (b *builder) notePages(sp *sheetPlan) error {
	sh := sp.g.sh
	if sh.Page.Notes != NotesAtEnd || len(sh.Notes) == 0 {
		return nil
	}
	if sp.single {
		b.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("sheet %s on one page prints no page of notes", quote(sh.Name)))
		return nil
	}
	if err := sp.checkRoom(int(math.Round(sp.zoom * 100))); err != nil {
		return err
	}
	margin := sp.margin
	_, margin[css.Top] = sp.band(css.Top, sp.zoom)
	_, margin[css.Bottom] = sp.band(css.Bottom, sp.zoom)
	notes := slices.Clone(sh.Notes)
	var tree *layout.Node
	var err error
	if b.doc.ExcelRules {
		// Excel prints the notes row by row.
		slices.SortStableFunc(notes, func(x, y Note) int { return cmp.Or(cmp.Compare(x.Row, y.Row), cmp.Compare(x.Column, y.Column)) })
		tree, err = b.excelNotes(sp, notes)
	} else {
		slices.SortStableFunc(notes, func(x, y Note) int { return cmp.Or(cmp.Compare(x.Column, y.Column), cmp.Compare(x.Row, y.Row)) })
		tree, err = b.calcNotes(notes)
	}
	if err != nil {
		return fmt.Errorf("laying the notes of sheet %s out: %w", quote(sh.Name), err)
	}
	res, err := layout.Layout(b.ctx, tree, b.fonts, layout.Options{
		Page:     layout.PageBox{Width: sp.width, Height: sp.height, Margin: margin},
		Lang:     b.lang,
		Fallback: b.fallback(),
		MaxPages: b.opts.PageLimit(),
	})
	if err != nil {
		return fmt.Errorf("laying the notes of sheet %s out: %w", quote(sh.Name), err)
	}
	for i, pg := range res.Pages {
		p := &pagePlan{sp: sp, notes: pg}
		if i == 0 {
			p.noteTags = &typeset.StructElem{Role: "Div", Kids: res.Structure.Kids}
		}
		sp.notes = append(sp.notes, p)
	}
	return nil
}

// noteStyle returns a block of the font f, its lines h points apart.
func (b *builder) noteStyle(f font, h float64) *css.Style {
	st := b.style()
	f.apply(st)
	st.WhiteSpace = css.PreWrap
	st.OverflowWrap = css.BreakWord
	st.LineHeight = css.Pts(h)
	return st
}

// CellName returns the name of the cell at row and col, counted from 0, as A1.
func CellName(row, col int) string {
	return ColumnName(col) + strconv.Itoa(row+1)
}

// noteLineCost is what one line of [builder.noteTree] holds: its five nodes
// of 288 bytes on a 64-bit platform, their lists of children and the name of
// its cell.
const noteLineCost = 1664

// notesPerCheck is how many notes [builder.noteTree] builds between two
// checks of its context.
const notesPerCheck = 1024

// noteTree returns the tree of notes, n lines each ([noteLine]), which lines
// returns for the i-th of them. The budget holds its nodes before they are
// built, and until they are: the layout charges the boxes it makes of them and
// the styles they share.
func (b *builder) noteTree(notes []Note, n int, lines func(i int, note Note) []*layout.Node) (*layout.Node, error) {
	mem, count := limits.BudgetFrom(b.ctx), int64(len(notes))*int64(n)
	if err := mem.ChargeUnits(count, noteLineCost, "layout nodes"); err != nil {
		return nil, err
	}
	defer mem.Release(count * noteLineCost)
	root := &layout.Node{Kind: layout.Element, Style: b.style(), Children: make([]*layout.Node, 0, count)}
	for i, note := range notes {
		if i%notesPerCheck == 0 && b.ctx.Err() != nil {
			return nil, b.ctx.Err()
		}
		root.Children = append(root.Children, lines(i, note)...)
	}
	return root, nil
}

// noteLine returns a paragraph of the style row holding name in the style
// label, then value in the style text. The notes share the three, which
// neither the converter nor the layout writes ([layout.ShareStyles]).
func noteLine(row, label, text *css.Style, name, value string) *layout.Node {
	return &layout.Node{Kind: layout.Element, Style: row, Role: "P", Children: []*layout.Node{
		{Kind: layout.Element, Style: label, Children: []*layout.Node{{Kind: layout.Text, Style: label, Text: name}}},
		{Kind: layout.Element, Style: text, Children: []*layout.Node{{Kind: layout.Text, Style: text, Text: value}}},
	}}
}

// calcNotes returns the notes as Calc prints them: each a line holding the
// cell's name and a colon, then the note's text from [calcNoteIndent],
// [calcNoteGap] below the note before.
func (b *builder) calcNotes(notes []Note) (*layout.Node, error) {
	f := resolveFont(b.doc.Default.Font, Font{})
	h := b.m.lineHeight(f)
	first := b.noteStyle(f, h)
	first.Position = css.Relative
	first.Padding[css.Left] = css.Pts(calcNoteIndent)
	next := *first
	next.Margin[css.Top] = css.Pts(calcNoteGap)
	label := b.noteStyle(f, h)
	label.Position = css.Absolute
	label.Left, label.Top = css.Pts(0), css.Pts(0)
	label.WhiteSpace = css.Pre
	text := b.noteStyle(f, h)
	return b.noteTree(notes, 1, func(i int, n Note) []*layout.Node {
		row := &next
		if i == 0 {
			row = first
		}
		return []*layout.Node{noteLine(row, label, text, CellName(n.Row, n.Column)+":", n.Text)}
	})
}

// The labels of the notes Excel prints at the end of a sheet, in its
// English interface.
const (
	excelCellLabel = "Cell:"
	excelNoteLabel = "Comment:"
)

// excelNotes returns the notes as Excel prints them at the end of a
// sheet: two lines a note, the bold label Cell: before the cell's name
// and the bold label Comment: before the note's text, the labels right
// aligned on the end of the wider, the cell's name and the text a space
// after it, in the book's default font, a line a row of the sheet's
// default height, an empty line between two notes. A note's text breaks
// as Office breaks a run ([css.Office.KeepInWord]): not after a solidus or
// a question mark before a letter, so that a web address moves whole to
// the next line, where UAX #14 breaks it after a solidus.
//
// # Corpus evidence
//
//   - litho/xlsx: comments_annotations and threaded_comments print the
//     address "https://go.microsoft.com/fwlink/?linkid=870924", which
//     follows "Learn more:" 412 points from the page's left edge, whole
//     at the start of the next line, 218 points wide, where UAX #14
//     breaks it after "com/".
//   - litho/xlsx: comments_at_end and threaded_comments print, after the
//     sheet's page, a page of notes in Calibri 11 points, B2, C5, A9 and
//     D11 in that order: "Cell:" and "Comment:" bold, ending 48.02 points
//     right of the 0.7 inch margin, the name and the text 2.52 points
//     further, the lines 14.52 points apart as the sheet's rows, two
//     lines from one note to the next; the note's text as it stores it,
//     author's name and line feeds included, a run's colour and weight
//     left out; a threaded comment prints its note's text, which Excel
//     writes for older versions to read.
func (b *builder) excelNotes(sp *sheetPlan, notes []Note) (*layout.Node, error) {
	f := resolveFont(b.doc.Default.Font, Font{})
	f.excel = true
	bold := f
	bold.bold = true
	h := sp.g.sh.DefaultRowHeight
	if h <= 0 {
		h = b.m.lineHeight(f)
	}
	labelW := max(b.noteWidth(bold, excelNoteLabel), b.noteWidth(bold, excelCellLabel))
	gap := b.noteWidth(f, "\u00a0")
	row := b.noteStyle(f, h)
	row.Position = css.Relative
	row.Padding[css.Left] = css.Pts(labelW + gap)
	end := *row
	end.Margin[css.Bottom] = css.Pts(h)
	label := b.noteStyle(bold, h)
	label.Position = css.Absolute
	label.Left, label.Top = css.Pts(0), css.Pts(0)
	label.Width = css.Pts(labelW)
	label.TextAlign = css.AlignRight
	label.WhiteSpace = css.Pre
	text := b.noteStyle(f, h)
	text.KeepInWord = true
	return b.noteTree(notes, 2, func(i int, n Note) []*layout.Node {
		last := &end
		if i == len(notes)-1 {
			last = row
		}
		return []*layout.Node{noteLine(row, label, text, excelCellLabel, CellName(n.Row, n.Column)), noteLine(last, label, text, excelNoteLabel, n.Text)}
	})
}

// noteWidth returns the advance of s in the font f.
func (b *builder) noteWidth(f font, s string) float64 {
	return b.m.runsWidth([]text.ParagraphRun{{Text: s, Style: f.textStyle(b.m.lang, b.m.fallback)}})
}
