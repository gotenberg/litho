package slides

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// sizedColors are the backgrounds of the slides of [sizedDeck].
var sizedColors = []css.Color{{R: 1, A: 1}, {G: 1, A: 1}, {B: 1, A: 1}}

// sizedDeck returns a deck of 720 by 540 points whose three slides are of the
// sizes returned, the first the deck's, each with a background of its own
// color and, near its bottom right corner, a link, a form field and a comment.
func sizedDeck() (*Document, [][2]float64) {
	sizes := [][2]float64{{720, 540}, {400, 700}, {900, 300}}
	face := func(_ context.Context, box typeset.Rect) (typeset.Rect, []typeset.Fragment, []typeset.Fragment) {
		return box, nil, nil
	}
	doc := deck()
	for i, size := range sizes {
		w, h := size[0], size[1]
		s := &Slide{
			Background: Fill{Kind: FillSolid, Color: sizedColors[i]}, HasNotes: true,
			Shapes:   []*Shape{{Box: typeset.Rect{X: w - 60, Y: h - 40, Width: 50, Height: 30}, Href: "https://example.com/"}},
			Fields:   []FormField{{Box: typeset.Rect{X: w - 120, Y: h - 40, Width: 50, Height: 30}, Face: face}},
			Comments: []Comment{{Comment: &typeset.Comment{Text: "c"}, At: typeset.Rect{X: w - 5, Y: h - 5, Width: 10, Height: 10}}},
		}
		if i > 0 {
			s.Width, s.Height = w, h
		}
		doc.Slides = append(doc.Slides, s)
	}
	return doc, sizes
}

// slidePicture returns where pg paints the background of the i-th slide of a
// [sizedDeck].
func slidePicture(t *testing.T, pg *typeset.Page, i int) typeset.Rect {
	t.Helper()
	var all []placedPath
	paths(pg.Content, typeset.Identity, &all)
	for _, p := range all {
		if p.p.Fill != nil && p.p.Fill.Color == typeset.Color(sizedColors[i]) {
			return p.bounds()
		}
	}
	t.Fatalf("no background of slide %d", i+1)
	return typeset.Rect{}
}

// onPicture returns the box r of a slide of the size given where its picture p
// shows it.
func onPicture(p typeset.Rect, size [2]float64, r typeset.Rect) typeset.Rect {
	k := p.Width / size[0]
	return typeset.Rect{X: p.X + r.X*k, Y: p.Y + r.Y*k, Width: r.Width * k, Height: r.Height * k}
}

// TestConvert_SlidesOfTheirOwnSize checks that each slide prints on a page of
// its own size, or scaled down and centered on the paper asked for, turned to
// each slide when asked, with its link, its form field and its comment at
// their places.
func TestConvert_SlidesOfTheirOwnSize(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		opts  office.Options
		pages [3][2]float64
	}{
		{name: "as they are", pages: [3][2]float64{{720, 540}, {400, 700}, {900, 300}}},
		{name: "landscape", opts: office.Options{Landscape: true}, pages: [3][2]float64{{720, 540}, {700, 400}, {900, 300}}},
		{name: "portrait", opts: office.Options{Portrait: true}, pages: [3][2]float64{{540, 720}, {400, 700}, {300, 900}}},
		{name: "paper", opts: office.Options{PageWidth: 300, PageHeight: 400}, pages: [3][2]float64{{300, 400}, {300, 400}, {300, 400}}},
		{name: "paper turned to each", opts: office.Options{PageWidth: 300, PageHeight: 400, KeepOrientation: true}, pages: [3][2]float64{{400, 300}, {300, 400}, {400, 300}}},
	} {
		doc, sizes := sizedDeck()
		out := convert(t, doc, tc.opts)
		if len(out.Pages) != len(sizes) {
			t.Fatalf("%s: %d pages", tc.name, len(out.Pages))
		}
		for i, pg := range out.Pages {
			pw, ph := tc.pages[i][0], tc.pages[i][1]
			w, h := sizes[i][0], sizes[i][1]
			if pg.Width != pw || pg.Height != ph {
				t.Errorf("%s: page %d is %v by %v, want %v by %v", tc.name, i+1, pg.Width, pg.Height, pw, ph)
			}
			k := min(pw/w, ph/h, 1)
			p := slidePicture(t, pg, i)
			if want := (typeset.Rect{X: (pw - w*k) / 2, Y: (ph - h*k) / 2, Width: w * k, Height: h * k}); !rectNear(p, want, 1e-6) {
				t.Errorf("%s: slide %d paints %+v, want %+v", tc.name, i+1, p, want)
			}
			if want := onPicture(p, sizes[i], typeset.Rect{X: w - 60, Y: h - 40, Width: 50, Height: 30}); len(pg.Links) != 1 || !rectNear(pg.Links[0].Rect, want, 1e-6) {
				t.Errorf("%s: links of page %d %+v, want one at %+v", tc.name, i+1, pg.Links, want)
			}
			if want := onPicture(p, sizes[i], typeset.Rect{X: w - 120, Y: h - 40, Width: 50, Height: 30}); len(pg.Fields) != 1 || !rectNear(pg.Fields[0].Rect, want, 1e-6) {
				t.Errorf("%s: fields of page %d %+v, want one at %+v", tc.name, i+1, pg.Fields, want)
			}
			// The marker stays on its slide.
			if want := onPicture(p, sizes[i], typeset.Rect{X: w - 10, Y: h - 10, Width: 10, Height: 10}); len(pg.Comments) != 1 || !rectNear(pg.Comments[0].At, want, 1e-6) {
				t.Errorf("%s: comments of page %d %+v, want one at %+v", tc.name, i+1, pg.Comments, want)
			}
		}
	}
}

