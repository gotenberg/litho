package models

// Limits bounds the resources litho spends on one document: how many bytes a
// stream may decode to, how many pixels an image may hold, how large an
// embedded PDF validation opens, how deeply form XObjects nest, how many
// parsed objects stay cached, how many pixels a rendered page may hold, and
// how large a source a [github.com/gotenberg/litho/pkg/pdf.Conversion] reads,
// how deeply the source's elements nest, how many pages it lays out, how much
// memory it holds and how large a file it writes. Each budget is an
// anti-DoS guard, not a requirement of ISO 32000: a few kilobytes of crafted
// input can otherwise ask for gigabytes of memory or unbounded work. The
// defaults ([github.com/gotenberg/litho/pkg/pdf.DefaultLimits]) sit far above
// what real documents need.
//
// A zero field keeps its default, so Limits{MaxStreamBytes: 1 << 30} raises
// one budget and leaves the others alone. A negative field, or one above its
// ceiling, makes [github.com/gotenberg/litho/pkg/pdf.Open] and
// [github.com/gotenberg/litho/pkg/pdf.Conversion.WriteTo] fail with
// [github.com/gotenberg/litho/pkg/pdf.ErrInvalidLimits], and
// [github.com/gotenberg/litho/pkg/pdf.ValidateLimits] reports the same error
// without opening a document. Pass it to
// [github.com/gotenberg/litho/pkg/pdf.Open] or
// [github.com/gotenberg/litho/pkg/pdf.OpenFile] with
// [github.com/gotenberg/litho/pkg/pdf.WithLimits], and to a
// [github.com/gotenberg/litho/pkg/pdf.Conversion] with
// [github.com/gotenberg/litho/pkg/pdf.WithConvertLimits].
//
// The ceilings below hold on a 64-bit platform. On a 32-bit one, where a Go
// int, and with it any one buffer, stops below 2 GiB, they are lower:
// MaxStreamBytes and MaxEmbeddedFileBytes at most 2 GiB - 1, MaxImagePixels at
// most 2^29 - 1 and MaxRenderPixels at most 2^27 - 1. The defaults are the same
// on both.
//
// The recursion guards that protect litho's own stack as it reads a PDF are
// not configurable: the depth of the page tree, of nested arrays and
// dictionaries, of name, number and structure trees, of CMap chains, and the
// like. A Go stack overflow is a fatal error that no recover can catch, so
// those bounds stay fixed at values real documents never approach.
//
// Limits is a plain value, safe to copy and share.
// [github.com/gotenberg/litho/pkg/pdf.Open] reads it once, and the
// [github.com/gotenberg/litho/pkg/pdf.Reader] applies it for its whole life,
// to every document a [github.com/gotenberg/litho/pkg/pdf.Writer] or
// [github.com/gotenberg/litho/pkg/pdf.Pipeline] re-reads from it too.
type Limits struct {
	// MaxStreamBytes bounds the decoded bytes of one stream: the output of
	// each FlateDecode, LZWDecode, BrotliDecode, RunLengthDecode and
	// CCITTFaxDecode filter in its chain, of a filter plugin, and of a
	// linearization hint stream. A stream past it fails to decode with
	// [github.com/gotenberg/litho/pkg/pdf.ErrStreamTooLarge]:
	// [github.com/gotenberg/litho/pkg/pdf.Reader.DecodeImage], an image's
	// Decode function and the Open function of an image or an embedded file
	// return that error, and so does a call that reads or draws a page made of
	// one, its content, a form, a pattern, a glyph procedure or a font program:
	// the stream is sound, and the page is not returned without it. Validation
	// answers for a content stream past it as for a damaged one, and reports it
	// as not checked
	// ([github.com/gotenberg/litho/pkg/pdf.WithUncheckedReport]). The image, mask
	// or shading of a page past it ends the drawing of the page with
	// [github.com/gotenberg/litho/pkg/pdf.ErrRenderTooLarge]. The image codecs,
	// DCTDecode, JPXDecode and JBIG2Decode, are bounded by MaxImagePixels
	// instead. An Open function streams a single FlateDecode, LZWDecode or
	// BrotliDecode filter without holding its output, and a read past the
	// bound fails with [github.com/gotenberg/litho/pkg/pdf.ErrStreamTooLarge]
	// as well. Default 256 MiB, at most 4 GiB.
	//
	// Ten further bounds move with it. The content of one page, summed across
	// the streams of its /Contents array, may take a quarter of it, 64 MiB by
	// default: text extraction, validation, remediation, auto-tagging and
	// redaction refuse a page with more, as they refuse a damaged one, and a call
	// that fails on it returns
	// [github.com/gotenberg/litho/pkg/pdf.ErrPageContentTooLarge]. The redaction
	// scan reads no more than that from any one stream. A quarter and not the
	// whole, because the operators parsed from a page hold several times its
	// bytes: about three and a half on a very large page, up to ten on a page of
	// short operators. The forms a page draws may take as much again, each counted
	// every time it is drawn as if the page held its content there: forms that draw
	// one another several times multiply, and the calls that read the page's text,
	// auto-tagging and redaction fail past it with the same error. A form that
	// draws nothing the call reads is not counted. The same calls fail with it too
	// on a page that shows more than 2,097,152 glyphs, those of its forms counted
	// each time they are drawn, and
	// [github.com/gotenberg/litho/pkg/pdf.Reader.ExtractTables] on a page whose
	// lines part it into more than 4,194,304 cells: those two bounds rise with a
	// raised MaxStreamBytes, and a lowered one leaves them in place.
	// [github.com/gotenberg/litho/pkg/pdf.Writer.StampPDF] and
	// [github.com/gotenberg/litho/pkg/pdf.Compose] parse none: they draw a source
	// page as one form XObject, which may take the whole of MaxStreamBytes, and a
	// form past a quarter of it is read from the source while the output is
	// written rather than held until then. The decoded object streams the
	// [github.com/gotenberg/litho/pkg/pdf.Reader] keeps cached may take the whole
	// of it, and the decoded font programs and the colour transforms built from
	// ICC profiles it keeps cached a quarter each, 64 MiB by default: when one
	// would take more, its cache is emptied and refilled, which costs re-decoding,
	// never a wrong answer. One ICC profile may take a sixteenth of it and never
	// less than 16 MiB, 16 MiB by default: a call that draws a page or decodes an
	// image it colours fails past it with
	// [github.com/gotenberg/litho/pkg/pdf.ErrStreamTooLarge]. The text one listing
	// of the interactive form makes, its fields' names, values, calculate scripts,
	// options and states, may take a sixteenth of it, 16 MiB by default:
	// [github.com/gotenberg/litho/pkg/pdf.Reader.FormFields] and
	// [github.com/gotenberg/litho/pkg/pdf.Reader.FormData] fail with
	// [github.com/gotenberg/litho/pkg/pdf.ErrFormTooLarge] past it, as they do
	// past 262,144 of its nodes, and so does
	// [github.com/gotenberg/litho/pkg/pdf.Reader.ExtractSignatures] when the names
	// of its signature fields pass it. What the parse of one object holds may take
	// a quarter of it and never less than 16 MiB, 64 MiB by default, a stream's
	// data aside: a call that needs, reads a page made of, or copies an object
	// that would hold more fails with
	// [github.com/gotenberg/litho/pkg/pdf.ErrObjectTooLarge], which wraps
	// [github.com/gotenberg/litho/pkg/pdf.ErrMalformedPDF]. The parsed objects the
	// [github.com/gotenberg/litho/pkg/pdf.Reader] keeps cached, a stream's data
	// counted at its length, may hold four times that bound, the whole of it by
	// default: past it, objects not used lately make room, as they do once
	// MaxCachedObjects are kept. The streams a write copies from a document, a
	// merge, a split, a full rewrite, keep their data within that bound together
	// until the output is written; past it, a copy reads its data from its source
	// when it is written and keeps none, so what a write holds does not grow with
	// the pages it copies. The output is the same either way.
	MaxStreamBytes int64 `json:"maxStreamBytes"`

	// MaxImagePixels bounds Width x Height of one image.
	// [github.com/gotenberg/litho/pkg/pdf.Reader.DecodeImage] and an image's
	// Decode function refuse a larger image before decoding it, and decoded
	// samples past four bytes a pixel of it, with
	// [github.com/gotenberg/litho/pkg/pdf.ErrImageTooLarge]. The sample caps
	// of the DCTDecode and JPXDecode codecs scale with it, so a codestream is
	// held to the same budget whatever its dictionary declares. JBIG2Decode,
	// one bit a pixel, is held to its bytes: a bitmap may take a byte for each
	// pixel of the budget, so a mask past it, which is read reduced to the
	// size it is drawn at, still decodes. What its segments draw and hold
	// together, however many symbols and instances they state, may take four
	// times that, and what they code the pixels of one such bitmap, eight times
	// the budget. The code-blocks of a JPEG 2000 image scale with a raised budget.
	// [github.com/gotenberg/litho/pkg/pdf.Reader.RenderPage] reads an image
	// past it reduced to about the resolution the page draws it at, and
	// [github.com/gotenberg/litho/pkg/pdf.Reader.RenderPageReport] counts it
	// in [RenderReport.ReducedImages]. It fails with
	// [github.com/gotenberg/litho/pkg/pdf.ErrRenderTooLarge] on one that
	// cannot be read so, such as a JPEG 2000 or progressive JPEG one.
	// [github.com/gotenberg/litho/pkg/pdf.WithMaxImageDPI] downsamples an
	// image past it to within it a row at a time. A
	// [github.com/gotenberg/litho/pkg/pdf.Conversion] holds each picture of
	// its source to it as well. A larger PNG that is not interlaced, or a
	// larger baseline or progressive JPEG, is drawn reduced: averaged over
	// square boxes of pixels, the smallest that leave it within the cap,
	// read a band of rows at a time or, for a JPEG, from the mean of each
	// 8 by 8 block its file codes, so the whole picture is never held. It
	// keeps its size on the page and is reported with a warning of code
	// [WarningLimitReached] and effect [EffectApproximated]. A larger
	// picture of another format, an interlaced PNG among them, fails the
	// conversion with
	// [github.com/gotenberg/litho/pkg/pdf.ErrConvertInputTooLarge], and
	// under [github.com/gotenberg/litho/pkg/pdf.WithStrictLimits] so does
	// one of any format.
	// [github.com/gotenberg/litho/pkg/pdf.Writer.ConvertColors] converts a
	// larger image a row at a time, to the bytes it converts to under a
	// larger budget, unless it is a JPEG, JPEG 2000, JBIG2 or CCITT image,
	// its soft mask has a /Matte, or its converted samples pass
	// MaxStreamBytes: it refuses those.
	// [github.com/gotenberg/litho/pkg/pdf.WithImageRecompression]
	// recompresses a larger image a row at a time, and leaves a larger JPEG
	// as it is. Default 100,000,000, at most 2^30.
	MaxImagePixels int64 `json:"maxImagePixels"`

	// MaxEmbeddedFileBytes bounds the decoded size of an embedded PDF that
	// PDF/A validation opens to check its conformance (ISO 19005-2, 6.8;
	// ISO 19005-4, 6.9). A larger embedded PDF is not validated and raises no
	// violation. An embedded file that is not a PDF is judged from its header
	// and reported whatever its size. Default 50 MiB, at most 4 GiB.
	MaxEmbeddedFileBytes int64 `json:"maxEmbeddedFileBytes"`

	// MaxFormDepth bounds how many form XObjects nest below the page: a form the
	// page paints directly, or an annotation's appearance, is at depth 1, and a
	// form that form paints at depth 2. The calls that read a page's text, its
	// text elements, tables, Markdown, contrast and generated bookmarks among
	// them, fail when the page draws a deeper one, with
	// [github.com/gotenberg/litho/pkg/pdf.ErrPageContentTooLarge] and an error
	// that names this field, and so does auto-tagging. A redaction fails when a
	// deeper one may draw in a region. Compliance validation reads forms down to
	// depth MaxFormDepth and tells the caller that asks what it did not check, and
	// a remediation leaves deeper ones as they are and reports them as not
	// checked. Compliance counts a tiling pattern and a Type 3 glyph description
	// as one level each, as a form. What forms that share sub-forms cost is bounded
	// by MaxStreamBytes, whatever their depth. Default 10, at most 256.
	//
	// Rendering and the listings of a page's images and color spaces do not
	// read it: they take whatever the content nests, to 256 levels, past which
	// they fail, [github.com/gotenberg/litho/pkg/pdf.Reader.RenderPage] with
	// [github.com/gotenberg/litho/pkg/pdf.ErrRenderTooLarge].
	MaxFormDepth int `json:"maxFormDepth"`

	// MaxCachedObjects bounds how many parsed objects the
	// [github.com/gotenberg/litho/pkg/pdf.Reader] keeps. When the cache is
	// full, an object not used lately makes room for the next one, which costs
	// parsing it again if it is asked for, never a wrong answer. What the
	// kept objects hold is bounded too, by a bound that moves with
	// MaxStreamBytes. Default 50,000, at most 8,388,607, the most indirect
	// objects ISO 32000-1, Annex C allows a file.
	MaxCachedObjects int `json:"maxCachedObjects"`

	// MaxRenderPixels bounds Width x Height of one page
	// [github.com/gotenberg/litho/pkg/pdf.Reader.RenderPage] draws, and of
	// every raster it allocates at the page's size, such as a clip. A page
	// whose size at the requested resolution exceeds it fails with
	// [github.com/gotenberg/litho/pkg/pdf.ErrRenderTooLarge] before anything
	// is drawn. The renderer holds 16 bytes a pixel for the page. Default
	// 50,000,000, a US Letter or A4 page at 600 dpi, at most 2^30.
	//
	// It bounds what drawing a page costs too: content that paints the page over
	// and over fails with the same error. A bound above the default allows as
	// much more work, and one below it no less.
	//
	// It bounds flattening transparency the same way
	// ([github.com/gotenberg/litho/pkg/pdf.Writer.FlattenTransparency], and
	// PDF/A-1 remediation). Flattening draws a page of more than a few million
	// pixels in bands of rows, at the same resolution, so what it holds of the
	// page does not grow with the bound. A page that alone passes the bound is
	// drawn at the highest resolution that fits, down to 72 dpi, and the
	// report says so. A page whose transparency does not fit at 72 dpi is not
	// flattened.
	MaxRenderPixels int64 `json:"maxRenderPixels"`

	// MaxConvertInputBytes bounds the source bytes one
	// [github.com/gotenberg/litho/pkg/pdf.Conversion] reads. A larger source
	// fails with [github.com/gotenberg/litho/pkg/pdf.ErrConvertInputTooLarge]
	// and is never truncated. The HTML, Markdown and CSV converters hold
	// the source whole, and a text source a piece at a time, within
	// MaxConvertMemoryBytes, which says what the document laid out from it
	// costs.
	//
	// For a DOCX, XLSX, PPTX, ODT, ODS, ODP, ODG or EPUB package it bounds the
	// document and not what the package carries beside it: the compressed
	// bytes of the parts a conversion parses, its XML, XHTML, relationships
	// and binary records, as the package's directory states them. Pictures,
	// fonts, media and embedded files, told by their file extension, do not
	// count: a picture is bounded by MaxImagePixels and by
	// MaxConvertOutputBytes, which bounds the file itself too, to 1 GiB at
	// most. The parts of a binary workbook count, though they are named as
	// embedded files are. A 30 MB presentation of 28 MB of photographs
	// converts under the default; a document of 20 MB of XML does not. A
	// package up to a sixty-fourth of MaxConvertMemoryBytes, 16 MiB by
	// default, is held whole; a larger one lies in a temporary file
	// ([github.com/gotenberg/litho/pkg/pdf.WithConvertTempDir]) while it is
	// converted, and its parts are read from there as they are needed, so
	// it costs the budget what the conversion parses of it. An encrypted
	// OOXML file and a flat OpenDocument file are no packages: they are
	// read whole, and the bound is their size.
	//
	// For an RTF file it bounds the file but for the data of its pictures and
	// embedded objects, within MaxConvertOutputBytes for the whole of it as
	// for a package. Like a package, one past a sixty-fourth of
	// MaxConvertMemoryBytes lies in a temporary file.
	//
	// For an email it bounds the text of the bodies, decoded, those of the
	// messages it forwards included; its pictures and files do not count.
	// MaxConvertOutputBytes bounds the source, to 1 GiB at most, and it is
	// held whole or in a temporary file as a package is.
	//
	// Default 16 MiB, more than 3,000 A4 pages of plain text at 12 points,
	// at most 1 GiB.
	MaxConvertInputBytes int64 `json:"maxConvertInputBytes"`

	// MaxConvertPages bounds the pages one
	// [github.com/gotenberg/litho/pkg/pdf.Conversion] lays out. A source of
	// any format that needs more fails with
	// [github.com/gotenberg/litho/pkg/pdf.ErrConvertTooManyPages], and
	// nothing is written: a PDF cut there would miss every page past it. The
	// pages of the whole document count, those
	// [github.com/gotenberg/litho/pkg/pdf.WithPageRanges] leaves out too, and
	// for an email
	// ([github.com/gotenberg/litho/pkg/pdf.FromEML]) those of the messages it
	// forwards and of the files merged with it; a page its application does
	// not print, such as a hidden slide, does not. The blank pages of a
	// workbook, which hold nothing to miss, are left out first when they
	// alone carry it past the bound
	// ([github.com/gotenberg/litho/pkg/pdf.FromXLSX]).
	//
	// [Limits.MaxConvertMemoryBytes] bounds what those pages hold, and a
	// document of many pages may need more than its default: a spreadsheet of
	// hundreds of thousands of cells, or Markdown of tens of thousands of
	// pages, fails with
	// [github.com/gotenberg/litho/pkg/pdf.ErrConvertMemoryBudget] first.
	// Default 10,000, at most 100,000.
	MaxConvertPages int `json:"maxConvertPages"`

	// MaxConvertMemoryBytes bounds the memory one
	// [github.com/gotenberg/litho/pkg/pdf.Conversion] holds, as litho accounts
	// it: the source, the inflated parts of a package and the XML trees built
	// from them, the HTML tree, the boxes of the layout and the computed style
	// each holds, the shaped lines, the cells of a sheet, the shapes of a
	// slide, the decoded pictures and effect bitmaps while they live, the font
	// programs an HTML source's @font-face rules load, the installed fonts it
	// draws with, and the pages and streams it writes. An installed font
	// costs its file, once for the faces of a collection that share their
	// outlines, and its parsed form: 1 to 4 MiB for a Latin face, and 25 to
	// 40 MiB for the first face of a pan-CJK file and 10 MiB for each other.
	// Conversions share the fonts they hold, and each is charged for them
	// whole, so what one is refused never depends on what runs beside it.
	// The index of the installed fonts, and the fonts it keeps between
	// conversions, are charged to none:
	// [github.com/gotenberg/litho/pkg/pdf.WithConvertFontDirs] says what they
	// hold. Each is charged before it is taken, so a conversion past the
	// budget fails with
	// [github.com/gotenberg/litho/pkg/pdf.ErrConvertMemoryBudget], naming
	// what was being held, before it takes the memory and without finishing
	// its work. Nothing is written.
	//
	// A picture whose decoded pixels, with what its decoder holds beside
	// them, would pass the budget by themselves is never decoded whole: a
	// PNG or JPEG one is drawn reduced as one past MaxImagePixels is, to at
	// most half the budget at 4 bytes a pixel, and reported the same way.
	// The bound is the budget and the picture's size alone, never what the
	// conversion holds when it meets the picture, so the same source gives
	// the same file. A picture that fits the budget by itself is decoded
	// whole, and fails the conversion as before when what is held beside it
	// leaves no room. Under
	// [github.com/gotenberg/litho/pkg/pdf.WithStrictLimits] no picture is
	// read reduced: each is decoded whole, and one the budget cannot hold
	// fails the conversion with
	// [github.com/gotenberg/litho/pkg/pdf.ErrConvertMemoryBudget].
	//
	// The account follows what a conversion keeps alive, so a document's
	// cost depends on its content and on the pages it holds at once. For
	// documents of plain paragraphs: a text source costs about 3 bytes a
	// source byte, since each page leaves memory once written, under
	// [github.com/gotenberg/litho/pkg/pdf.WithPageRanges] too, which holds
	// only the pages it writes later than they come; HTML about 120 bytes a
	// source byte in paragraphs of one line and 75 in paragraphs of several,
	// some 250 KiB a full page; a DOCX some 220 KiB a full page and a few
	// KiB a page of one line; a sheet about 0.85 to 1.5 KiB a
	// cell, half a KiB or more of it for its tags; a picture 4
	// bytes a pixel (8 for 16 bits a channel) while it is decoded, then its
	// compressed samples, and a JPEG written as it is its file. So the
	// default holds a text source at the default MaxConvertInputBytes, and
	// refuses an HTML source of more than about 8 MiB of paragraphs of one
	// line, or 14 MiB of paragraphs of several. It holds a workbook with
	// its tags up to about 680,000 cells read from ODS or 810,000 from XLSX,
	// and without them up to about 1,000,000 from ODS, more where the file
	// repeats cells, and 1,300,000 from XLSX: a spreadsheet whose tags do not
	// fit is written without them, with a [WarningLimitReached], unless
	// [github.com/gotenberg/litho/pkg/pdf.WithStrictLimits] is given.
	// [github.com/gotenberg/litho/pkg/pdf.WithConvertLogger] logs the peak
	// of the account of each conversion at Debug, which measures a caller's
	// own documents. The Go heap a
	// conversion adds peaks at about twice the budget, a refused conversion
	// included, since the garbage collector frees what is released a while
	// later, and to about three times it on a page whose painted outlines
	// multiply, beside the source as it is read, up to three times its
	// size while the buffer that holds it grows: size a host for three
	// times the budget and three times MaxConvertInputBytes per concurrent
	// conversion. Default 1 GiB, at most 64 GiB.
	MaxConvertMemoryBytes int64 `json:"maxConvertMemoryBytes"`

	// MaxConvertOutputBytes bounds the bytes of the PDF one
	// [github.com/gotenberg/litho/pkg/pdf.Conversion] writes. A conversion
	// whose file would pass it fails with
	// [github.com/gotenberg/litho/pkg/pdf.ErrConvertOutputTooLarge], naming
	// what was being written, and its file is never truncated. A source of
	// a few kilobytes can ask for gigabytes of output: one picture
	// recoloured a thousand times, a drawing repeated on ten thousand
	// pages.
	//
	// The conversion counts each picture as it encodes it, a picture it
	// then leaves out included, and each page's content and each font
	// program as it writes them, so it stops as soon as what it has made
	// passes the bound, before it encodes another picture or writes
	// another page, and nothing reaches the destination; a page selection
	// ([github.com/gotenberg/litho/pkg/pdf.WithPageRanges]) counts the
	// pictures of every page laid out. The file is counted again as it is
	// copied to the destination, and a refusal then leaves the destination
	// holding a part of it, less than the bound. The intermediate files of
	// a conversion ([github.com/gotenberg/litho/pkg/pdf.WithConvertTempDir])
	// hold no more than the bound together, beside the copy of a package
	// source, which is no larger than the bound and than 1 GiB.
	//
	// A document's file mostly holds its pictures as the file stores them,
	// a JPEG as it is and a PNG's pixels compressed again, a fifth to a
	// third larger than the PNG for a photograph and up to twenty times for
	// a smooth gradient; a sheet some 180 bytes a cell, and a page of text
	// some 5 KB. Default 1 GiB, which holds a workbook
	// at the default MaxConvertMemoryBytes six times over, at most 10^10
	// bytes, the largest file a cross-reference table addresses.
	MaxConvertOutputBytes int64 `json:"maxConvertOutputBytes"`

	// MaxConvertDepth bounds how deeply the elements of a source nest in one
	// another. A source past it fails with
	// [github.com/gotenberg/litho/pkg/pdf.ErrConvertInputTooLarge], and what
	// lies deeper is never left out. It counts every element of the XML of an
	// Office or OpenDocument document and of an SVG drawing, and the blocks,
	// the imports and the custom properties of a style sheet, so a table nested
	// in a table takes three levels and a content control two; the documents a
	// DOCX holds in chunks count from the element that places them; and for an
	// email, the messages forwarded in one another, the parts of a multipart
	// message and the groups of an RTF body, each on their own.
	//
	// HTML and Markdown, the XHTML of an EPUB and the HTML a DOCX or an email
	// holds stop at 512 elements whatever this field says: the bound of the
	// HTML parser, past which a browser flattens the tree too. A lower value
	// applies to them.
	//
	// Nesting takes no memory to speak of but time: tables nested in one
	// another are measured level by level, and the context's deadline stops
	// such a document. Default 1,024, more than ten times what the documents
	// people write nest, at most 4,096: every level takes stack, and a stack
	// overflow ends the process.
	MaxConvertDepth int `json:"maxConvertDepth"`
}
