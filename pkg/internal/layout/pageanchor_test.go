package layout

import (
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestPageAnchor positions a page-anchored box in the page box of the page
// its static position falls on, over the margins, and paints it there
// alone.
func TestPageAnchor(t *testing.T) {
	abs := func(top, left float64) func(*css.Style) {
		return func(s *css.Style) {
			s.Position = css.Absolute
			s.PageAnchor = true
			s.Top, s.Left = css.Pts(px(top)), css.Pts(px(left))
		}
	}
	pb := PageBox{Width: px(8), Height: px(8), Margin: [4]float64{px(2), px(2), px(2), px(2)}}
	tall := el(sty(height(5), bg(blue)))
	frame := el(sty(abs(1, 6), width(2), height(2), bg(red)))
	anchor := el(sty(height(1)), frame)
	res := run(t, doc(tall, anchor), pb)
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	assertPixels(t, res, 1, `
		________
		________
		__BBBB__
		__BBBB__
		__BBBB__
		__BBBB__
		________
		________`)
	assertPixels(t, res, 2, `
		________
		______RR
		__BBBBRR
		________
		________
		________
		________
		________`)
}

// TestPageAnchor_Page puts a page-anchored box on the page its AnchorPage
// names, adding the pages the flow does not reach, and counts a box whose
// height runs past its page area by the page it sits on alone.
func TestPageAnchor_Page(t *testing.T) {
	pb := PageBox{Width: px(8), Height: px(8), Margin: [4]float64{px(2), px(2), px(2), px(2)}}
	tests := []struct {
		name  string
		page  int
		top   float64
		pages int
		on    int
		want  string
	}{
		{"third page", 3, 1, 3, 3, `
			________
			______RR
			______RR
			________
			________
			________
			________
			________`},
		{"own page", 0, 5, 1, 1, `
			________
			________
			__BB____
			________
			________
			______RR
			______RR
			________`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame := el(sty(func(s *css.Style) {
				s.Position = css.Absolute
				s.PageAnchor = true
				s.AnchorPage = tt.page
				s.Top, s.Left = css.Pts(px(tt.top)), css.Pts(px(6))
			}, width(2), height(2), bg(red)))
			res := run(t, doc(el(sty(height(1), width(2), bg(blue)), frame)), pb)
			if len(res.Pages) != tt.pages {
				t.Fatalf("%d pages, want %d", len(res.Pages), tt.pages)
			}
			assertPixels(t, res, tt.on, tt.want)
		})
	}
}

// TestPageClamp keeps a box positioned from its anchor inside the page box
// of the anchor's page: a box above the page moves down to its top edge, a
// box below its bottom edge moves up, a box taller than the page keeps its
// top on the page's top edge, and none adds a page. A box of
// [css.Office.AreaClamp] keeps to the page's area the same way.
func TestPageClamp(t *testing.T) {
	pb := PageBox{Width: px(8), Height: px(8), Margin: [4]float64{px(2), px(2), px(2), px(2)}}
	tests := []struct {
		name string
		top  float64
		h    float64
		area bool
		want string
	}{
		{"above", -9, 2, false, `
			__RR____
			__RR____
			__BB____
			________
			________
			________
			________
			________`},
		{"below", 7, 2, false, `
			________
			________
			__BB____
			________
			________
			________
			__RR____
			__RR____`},
		{"taller", -1, 12, false, `
			__RR____
			__RR____
			__RR____
			__RR____
			__RR____
			__RR____
			__RR____
			__RR____`},
		{"inside", 1, 2, false, `
			________
			________
			__BB____
			__RR____
			__RR____
			________
			________
			________`},
		{"above the area", -9, 2, true, `
			________
			________
			__RR____
			__RR____
			________
			________
			________
			________`},
		{"below the area", 7, 2, true, `
			________
			________
			__BB____
			________
			__RR____
			__RR____
			________
			________`},
		{"taller than the area", -1, 12, true, `
			________
			________
			__RR____
			__RR____
			__RR____
			__RR____
			__RR____
			__RR____`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame := el(sty(func(s *css.Style) {
				s.Position = css.Absolute
				s.PageClamp, s.AreaClamp = true, tt.area
				s.Top = css.Pts(px(tt.top))
			}, width(2), height(tt.h), bg(red)))
			anchor := el(sty(height(1), width(2), bg(blue), func(s *css.Style) { s.Position = css.Relative }), frame)
			res := run(t, doc(anchor), pb)
			if len(res.Pages) != 1 {
				t.Fatalf("%d pages, want 1", len(res.Pages))
			}
			cut := slices.ContainsFunc(res.Warnings, func(w typeset.Warning) bool {
				return w.Effect == warn.Omitted && strings.Contains(w.Message, "taller than its page")
			})
			if cut != (tt.h > 8) {
				t.Errorf("warnings %v", res.Warnings)
			}
			assertPixels(t, res, 1, tt.want)
		})
	}
}

