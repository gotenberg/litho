package svg

import (
	"context"
	"math"
	"strings"
	"sync"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// sizing is what a drawing that is a document of its own is styled anew from
// at each size it is drawn at, where its style sheets ask for the size of the
// viewport or a length is a fraction of it: an image has the viewport it is
// shown in (CSS Images 3, 4.3; Media Queries 4, 4). The tree, the images and
// the warnings are shared.
type sizing struct {
	sheets []css.Sheet
	// queries are the media queries that ask for the size, nil for none.
	queries *css.SizeQueries
	// units reports a length in a viewport unit, or an if() of a media query:
	// each size then has its own styles.
	units bool

	mu sync.Mutex
	// sized holds the drawing by what distinguishes its styles, up to
	// maxDrawCache, and at that of the sizes met.
	sized map[sizeKey]*Document
	at    map[[2]float64]*Document
}

// sizeKey is what the styles of a drawing depend on of its size: the answers
// to its media queries and, with viewport units, the size.
type sizeKey struct {
	answers string
	w, h    float64
}

// sizeEntryCost is what the memory budget is charged for a size met.
const sizeEntryCost = 64

// queriesPerVisit is how many media queries answered count as an element
// visited ([Page.visit]).
const queriesPerVisit = 4

// viewportSize returns the size the media queries and the viewport units of a
// drawing shown w by h CSS pixels large see.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 answers the queries of an SVG image 100.45
//     pixels wide as of 100, and of one 100.5 or 100.7 wide as of 101. An
//     object-fit and a background-size size it by the picture they draw; a
//     padding, and a transform around it, change nothing.
func viewportSize(w, h float64) (float64, float64) {
	return max(math.Floor(w+0.5), 1), max(math.Floor(h+0.5), 1)
}

// mediaOf returns the medium of an image shown w by h whole CSS pixels large.
// Chromium shows it on a screen, whatever medium shows the image.
func mediaOf(w, h float64) css.Media {
	return css.Media{Type: "screen", Width: w * ptPerPx, Height: h * ptPerPx}
}

// newSizing returns the sizing of the drawing d styled by sheets, whose text is
// texts, at its default size, nil where its size changes nothing.
func (d *Document) newSizing(sheets []css.Sheet, texts []sheetText) *sizing {
	s := &sizing{sheets: sheets, queries: css.SizeQueriesOf(sheets)}
	for _, t := range texts {
		s.units = s.units || asksViewport(t.text)
	}
	s.units = s.units || attributesAskViewport(d.root)
	if s.queries == nil && !s.units {
		return nil
	}
	w, h := viewportSize(d.defaultViewport())
	s.sized = map[sizeKey]*Document{s.key(w, h): d}
	s.at = map[[2]float64]*Document{{w, h}: d}
	return s
}

// key returns the key of the size w by h.
func (s *sizing) key(w, h float64) sizeKey {
	var k sizeKey
	if s.queries != nil {
		k.answers = s.queries.Answers(mediaOf(w, h))
	}
	if s.units {
		k.w, k.h = w, h
	}
	return k
}

// sizedFor returns d styled for a viewport of w by h CSS pixels, which is d
// where its size changes nothing, and the function that gives back what the
// budget holds for it when nothing keeps it.
func (d *Document) sizedFor(ctx context.Context, w, h float64) (*Document, func()) {
	s := d.sizing
	if s == nil || !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) {
		return d, func() {}
	}
	w, h = viewportSize(w, h)
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.at[[2]float64{w, h}]; v != nil {
		return v, func() {}
	}
	if ctx.Err() != nil || d.mem.Err() != nil {
		return d, func() {} // the conversion ends: Draw draws nothing
	}
	if s.queries != nil {
		d.repeats(1 + s.queries.Len()/queriesPerVisit)
	}
	k := s.key(w, h)
	v := s.sized[k]
	keep := v != nil || len(s.sized) < maxDrawCache
	if v == nil {
		for _, sh := range s.sheets {
			d.repeats(sh.Sheet.Rules())
		}
		v = &Document{
			root: d.root, opts: d.opts, mem: d.mem, ids: d.ids, size: d.size, viewBox: d.viewBox, par: d.par, disabled: d.disabled,
			page:   &Page{Styles: d.stylesOn(mediaOf(w, h), s.sheets), Units: css.Units{RootFontSize: 16, ViewportWidth: w, ViewportHeight: h}, whole: d.page},
			record: d.record, cache: map[[2]float64]rendering{}, drawn: true, resized: true,
		}
		v.rootStyle = v.styleOf(ctx, d.root)
		v.page.Units.RootFontSize = v.rootStyle.fontSize
	}
	if !keep {
		return v, v.release
	}
	s.sized[k] = v
	d.hold(sizeEntryCost)
	s.at[[2]float64{w, h}] = v
	return v, func() {}
}

// attributesAskViewport reports whether an attribute of an element under n asks
// for the size of the viewport ([asksViewport]). Those that take no length of
// CSS are not read.
func attributesAskViewport(n *html.Node) bool {
	ask := func(n *html.Node) bool {
		for i := range n.Attr {
			switch a := &n.Attr[i]; a.Key {
			case "d", "points", "href", "id", "class", "xmlns":
			default:
				if asksViewport(a.Val) {
					return true
				}
			}
		}
		return false
	}
	if ask(n) {
		return true
	}
	for c := range n.Descendants() {
		if c.Type == html.ElementNode && c.Namespace == "svg" && ask(c) {
			return true
		}
	}
	return false
}

// viewportUnits are the units of a fraction of the viewport (CSS Values 4,
// 6.1.2), and those of a container, which a drawing has none of (CSS
// Conditional 5, 7), without the letter of the large, small and dynamic ones.
var viewportUnits = [...]string{"vw", "vh", "vi", "vb", "vmin", "vmax", "cqw", "cqh", "cqi", "cqb", "cqmin", "cqmax"}

// asksViewport reports whether the text of a style sheet or an attribute can
// hold a length in a viewport unit or an if() of a media query (CSS Values 5,
// 12).
func asksViewport(s string) bool {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case 'v', 'V', 'c', 'C':
			at := i - 1
			if strings.IndexByte("lLsSdD", s[at]) >= 0 && at > 0 {
				at--
			}
			if s[at] != '.' && (s[at] < '0' || s[at] > '9') {
				continue
			}
			for _, u := range viewportUnits {
				if len(s)-i >= len(u) && strings.EqualFold(s[i:i+len(u)], u) {
					return true
				}
			}
		case 'm', 'M':
			if s[i-1] != '@' && len(s)-i >= len("media(") && strings.EqualFold(s[i:i+len("media(")], "media(") {
				return true
			}
		}
	}
	return false
}
