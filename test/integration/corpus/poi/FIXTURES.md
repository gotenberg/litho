# poi corpus fixtures

Apache POI's test documents scored by the `diff` feature (see `FEATURES.md`) against Microsoft Office as Office for the web prints them through Microsoft Graph, as the libreoffice OOXML corpora are (see `corpus/libreoffice/docx/FIXTURES.md`). Office refuses some, which go unscored: in docx 4 it cannot open and 7 signed documents (`ErrorCodeLimitExceeded`); in xlsx 12 with nothing to print, 2 corrupt and 1 over its page limit; in pptx 3 corrupt, 3 signed and 1 whose archive it cannot read; in doc 1 failing its security check; in xls 17 with nothing to print, 1 corrupt and 1 over the page limit; in ppt 2 it cannot read. POI's `test-data/` holds the documents its bug reports came with, most written by Microsoft Office, in the OOXML formats and in the Word, Excel and PowerPoint 97 to 2003 binary formats. Only the lists and the hashes are committed: `make corpus-fetch CORPUS=poi` downloads the documents at the commit `POI_COMMIT` pins, and `make office-references SOURCES=poi` builds their references in the testdata, both as the libreoffice corpora's `FIXTURES.md` documents.

| Corpus     | Documents | Extensions             |
| ---------- | --------- | ---------------------- |
| `poi/docx` | 141       | `.docx`, `.dotx`       |
| `poi/xlsx` | 210       | `.xlsx`, `.xltx`       |
| `poi/xlsb` | 13        | `.xlsb`, `.xlsx` twins |
| `poi/pptx` | 74        | `.pptx`, `.potx`       |
| `poi/doc`  | 85        | `.doc`, Word 97+       |
| `poi/xls`  | 200       | `.xls`, BIFF8          |
| `poi/ppt`  | 73        | `.ppt`, PowerPoint 97+ |

litho reads none of the 97 to 2003 binary formats yet: the `doc`, `xls` and `ppt` cells score a convert error on every document until it does. Their references are the target its converters work towards.

| Path                      | What it holds                                                                                                    |
| ------------------------- | ---------------------------------------------------------------------------------------------------------------- |
| `<format>/documents.json` | The documents, each `{"id", "path"}`: the ID its path under `test-data/`, the path its path in POI               |
| `<format>/files.sha256`   | `<sha256>  <path>` for each document, then POI's `legal/LICENSE` and `legal/NOTICE`                              |
| `<format>/manifest.json`  | The corpus manifest; `references.source_pin` names `POI_COMMIT`                                                  |
| `corpus update`           | `make corpus-update CORPUS=poi/<format> CHECKOUT=<dir>`: rewrites the two lists above from a checkout at the pin |
| `corpus fetch`            | `make corpus-fetch CORPUS=poi`: downloads the listed files from GitHub at the pin, hash-checked                  |

## How the documents were chosen

`corpus update` walks `test-data/` and keeps a document of the format's extensions when:

- it is at most 150 KiB, as the libreoffice corpora's documents are;
- POI's own `test-data/poi-integration-exceptions.csv` does not list it: those are the encrypted, malformed and fuzzed files POI expects to fail on;
- it qualifies as `corpus update` (`cmd/corpus/select_qualify.go`) decides: a well-formed package or compound file of its format with no macros, ActiveX controls or embedded objects (charts aside), no EMF, WMF, SVM or TIFF picture and no audio or video; a binary document must be Word 97 or later, Excel 97 or later (BIFF8) or PowerPoint 97 or later, and unencrypted;
- its bytes are not those of a document already kept.

The qualifying documents are sorted by ID and the first 200 of each format kept.

The DOCX, XLSX and PPTX documents left out for an EMF, WMF or TIFF picture alone, or for an embedded object its picture stands for, are selected beside them, up to 60 of each format, each of at most 1 MiB: a document that holds an EMF, WMF or TIFF picture (`.emf`, `.wmf`, `.emz`, `.wmz`, `.tif`, `.tiff`) and no macros, ActiveX control, SVM picture, audio or video (`metafileQualifies` in `cmd/corpus/select_qualify.go`). Their embedded objects stay: the picture is most often the preview an application prints in place of one. The documents selected without them keep their place, so a list only grows. That adds 12 documents in docx, 10 in xlsx and 17 in pptx. POI's list of exceptions and the rule on identical bytes apply to them too.

