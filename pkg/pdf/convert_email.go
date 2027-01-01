package pdf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"

	emailconv "github.com/gotenberg/litho/pkg/internal/convert/email"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/email"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// mergedFileBytes is what merging holds for each file of an email, whatever its
// pages: its document, open until the last is written, and the copy the merge
// reads.
const mergedFileBytes = 64 << 10

// FromEML returns the conversion of src, an email in the Internet message
// format (RFC 5322 and MIME, RFC 2045 to 2049): the .eml file a mail
// application saves.
//
//   - A block at the top of the first page shows the subject, then who
//     sent the message to whom, when, and the files it carries with their
//     sizes, in the language of [WithLocale]. The date is in the zone the
//     message was sent from. Blind copies are not shown.
//   - The body is below it: the HTML form of the message, laid out as
//     [FromHTML] lays one out, else its plain text, in a monospaced font
//     with its line breaks, its quotes barred and its URLs linked. The style
//     sheets of the message reach neither the block nor the page setup, and
//     nothing in it can cover the block.
//   - The pictures the message carries for its body are drawn, those in EMF
//     and WMF included. Those it names on the network are left out unless
//     [WithHTTPClient] fetches them. No script runs.
//   - A forwarded message prints on pages of its own after the one that
//     carries it, with its own block.
//   - The files are attached to the PDF, or as [WithEmailAttachments] says.
//
// The document's title is the subject and its author the sender's name. The
// structure tree holds the subject as a heading, the block as a table and
// the body's elements, and the outline has an entry a message.
//
// The text of a message is read in the encoding it declares; without one,
// or where the text is not in it, in UTF-8 when it is valid, else in the
// encoding of the language of [WithLocale], with a
// [models.WarningEncodingGuessed]. A message that breaks its format, with a
// boundary missing or a header cut short, prints what can be read of it.
//
// A signed message prints its content; the signature is neither checked
// nor kept. The winmail.dat file Outlook sends to others is attached as it
// is.
//
// A message encrypted with S/MIME or OpenPGP fails with
// [ErrConvertEncrypted]: litho opens none. An encrypted message or part
// within one that reads is a file of it, reported as a
// [models.WarningContentUnsupported]; an OpenPGP block quoted in a text
// prints as text.
//
// The options of an HTML source that an email has a use for, those of
// [WebOption] and [WithSinglePage], hold for the block and the body of each
// message:
//
//   - A style sheet of [WithUserStylesheet] styles both, below the block's
//     own styles and those of the message, and above them where it says
//     !important; its @page rules set the pages.
//   - A band of [WithHeader] or [WithFooter], a page-margin box and the page
//     numbers count the pages of the whole PDF, those of the forwarded and
//     of the merged files included. string(document-title) is the subject of
//     the email. The message's own styles reach none of them.
//   - [WithSinglePage] writes a page a message, its block above its body.
//
// The conversion costs what the bodies hold, not what the message carries.
// [models.Limits.MaxConvertInputBytes] bounds the text of the bodies, and
// [models.Limits.MaxConvertMemoryBytes] what laying each message out holds,
// as an HTML source's. The source may be as large as
// [models.Limits.MaxConvertOutputBytes]: past a sixty-fourth of the memory
// limit it lies in a temporary file ([WithConvertTempDir]), and each attached
// file goes from there to the PDF as it is decoded, compressed unless its
// first bytes show that it is compressed already. Merged attachments cost
// what [WithEmailAttachments] says. A source without any field of a message
// header fails with [ErrConvertMalformed].
func FromEML(src io.Reader, opts ...EmailOption) *Conversion {
	return newEmail(kindEML, src, opts)
}

// FromMSG returns the conversion of src, an email Outlook saved as a .msg
// file (MS-OXMSG). It prints as [FromEML] prints a message, with the same
// options. The body is the HTML form the file stores, plain or within
// rich text (MS-OXRTFEX), else the rich text the message was written in, else
// its plain text. Rich text prints as an HTML body does: its formatting,
// lists, tables, links and pictures, not the size, the headers and the footers
// of its pages. A drawing in it that holds neither a picture nor text is left
// out, with a [models.WarningContentUnsupported]. It costs what [FromEML]
// says, within the same limits, rich text counting as text of the body.
func FromMSG(src io.Reader, opts ...EmailOption) *Conversion {
	return newEmail(kindMSG, src, opts)
}

func newEmail(kind convertKind, src io.Reader, opts []EmailOption) *Conversion {
	var cfg convertConfig
	for _, o := range opts {
		if o != nil {
			o.applyConvert(&cfg)
		}
	}
	return newConversion(kind, src, cfg)
}

