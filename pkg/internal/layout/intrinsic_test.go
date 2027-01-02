package layout

import (
	"context"
	"image/color"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// findNode returns the first box under b, in tree order, that n generated.
func findNode(b *box, n *Node) *box {
	if b.node == n {
		return b
	}
	for _, k := range b.kids {
		if f := findNode(k, n); f != nil {
			return f
		}
	}
	return nil
}

// position returns a modifier that sets position.
func position(p css.Position) func(*css.Style) {
	return func(s *css.Style) { s.Position = p }
}

// maxWidth, minWidth and widthDim return modifiers that set the property
// to d.
func maxWidth(d css.Dimension) func(*css.Style) { return func(s *css.Style) { s.MaxWidth = d } }
func minWidth(d css.Dimension) func(*css.Style) {
	return func(s *css.Style) { s.MinWidth, s.MinWidthAuto = d, false }
}
func widthDim(d css.Dimension) func(*css.Style) { return func(s *css.Style) { s.Width = d } }

// A percentage of the width of a container sized by its content counts as
// none in the max-width and as auto in the width of a picture while the
// container is measured, its min-content contribution is 0, and it
// resolves against the container's used width (CSS Sizing 3, 5.2.1 and
// 5.2.2). Every size is Chromium's for a picture of 120 by 40 pixels.
func TestPercentageWidth_InContainersSizedByContent(t *testing.T) {
	block := func(mods ...func(*css.Style)) func(...*Node) (*Node, *Node) {
		return func(kids ...*Node) (*Node, *Node) {
			c := el(sty(mods...), kids...)
			return c, c
		}
	}
	// wrapped puts a plain block holding the kids in a container of mods.
	wrapped := func(mods ...func(*css.Style)) func(...*Node) (*Node, *Node) {
		return func(kids ...*Node) (*Node, *Node) {
			in := el(sty(), kids...)
			return el(sty(mods...), in), in
		}
	}
	cell := func(tm ...func(*css.Style)) func(...*Node) (*Node, *Node) {
		return func(kids ...*Node) (*Node, *Node) {
			c := part(css.TableCell, nil, kids...)
			return table(tm, tr(nil, c)), c
		}
	}
	captioned := func(kids ...*Node) (*Node, *Node) {
		c := caption(nil, kids...)
		return table(nil, c, tr(nil, td(nil, "xx"))), c
	}
	column := func(s *css.Style) { s.FlexDirection, s.AlignItems = css.FlexColumn, css.BoxAlign(css.BoxFlexStart) }
	autoAuto := func(s *css.Style) { s.JustifyContent = css.BoxAlign(css.BoxStart) }
	keyword := func(k css.DimKind) func(*css.Style) { return widthDim(css.Dimension{Kind: k}) }
	containers := []struct {
		name string
		make func(...*Node) (*Node, *Node)
	}{
		{"float", block(float(css.FloatLeft))},
		{"inline block", block(display(css.InlineBlock))},
		{"absolute", block(position(css.Absolute))},
		{"fixed", block(position(css.Fixed))},
		{"table cell", cell()},
		{"flex row", wrapped(display(css.Flex))},
		{"flex column", wrapped(display(css.Flex), column)},
		{"inline flex", wrapped(display(css.InlineFlex))},
		{"grid", wrapped(display(css.Grid), autoAuto)},
		{"inline grid", wrapped(display(css.InlineGrid))},
		{"fit-content", block(keyword(css.FitContent))},
		{"max-content", block(keyword(css.MaxContent))},
		{"nested", wrapped(float(css.FloatLeft))},
	}
	calc := css.Dimension{Kind: css.Calc, Value: px(-10), Fraction: 1}
	pictures := []struct {
		name string
		mods []func(*css.Style)
		// wide is the picture's size and its container's width in a page
		// of 400 pixels, narrow in one of 60.
		wide, narrow [3]float64
	}{
		{"max-width 100%", []func(*css.Style){maxWidth(pct(1))}, [3]float64{120, 40, 120}, [3]float64{60, 20, 60}},
		{"max-width 50%", []func(*css.Style){maxWidth(pct(0.5))}, [3]float64{60, 20, 120}, [3]float64{30, 10, 60}},
		{"max-width calc", []func(*css.Style){maxWidth(calc)}, [3]float64{110, 110.0 / 3, 120}, [3]float64{50, 50.0 / 3, 60}},
		{"width 100%", []func(*css.Style){widthDim(pct(1))}, [3]float64{120, 40, 120}, [3]float64{60, 20, 60}},
		{"width 50%", []func(*css.Style){widthDim(pct(0.5))}, [3]float64{60, 20, 120}, [3]float64{30, 10, 60}},
		{"width 100%, max-width 80px", []func(*css.Style){widthDim(pct(1)), maxWidth(css.Pts(px(80)))}, [3]float64{80, 80.0 / 3, 80}, [3]float64{60, 20, 60}},
		{"width 200px, max-width 100%", []func(*css.Style){width(200), maxWidth(pct(1))}, [3]float64{200, 200.0 / 3, 200}, [3]float64{60, 20, 60}},
		{"max-width 100%, height 60px", []func(*css.Style){maxWidth(pct(1)), height(60)}, [3]float64{180, 60, 180}, [3]float64{60, 60, 60}},
		{"max-width 100%, min-width 70px", []func(*css.Style){maxWidth(pct(1)), minWidth(css.Pts(px(70)))}, [3]float64{120, 40, 120}, [3]float64{70, 70.0 / 3, 70}},
		{"min-width 50%", []func(*css.Style){minWidth(pct(0.5))}, [3]float64{120, 40, 120}, [3]float64{120, 40, 120}},
		{"max-width 80px", []func(*css.Style){maxWidth(css.Pts(px(80)))}, [3]float64{80, 80.0 / 3, 80}, [3]float64{80, 80.0 / 3, 80}},
	}
	check := func(t *testing.T, build func(...*Node) (*Node, *Node), mods []func(*css.Style), w float64, want [3]float64) {
		t.Helper()
		img := &Node{Kind: Replaced, Style: inlineSty(mods...), Picture: pic(color.NRGBA{R: 255, A: 255}, 120, 40)}
		outer, holder := build(img)
		rb := boxes(t, doc(outer), page(w, 400))
		b, c := findNode(rb, img), findNode(rb, holder)
		if b == nil || c == nil {
			t.Fatal("no box for the picture or its container")
		}
		if got := [3]float64{b.w / css.Pt, b.h / css.Pt, c.w / css.Pt}; !near(got[0], want[0]) || !near(got[1], want[1]) || !near(got[2], want[2]) {
			t.Errorf("page %v wide: picture and container width %v, want %v", w, got, want)
		}
	}
	for _, c := range containers {
		for _, p := range pictures {
			t.Run(c.name+"/"+p.name, func(t *testing.T) {
				check(t, c.make, p.mods, 400, p.wide)
				// A max-content width does not follow the page's.
				if c.name != "max-content" {
					check(t, c.make, p.mods, 60, p.narrow)
				}
			})
		}
	}
	full := []func(*css.Style){maxWidth(pct(1))}
	vertical := func(s *css.Style) { s.WritingMode = css.VerticalRL }
	for _, tt := range []struct {
		name string
		make func(...*Node) (*Node, *Node)
		mods []func(*css.Style)
		want [3]float64
	}{
		// A container of a definite width gives the percentage its
		// reference whatever it holds.
		{"definite width", block(float(css.FloatLeft), width(300)), full, [3]float64{120, 40, 300}},
		{"narrow definite width", block(float(css.FloatLeft), width(60)), full, [3]float64{60, 20, 60}},
		{"block", block(), []func(*css.Style){maxWidth(pct(0.25))}, [3]float64{100, 100.0 / 3, 400}},
		// A caption widens its table by its min-content width alone, 0
		// here: the cell sizes it.
		{"caption", captioned, full, [3]float64{20, 20.0 / 3, 20}},
		{"fixed table", cell(width(60), func(s *css.Style) { s.TableLayout = css.TableFixed }), full, [3]float64{60, 20, 60}},
		// The min-content width of a picture that shrinks is 0, so what
		// stands beside it sizes the container.
		{"min-content alone", block(keyword(css.MinContent)), full, [3]float64{0, 0, 0}},
		{"min-content with text", func(kids ...*Node) (*Node, *Node) {
			return block(keyword(css.MinContent))(append(kids, txt(sty(), "xx"))...)
		}, full, [3]float64{20, 20.0 / 3, 20}},
		{"min-content, max-width calc", block(keyword(css.MinContent)), []func(*css.Style){maxWidth(calc)}, [3]float64{0, 0, 0}},
		{"min-content, width calc", block(keyword(css.MinContent)), []func(*css.Style){widthDim(calc)}, [3]float64{0, 0, 0}},
		// The width of a vertical picture in a horizontal flow is its
		// block size, which does not shrink.
		{"min-content, vertical picture", block(keyword(css.MinContent)), []func(*css.Style){widthDim(pct(1)), vertical}, [3]float64{120, 40, 120}},
		{"min-content, vertical picture, max-width", block(keyword(css.MinContent)), []func(*css.Style){maxWidth(pct(1)), vertical}, [3]float64{120, 40, 120}},
		{"with text", func(kids ...*Node) (*Node, *Node) {
			return block(float(css.FloatLeft))(append(kids, txt(sty(), "xx"))...)
		}, full, [3]float64{120, 40, 140}},
		{"two in a row", func(kids ...*Node) (*Node, *Node) {
			return block(float(css.FloatLeft))(kids[0], &Node{Kind: Replaced, Style: kids[0].Style, Picture: kids[0].Picture})
		}, full, [3]float64{120, 40, 240}},
		{"in a link", func(kids ...*Node) (*Node, *Node) {
			return block(float(css.FloatLeft))(el(inlineSty(), kids...))
		}, full, [3]float64{120, 40, 120}},
	} {
		t.Run(tt.name, func(t *testing.T) { check(t, tt.make, tt.mods, 400, tt.want) })
	}
}

// A picture without a natural size takes the default object width, 300
// pixels, when a percentage width is measured (CSS 2.1, 10.3.2), and
// follows its container when its width is auto.
func TestPercentageWidth_PictureWithoutNaturalSize(t *testing.T) {
	calc := css.Dimension{Kind: css.Calc, Value: px(-10), Fraction: 1}
	high := &Picture{Width: px(120), Height: px(40), NoNaturalWidth: true, Vector: func(context.Context, typeset.Rect) []typeset.Fragment { return nil }}
	vector := func(w, h float64, noRatio bool) *Picture {
		return &Picture{Width: px(w), Height: px(h), NoNaturalWidth: true, NoNaturalHeight: true, NoRatio: noRatio, Vector: func(context.Context, typeset.Rect) []typeset.Fragment { return nil }}
	}
	for _, tt := range []struct {
		name string
		pic  *Picture
		mods []func(*css.Style)
		page float64
		want [2]float64
	}{
		{"wide", vector(300, 100, false), []func(*css.Style){widthDim(pct(1))}, 400, [2]float64{300, 100}},
		{"tall", vector(50, 150, false), []func(*css.Style){widthDim(pct(1))}, 400, [2]float64{300, 900}},
		{"half", vector(300, 100, false), []func(*css.Style){widthDim(pct(0.5))}, 400, [2]float64{150, 50}},
		{"calc", vector(300, 100, false), []func(*css.Style){widthDim(calc)}, 400, [2]float64{290, 290.0 / 3}},
		{"natural height", high, []func(*css.Style){widthDim(pct(1))}, 400, [2]float64{120, 40}},
		{"narrow", vector(300, 100, false), []func(*css.Style){widthDim(pct(1))}, 60, [2]float64{60, 20}},
		{"max-width", vector(300, 100, false), []func(*css.Style){widthDim(pct(1)), maxWidth(css.Pts(px(80)))}, 400, [2]float64{80, 80.0 / 3}},
		{"max-height", vector(50, 150, false), []func(*css.Style){widthDim(pct(1)), func(s *css.Style) { s.MaxHeight = css.Pts(px(60)) }}, 400, [2]float64{20, 60}},
		{"auto width", vector(300, 100, false), nil, 400, [2]float64{0, 0}},
		{"preferred ratio", vector(300, 150, true), []func(*css.Style){widthDim(pct(1)), ratio(3, 1)}, 400, [2]float64{300, 100}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			img := &Node{Kind: Replaced, Style: inlineSty(tt.mods...), Picture: tt.pic}
			b := findNode(boxes(t, doc(el(sty(float(css.FloatLeft)), img)), page(tt.page, 2000)), img)
			if got := [2]float64{b.w / css.Pt, b.h / css.Pt}; !near(got[0], tt.want[0]) || !near(got[1], tt.want[1]) {
				t.Errorf("picture %v, want %v", got, tt.want)
			}
		})
	}
}
