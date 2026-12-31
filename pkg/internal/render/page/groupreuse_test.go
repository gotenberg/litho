package page

import (
	"context"
	"errors"
	"fmt"
	"image"
	"maps"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
	"github.com/gotenberg/litho/pkg/models"
)

// groupsPage draws groups of two sizes, each through a soft mask, one of them
// nested, beside a tiling pattern whose cells draw groups and a knockout text
// object, so that a group drawn after another takes its rasters wherever the
// renderer makes one.
func groupsPage(side int) fixture {
	form := fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %d %d] ", side, side)
	small := fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %d %d] ", side/2, side/3)
	res := "/Resources << /XObject << /G 5 0 R /H 6 0 R >> /Pattern << /P 9 0 R >> " +
		"/ExtGState << /M << /SMask << /S /Luminosity /G 7 0 R >> >> /N << /SMask << /S /Alpha /G 8 0 R >> /BM /Multiply >> /O << /OP true /op true /OPM 1 >> /A << /ca 0.5 >> >> " +
		"/ColorSpace << /Sp [/Separation /Gold /DeviceCMYK << /FunctionType 2 /Domain [0 1] /C0 [0 0 0 0] /C1 [0 0.2 1 0] /N 1 >>] >> " +
		"/Font << /F << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >> "
	once := "q /M gs /G Do Q q /N gs /H Do Q q 1 0 0 1 20 10 cm /M gs /H Do Q q /N gs /G Do Q "
	return fixture{
		page: fmt.Sprintf("/MediaBox [0 0 %d %d] /Group << /S /Transparency >> ", side, side) + res,
		content: "0.9 0.8 0.1 rg 0 0 1000 1000 re f /O gs /Sp cs 0.5 scn 0 0 60 60 re f " + strings.Repeat(once, 4) +
			"/Pattern cs /P scn 10 10 60 60 re f q /A gs BT /F 30 Tf -12 Tc 5 40 Td (www) Tj ET Q",
		objs: []string{
			stream(form+"/Group << /S /Transparency >> "+res, "0 0 1 rg 10 10 50 70 re f /N gs /H Do"),
			stream(small+"/Group << /S /Transparency /I true >> "+res, "1 0 0 rg 0 0 40 20 re f"),
			stream(form+"/Group << /S /Transparency /CS /DeviceGray >> "+res, "0.7 g 0 0 1000 50 re f 1 g 30 30 40 40 re f"),
			stream(form+"/Group << /S /Transparency /CS /DeviceRGB >> "+res, "0 g 5 5 55 65 re f"),
			stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 30 30] /XStep 30 /YStep 30 "+res, "/N gs /H Do"),
		},
	}
}

// drawGroups draws f with the options given, on group rasters reused or each
// on new ones, and returns its canvas, its report and its error.
func drawGroups(ctx context.Context, t *testing.T, f fixture, lim models.Limits, opts Options, fresh bool) (*surface.Canvas, Report, error) {
	t.Helper()
	doc, pg := open(t, f.bytes(), lim)
	opts.DPI, opts.Background, opts.freshGroups = 72, white, fresh
	return Render(ctx, doc, pg, opts)
}

// TestReusedGroupRastersDrawAlike draws a page of groups of several sizes on
// reused rasters and on new ones, with and without spot colour planes: every
// pixel is the same, bit for bit.
func TestReusedGroupRastersDrawAlike(t *testing.T) {
	t.Parallel()
	all := func(int, int) bool { return true }
	for _, opts := range []Options{{}, {Overprint: true}, {GroupSpace: true, DefaultGroupSpace: ast.PdfName("DeviceCMYK")}, {Window: image.Rect(10, 20, 80, 90)}} {
		want, _, err := drawGroups(t.Context(), t, groupsPage(100), models.Limits{}, opts, true)
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := drawGroups(t.Context(), t, groupsPage(100), models.Limits{}, opts, false)
		if err != nil {
			t.Fatal(err)
		}
		sameBits(t, want, got, all)
	}
}

// TestReusedGroupRastersKeepTheBudget draws the page of groups under budgets
// from one that refuses it to one that holds every group: at each, the render
// passes or fails, and falls back, as it does on new rasters, and draws the same
// pixels.
func TestReusedGroupRastersKeepTheBudget(t *testing.T) {
	t.Parallel()
	all := func(int, int) bool { return true }
	refused, short, whole := 0, 0, 0
	for budget := int64(4_000); budget <= 120_000; budget += 1_500 {
		lim := models.Limits{MaxRenderPixels: budget}
		want, wantReport, wantErr := drawGroups(t.Context(), t, groupsPage(64), lim, Options{}, true)
		got, report, err := drawGroups(t.Context(), t, groupsPage(64), lim, Options{}, false)
		if fmt.Sprint(err) != fmt.Sprint(wantErr) {
			t.Fatalf("budget %d: %v, want %v", budget, err, wantErr)
		}
		if report.CoarseMasks != wantReport.CoarseMasks || !maps.Equal(report.Unsupported, wantReport.Unsupported) {
			t.Fatalf("budget %d: report %+v, want %+v", budget, report, wantReport)
		}
		switch {
		case err != nil:
			refused++
			continue
		case report.CoarseMasks > 0 || report.Unsupported[TransparencyOverBudget] > 0:
			short++
		default:
			whole++
		}
		sameBits(t, want, got, all)
	}
	if refused == 0 || short == 0 || whole == 0 {
		t.Errorf("%d renders refused, %d past the budget and %d within it, want some of each", refused, short, whole)
	}
}

// TestReusedGroupRastersEndWithTheRender pins that a render cut short leaves
// nothing a later one could take: its pool ends with it.
func TestReusedGroupRastersEndWithTheRender(t *testing.T) {
	t.Parallel()
	f := groupsPage(100)
	want, _, err := drawGroups(t.Context(), t, f, models.Limits{}, Options{}, true)
	if err != nil {
		t.Fatal(err)
	}
	doc, pg := open(t, f.bytes(), models.Limits{})
	opts := Options{DPI: 72, Background: white, Shared: NewShared(1 << 20)}
	ctx, cancel := context.WithCancel(t.Context())
	shown := 0
	opts.OmitGlyph = func(geom.Point) bool { shown++; cancel(); return false }
	if _, _, err := Render(ctx, doc, pg, opts); !errors.Is(err, context.Canceled) || shown == 0 {
		t.Fatalf("a cancelled render returned %v after %d glyphs", err, shown)
	}
	opts.OmitGlyph = nil
	got, _, err := Render(t.Context(), doc, pg, opts)
	if err != nil {
		t.Fatal(err)
	}
	sameBits(t, want, got, func(int, int) bool { return true })
}

// TestGroupsReuseTheirRasters pins what the groups of a page allocate: the
// rasters of the first, not those of each. It is not parallel: it counts the
// bytes the process allocates.
func TestGroupsReuseTheirRasters(t *testing.T) {
	bytes := func(fresh bool) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, _, err := drawGroups(t.Context(), t, groupsPage(600), models.Limits{}, Options{}, fresh); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	if fresh, reused := bytes(true), bytes(false); reused > fresh/2 {
		t.Errorf("groups on reused rasters allocate %d bytes, %d on new ones", reused, fresh)
	}
}
