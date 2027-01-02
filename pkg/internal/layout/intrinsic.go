package layout

import (
	"github.com/gotenberg/litho/pkg/internal/css"
)

// edgesOf returns the padding, border widths and margins of b against the
// containing block width cbw, an auto margin as 0, without setting them.
func edgesOf(b *box, cbw float64) (pd, bd, m [4]float64) {
	st := b.st
	for s := range 4 {
		pd[s] = max(resolve(st.Padding[s], cbw), 0)
		if bs := st.Border[s].Style; bs != css.BorderNone && bs != css.BorderHidden {
			bd[s] = max(clamp(st.Border[s].Width), 0)
		}
		m[s] = resolve(st.Margin[s], cbw)
	}
	return pd, bd, m
}

// intrinsic returns the min- and max-content widths of b's content box
// (CSS Sizing 3, 5.1), memoized: a percentage width counts as auto, a
// fixed one as itself, a sizing keyword as [keywordIntrinsic] says, and
// min-width and max-width apply.
func (e *engine) intrinsic(b *box) (float64, float64) {
	if b.measured {
		return b.minW, b.maxW
	}
	b.measured = true
	src := b.sizeSrc()
	var lo, hi, clo, chi float64
	pd, bd, _ := edgesOf(b, 0)
	edges := pd[css.Left] + pd[css.Right] + bd[css.Left] + bd[css.Right]
	if b.kind == kindReplaced {
		w := 0.0
		if src.Width.Kind == css.Points {
			w = max(clamp(src.Width.Value), 0)
			if src.BoxSizing == css.BorderBox {
				w = max(w-edges, 0)
			}
		} else if b.picture != nil {
			// The box carries b's padding and borders, which a
			// border-box min or max size takes out (CSS UI 3, 4.1).
			w, _ = e.replacedSize(&box{st: autoWidth(src), picture: defaultSized(src, b.picture), kind: kindReplaced, pd: pd, bd: bd}, cblock{})
		}
		lo, hi = w, w
		if shrinksToNothing(src) && !e.acrossFlow(b) {
			lo = 0
		}
	} else {
		lo, hi = formatterFor(b).intrinsic(e, b)
		if isControl(b) && src.Width.HasPercent() && !e.acrossFlow(b) {
			lo, hi = e.cyclicControlWidths(b, lo, hi)
		} else {
			lo, hi = containedWidths(b, src, lo, hi)
		}
		lo, hi = ratioIntrinsic(b, src, pd, bd, lo, hi)
		clo, chi = lo, hi
		if src.Width.Kind == css.Points {
			w := max(clamp(src.Width.Value), 0)
			if src.BoxSizing == css.BorderBox {
				w = max(w-edges, 0)
			}
			lo, hi = w, w
		}
		lo, hi = keywordWidth(src, lo, hi, clo, chi, edges)
		if src.Width.SizeCalc() {
			// A calc-size() width contributes its calculation of the
			// contribution its basis makes (CSS Sizing 4, 7.1).
			borderBox := src.BoxSizing == css.BorderBox
			lo, hi = throughCalc(src.Width, lo, edges, borderBox, 0), throughCalc(src.Width, hi, edges, borderBox, 0)
		}
	}
	if src.MaxWidth.Kind == css.Points {
		mx := clamp(src.MaxWidth.Value)
		if src.BoxSizing == css.BorderBox {
			mx -= edges
		}
		lo, hi = min(lo, max(mx, 0)), min(hi, max(mx, 0))
	}
	if k := src.MinWidth.Kind; k == css.Points || k == css.Calc {
		// A percentage of a min-width resolves against zero here (CSS
		// Sizing 3, 5.2.1c), and so does that of a calculation.
		mn := clamp(src.MinWidth.Resolve(0))
		if src.BoxSizing == css.BorderBox {
			mn -= edges
		}
		lo, hi = max(lo, mn), max(hi, mn)
	}
	if hasSizing(src) && b.kind != kindReplaced {
		lo, hi = keywordIntrinsic(src, lo, hi, clo, chi, edges)
	}
	hi = max(hi, lo)
	b.minW, b.maxW = lo, hi
	return lo, hi
}

// autoWidth returns a copy of st whose width is auto and whose max-width
// is none when it holds a percentage, for measuring a box whose
// percentages have no reference yet (CSS Sizing 3, 5.2.1a).
func autoWidth(st *css.Style) *css.Style {
	c := *st
	c.Width = css.Dimension{Kind: css.Auto}
	if c.MaxWidth.HasPercent() {
		c.MaxWidth = css.Dimension{Kind: css.None}
	}
	return &c
}

// shrinksToNothing reports whether a replaced box of computed style st has a
// min-content contribution of 0: a percentage in its width or max-width
// lets it shrink with its container (CSS Sizing 3, 5.2.2).
func shrinksToNothing(st *css.Style) bool {
	return st.Width.HasPercent() || st.MaxWidth.HasPercent()
}

// acrossFlow reports whether b is horizontal in a vertical flow or vertical
// in a horizontal one (CSS Writing Modes 4, 7.3). The width of such a box
// in the flow is its block size, which a percentage does not compress.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.18.1 keeps a picture
//     120 pixels wide of width: 100% and writing-mode: vertical-rl at 120
//     pixels in a horizontal box of width: min-content, and narrows it to
//     nothing without the writing mode.
func (e *engine) acrossFlow(b *box) bool {
	return b.st.WritingMode.Vertical() != e.frameOf(b).Vertical()
}

