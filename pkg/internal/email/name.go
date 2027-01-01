package email

import (
	"path"
	"strconv"
	"strings"
)

// extensions are the extensions given to files a message leaves without a
// name, by media type. They are litho's own: the ones of package mime
// depend on the machine.
var extensions = map[string]string{
	"application/json": ".json", "application/msword": ".doc", "application/pdf": ".pdf",
	"application/pgp-encrypted": ".asc", "application/pkcs7-mime": ".p7m", "application/x-pkcs7-mime": ".p7m",
	"application/rtf": ".rtf", "application/xml": ".xml", "application/zip": ".zip",
	"application/vnd.ms-excel": ".xls", "application/vnd.ms-excel.sheet.binary.macroenabled.12": ".xlsb", "application/vnd.ms-powerpoint": ".ppt",
	"application/vnd.oasis.opendocument.graphics":                               ".odg",
	"application/vnd.oasis.opendocument.graphics-template":                      ".otg",
	"application/vnd.oasis.opendocument.presentation":                           ".odp",
	"application/vnd.oasis.opendocument.spreadsheet":                            ".ods",
	"application/vnd.oasis.opendocument.text":                                   ".odt",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         ".xlsx",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   ".docx",
	"application/vnd.openxmlformats-officedocument.presentationml.slideshow":    ".ppsx",
	"application/epub+zip": ".epub", "application/vnd.ms-outlook": ".msg",
	"image/emf": ".emf", "image/x-emf": ".emf", "image/wmf": ".wmf", "image/x-wmf": ".wmf", "image/jp2": ".jp2",
	"image/vnd.microsoft.icon": ".ico", "image/x-icon": ".ico",
	"image/bmp": ".bmp", "image/gif": ".gif", "image/jpeg": ".jpg", "image/pjpeg": ".jpg", "image/png": ".png",
	"image/svg+xml": ".svg", "image/tiff": ".tif", "image/webp": ".webp",
	"message/delivery-status": ".txt", "message/rfc822": ".eml", "text/calendar": ".ics", "text/csv": ".csv",
	"text/html": ".html", "text/markdown": ".md", "text/plain": ".txt", "text/rtf": ".rtf", "text/tab-separated-values": ".tsv", "text/rfc822-headers": ".txt",
	"text/vcard": ".vcf", "text/x-vcard": ".vcf", "text/xml": ".xml",
}

// fileName returns name safe to show and to save: without a directory,
// control characters or characters that reorder it, at most
// [maxNameRunes] long with its extension kept. A name left empty is
// "attachment-" and n with the extension of mimeType.
func fileName(name, mimeType string, n int) string {
	name = clean(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSpace(name)
	if strings.Trim(name, ". ") == "" {
		return "attachment-" + strconv.Itoa(n) + extensions[mimeType]
	}
	if runes := []rune(name); len(runes) > maxNameRunes {
		ext := []rune(path.Ext(name))
		if len(ext) > 16 {
			ext = nil
		}
		name = string(runes[:maxNameRunes-len(ext)]) + string(ext)
	}
	return name
}

// uniqueNames gives each attachment of m a name none before it has.
func (m *Message) uniqueNames() {
	seen := map[string]int{}
	for i := range m.Attachments {
		m.Attachments[i].Name = UniqueName(seen, m.Attachments[i].Name)
	}
}

// UniqueName returns name, with a number before its extension when it
// returned it before. seen counts the files of each name between calls, so
// that the thousandth of one name is not counted from the first.
func UniqueName(seen map[string]int, name string) string {
	seen[name]++
	if seen[name] == 1 {
		return name
	}
	ext := path.Ext(name)
	for {
		unique := strings.TrimSuffix(name, ext) + " (" + strconv.Itoa(seen[name]) + ")" + ext
		if seen[unique] == 0 {
			seen[unique] = 1
			return unique
		}
		seen[name]++
	}
}

// Extension returns the extension of the files of a media type, "" for one
// it does not know.
func Extension(mimeType string) string { return extensions[mimeType] }