// readEmail reads the message src holds, or o.emailSource. The files of the
// message are cut from the source as they are read, so both stay open until
// the caller calls closeAll.
func readEmail(ctx context.Context, src io.Reader, kind convertKind, o *convertConfig, l models.Limits) (_ *email.Message, _ []typeset.Warning, closeAll func() error, err error) {
	file, parsed := packageInput(l)
	hold := sourceHold(l, o.spool)
	source := o.emailSource
	release := func() error { return nil }
	if source == nil {
		if source, err = office.ReadSource(ctx, src, office.SourceOptions{MaxBytes: file, Hold: hold, Dir: o.tempDir}); err != nil {
			return nil, nil, nil, err
		}
		release = source.Close
	}
	read := email.ReadEML
	if kind == kindMSG {
		read = email.ReadMSG
	}
	m, warnings, err := read(ctx, source, email.Options{Locale: o.locale, MaxTextBytes: parsed, Hold: hold, TempDir: o.tempDir})
	if err != nil {
		return nil, nil, nil, errors.Join(err, release())
	}
	return m, warnings, func() error { return errors.Join(m.Close(), release()) }, nil
}

// convertEmail lays m, an email, out. Its errors wrap the public sentinels
// themselves.
func convertEmail(ctx context.Context, m *email.Message, warnings []typeset.Warning, kind convertKind, fonts *text.Fonts, o *convertConfig, version typeset.Version, l models.Limits) (*typeset.Document, error) {
	opts := emailconv.Options{
		// The text a body is written into passes the bytes it was read from by
		// its markup.
		Page:   o.htmlOptions(version, limits.MaxConvertInputBytesCeiling, l.MaxConvertPages),
		Locale: o.locale,
		Keep:   o.emailKeep,
		Merged: o.emailKeep != nil,
		After:  o.emailAfter,
	}
	if o.emailAttachments == models.EmailAttachmentsListed {
		opts.Keep = func(int) bool { return false }
	}
	doc, err := emailconv.Convert(ctx, m, warnings, fonts, opts)
	if err != nil {
		return nil, fmt.Errorf("converting %s: %w", kind.name(), err)
	}
	return doc, nil
}

// attachmentKinds are the formats an attachment converts from, by its
// name's extension.
var attachmentKinds = map[string]convertKind{
	".txt": kindText, ".log": kindText,
	".html": kindHTML, ".htm": kindHTML,
	".md":   kindMarkdown,
	".epub": kindEPUB,
	".docx": kindDOCX, ".docm": kindDOCX, ".dotx": kindDOCX, ".dotm": kindDOCX,
	".rtf": kindRTF,
	".odt": kindODT, ".ott": kindODT, ".fodt": kindODT,
	".xlsx": kindXLSX, ".xlsm": kindXLSX, ".xltx": kindXLSX, ".xltm": kindXLSX, ".xlsb": kindXLSX,
	".ods": kindODS, ".ots": kindODS, ".fods": kindODS,
	".csv": kindCSV, ".tsv": kindCSV,
	".pptx": kindPPTX, ".pptm": kindPPTX, ".potx": kindPPTX, ".potm": kindPPTX, ".ppsx": kindPPTX, ".ppsm": kindPPTX,
	".odp": kindODP, ".otp": kindODP, ".fodp": kindODP,
	".odg": kindODG, ".otg": kindODG, ".fodg": kindODG,
	".png": kindImage, ".jpg": kindImage, ".jpeg": kindImage, ".gif": kindImage, ".webp": kindImage,
	".bmp": kindImage, ".tif": kindImage, ".tiff": kindImage, ".jp2": kindImage, ".ico": kindImage,
	".svg": kindImage, ".svgz": kindImage, ".emf": kindImage, ".emz": kindImage, ".wmf": kindImage, ".wmz": kindImage,
	".eml": kindEML, ".msg": kindMSG,
}

// emailFile is a file of an email a conversion merges
// ([models.EmailAttachmentsMerged]).
type emailFile struct {
	name string
	kind convertKind
	// isPDF is a file that is a PDF, taken as it is.
	isPDF bool
	// data is the file, and pdf its pages.
	data, pdf *io.SectionReader
	// why is why it does not print, "" for a file that does.
	why string
	// keep attaches it to the PDF beside its pages.
	keep   bool
	report *models.ConvertReport
}

// notMergedError is why a file is not merged, in the report's words.
type notMergedError string

func (e notMergedError) Error() string { return string(e) }

// mailSpool holds what the steps of a merged email hand on, one after the
// other in one temporary file: an email may carry more files than a process
// may open.
type mailSpool struct {
	file   *os.File
	size   int64
	source *office.Source // the email
}