// defaultSized returns the picture pic of a replaced box of computed style
// st as its width is measured: one without a natural size, such as an SVG
// that states only its ratio, takes the default object width, 300 CSS
// pixels (CSS 2.1, 10.3.2), when the width of st holds a percentage. pic
// itself in every other case: an auto width then follows the container.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.18.1 floats an SVG of
//     viewBox 0 0 120 40 and width: 100% 300 by 100 pixels, one of viewBox
//     0 0 40 120 300 by 900, and either of width: auto at 0.
func defaultSized(st *css.Style, pic *Picture) *Picture {
	if !st.Width.HasPercent() || !pic.NoNaturalWidth || !pic.NoNaturalHeight {
		return pic
	}
	c := *pic
	c.Width, c.NoNaturalWidth = defaultObjectWidth, false
	if r := pictureRatio(pic); r > 0 {
		c.Height = c.Width / r
	}
	return &c
}

// defaultObjectWidth is the width of a replaced box that nothing else
// sizes, 300 CSS pixels (CSS 2.1, 10.3.2).
const defaultObjectWidth = 300 * css.Pt

// cyclicControlWidths returns the min- and max-content widths of the form
// control b, whose width holds a percentage of the container being
// measured and whose content takes lo and hi. The default width of b, or
// its contain-intrinsic-width under size containment, stands for its
// content, and the min-content width of a control that compresses is what
// its width comes to against 0 (CSS Sizing 3, 5.2.2). A control that its
// content or the user agent sheet sizes keeps lo and hi.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.18.1 floats every
//     control of width: 100% as wide as one of width: auto but a color
//     well, a progress bar and a meter, and a text field of width:
//     calc(50% + 10px) takes 10 pixels and its padding and borders in a box
//     of width: min-content. A percentage max-width compresses no control.
func (e *engine) cyclicControlWidths(b *box, lo, hi float64) (float64, float64) {
	src := b.sizeSrc()
	st := e.controlStyle(b.node.Control, autoWidth(src), b.lang)
	if st.Width.Kind != css.Points {
		return containedWidths(b, src, lo, hi)
	}
	edges := boxSizingEdges(st, true)
	w := max(st.Width.Value-edges, 0)
	lo, hi = containedWidths(b, src, w, w)
	if compresses(b.node.Control.Kind) {
		lo = max(src.Width.Resolve(0)-edges, 0)
	}
	return lo, hi
}

// compresses reports whether the min-content width of a control of kind k
// gives way to a percentage width: that of a control whose default width is
// only a convenient length, such as a number of characters, the longest
// option or the length of a track. A control that is as wide as the parts it
// shows, the mark of a check box or the fields of a date, keeps its width.
// CSS Sizing 3, 5.2.2 names selects, text areas and the inputs that are not
// like buttons, which it says vary with the user agent.
//
// # Corpus evidence
//
//   - probe, html: in a box of width: min-content, Chromium of
//     gotenberg/gotenberg:9.18.1 narrows text fields, text areas, ranges,
//     file controls, drop-down and list boxes of width: 100% to their
//     padding and borders, and keeps check boxes and radio buttons 13
//     pixels wide and date, month, week, time and local date and time
//     fields at their default width.
func compresses(k ControlKind) bool {
	switch k { //nolint:exhaustive // the other controls keep their width
	case ControlTextField, ControlTextArea, ControlDropDown, ControlListBox, ControlRange, ControlFile:
		return true
	}
	return false
}

// contribution returns the min- and max-content contributions of b to its
// containing block: its margin box at its intrinsic widths (CSS Sizing 3,
// 5.2), auto margins counting as 0 and percentages resolving against 0.
func (e *engine) contribution(b *box) (float64, float64) {
	if b.kind == kindText || b.kind == kindBreak || b.kind == kindInline || b.abs || isLeader(b) {
		// A leader takes the room a line leaves: it contributes nothing
		// of its own (CSS Generated Content 3, leader()).
		// An absolutely positioned box is out of flow: it contributes
		// nothing (CSS Sizing 3, 5.2).
		return 0, 0
	}
	lo, hi := e.intrinsic(b)
	pd, bd, m := edgesOf(b, 0)
	out := pd[css.Left] + pd[css.Right] + bd[css.Left] + bd[css.Right]
	for _, s := range []css.Side{css.Left, css.Right} {
		if b.st.Margin[s].IsLength() && !wrapDistances(b) {
			out += m[s]
		}
	}
	return lo + out, hi + out
}

// wrapDistances reports a floating table laid out by Word's rules
// (css.Style.WordRules), whose horizontal margins are the distances the
// text keeps from it (ECMA-376 Part 1, 17.4.58 leftFromText and
// rightFromText): they keep the text away and take no part in the widths
// of the table or of the cell holding it.
//
// # Corpus evidence
//
//   - probe, docx: n01 and n02-docx-nested-tables F1, F2 (compatibility
//     modes 15 and 14): Word prints a floating table of rightFromText 720
//     in an autofit cell 139.2 pt wide at the cell's text width, its grid
//     139.2 or 250 pt, and the cell 150 pt as its grid says.
//   - libreoffice/docx ooxmlexport/fdo74357.docx: the outer table's right
//     border 8.65 pt right of Word's by the inner table's rightFromText.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/O12_templates/BingoSheet_TP10220238.dotx:
//     9.0 pt right of Word's by rightFromText.
func wrapDistances(b *box) bool {
	return b.tpart == partWrapper && b.float != css.FloatNone && b.st.WordRules > 0
}
