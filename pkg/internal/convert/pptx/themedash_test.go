package pptx

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestLine_DashesOfTheTheme checks that the shapes that take the line of a
// theme share its dashes, and that the dashes of each width of it count
// against the memory of a conversion.
func TestLine_DashesOfTheTheme(t *testing.T) {
	t.Parallel()
	const style = `<p:style><a:lnRef idx="1"><a:schemeClr val="accent2"/></a:lnRef><a:fillRef idx="0"><a:schemeClr val="accent1"/></a:fillRef><a:effectRef idx="0"><a:schemeClr val="accent1"/></a:effectRef><a:fontRef idx="minor"/></p:style>`
	theme := strings.Replace(testTheme, `</a:solidFill></a:ln>`, `</a:solidFill><a:custDash>`+strings.Repeat(`<a:ds d="100000" sp="100000"/>`, 4000)+`</a:custDash></a:ln>`, 1)
	for name, width := range map[string]func(i int) int{
		"one width":    func(int) int { return 12700 },
		"a width each": func(i int) int { return 12700 * (i + 1) },
	} {
		var shapes strings.Builder
		for i := range 1000 {
			shapes.WriteString(sp("S", `<a:prstGeom prst="rect"/><a:ln w="`+strconv.Itoa(width(i))+`"/>`, style))
		}
		data := zipFiles(t, deckFiles(testDeck{
			slides: []testSlide{{tree: shapes.String()}},
			parts:  map[string]string{"ppt/theme/theme1.xml": theme},
		}))
		ctx, _, end := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 32 << 20})
		_, _, _, err := load(ctx, bytes.NewReader(data), testFonts(t), office.Options{})
		if refused, want := err != nil && errors.Is(context.Cause(ctx), limits.ErrMemoryBudget), name == "a width each"; refused != want {
			t.Errorf("shapes of %s: error %v, want the memory budget's: %v", name, err, want)
		}
		end()
	}
}
