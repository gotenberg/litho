package odf

import "strings"

// ViewItem returns the text of the configuration item name of the first view
// settings describe, and whether that view holds one: settings is the root of
// a settings document or of a flat one, and LibreOffice writes the windows a
// document was open in as the entries of the map "Views" of its item set
// "ooo:view-settings" (ODF 1.3, Part 3, 3.10). A nil settings holds none.
//
// # Corpus evidence
//
//   - probe, odg: of two views that name different layers to print, the pinned
//     LibreOffice prints those of the first; a first view that names none
//     prints every layer, whatever the second says; an item outside the map of
//     views has no effect.
func ViewItem(settings *Element, name string) (string, bool) {
	for _, set := range Section(settings, "settings").All(configNS, "config-item-set") {
		// The prefix of the name is the document's.
		if n := set.A(configNS, "name"); n[strings.LastIndexByte(n, ':')+1:] != "view-settings" {
			continue
		}
		for _, views := range set.All(configNS, "config-item-map-indexed") {
			if views.A(configNS, "name") != "Views" {
				continue
			}
			for _, item := range views.Child(configNS, "config-item-map-entry").All(configNS, "config-item") {
				if item.A(configNS, "name") == name {
					return item.TextContent(), true
				}
			}
			return "", false
		}
	}
	return "", false
}
