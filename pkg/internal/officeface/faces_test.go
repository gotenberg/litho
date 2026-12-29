package officeface

import (
	"math"
	"slices"
	"testing"
)

// TestUnderline locks Office's single underline of a face: the face's
// post metrics at the size, each rounded to the application's grid, at
// least one step thick, and nothing for a face without an entry.
func TestUnderline(t *testing.T) {
	t.Parallel()
	const word, powerPoint, excel = 0.25, 0.72, 72.0 / 600
	for _, tc := range []struct {
		family     string
		bold       bool
		size, grid float64
		top, thick float64
		ok         bool
	}{
		{"Calibri", false, 11, word, 1.25, 0.75, true},
		// 0.113 em: Calibri 10 lies at 1.25, where 0.109 em gives 1.0.
		{"Calibri", false, 10, word, 1.25, 0.75, true},
		{"calibri", false, 16, word, 1.75, 1.0, true},
		{"Calibri", true, 36, word, 4.0, 2.25, true},
		{"Times New Roman", false, 8, word, 0.75, 0.5, true},
		{"Times New Roman", true, 12.5, word, 1.25, 1.25, true},
		{"Arial", true, 11, word, 1.25, 1.25, true},
		{"Times", false, 12, word, 1.25, 0.5, true},
		{"HELVETICA", true, 11, word, 1.25, 1.25, true},
		{"Courier", false, 8, word, 1.75, 0.25, true},
		{"Georgia", false, 11, word, 1.0, 0.5, true},
		// A line thinner than the grid is one step thick.
		{"Candara", false, 9, word, 0.5, 0.25, true},
		// Word's print of Cambria, Calibri Light and Courier New: the
		// face's post values, Courier New Bold's top 418 units below.
		{"Cambria", false, 28, word, 1.75, 1.5, true},
		{"Cambria", true, 12, word, 0.5, 1.0, true},
		{"Calibri Light", false, 11, word, 1.5, 0.5, true},
		{"Calibri Light", true, 28, word, 3.5, 1.5, true},
		{"Courier New", false, 8, word, 1.75, 0.25, true},
		{"Courier New", true, 28, word, 5.75, 2.75, true},
		{"Calibri", false, 24, powerPoint, 2.88, 1.44, true},
		{"Verdana", true, 24, powerPoint, 1.44, 2.16, true},
		{"Calibri", false, 11, excel, 1.20, 0.72, true},
		{"Calibri", false, 8, excel, 0.96, 0.48, true},
		{"Carlito", false, 11, word, 0, 0, false},
		{"Calibri", false, 0, word, 0, 0, false},
		{"Calibri", false, math.NaN(), word, 0, 0, false},
		{"Calibri", false, 11, 0, 0, 0, false},
	} {
		top, thick, ok := Underline(tc.family, tc.bold, tc.size, tc.grid)
		if ok != tc.ok || math.Abs(top-tc.top) > 1e-9 || math.Abs(thick-tc.thick) > 1e-9 {
			t.Errorf("Underline(%q, %v, %v, %v) = %v, %v, %v; want %v, %v, %v", tc.family, tc.bold, tc.size, tc.grid, top, thick, ok, tc.top, tc.thick, tc.ok)
		}
	}
}

// TestStandIn locks the families that draw Office's default and most used faces
// without a clone, whatever the case of the name, and which have one weight.
func TestStandIn(t *testing.T) {
	t.Parallel()
	for family, want := range map[string]struct {
		by      string
		regular bool
	}{
		"Aptos": {"arial", false}, "Aptos Display": {"calibri", false}, "Calibri Light": {"calibri", true}, "VERDANA": {"dejavu sans", false}, "Calibri": {"", false},
		"Traditional Arabic": {"noto naskh arabic", false}, "Simplified Arabic": {"noto naskh arabic", false}, "Arabic Typesetting": {"noto naskh arabic", false}, "Sakkal Majalla": {"noto naskh arabic", false},
		"Urdu Typesetting": {"noto nastaliq urdu", false}, "Jameel Noori Nastaleeq": {"noto nastaliq urdu", false},
		"David": {"noto serif hebrew", false}, "FrankRuehl": {"noto serif hebrew", false}, "Miriam": {"noto sans hebrew", false},
	} {
		if by, regular := StandIn(family); by != want.by || regular != want.regular {
			t.Errorf("%s: drawn by %q, single weight %v, want %q, %v", family, by, regular, want.by, want.regular)
		}
	}
}

// TestStandInLine checks that every family another stands in for has a line of
// its own, its ascent and descent, but for those that keep their stand-in's,
// and that no other family does.
func TestStandInLine(t *testing.T) {
	t.Parallel()
	keep := []string{"simplified arabic", "arabic typesetting", "urdu typesetting", "jameel noori nastaleeq", "frankruehl", "miriam"}
	for _, s := range standIns {
		if slices.Contains(keep, s.family) {
			if _, _, ok := StandInLine(s.family); ok {
				t.Errorf("%s does not keep its stand-in's line", s.family)
			}
			continue
		}
		if ascent, descent, ok := StandInLine(s.family); !ok || !(ascent > 0.7 && ascent < 1.2) || !(descent > 0.2 && descent < 0.52) {
			t.Errorf("%s: line %v and %v, %v", s.family, ascent, descent, ok)
		}
	}
	if ascent, descent, ok := StandInLine("GARAMOND"); !ok || math.Abs(ascent-1765.0/2048) > 1e-12 || math.Abs(descent-539.0/2048) > 1e-12 {
		t.Errorf("Garamond: line %v and %v, %v", ascent, descent, ok)
	}
	for _, family := range []string{"Calibri", "Carlito", "No Such Font", ""} {
		if _, _, ok := StandInLine(family); ok {
			t.Errorf("%q has the line of a face it stands in for", family)
		}
	}
}