// TestPageClamp_ReachesNoPage checks that a box kept on the page of its anchor
// does not count the pages it would fill, were it cut across them.
func TestPageClamp_ReachesNoPage(t *testing.T) {
	frame := el(sty(func(s *css.Style) {
		s.Position = css.Absolute
		s.PageClamp = true
	}, width(2), height(10000), bg(red)))
	res := runWith(t, doc(el(sty(height(1), func(s *css.Style) { s.Position = css.Relative }), frame)), Options{Page: page(8, 8), MaxPages: 2})
	if len(res.Pages) != 1 {
		t.Errorf("%d pages, want 1", len(res.Pages))
	}
}

// TestPageClamp_InColumns checks that a float kept on its page is not reported
// cut where the column set that holds it does not run past the page, though the
// columns end to end do.
func TestPageClamp_InColumns(t *testing.T) {
	frame := el(sty(func(s *css.Style) { s.Float, s.PageClamp = css.FloatLeft, true }, width(1), height(3), bg(red)))
	columns := sty(height(6), func(s *css.Style) {
		s.Columns.Count, s.Columns.Fill, s.ColumnGap = 2, css.FillAuto, css.Pts(0)
	})
	res := run(t, doc(el(columns, el(sty(height(6))), frame)), page(8, 8))
	if len(res.Pages) != 1 || len(res.Warnings) != 0 {
		t.Errorf("%d pages, warnings %v, want one page and none", len(res.Pages), res.Warnings)
	}
	assertPixels(t, res, 1, `
		____R___
		____R___
		____R___
		________
		________
		________
		________
		________`)
}

// TestPageCut checks that an absolutely positioned box of css.Office.PageCut
// keeps the place its offsets give, on its anchor's page alone: the page
// box's edges cut what reaches past them, and none adds a page.
func TestPageCut(t *testing.T) {
	pb := PageBox{Width: px(8), Height: px(8), Margin: [4]float64{px(2), px(2), px(2), px(2)}}
	tests := []struct {
		name string
		top  float64
		h    float64
		want string
	}{
		{"above", -3, 2, `
			__RR____
			________
			__BB____
			________
			________
			________
			________
			________`},
		{"below", 5, 3, `
			________
			________
			__BB____
			________
			________
			________
			________
			__RR____`},
		{"inside", 1, 2, `
			________
			________
			__BB____
			__RR____
			__RR____
			________
			________
			________`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame := el(sty(func(s *css.Style) {
				s.Position = css.Absolute
				s.PageClamp = true
				s.PageCut = true
				s.Top = css.Pts(px(tt.top))
			}, width(2), height(tt.h), bg(red)))
			anchor := el(sty(height(1), width(2), bg(blue), func(s *css.Style) { s.Position = css.Relative }), frame)
			res := run(t, doc(anchor), pb)
			if len(res.Pages) != 1 {
				t.Fatalf("%d pages, want 1", len(res.Pages))
			}
			assertPixels(t, res, 1, tt.want)
		})
	}
}
