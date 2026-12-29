package text

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// TestWithOfficeFamilies checks that under Office's names a family no face
// answers to, ending in a weight, resolves to the face of that style of
// its family or of the family's metric alias, a bold run to it too, that
// a family of the exact name wins, and that the index without Office's
// names resolves none of them so.
func TestWithOfficeFamilies(t *testing.T) {
	t.Parallel()
	plain := newTestFonts(t,
		fontFile{name: "selawik.ttf", data: familyFace("Selawik", "Regular", 400, false)},
		fontFile{name: "selawkl.ttf", data: familyFace("Selawik", "Light", 300, false)},
		fontFile{name: "selawksb.ttf", data: familyFace("Selawik", "Semibold", 600, false)},
		fontFile{name: "work.ttf", data: familyFace("Work", "Light", 300, false)},
		fontFile{name: "worklight.ttf", data: familyFace("Work Light", "Regular", 400, false)},
	)
	office := plain.WithOfficeFamilies()
	for _, tc := range []struct {
		family     string
		weight     int
		want       string
		wantWeight int
	}{
		{"Segoe UI Light", 400, "Selawik", 300},
		{"Segoe UI Light", 700, "Selawik", 300},
		{"Segoe UI Semibold", 400, "Selawik", 600},
		{"Selawik Light", 400, "Selawik", 300},
		{"Work Light", 400, "Work Light", 400},
	} {
		st := style()
		st.Families = []string{tc.family}
		st.Weight = tc.weight
		fc := office.Match(st)
		if fc.Family() != tc.want || fc.weight != tc.wantWeight {
			t.Errorf("%s %d: %s at %d, want %s at %d", tc.family, tc.weight, fc.Family(), fc.weight, tc.want, tc.wantWeight)
		}
		if tc.family != "Work Light" {
			if fc := plain.Match(st); fc.weight == tc.wantWeight && fc.Family() == tc.want && tc.wantWeight != 400 {
				t.Errorf("%s %d without Office's names: %s at %d", tc.family, tc.weight, fc.Family(), fc.weight)
			}
		}
	}
	if office.WithOfficeFamilies() != office || plain.ForConversion().WithOfficeFamilies() == nil {
		t.Errorf("WithOfficeFamilies on an Office index returns another")
	}
}

// TestOfficeStyleKey checks the legacy family a face answers to: its
// family and its style past regular, bold and italic.
func TestOfficeStyleKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ family, sub, want string }{
		{"Selawik", "Light", officeKeyPrefix + "selawiklight"},
		{"Work Sans", "Light Italic", officeKeyPrefix + "worksanslight"},
		{"Work Sans", "SemiBold", officeKeyPrefix + "worksanssemibold"},
		{"Arial", "Bold Italic", ""},
		{"Arial", "Regular", ""},
		{"Noto Sans", "Display", ""},
	} {
		if got := officeStyleKey(tc.family, tc.sub); got != tc.want {
			t.Errorf("%s %s: %q, want %q", tc.family, tc.sub, got, tc.want)
		}
	}
}