func newMailSpool(dir string) (*mailSpool, error) {
	f, err := os.CreateTemp(dir, "litho-email-*")
	if err != nil {
		return nil, err
	}
	return &mailSpool{file: f}, nil
}

// Write appends p.
func (s *mailSpool) Write(p []byte) (int, error) {
	n, err := s.file.WriteAt(p, s.size)
	s.size += int64(n)
	return n, err
}

// since returns what was written from start on.
func (s *mailSpool) since(start int64) *io.SectionReader {
	return io.NewSectionReader(s.file, start, s.size-start)
}

// close closes the email, and closes and removes the file.
func (s *mailSpool) close() error {
	var err error
	if s.source != nil {
		err = s.source.Close()
	}
	return errors.Join(err, s.file.Close(), os.Remove(s.file.Name()))
}

// convertMerged converts an email and the files it carries, each on its own
// and one after the other, and merges their pages into dst
// ([models.EmailAttachmentsMerged]). The files come first: one that does not
// convert is then attached to the message.
//
// Under a [MemoryPool] the steps are one conversion: each holds the one lease
// they share, at the age of the first, and gives back what it held before the
// next starts. Between two steps the source and its files are on disk.
func (c *Conversion) convertMerged(ctx context.Context, dst io.Writer, o convertConfig, version typeset.Version, env convertEnv) (*models.ConvertReport, error) {
	name := c.kind.name()
	if o.logger == nil {
		o.logger = slog.New(slog.DiscardHandler)
	}
	budget := limits.WithDefaults(o.limits)
	spool, err := newMailSpool(o.tempDir)
	if err != nil {
		return nil, fmt.Errorf("converting %s: %w", name, err)
	}
	defer func() {
		if err := spool.close(); err != nil {
			o.logger.Debug("convert: removing the files of an email failed", slog.Any("error", err))
		}
	}()
	limit, _ := packageInput(budget)
	source, err := office.ReadSource(ctx, c.src, office.SourceOptions{MaxBytes: limit, Hold: 1, Dir: o.tempDir})
	if err != nil {
		return nil, fmt.Errorf("converting %s: %w", name, err)
	}
	spool.source = source
	o.emailSource = source
	if pool := limits.PoolFrom(ctx); pool != nil {
		o.lease = pool.Conversion(ctx)
	}
	title, files, err := c.spoolFiles(ctx, &o, budget, spool)
	if err != nil {
		return nil, fmt.Errorf("converting %s: %w", name, err)
	}

	room := budget.MaxConvertPages - 1 // the message has one at least
	for i := range files {
		f := &files[i]
		if f.why != "" {
			continue
		}
		if err := f.convert(ctx, o, env, room, spool); err != nil {
			if errors.Is(err, ErrConvertTooManyPages) {
				return nil, fmt.Errorf("converting %s: %w", name, limits.TooManyPages(budget.MaxConvertPages))
			}
			if ctx.Err() != nil || errors.Is(err, ErrConvertNoFonts) || errors.Is(err, ErrConvertResourceUnavailable) || pastLimit(err) {
				// The file reads: attached, it would lack the pages the caller
				// asked for, which a larger limit makes.
				return nil, fmt.Errorf("converting %s: attachment %q: %w", name, warn.Shown(f.name), err)
			}
			f.why = err.Error()
			continue
		}
		room -= f.report.Pages
	}

	message := o
	message.pageRanges = ""
	message.emailAfter = budget.MaxConvertPages - 1 - room
	message.emailKeep = func(n int) bool { return files[n].why != "" || files[n].keep }
	message.limits = budget
	message.limits.MaxConvertPages = room + 1
	start := spool.size
	// The reader is not read: it says that the step can start again.
	again := io.NewSectionReader(source, 0, source.Size())
	report, err := newConversion(c.kind, again, message).attempt(ctx, spool, message, version)
	if errors.Is(err, ErrConvertTooManyPages) {
		// Its limit was what the files left of the email's.
		err = fmt.Errorf("converting %s: %w", name, limits.TooManyPages(budget.MaxConvertPages))
	}
	if err != nil {
		return nil, err
	}

	parts, labels := []*io.SectionReader{spool.since(start)}, []string{title}
	for _, f := range files {
		if f.why != "" {
			w := emailconv.NotPrinted(f.name, true, f.why)
			addWarning(report, models.ConvertWarning{Code: models.WarningContentUnsupported, Effect: models.EffectOmitted, Message: warn.Message(w.Message)})
			continue
		}
		parts, labels = append(parts, f.pdf), append(labels, f.name)
		addReport(report, f.report, f.name)
	}
	if o.pageRanges == "" {
		if err := mergeFiles(ctx, parts, labels, dst, &o, version); err != nil {
			return nil, fmt.Errorf("converting %s: merging its attachments: %w", name, err)
		}
		return report, nil
	}
	pages, err := resolvePageRanges(o.pageRanges, report.Pages)
	if err != nil {
		return nil, fmt.Errorf("converting %s: %w", name, err)
	}
	start = spool.size
	if err := mergeFiles(ctx, parts, labels, spool, &o, version); err != nil {
		return nil, fmt.Errorf("converting %s: merging its attachments: %w", name, err)
	}
	if err := writePages(ctx, spool.since(start), pages, dst, &o, version); err != nil {
		return nil, fmt.Errorf("converting %s: selecting pages: %w", name, err)
	}
	report.Pages = len(pages)
	for i := range report.Warnings {
		// 0 for a page left out.
		w := &report.Warnings[i]
		w.Page = slices.Index(pages, w.Page) + 1
	}
	return report, nil
}

