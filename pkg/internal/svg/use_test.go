package svg

import "testing"

// TestUse_MovesWhatAppliesToIt checks that the x and the y of a use element move
// what clips, masks, filters and turns it with what it draws.
func TestUse_MovesWhatAppliesToIt(t *testing.T) {
	const defs = `<defs><rect id="r" width="20" height="20" fill="blue"/><symbol id="s"><rect width="20" height="20" fill="blue"/></symbol>
		<clipPath id="c"><rect width="10" height="20"/></clipPath>
		<mask id="m" maskUnits="userSpaceOnUse" x="0" y="0" width="10" height="20"><rect width="40" height="40" fill="white"/></mask>
		<filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="10" height="20"><feOffset/></filter></defs>`
	half := []probe{{8, 15, white}, {12, 15, blue}, {18, 15, blue}, {22, 15, white}}
	for name, tc := range map[string]struct {
		use    string
		probes []probe
	}{
		"clipPath":              {`<use href="#r" x="10" y="10" clip-path="url(#c)"/>`, half},
		"mask":                  {`<use href="#r" x="10" y="10" mask="url(#m)"/>`, half},
		"filter":                {`<use href="#r" x="10" y="10" filter="url(#f)"/>`, half},
		"symbol":                {`<use href="#s" x="10" y="10" clip-path="url(#c)"/>`, half},
		"properties":            {`<use href="#r" style="x: 10px; y: 10px" clip-path="url(#c)"/>`, half},
		"after the transform":   {`<use href="#r" x="5" y="5" transform="scale(2)" clip-path="url(#c)"/>`, []probe{{8, 15, white}, {12, 15, blue}, {28, 38, blue}, {32, 15, white}}},
		"use of a use":          {`<defs><use id="u" href="#r" x="4" y="4" clip-path="url(#c)"/></defs><use href="#u" x="6" y="6"/>`, half},
		"the view-box":          {`<use href="#r" x="10" y="10" style="clip-path: inset(0 30px 0 0) view-box"/>`, half},
		"no clip":               {`<use href="#r" x="10" y="10"/>`, []probe{{8, 15, white}, {12, 15, blue}, {28, 28, blue}}},
		"in the parent's box":   {`<g style="clip-path: inset(0 50% 0 0) fill-box"><use href="#r" x="10" y="10"/></g>`, half},
		"in a clipPath":         {`<clipPath id="k"><use href="#r" x="10" y="10"/></clipPath><rect width="20" height="40" fill="blue" clip-path="url(#k)"/>`, half},
		"the fill-box's origin": {`<use href="#r" x="10" y="10" style="transform: scale(.5); transform-box: fill-box; transform-origin: 0 0"/>`, []probe{{3, 7, white}, {7, 7, blue}, {13, 13, blue}, {17, 13, white}}},
	} {
		t.Run(name, func(t *testing.T) {
			checkProbes(t, draw(t, `<svg width="40" height="40">`+defs+tc.use+`</svg>`, 40, 40), 4, tc.probes)
		})
	}
}

// TestUse_SelectorsMatchInItsTree checks that selectors match what a use
// element draws without the ancestors and the siblings it has in the document,
// that the same elements drawn where they stand keep them, and that what one
// tree matches is not taken for another's.
func TestUse_SelectorsMatchInItsTree(t *testing.T) {
	const (
		nested   = `<g class="o"><circle class="a" r="0"/><g id="t" class="t"><rect class="k" width="20" height="20"/></g><circle class="z" r="0"/></g>`
		symbol   = `<symbol id="t" class="t"><circle class="a" r="0"/><rect class="k" width="20" height="20"/></symbol>`
		chained  = `<g class="o"><use id="t" class="t" href="#k"/></g><g class="p"><circle class="a" r="0"/><rect id="k" class="k" width="20" height="20"/></g>`
		twoTrees = `<g class="p"><g id="t" class="t"><g id="k" class="i"><rect class="k" width="20" height="20"/></g></g></g>`
	)
	for _, tc := range []struct {
		defs, sheet string
		want        bool
	}{
		{nested, ".k{fill:lime}", true},
		{nested, ".t .k{fill:lime}", true},
		{nested, "#t > .k{fill:lime}", true},
		{nested, "g > rect{fill:lime}", true},
		{nested, ".o .k{fill:lime}", false},
		{nested, ".o > .t{fill:lime}", false},
		{nested, "defs .k{fill:lime}", false},
		{nested, "svg .k{fill:lime}", false},
		{nested, ":root .k{fill:lime}", false},
		{nested, ".u .k{fill:lime}", false},
		{nested, "use > .t{fill:lime}", false},
		{nested, ".u{fill:lime}", true},
		{nested, ".k:not(.o *){fill:lime}", true},
		{nested, ".k:not(.t *){fill:lime}", false},
		{nested, ".k:is(.o *){fill:lime}", false},
		{nested, ".a + .t{fill:lime}", false},
		{nested, ".a ~ .t{fill:lime}", false},
		{nested, ".t:nth-child(2){fill:lime}", false},
		{nested, ".t:nth-child(1 of g){fill:lime}", true},
		{nested, ".t:first-child:last-child:only-child{fill:lime}", true},
		{nested, ".t:only-of-type{fill:lime}", true},
		{nested, ".t:has(+ .z){fill:lime}", false},
		{nested, ".t:has(~ .z){fill:lime}", false},
		{nested, ".t:has(.k){fill:lime}", true},
		{nested, ".t:has(:is(.o .k)){fill:lime}", false},
		{nested, ":has(> .a) > .t{fill:lime}", false},
		{nested, "@scope (.o){.k{fill:lime}}", false},
		{nested, "@scope (.t){.k{fill:lime}}", true},
		{nested, ".o .k{--c:lime} .k{fill:var(--c)}", false},
		{nested, ".t .k{--c:lime} .k{fill:var(--c)}", true},
		{nested, ".o .t{--c:lime} .k{fill:var(--c)}", false},
		{symbol, "symbol > .k{fill:lime}", true},
		{symbol, ".a + .k:nth-child(2){fill:lime}", true},
		{symbol, "defs > symbol{fill:lime}", false},
		{chained, ".t .k{fill:lime}", false},
		{chained, ".o .t{fill:lime}", false},
		{chained, ".p .k{fill:lime}", false},
		{chained, ".t{fill:lime}", true},
		{chained, ".k:first-child{fill:lime}", true},
		{twoTrees, ".t .k{fill:lime}", true},
		{twoTrees, ".p .k{fill:lime}", false},
	} {
		src := `<svg width="40" height="40"><style>` + tc.sheet + `</style><defs>` + tc.defs + `</defs>`
		want := [3]uint8{}
		if tc.want {
			want = lime
		}
		checkProbes(t, draw(t, src+`<use class="u" href="#t"/></svg>`, 40, 40), 4, []probe{{10, 10, want}})
		if t.Failed() {
			t.Fatalf("%s on %s", tc.sheet, tc.defs)
		}
	}
	const ways = `<svg width="60" height="20"><style>.p .k{fill:red} .t .k{fill:lime} .i:first-child:last-child .k{fill:blue}</style>` +
		`<g class="p"><g id="t" class="t"><g id="k" class="i"><rect class="k" width="20" height="20"/></g><circle r="0"/></g></g>` +
		`<use x="20" href="#t"/><use x="40" href="#k"/><use x="20" href="#t"/></svg>`
	checkProbes(t, draw(t, ways, 60, 20), 4, []probe{{10, 10, lime}, {30, 10, lime}, {50, 10, [3]uint8{0, 0, 255}}})
}