// TestWithOfficeFamilies_WindowsFaces checks that Times, Helvetica and
// Courier draw in the faces Windows draws them in, or their clones, before
// their own clones, but in a face of the exact name, of the index or of the
// document, where there is one, and that they are the families reported
// missing.
func TestWithOfficeFamilies_WindowsFaces(t *testing.T) {
	t.Parallel()
	files := []fontFile{
		{name: "a.ttf", data: namedFace("Nimbus Roman")}, {name: "b.ttf", data: namedFace("Times New Roman")},
		{name: "c.ttf", data: namedFace("Nimbus Sans")}, {name: "d.ttf", data: namedFace("Liberation Sans")},
		{name: "e.ttf", data: namedFace("Courier")}, {name: "f.ttf", data: namedFace("Courier New")},
	}
	var subs Substitutions
	base := newTestFonts(t, files...).Recording(&subs)
	doc := docFace(t, namedFace("Helvetica"), "Helvetica", FaceDescriptor{})
	embedded := base.WithFaces(NewFaceSet([]*Face{doc})).WithOfficeFamilies()
	for _, tc := range []struct {
		f    *Fonts
		name string
		want string
	}{
		{base, "Times", "Nimbus Roman"},
		{base.WithOfficeFamilies(), "Times", "Times New Roman"},
		{base.WithOfficeFamilies(), "Helvetica", "Liberation Sans"},
		{base.WithOfficeFamilies(), "Courier", "Courier"},
		{embedded, "Helvetica", "Helvetica"},
		{embedded, "Times", "Times New Roman"},
	} {
		st := style()
		st.Families = []string{tc.name}
		if got := tc.f.Match(st).Family(); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
	if refs := embedded.familyRefs(Style{Families: []string{"Helvetica", "Times"}}); len(refs) < 3 || refs[2].key != familyKey("Times New Roman") {
		t.Errorf("beside a family of the document Times is tried as %+v", refs)
	}
	layoutRuns(t, base.WithOfficeFamilies(), run("AB", FallbackFontconfig, "Times"))
	if got := fmt.Sprint(subs.List()); got != "[{Times Times New Roman true}]" {
		t.Errorf("missing %s", got)
	}
}

// TestWithOfficeFamilies_StandIns checks that a family of Office's without a
// clone draws in the family closest to it, or a clone of that one, before a
// generic family or the next family of the list, and only under Office's names.
func TestWithOfficeFamilies_StandIns(t *testing.T) {
	t.Parallel()
	plain := newTestFonts(t,
		fontFile{name: "a.ttf", data: namedFace("Noto Sans")}, fontFile{name: "b.ttf", data: namedFace("Caladea")},
		fontFile{name: "c.ttf", data: namedFace("Carlito")}, fontFile{name: "d.ttf", data: namedFace("Selawik")},
		fontFile{name: "e.ttf", data: namedFace("Liberation Sans")}, fontFile{name: "f.ttf", data: namedFace("Noto Sans Mono")},
		fontFile{name: "g.ttf", data: namedFace("DejaVu Sans Mono")}, fontFile{name: "h.ttf", data: namedFace("Noto Naskh Arabic")},
		fontFile{name: "i.ttf", data: namedFace("Noto Nastaliq Urdu")},
		fontFile{name: "j.ttf", data: namedFace("Noto Serif Hebrew")}, fontFile{name: "k.ttf", data: namedFace("Noto Sans Hebrew")})
	office := plain.WithOfficeFamilies()
	for _, tc := range []struct {
		f    *Fonts
		name string
		want string
	}{
		{office, "Constantia", "Caladea"},
		{office, "corbel", "Carlito"},
		{office, "Segoe UI", "Selawik"},
		{office, "Arial Unicode MS", "Liberation Sans"},
		{office, "Consolas", "DejaVu Sans Mono"},
		{office, "Traditional Arabic", "Noto Naskh Arabic"},
		{office, "Sakkal Majalla", "Noto Naskh Arabic"},
		{office, "Urdu Typesetting", "Noto Nastaliq Urdu"},
		{office, "Jameel Noori Nastaleeq", "Noto Nastaliq Urdu"},
		{office, "David", "Noto Serif Hebrew"},
		{office, "FrankRuehl", "Noto Serif Hebrew"},
		{office, "Miriam", "Noto Sans Hebrew"},
		{office, "No Such Font", "Noto Sans"},
		{plain, "Constantia", "Noto Sans"},
	} {
		st := style()
		st.Families = []string{tc.name, "Noto Sans"}
		if got := tc.f.Match(st).Family(); got != tc.want {
			t.Errorf("%s draws in %s, want %s", tc.name, got, tc.want)
		}
	}
}

// TestFonts_OfficeMetrics checks that a face standing in for one of Office's
// has that one's line, under Office's names alone and not where the text names
// the face itself, or a family it is a clone of, first; and that Word's metrics
// ([Style.WordMetrics]) give it the same line.
func TestFonts_OfficeMetrics(t *testing.T) {
	t.Parallel()
	plain := newTestFonts(t, fontFile{name: "a.ttf", data: namedFace("Carlito")}, fontFile{name: "b.ttf", data: namedFace("Liberation Sans")})
	office := plain.WithOfficeFamilies()
	for _, tc := range []struct {
		f               *Fonts
		families        []string
		ascent, descent float64
	}{
		{office, []string{"Eras Light ITC"}, 1810, 496},
		{office, []string{"No Such Font", "Tw Cen MT"}, 1753, 477},
		{office, []string{ownFaceMark + "Tw Cen MT", "Calibri"}, 1753, 477},
		{office, []string{"Segoe UI"}, 2210, 514},
		{office, []string{"Calibri", "Tw Cen MT"}, 0, 0},
		{office, []string{"Carlito", "Tw Cen MT"}, 0, 0},
		{office, []string{"No Such Font", "Calibri"}, 0, 0},
		{plain, []string{"Tw Cen MT", "Carlito"}, 0, 0},
	} {
		st := style()
		st.Families, st.Size = tc.families, 20
		fc := tc.f.Match(st)
		want := fc.Metrics(20)
		if tc.ascent > 0 {
			want.Ascent, want.Descent, want.LineGap = tc.ascent*20/2048, tc.descent*20/2048, 0
		}
		near := func(m Metrics) bool {
			return math.Abs(m.Ascent-want.Ascent) < 1e-9 && math.Abs(m.Descent-want.Descent) < 1e-9 && m.LineGap == want.LineGap
		}
		if got := tc.f.OfficeMetrics(fc, tc.families, 20); !near(got) {
			t.Errorf("%q: metrics %+v, want %+v", tc.families, got, want)
		}
		if tc.f == plain {
			continue
		}
		st.WordMetrics = true
		if got := fc.MetricsFor(st); !near(got) {
			t.Errorf("%q: Word's metrics %+v, want %+v", tc.families, got, want)
		}
	}
}

// TestFonts_OwnFacesFirst checks that a family of Office's draws in the next
// family of a list the source gives whole that has a face, in its stand-in
// where none before a generic family has, and that the list still names it
// first, as the report of missing families reads it.
func TestFonts_OwnFacesFirst(t *testing.T) {
	t.Parallel()
	office := newTestFonts(t,
		fontFile{name: "a.ttf", data: namedFace("Noto Sans")}, fontFile{name: "b.ttf", data: namedFace("Caladea")},
		fontFile{name: "c.ttf", data: namedFace("Roboto")}).WithOfficeFamilies()
	for _, tc := range []struct {
		list []string
		want string
	}{
		{[]string{"Constantia", "Roboto"}, "Roboto"},
		{[]string{"Constantia", "Cambria", "Roboto"}, "Caladea"},
		{[]string{"Constantia", "No Such Font"}, "Caladea"},
		{[]string{"Constantia", "sans-serif", "Roboto"}, "Caladea"},
		{[]string{"Constantia"}, "Caladea"},
		{nil, "Noto Sans"},
	} {
		st := style()
		st.Families = office.OwnFacesFirst(tc.list)
		if got := office.Match(st).Family(); got != tc.want {
			t.Errorf("%q draws in %s, want %s", tc.list, got, tc.want)
		}
		if src := sourceFamilies(st.Families); len(tc.list) > 0 && src[0].name != tc.list[0] {
			t.Errorf("%q names %q first", tc.list, src[0].name)
		}
		if len(tc.list) > 0 && OwnName(st.Families[0]) != tc.list[0] {
			t.Errorf("%q marked reads %q", tc.list, OwnName(st.Families[0]))
		}
	}
}

// TestWithOfficeFamilies_SingleWeight checks that the bold of a family of
// Office's of one weight is its stand-in's regular face thickened, as
// Office thickens its own, and that of one with a bold the stand-in's bold.
func TestWithOfficeFamilies_SingleWeight(t *testing.T) {
	t.Parallel()
	office := newTestFonts(t,
		fontFile{name: "a.ttf", data: namedFace("Noto Sans")}, fontFile{name: "b.ttf", data: familyFace("Noto Sans", "Bold", 700, false)},
		fontFile{name: "c.ttf", data: namedFace("Carlito")}, fontFile{name: "d.ttf", data: familyFace("Carlito", "Bold", 700, false)}).WithOfficeFamilies()
	for _, tc := range []struct {
		name, key string
		thick     bool
	}{
		{"Lucida Sans Unicode", "a.ttf", true},
		{"Franklin Gothic Medium", "c.ttf", true},
		{"Corbel", "d.ttf", false},
		{"Noto Sans", "b.ttf", false},
	} {
		st := style()
		st.Families, st.Weight = []string{tc.name}, 700
		fc := office.Match(st)
		stroke, _ := synthesis(requestOf(st), fc, st.Size)
		if !strings.Contains(fc.Key(), tc.key) || stroke > 0 != tc.thick {
			t.Errorf("bold %s draws in %s with a stroke of %v, want %s, thickened: %v", tc.name, fc.Key(), stroke, tc.key, tc.thick)
		}
	}
}