// TestConvert_NotesOfSlidesOfTheirOwnSize checks that a notes page keeps its
// size whatever its slide's, and shows the slide whole, in its own
// proportions, as large as its box holds it and centered there, with the link
// at its place when the notes pages print alone.
func TestConvert_NotesOfSlidesOfTheirOwnSize(t *testing.T) {
	t.Parallel()
	area := typeset.Rect{X: 90, Y: 54, Width: 360, Height: 270}
	for _, notes := range []models.Notes{models.NotesAfterSlides, models.NotesOnly} {
		doc, sizes := sizedDeck()
		doc.NotesWidth, doc.NotesHeight, doc.NotesSlideBox = 540, 720, area
		pages := convert(t, doc, office.Options{Notes: notes}).Pages
		if notes == models.NotesAfterSlides {
			pages = pages[len(sizes):]
		}
		for i, pg := range pages {
			w, h := sizes[i][0], sizes[i][1]
			if pg.Width != 540 || pg.Height != 720 {
				t.Errorf("%v: notes page %d is %v by %v", notes, i+1, pg.Width, pg.Height)
			}
			k := min(area.Width/w, area.Height/h)
			p := slidePicture(t, pg, i)
			if want := (typeset.Rect{X: area.X + (area.Width-w*k)/2, Y: area.Y + (area.Height-h*k)/2, Width: w * k, Height: h * k}); !rectNear(p, want, 1e-6) {
				t.Errorf("%v: slide %d paints %+v, want %+v", notes, i+1, p, want)
			}
			if notes == models.NotesAfterSlides {
				continue
			}
			if want := onPicture(p, sizes[i], typeset.Rect{X: w - 60, Y: h - 40, Width: 50, Height: 30}); len(pg.Links) != 1 || !rectNear(pg.Links[0].Rect, want, 1e-6) {
				t.Errorf("links of notes page %d %+v, want one at %+v", i+1, pg.Links, want)
			}
		}
	}
}

