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
