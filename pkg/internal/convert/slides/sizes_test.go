package slides

import (
	"context"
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

// TestConvert_SlideLongerThanAPaper checks that a slide of its own size past
// 14,400 points prints on a page of that size, scaled down past the limit of
// the file's version, with a warning, and on a paper asked for.
func TestConvert_SlideLongerThanAPaper(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		opts office.Options
		// w is the slide's width, 900 points high, page its page's.
		w    float64
		page [2]float64
		warn string
	}{
		{name: "six meters", w: 17000, page: [2]float64{17000, 900}},
		{name: "the longest page", w: 1 << 20, page: [2]float64{1 << 20, 900}},
		{name: "past it", w: 1 << 21, page: [2]float64{1 << 20, 900}, warn: "a slide of 2097152 by 900 points prints on a page of 1048576 points a side at most, scaled down to fit it"},
		{name: "PDF 1.4", w: 40000, opts: office.Options{FittedLimit: 32767}, page: [2]float64{32767, 900}, warn: "a slide of 40000 by 900 points prints on a page of 32767 points a side at most, scaled down to fit it"},
		{name: "on a paper", w: 17000, opts: office.Options{PageWidth: 850, PageHeight: 600}, page: [2]float64{850, 600}},
	} {
		doc := deck(&Slide{Width: tc.w, Height: 900, Background: Fill{Kind: FillSolid, Color: red}})
		out := convert(t, doc, tc.opts)
		pg := out.Pages[0]
		if pg.Width != tc.page[0] || pg.Height != tc.page[1] || pg.Fitted != (tc.page[0] > office.MaxPageSide) {
			t.Errorf("%s: a page of %v by %v, fitted %v; want %v", tc.name, pg.Width, pg.Height, pg.Fitted, tc.page)
		}
		h := 900 * tc.page[0] / tc.w
		if p, want := slidePicture(t, pg, 0), (typeset.Rect{Y: (tc.page[1] - h) / 2, Width: tc.page[0], Height: h}); !rectNear(p, want, 1e-6) {
			t.Errorf("%s: the slide paints %+v, want %+v", tc.name, p, want)
		}
		switch {
		case tc.warn == "" && len(out.Warnings) != 0, tc.warn != "" && (len(out.Warnings) != 1 || out.Warnings[0].Message != tc.warn):
			t.Errorf("%s: warnings %+v, want %q", tc.name, out.Warnings, tc.warn)
		}
	}
}