// TestStandInDigit checks that each family with measured digits is one another
// stands in for, whatever the case of its name, and that no other family has
// any.
func TestStandInDigit(t *testing.T) {
	t.Parallel()
	for _, d := range digits {
		if by, _ := StandIn(d.family); by == "" {
			t.Errorf("no family stands in for %s", d.family)
		}
	}
	if digit, space, ok := StandInDigit("Franklin Gothic BOOK"); !ok || digit != 1201.0/2048 || space != 0.25 {
		t.Errorf("Franklin Gothic Book: %v, %v, %v", digit, space, ok)
	}
	for _, family := range []string{"Calibri", ""} {
		if _, _, ok := StandInDigit(family); ok {
			t.Errorf("%q has digits of a face another stands in for", family)
		}
	}
}

// TestStrike locks Word's strikeout of a face: the face's OS/2 strikeout
// position and size at the size, each rounded to a quarter point, and
// nothing for a face without an entry.
func TestStrike(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		family     string
		bold       bool
		size       float64
		top, thick float64
		ok         bool
	}{
		{"Calibri", false, 11, 2.75, 0.75, true},
		{"Calibri", true, 28, 7.0, 2.5, true},
		{"Calibri", true, 8, 2.0, 0.75, true},
		{"Times New Roman", false, 16, 4.25, 0.75, true},
		{"Arial", true, 28, 7.25, 1.5, true},
		{"Arial", false, 8, 2.0, 0.5, true},
		{"Cambria", false, 11, 0, 0, false},
		{"Calibri", false, math.Inf(1), 0, 0, false},
	} {
		top, thick, ok := Strike(tc.family, tc.bold, tc.size, 0.25)
		if ok != tc.ok || math.Abs(top-tc.top) > 1e-9 || math.Abs(thick-tc.thick) > 1e-9 {
			t.Errorf("Strike(%q, %v, %v) = %v, %v, %v; want %v, %v, %v", tc.family, tc.bold, tc.size, top, thick, ok, tc.top, tc.thick, tc.ok)
		}
	}
}

// TestUnderline_NoAllocation locks that the lookup allocates nothing: it
// runs on every underlined run.
func TestUnderline_NoAllocation(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() { Underline("Times New Roman", true, 12, 0.25) }); n != 0 {
		t.Errorf("%v allocations a lookup", n)
	}
}

// TestLineShares locks that the line shares of a family PowerPoint was
// measured on are read by name, whatever its case, and a family without
// them has none.
func TestLineShares(t *testing.T) {
	t.Parallel()
	if line, typo, ok := LineShares("Calibri"); !ok || line != 1950.0/2500 || typo != 1536.0/2048 {
		t.Errorf("Calibri: %v, %v, %v", line, typo, ok)
	}
	if _, _, ok := LineShares("HELVETICA"); !ok {
		t.Error("Helvetica has no shares")
	}
	// Palatino Linotype's underline was measured, its line not.
	if _, _, ok := LineShares("Palatino Linotype"); ok {
		t.Error("Palatino Linotype has shares")
	}
	// PowerPoint prints Liberation Sans in Arial.
	if line, _, ok := LineShares("Liberation Sans"); !ok || line != 1854.0/2288 {
		t.Errorf("Liberation Sans: %v, %v", line, ok)
	}
}

// TestLineShares_FirstBaselines locks that the line shares of the families
// of the line pitch probe put the first baseline of a single spaced box,
// 1.2 times the size times the line share rounded to PowerPoint's
// 0.72-point grid, where PowerPoint printed it at 12, 18 and 24 points.
func TestLineShares_FirstBaselines(t *testing.T) {
	t.Parallel()
	tests := []struct {
		family string
		want   [3]float64
	}{
		{"Comic Sans MS", [3]float64{11.52, 17.28, 23.04}},
		{"Century", [3]float64{11.52, 18.0, 23.76}},
		{"Century Schoolbook", [3]float64{11.52, 18.0, 23.76}},
		{"Bookman Old Style", [3]float64{11.52, 17.28, 23.04}},
		{"Arial Narrow", [3]float64{11.52, 17.28, 23.76}},
		{"Lucida Sans Typewriter", [3]float64{11.52, 18.0, 23.76}},
		{"Microsoft JhengHei", [3]float64{11.52, 17.28, 23.04}},
		{"Yu Gothic", [3]float64{10.80, 16.56, 22.32}},
		{"MS Mincho", [3]float64{12.24, 18.72, 24.48}},
		{"ＭＳ 明朝", [3]float64{12.24, 18.72, 24.48}},
		{"MS Gothic", [3]float64{12.24, 18.72, 24.48}},
		{"PMingLiU", [3]float64{11.52, 17.28, 23.04}},
		{"微軟正黑體", [3]float64{11.52, 17.28, 23.04}},
		{"游ゴシック", [3]float64{10.80, 16.56, 22.32}},
		{"新細明體", [3]float64{11.52, 17.28, 23.04}},
	}
	for _, tt := range tests {
		line, _, ok := LineShares(tt.family)
		if !ok {
			t.Errorf("%s has no shares", tt.family)
			continue
		}
		for i, size := range []float64{12, 18, 24} {
			got := math.Round(1.2*size*line/0.72) * 0.72
			if math.Abs(got-tt.want[i]) > 1e-9 {
				t.Errorf("%s %v points: first baseline %.2f, want %.2f", tt.family, size, got, tt.want[i])
			}
		}
	}
}
