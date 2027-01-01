package svg

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestFilterArea_PartOfADrawing checks that the part of a filtered element a
// small view shows is what the whole element has there: what a primitive reads
// from outside the view is drawn.
func TestFilterArea_PartOfADrawing(t *testing.T) {
	if raceEnabled {
		t.Skip("the pixels of its pictures take too long under the race detector")
	}
	const whole, part = 240, 60
	for name, tc := range map[string]struct {
		filter string
		x, y   int // the corner of the part
	}{
		"blur":              {`<feGaussianBlur stdDeviation="12"/>`, 40, 40},
		"wrapped blur":      {`<feOffset dx="-52" dy="100"/><feGaussianBlur stdDeviation="6" edgeMode="wrap"/>`, 180, 150},
		"shadow":            {`<feDropShadow dx="70" dy="60" stdDeviation="4"/>`, 130, 120},
		"shadow, defaults":  {`<feOffset dx="-3" dy="-3"/><feDropShadow stdDeviation="1"/>`, 60, 60},
		"offset":            {`<feOffset dx="90" dy="-50"/>`, 120, 20},
		"offsets":           {`<feOffset dx="60"/><feOffset dy="60"/><feOffset dx="40" dy="30"/>`, 150, 140},
		"morphology":        {`<feMorphology operator="dilate" radius="30 20"/>`, 115, 60},
		"displacement":      {`<feFlood flood-color="#000"/><feDisplacementMap in="SourceGraphic" scale="160" xChannelSelector="R" yChannelSelector="A"/>`, 120, 0},
		"displacement by":   {`<feOffset dx="50" result="o"/><feDisplacementMap in="SourceGraphic" in2="o" scale="20" xChannelSelector="A"/>`, 95, 50},
		"kernel":            {`<feConvolveMatrix order="40 1" targetX="39" kernelMatrix="` + strings.Repeat("0 ", 39) + `1"/>`, 112, 50},
		"wrapped kernel":    {`<feOffset dx="-52"/><feConvolveMatrix order="40 1" targetX="0" kernelMatrix="1` + strings.Repeat(" 0", 39) + `" edgeMode="wrap"/>`, 180, 50},
		"lighting":          {`<feDiffuseLighting surfaceScale="8"><feDistantLight azimuth="30" elevation="40"/></feDiffuseLighting>`, 40, 40},
		"tile":              {`<feOffset x="50" y="50" width="30" height="30"/><feTile/>`, 180, 150},
		"tiled flood":       {`<feFlood x="4" y="4" width="8" height="12" result="f"/><feOffset x="0" y="0" width="20" height="20"/><feTile/>`, 180, 150},
		"both inputs":       {`<feOffset dx="-40" result="a"/><feOffset in="SourceGraphic" dx="40" result="b"/><feComposite in="a" in2="b" operator="xor"/>`, 60, 60},
		"merged":            {`<feOffset dx="-40" result="a"/><feOffset in="SourceGraphic" dx="60" result="b"/><feMerge><feMergeNode in="a"/><feMergeNode in="b"/></feMerge>`, 120, 60},
		"alpha":             {`<feOffset in="SourceAlpha" dx="90"/>`, 140, 60},
		"blur of an offset": {`<feOffset dx="80"/><feGaussianBlur stdDeviation="9"/>`, 160, 50},
	} {
		for _, last := range []string{"", `<feConvolveMatrix order="1" kernelMatrix="1"/>`} {
			content := `<filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="240" height="240" color-interpolation-filters="sRGB">` + tc.filter + last + `</filter>` +
				`<g filter="url(#f)"><rect x="50" y="50" width="40" height="40" fill="#d02040"/><rect x="60" y="70" width="50" height="30" fill="#2060d0"/></g></svg>`
			all := draw(t, fmt.Sprintf(`<svg width="%d" height="%d">`, whole, whole)+content, whole, whole)
			got := draw(t, fmt.Sprintf(`<svg width="%d" height="%d" viewBox="%d %d %d %d">`, part, part, tc.x, tc.y, part, part)+content, part, part)
			drawn := false
			for y := 3; y < part-3; y += 3 {
				for x := 3; x < part-3; x += 3 {
					want := at(all, tc.x+x, tc.y+y)
					drawn = drawn || !near(want, white, 8)
					// An edge that falls inside a pixel is not in the same place of
					// it in the two.
					if c := at(got, x, y); !near(c, want, 6) && !nearAround(all, tc.x+x, tc.y+y, c) {
						t.Errorf("%s%s: pixel (%d, %d) of the part is %v, want %v", name, last, x, y, c, want)
						x, y = part, part
					}
				}
			}
			if !drawn {
				t.Errorf("%s: the part shows nothing", name)
			}
		}
	}
}

// TestFilterArea_Reads checks the area a graph reads for one, where the pixels
// of a part of a drawing do not tell it.
func TestFilterArea_Reads(t *testing.T) {
	for name, tc := range map[string]struct {
		filter string
		want   typeset.Rect
	}{
		"the area":              {`<feColorMatrix/>`, typeset.Rect{X: 4, Y: 4, Width: 2, Height: 2}},
		"lighting":              {`<feSpecularLighting><feDistantLight/></feSpecularLighting>`, typeset.Rect{X: 3, Y: 3, Width: 4, Height: 4}},
		"a kernel":              {`<feConvolveMatrix order="2 5" kernelMatrix="0 0 0 0 0 0 0 0 0 1"/>`, typeset.Rect{X: 2, Y: -1, Width: 6, Height: 12}},
		"what no step reads":    {`<feOffset dx="50"/><feColorMatrix in="SourceGraphic"/>`, typeset.Rect{X: 4, Y: 4, Width: 2, Height: 2}},
		"past a subregion":      {`<feOffset dx="7" x="8" y="0" width="1" height="10"/><feColorMatrix/>`, typeset.Rect{X: 4, Y: 4, Width: 2, Height: 2}},
		"a shadow and its cast": {`<feOffset dx="60"/><feDropShadow dx="-3" dy="0" stdDeviation="0"/>`, typeset.Rect{X: -57, Y: 2, Width: 67, Height: 6}},
		"lit from nothing":      {`<feOffset x="500" width="1"/><feDiffuseLighting/><feOffset dx="2"/>`, typeset.Rect{X: 1, Y: 3, Width: 5, Height: 4}},
		"lengths of a drawing":  {`<feOffset dx="1e308"/>`, typeset.Rect{X: 3 - maxCoordinate, Y: 3, Width: maxCoordinate + 3, Height: 4}},
	} {
		if got := graphOf(t, tc.filter).readsRect(typeset.Rect{X: 4, Y: 4, Width: 2, Height: 2}, 1); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

// nearAround reports whether c lies between the colors within a pixel of (x, y),
// as one of an edge between them does.
func nearAround(img image.Image, x, y int, c [3]uint8) bool {
	lo, hi := white, black
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			for i, v := range at(img, x+dx, y+dy) {
				lo[i], hi[i] = min(lo[i], v), max(hi[i], v)
			}
		}
	}
	for i, v := range c {
		if int(v) < int(lo[i])-6 || int(v) > int(hi[i])+6 {
			return false
		}
	}
	return true
}