// writePages writes the pages of the PDF f to dst, in their order: a link to
// another page is dropped, and a bookmark on one replaced by those under it
// ([WithPageRanges]).
func writePages(ctx context.Context, f *io.SectionReader, pages []int, dst io.Writer, o *convertConfig, version typeset.Version) error {
	r, err := openTemp(ctx, f, o)
	if err != nil {
		return err
	}
	defer r.Close()
	_, mem, end := limits.WithBudget(ctx, limits.WithDefaults(o.limits))
	defer end()
	return Split(ctx, r, pages, mem.LimitOutput(dst), mergeOptions(o, version)...)
}

// mergeOptions returns how the PDFs of a merged email are written.
func mergeOptions(o *convertConfig, version typeset.Version) []WriteOption {
	opts := []WriteOption{WithWriteLogger(o.logger), WithSignatureRemoval()}
	if version != typeset.Version14 {
		opts = append(opts, WithObjectStreams())
	}
	return opts
}

// forAttachment returns the options an attached file converts under, those of
// the email that its format takes. The bands and the page numbers are the
// messages': most files print with their own, and so do all. The file has a
// name of its own.
func (o *convertConfig) forAttachment(name string, maxPages int) convertConfig {
	c := *o
	c.bands, c.firstPageNumber, c.firstPageNumberSet = nil, 0, false
	c.pageRanges = ""
	c.sourceFileName = office.FileName(name)
	if strings.EqualFold(path.Ext(name), ".tsv") {
		c.csvSeparators, c.csvSeparatorSet = []rune{'\t'}, true
	}
	c.emailAttachments, c.emailSource = models.EmailAttachmentsEmbedded, nil
	c.limits.MaxConvertPages = maxPages
	return c
}

// spoolFiles reads the email in o.emailSource and writes each of its files that
// may print to a temporary file. title is the message's.
func (c *Conversion) spoolFiles(ctx context.Context, o *convertConfig, budget models.Limits, spool *mailSpool) (title string, files []emailFile, err error) {
	ctx, mem, end := limits.WithBudget(ctx, budget)
	defer end()
	if o.lease != nil {
		defer o.lease.End()
		if ctx, err = mem.Lease(ctx, o.lease, false); err != nil {
			return "", nil, fmt.Errorf("waiting for memory: %w", err)
		}
	}
	m, _, closeMail, err := readEmail(ctx, nil, c.kind, o, budget)
	if err != nil {
		return "", nil, err
	}
	defer func() { err = errors.Join(err, closeMail()) }()
	for _, a := range emailconv.Files(m) {
		f := emailFile{name: a.Name}
		var known bool
		f.kind, f.isPDF, known = attachmentKind(a)
		switch {
		case a.Encrypted != "":
			f.why = "it is encrypted with " + a.Encrypted
		case !known:
			f.why = "its format is not one litho converts"
		default:
			data, err := a.Open(ctx)
			if err != nil {
				return "", nil, err
			}
			start := spool.size
			if _, err := io.Copy(spool, data); err != nil {
				return "", nil, err
			}
			f.data = spool.since(start)
			// A PDF is often sent under a type or a name of no meaning.
			head := make([]byte, len("%PDF-"))
			if n, _ := f.data.ReadAt(head, 0); string(head[:n]) == "%PDF-" {
				f.isPDF = true
			}
		}
		files = append(files, f)
	}
	return emailconv.Title(m, o.locale), files, mem.Err()
}