`poi/xlsb` keeps, beside its nine binary workbooks, the four documents their options name (see "Twins of the binary workbooks"), whatever the rules above say of them.

POI is under the Apache License 2.0; its test documents come from its bug reports and are downloaded for testing, never committed.

## Twins of the binary workbooks

Microsoft Graph converts no `.xlsb`. Where POI holds the same workbook saved as `.xlsx`, `xlsb/options/<fixture ID with / written __>/options.json` names it under `reference_of`, and Excel's print of it is the reference of both (`FEATURES.md`, "Twins and litho's own options"). Office wrote both files of each pair.

| Fixtures                                                                      | Reference                                                                                |
| ----------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------- |
| `51519`, `WithTextBox`, `comments`, `sample` in `spreadsheet/`                | The `.xlsx` of the same name                                                             |
| `62815`, `Simple`, `bug66682`, `date`, `hyperlink` in `spreadsheet/`, `.xlsb` | None: POI holds no other file of the workbook, and `diff` leaves it unscored, saying why |

## Expected text

Six references hold part of the text, text the page does not show, or words in broken tokens. Each keeps, under `<format>/options/<fixture ID with / written __>/`, an `options.json` naming `expectedText` and the file `expected-text.txt` it names: the page's text in reading order, written from the source's runs and read against the reference drawn at 72 dpi. `corpus update` rewrites the lists alone and leaves the directory, and a directory that names no listed fixture fails the corpus's load. The `diff` cell scores litho's text against the file and reads the reference for the pages, layout, links and outline alone; the reference is the one built without the file (`FEATURES.md`, "Expected text").

| Fixture                                       | What the reference does                                                                                                                                                                                 |
| --------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `pptx` `slideshow/smartart-rotated-text.pptx` | Draws the text of turned SmartArt nodes and of a turned text box as outlines                                                                                                                            |
| `pptx` `slideshow/smartart-simple.pptx`       | Spaces the slide's text box out of its words, so a word reads as several tokens (`cont ains`)                                                                                                           |
| `xlsx` `spreadsheet/57362.xlsx`               | Writes the chart crossing pages 2 and 3 whole on page 3 under the clip of the print area, its right value axis title `Axis Title` included, which page 3 does not show; pages 1 and 2 hold litho's text |
| `pptx` `slideshow/ArtisticEffectSample.pptx`  | Spaces the first slide's footer out of its words, so a word reads as several tokens (`Co pyrigh t`)                                                                                                     |
| `pptx` `slideshow/bug65228.pptx`              | Draws the slide's footer and its number as outlines; holds the title                                                                                                                                    |
| `xlsx` `spreadsheet/49156.xlsx`               | Writes column K, past the print area `$A$1:$J$78`, in the first page's text, 30 cells of digits no page shows                                                                                           |

## Dead ends

Three fixtures fail `diff` for a reason no converter faithful to the application's page can act on. Each keeps, under `<format>/options/<fixture ID with / written __>/`, an `options.json` naming `deadEnd`, its kind and a line saying what the reference or the document does: the `diff` cell leaves it unscored with that reason and its scores, counts it in `dead_end`, and fails it once its scores clear the bars (`FEATURES.md`, "Dead ends"). The scores in parentheses are those of litho's conversion against the reference.

| Fixture                         | Kind | What the reference or the document does, and the evidence                                                                                                                                                                                                                                                                                                                                                                        |
| ------------------------------- | ---- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `pptx` `slideshow/51187.pptx`   | web  | PowerPoint for the web prints a picture's description, `SRS_Globe_lr2`, as text on the slide; litho keeps it in the structure tree (text 0, layout 0.973)                                                                                                                                                                                                                                                                        |
| `xlsx` `spreadsheet/47504.xlsx` | web  | Excel for the web writes a picture's link to `Sheet1!A1` as a URI that leads nowhere; litho writes no dead link (links 0; text 1, layout 0.757)                                                                                                                                                                                                                                                                                  |
| `xlsx` `spreadsheet/64508.xlsx` | rig  | Both pages show each 13-digit barcode cut at its column's edge, then the quantity, alike at 130 dpi; the clipped barcode ends 0.78 point before the quantity in Excel's PDF, so PDF.js reads `06309965102852.000`, and 1.8 points before it in litho's, which litho's reader reads as two words. A text written from the cells scores 0.55: both readers also join the cut headers and the fourth row (text 0.847, layout 0.963) |