// TestConvert_HandoutsOfSlidesOfTheirOwnSize checks that a handout page of
// slides of several sizes keeps its size and the grid of a deck of one size:
// each slide is centered in the cell it would have there, whole and in its own
// proportions, as large as the cell holds it, its link at its place, and the
// rules for its notes are of its size in the cell beside it.
func TestConvert_HandoutsOfSlidesOfTheirOwnSize(t *testing.T) {
	t.Parallel()
	for _, per := range []int{1, 2, 3, 4, 6, 9} {
		for _, landscape := range []bool{false, true} {
			doc, sizes := sizedDeck()
			doc.HandoutWidth, doc.HandoutHeight = 540, 720
			doc.HandoutMargins = [4]float64{10, 20, 30, 40}
			pages := convert(t, doc, office.Options{Handouts: per, Landscape: landscape}).Pages
			w, h := 540.0, 720.0
			if landscape {
				w, h = h, w
			}
			// The cells, from what a slide much wider and one much higher than
			// a cell take of each.
			wide, _ := handoutAreas(w, h, doc.HandoutMargins, 1000, 1, per)
			high, _ := handoutAreas(w, h, doc.HandoutMargins, 1, 1000, per)
			for i, size := range sizes {
				pg, c := pages[i/per], i%per
				if pg.Width != w || pg.Height != h {
					t.Errorf("%d a page: page %v by %v, want %v by %v", per, pg.Width, pg.Height, w, h)
				}
				k := min(wide[c].Width/size[0], high[c].Height/size[1])
				p := slidePicture(t, pg, i)
				want := typeset.Rect{Width: size[0] * k, Height: size[1] * k}
				want.X, want.Y = wide[c].X+(wide[c].Width-want.Width)/2, high[c].Y+(high[c].Height-want.Height)/2
				if !rectNear(p, want, 1e-6) {
					t.Errorf("%d a page, landscape %v: slide %d paints %+v, want %+v", per, landscape, i+1, p, want)
				}
				if want := onPicture(p, size, typeset.Rect{X: size[0] - 60, Y: size[1] - 40, Width: 50, Height: 30}); len(pg.Links) <= c || !rectNear(pg.Links[c].Rect, want, 1e-6) {
					t.Errorf("%d a page: links %+v, want one at %+v", per, pg.Links, want)
				}
				if per != 3 {
					continue
				}
				lines := ruledPaths(pg.Content)
				if len(lines) != len(sizes) {
					t.Fatalf("%d slides have rules for their notes", len(lines))
				}
				if r := (placedPath{lines[c], typeset.Identity}).bounds(); !near(r.Width, p.Width, 1e-6) || !near(r.Y+r.Height, p.Y+p.Height, 1e-6) && !near(r.X, p.X, 1e-6) {
					t.Errorf("landscape %v: slide %d at %+v has its rules at %+v", landscape, i+1, p, r)
				}
			}
		}
	}
}

// TestConvert_EffectsOnASlideOfItsOwnSize checks that the blurred shadow of a
// shape lies on the page of its slide past the size of the deck, as it does in
// a deck of the slide's size.
func TestConvert_EffectsOnASlideOfItsOwnSize(t *testing.T) {
	t.Parallel()
	shadow := func(doc *Document) typeset.Rect {
		s := &Shape{
			Box: typeset.Rect{X: 1000, Y: 700, Width: 100, Height: 100}, Fill: Fill{Kind: FillSolid, Color: red},
			Shadow: &Shadow{Color: css.Color{A: 1}, Opacity: 1, Blur: 10, OffsetX: 10},
		}
		doc.Slides = []*Slide{{Width: 1200, Height: 900, Shapes: []*Shape{s}}}
		var all []placed
		flatten(convert(t, doc, office.Options{}).Pages[0].Content, typeset.Identity, 1, &all)
		for _, p := range all {
			if p.img != nil {
				return p.bounds()
			}
		}
		return typeset.Rect{}
	}
	want := shadow(&Document{Width: 1200, Height: 900})
	if got := shadow(deck()); want.Width == 0 || got != want {
		t.Errorf("the shadow lies at %+v, want %+v", got, want)
	}
}

// TestConvert_PageUnderTheShortest checks that a page shorter or narrower than
// 3 points is grown to them, with what it holds in its middle and a warning: a
// slide's, a notes page's, a handout's, and the blank page of a show of no
// slide.
func TestConvert_PageUnderTheShortest(t *testing.T) {
	t.Parallel()
	const warning = "is grown to 3 points a side, the PDF minimum"
	painted := Fill{Kind: FillSolid, Color: sizedColors[0]}
	doc := deck(&Slide{Width: 1, Height: 700, Background: painted})
	out := convert(t, doc, office.Options{})
	pg := out.Pages[0]
	if got, want := slidePicture(t, pg, 0), (typeset.Rect{X: 1, Width: 1, Height: 700}); pg.Width != 3 || pg.Height != 700 || !rectNear(got, want, 1e-9) || len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0].Message, "a page of 1.00 by 700.00 points "+warning) {
		t.Errorf("a page of %v by %v painted %+v, warnings %+v; want 3 by 700 painted %+v", pg.Width, pg.Height, got, out.Warnings, want)
	}
	doc.NotesWidth, doc.NotesHeight, doc.HandoutWidth, doc.HandoutHeight = 500, 1e-9, 500, 1e-9
	hidden := deck(&Slide{Hidden: true})
	hidden.Width, hidden.Height = 500, 1e-9
	for name, tc := range map[string]struct {
		doc  *Document
		opts office.Options
	}{
		"notes":    {doc, office.Options{Notes: models.NotesOnly}},
		"handouts": {doc, office.Options{Handouts: 2}},
		"no slide": {hidden, office.Options{}},
	} {
		out := convert(t, tc.doc, tc.opts)
		if pg := out.Pages[0]; pg.Width != 500 || pg.Height != 3 || !slices.ContainsFunc(out.Warnings, func(w typeset.Warning) bool { return strings.Contains(w.Message, warning) }) {
			t.Errorf("%s: a page of %v by %v, warnings %+v; want 500 by 3 and one", name, pg.Width, pg.Height, out.Warnings)
		}
	}
}