// attachmentKind returns the format a converts from, or that it is a PDF, by
// its name, else by its type. known is false for a file that is neither.
func attachmentKind(a email.Attachment) (kind convertKind, isPDF, known bool) {
	for _, ext := range []string{strings.ToLower(path.Ext(a.Name)), email.Extension(a.MIMEType)} {
		if ext == ".pdf" {
			return 0, true, true
		}
		if kind, ok := attachmentKinds[ext]; ok {
			return kind, false, true
		}
	}
	return 0, false, false
}

// convert makes the pages of f, at most maxPages, under the options o of
// the email.
func (f *emailFile) convert(ctx context.Context, o convertConfig, env convertEnv, maxPages int, spool *mailSpool) error {
	if maxPages <= 0 {
		return ErrConvertTooManyPages
	}
	if f.isPDF {
		return f.take(ctx, &o, maxPages)
	}
	start := spool.size
	report, err := newConversion(f.kind, f.data, o.forAttachment(f.name, maxPages)).run(ctx, spool, env)
	if err != nil {
		return err
	}
	f.pdf, f.report = spool.since(start), report
	return nil
}

// take makes the pages of a file that is a PDF its own.
func (f *emailFile) take(ctx context.Context, o *convertConfig, maxPages int) error {
	r, err := openTemp(ctx, f.data, o)
	if err != nil {
		return err
	}
	defer r.Close()
	if r.IsEncrypted() {
		return notMergedError("it is encrypted")
	}
	n, err := r.PageCount(ctx)
	if err != nil {
		return err
	}
	if n > maxPages {
		return ErrConvertTooManyPages
	}
	// The merged pages lose a signature: the file it signs stays whole.
	if f.keep, err = r.HasSignatures(ctx); err != nil {
		return err
	}
	f.pdf, f.report = f.data, &models.ConvertReport{Pages: n}
	return nil
}

// pastLimit reports whether err is a limit other than the one on the pages.
func pastLimit(err error) bool {
	return errors.Is(err, ErrConvertInputTooLarge) || errors.Is(err, ErrConvertOutputTooLarge) ||
		errors.Is(err, ErrImageTooLarge) || errors.Is(err, ErrStreamTooLarge) || errors.Is(err, ErrObjectTooLarge)
}

// addReport adds the report of the attachment name, whose pages follow, to
// report.
func addReport(report, of *models.ConvertReport, name string) {
	for _, w := range of.Warnings {
		w.Message = warn.Message(warn.Shown(name) + ": " + w.Message)
		if w.Page > 0 {
			w.Page += report.Pages
		}
		addWarning(report, w)
	}
	for _, m := range of.MissingFonts {
		if !slices.Contains(report.MissingFonts, m) {
			report.MissingFonts = append(report.MissingFonts, m)
		}
	}
	report.Pages += of.Pages
}

// addWarning adds w to report, which lists as many as that of any
// conversion, and says so of the first past them.
func addWarning(report *models.ConvertReport, w models.ConvertWarning) {
	switch n := len(report.Warnings); {
	case n < warn.MaxReported:
		report.Warnings = append(report.Warnings, w)
	case n == warn.MaxReported:
		report.Warnings = append(report.Warnings, models.ConvertWarning{
			Code: models.WarningLimitReached, Effect: models.EffectOmitted,
			Message: "the conversion met more warnings in the attachments, left out of the report",
		})
	}
}

// openTemp opens the PDF f holds.
func openTemp(ctx context.Context, f *io.SectionReader, o *convertConfig) (*Reader, error) {
	return Open(ctx, f, f.Size(), WithLimits(o.limits), WithLogger(o.logger))
}

// mergeFiles merges the PDF files into dst, each under a bookmark of its
// label.
func mergeFiles(ctx context.Context, files []*io.SectionReader, labels []string, dst io.Writer, o *convertConfig, version typeset.Version) error {
	_, mem, end := limits.WithBudget(ctx, limits.WithDefaults(o.limits))
	defer end()
	if err := mem.Charge(int64(len(files))*mergedFileBytes, "files to merge"); err != nil {
		return err
	}
	readers := make([]*Reader, 0, len(files))
	for _, f := range files {
		r, err := openTemp(ctx, f, o)
		if err != nil {
			return err
		}
		defer r.Close()
		readers = append(readers, r)
	}
	bookmarks := BookmarkOptions{WrapEachSource: true, SourceLabels: labels}
	if o.omitOutline {
		// A file that is a PDF may bring an outline of its own.
		bookmarks = BookmarkOptions{Handling: models.BookmarkNone}
	}
	opts := append(mergeOptions(o, version), WithBookmarks(bookmarks))
	return Merge(ctx, readers, mem.LimitOutput(dst), opts...)
}
