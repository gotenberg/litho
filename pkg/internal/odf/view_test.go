package odf

import (
	"context"
	"testing"
)

// TestViewItem checks where the item of a view is read: in the first entry of
// the map of views of the view settings, and nowhere else.
func TestViewItem(t *testing.T) {
	t.Parallel()
	item := func(name, value string) string {
		return `<config:config-item config:name="` + name + `">` + value + `</config:config-item>`
	}
	views := func(name string, entries ...string) string {
		s := `<config:config-item-map-indexed config:name="` + name + `">`
		for _, e := range entries {
			s += `<config:config-item-map-entry>` + e + `</config:config-item-map-entry>`
		}
		return s + `</config:config-item-map-indexed>`
	}
	set := func(name, content string) string {
		return `<config:config-item-set config:name="` + name + `">` + content + `</config:config-item-set>`
	}
	x := item("X", "x")
	for name, tc := range map[string]struct{ settings, want string }{
		"the first view":              {set("ooo:view-settings", views("Views", item("Y", "y")+x, item("X", "second"))), "x"},
		"another prefix":              {set("o:view-settings", views("Views", x)), "x"},
		"no prefix":                   {set("view-settings", views("Views", x)), "x"},
		"after another set":           {set("ooo:configuration-settings", views("Views", item("X", "other"))) + set("ooo:view-settings", views("Views", x)), "x"},
		"after another map":           {set("ooo:view-settings", views("NamedItems", item("X", "other"))+views("Views", x)), "x"},
		"the second view alone":       {set("ooo:view-settings", views("Views", item("Y", "y"), x)), ""},
		"a second map of views alone": {set("ooo:view-settings", views("Views", item("Y", "y"))+views("Views", x)), ""},
		"another set alone":           {set("ooo:configuration-settings", views("Views", x)), ""},
		"outside the views":           {set("ooo:view-settings", x), ""},
		"no settings":                 {"", ""},
	} {
		el, err := ParseXML(context.Background(), []byte(`<office:document-settings xmlns:office="`+NSOffice+`" xmlns:config="`+configNS+`"><office:settings>`+tc.settings+`</office:settings></office:document-settings>`))
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := ViewItem(el, "X"); got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s: %q, %v; want %q", name, got, ok, tc.want)
		}
	}
}