// TestConvert_ShapesOfALongSlide checks that a slide longer than coordinates go
// on others draws what lies on it, its shapes, one that passes both its ends
// among them, its text, its tables and its links, and that a slide after it leaves out what lies as far.
func TestConvert_ShapesOfALongSlide(t *testing.T) {
	t.Parallel()
	const far = maxCoordinate + 1000
	at := func(x, w float64) *Shape {
		return &Shape{Kind: KindGeometry, Name: "far", Box: typeset.Rect{X: x, Y: 100, Width: w, Height: 50}, Fill: Fill{Kind: FillSolid, Color: sizedColors[0]}, Line: Line{Color: sizedColors[1], Width: 1}, Href: "https://example.com/"}
	}
	table := &Shape{Kind: KindTable, Box: typeset.Rect{Y: 300, Width: 1 << 20, Height: 50}, Table: &Table{ColumnWidths: []float64{1 << 20}, Rows: []TableRow{{Height: 50, Cells: []TableCell{{Fill: Fill{Kind: FillSolid, Color: sizedColors[1]}}}}}}}
	child := at(far, 100)
	group := &Shape{Kind: KindGroup, Box: child.Box, Child: child.Box, Kids: []*Shape{child}}
	whole := at(-1<<18, 3<<19)
	whole.Text = &TextBody{Paragraphs: []Paragraph{para("whole", arial(20))}, Wrap: true}
	out := convert(t, deck(&Slide{Width: 1 << 20, Height: 900, Shapes: []*Shape{at(1<<20-100, 200), whole, group, table}}, &Slide{Shapes: []*Shape{at(far, 100)}}), office.Options{})
	var all []placed
	flatten(out.Pages[0].Content, typeset.Identity, 1, &all)
	texts := runs(out.Pages[0])
	var filled []typeset.Rect
	for _, p := range all {
		if p.path != nil && p.path.Fill != nil {
			filled = append(filled, p.bounds())
		}
	}
	want := []typeset.Rect{{X: 1<<20 - 100, Y: 100, Width: 200, Height: 50}, {X: -1 << 18, Y: 100, Width: 3 << 19, Height: 50}, {X: far, Y: 100, Width: 100, Height: 50}, {Y: 300, Width: 1 << 20, Height: 50}}
	if !slices.EqualFunc(filled, want, func(a, b typeset.Rect) bool { return rectNear(a, b, 1e-6) }) || len(texts) != 1 || texts[0].text != "whole" || len(out.Pages[0].Links) != 3 {
		t.Errorf("the long slide paints %+v, %+v and %d links, want %+v", filled, texts, len(out.Pages[0].Links), want)
	}
	if len(out.Pages[1].Content) != 0 || len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0].Message, "too far from its slide") {
		t.Errorf("the other slide paints %d fragments, warnings %+v", len(out.Pages[1].Content), out.Warnings)
	}
}

// TestConvert_SlideLongerThanAPaper checks that a slide of its own size past
// 14,400 points prints on a page of that size, scaled down past the limit of
// the file's version, with a warning, and on a paper asked for, and that the
// scale its content stream holds fills the page and cuts nothing.
func TestConvert_SlideLongerThanAPaper(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		opts office.Options
		// w and h are the slide's sides, 900 points for none, page its page's.
		w, h float64
		page [2]float64
		warn string
	}{
		{name: "six meters", w: 17000, page: [2]float64{17000, 900}},
		{name: "the longest page", w: 1 << 20, page: [2]float64{1 << 20, 900}},
		{name: "past it", w: 1 << 21, page: [2]float64{1 << 20, 900}, warn: "a slide of 2097152 by 900 points prints on a page of 1048576 points a side at most, scaled down to fit it"},
		{name: "past it, upright", w: 900, h: 1 << 21, page: [2]float64{900, 1 << 20}, warn: "a slide of 900 by 2097152 points prints on a page of 1048576 points a side at most, scaled down to fit it"},
		{name: "PDF 1.4", w: 40000, opts: office.Options{FittedLimit: 32767}, page: [2]float64{32767, 900}, warn: "a slide of 40000 by 900 points prints on a page of 32767 points a side at most, scaled down to fit it"},
		{name: "on a paper", w: 17000, opts: office.Options{PageWidth: 850, PageHeight: 600}, page: [2]float64{850, 600}},
		{name: "300 meters on a paper", w: 850394, opts: office.Options{PageWidth: 792, PageHeight: 612}, page: [2]float64{792, 612}},
		{name: "2 kilometers on a paper", w: 5669291, opts: office.Options{PageWidth: 792, PageHeight: 612}, page: [2]float64{792, 612}},
		{name: "21 kilometers on a paper", h: 60873958, w: 900, opts: office.Options{PageWidth: 792, PageHeight: 612}, page: [2]float64{792, 612}},
	} {
		if tc.h == 0 {
			tc.h = 900
		}
		doc := deck(&Slide{Width: tc.w, Height: tc.h, Background: Fill{Kind: FillSolid, Color: red}})
		out := convert(t, doc, tc.opts)
		pg := out.Pages[0]
		if pg.Width != tc.page[0] || pg.Height != tc.page[1] || pg.Fitted != (max(tc.page[0], tc.page[1]) > office.MaxPageSide) {
			t.Errorf("%s: a page of %v by %v, fitted %v; want %v", tc.name, pg.Width, pg.Height, pg.Fitted, tc.page)
		}
		k := min(tc.page[0]/tc.w, tc.page[1]/tc.h)
		want := typeset.Rect{X: (tc.page[0] - k*tc.w) / 2, Y: (tc.page[1] - k*tc.h) / 2, Width: k * tc.w, Height: k * tc.h}
		p, short := written(pg.Content), 1e-3*max(want.Width, want.Height)
		if !rectNear(p, want, short) || p.X < want.X-1e-3 || p.Y < want.Y-1e-3 || p.X+p.Width > want.X+want.Width+1e-3 || p.Y+p.Height > want.Y+want.Height+1e-3 {
			t.Errorf("%s: the slide paints %+v, want %+v", tc.name, p, want)
		}
		switch {
		case tc.warn == "" && len(out.Warnings) != 0, tc.warn != "" && (len(out.Warnings) != 1 || out.Warnings[0].Message != tc.warn):
			t.Errorf("%s: warnings %+v, want %q", tc.name, out.Warnings, tc.warn)
		}
	}
}

// TestConvert_PictureOfALongSlide checks that a slide longer than 14,400 points
// lies in its frame on a notes page and on a handout page, whole, by the scale
// the content stream of the page holds.
func TestConvert_PictureOfALongSlide(t *testing.T) {
	t.Parallel()
	for name, opts := range map[string]office.Options{
		"notes":                 {Notes: models.NotesOnly},
		"handout, two a page":   {Handouts: 2},
		"handout, three a page": {Handouts: 3},
	} {
		for _, size := range [][2]float64{{17000, 900}, {5669291, 567}, {900, 40_000_000}, {60_873_958, 900}} {
			s := &Slide{Width: size[0], Height: size[1], Background: Fill{Kind: FillSolid, Color: red}}
			pg := convert(t, deck(s), opts).Pages[0]
			i := slices.IndexFunc(pg.Content, func(f typeset.Fragment) bool {
				p, ok := f.(*typeset.Path)
				return ok && p.Stroke != nil && p.Fill == nil
			})
			if i < 0 {
				t.Fatalf("%s: no frame", name)
			}
			frame, p := bounds(pg.Content[i].(*typeset.Path).Ops), written(pg.Content)
			if max(frame.Width, frame.Height) < 200 || !rectNear(p, frame, 1e-2) {
				t.Errorf("%s: a slide of %v paints %+v, want its frame %+v", name, size, p, frame)
			}
		}
	}
}

// written returns the box of the first path of content, the numbers of each
// matrix around it those of a content stream, of four decimals.
func written(content []typeset.Fragment) typeset.Rect {
	for _, f := range content {
		switch v := f.(type) {
		case *typeset.Group:
			m := v.Transform
			for _, n := range []*float64{&m.A, &m.B, &m.C, &m.D, &m.E, &m.F} {
				*n = math.Round(*n*1e4) / 1e4
			}
			return m.Bounds(written(v.Content))
		case *typeset.Path:
			return bounds(v.Ops)
		}
	}
	return typeset.Rect{}
}
