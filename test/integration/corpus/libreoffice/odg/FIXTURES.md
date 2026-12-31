# libreoffice/odg corpus fixtures

OpenDocument drawings scored by the `diff` feature (see `FEATURES.md`) against LibreOffice Draw as Gotenberg's LibreOffice route prints them: the image `GOTENBERG_IMAGE` in `corpus/versions.env` pins (`gotenberg/gotenberg:9.16.0`, LibreOffice 26.8.3.1), route `/forms/libreoffice/convert`. A selection of the drawings LibreOffice's tests hold at the commit `LIBREOFFICE_CORE_COMMIT` pins, of which only the list and the hashes are committed; the references are built by `corpus references` into the testdata and never committed. The corpus works as the libreoffice/odp corpus does: its `FIXTURES.md` and those it names document the scripts, the provisioning and the reference checks, which apply here with `odg` for `odp` (`make corpus-fetch CORPUS=libreoffice/odg`, `make corpus-references CORPUS=libreoffice/odg`).

| Path                                      | What it holds                                                                              |
| ----------------------------------------- | ------------------------------------------------------------------------------------------ |
| `documents.json`                          | The 77 drawings, each by its ID, `<dir>/<file>` (`svx/a.odg`, `xmloff/b.fodg`)             |
| `files.sha256`                            | Every fetched file, `<sha256>  <path in LibreOffice core>`: the drawings and `COPYING.MPL` |
| `options/<fixture ID with / written __>/` | The expected text of a drawing (see "Expected text")                                       |

## How the documents were chosen

LibreOffice has few drawings, spread over the tests of every module that draws. `corpus update` reads the `.odg` and `.fodg` files at the top of the directories below at the pinned commit and keeps a drawing when:

- it is at most 1 MiB, not the 150 KiB of the other corpora: two drawings are larger, `sd/rhbz1870501.odg` and `sd/tdf151746.odg`;
- its name is plain ASCII (letters, digits, dot, underscore, hyphen);
- a `.odg` is a zip package whose `content.xml` holds an `office:drawing` body, with no entry under `Basic/` (macros), no audio or video file, and every `Object*/` directory a chart by the manifest's media type; a `.fodg` is a flat file holding an `office:drawing` body, with no `draw:plugin` and no audio or video. A drawing that holds a WMF, EMF or SVM picture stays, unlike a presentation: a picture litho does not draw is a difference to score;
- the route converts it: every candidate did.

| Directory                        | IDs                        | Drawings | Qualifying | Cap |
| -------------------------------- | -------------------------- | -------- | ---------- | --- |
| `sd/qa/unit/data/odg`            | `sd/<file>`                | 15       | 15         | 20  |
| `sd/qa/unit/data`                | `sd-data/<file>`           | 15       | 15         | 20  |
| `sd/qa/unit/tiledrendering/data` | `sd-tiledrendering/<file>` | 5        | 5          | 10  |
| `svx/qa/unit/data`               | `svx/<file>`               | 17       | 17         | 20  |
| `svx/doc`                        | `svx-doc/<file>`           | 1        | 1          | 5   |
| `xmloff/qa/unit/data`            | `xmloff/<file>`            | 9        | 9          | 20  |
| `filter/qa/unit/data`            | `filter/<file>`            | 8        | 7          | 10  |
| `vcl/qa/cppunit/pdfexport/data`  | `vcl/<file>`               | 4        | 4          | 10  |
| `desktop/qa/data`                | `desktop/<file>`           | 2        | 2          | 5   |
| `sfx2/qa/cppunit/data`           | `sfx2/<file>`              | 1        | 1          | 5   |
| `xmlsecurity/doc`                | `xmlsecurity/<file>`       | 1        | 1          | 5   |
| Total                            |                            | 78       | 77         | 130 |

LibreOffice core holds five more files with a drawing's extension, none scored:

| File                                                      | Why it is not scored                                                                                      |
| --------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- |
| `sd/qa/unit/data/odg/pass/CVE-2012-4233-2.odg`            | A sample of an attack on LibreOffice, which no reference engine opens. Its directory is not read          |
| `extras/source/shellnew/soffice.odg`                      | An empty file, the template of the desktop's New menu. Its directory is not read                          |
| `filter/qa/unit/data/semi-transparent-text-bullet.odg`    | Its body is an `office:presentation`: a presentation under a drawing's name                               |
| `odk/examples/basic/drawing/importexportofasciifiles.odg` | It holds Basic macros, and the route refuses it. Its directory is not read                                |
| `package/qa/cppunit/data/tdf163818.odg`                   | A damaged package for the tests of the package reader, which the route refuses. Its directory is not read |

LibreOffice's test documents are under the Mozilla Public License 2.0 (some also under the LGPL 3.0 or later, `COPYING.MPL` is fetched beside them): they are downloaded for testing and never committed or redistributed.

## Fonts

Of the 77 references, 28 draw Liberation Sans and 9 Liberation Serif, Draw's defaults, 2 OpenSymbol and 1 Noto Sans CJK. The cell converts with the image's fonts, which hold all of them.

## How the rig was proven

Each reference handed to the cell as litho's conversion scores 1 on pages, links, outline, layout and strict for every drawing, and clears the bar of text F1 but for the four that name an expected text: the two sides are then one renderer's drawing of one PDF.

## Page sizes and layers

litho prints each page of a drawing at its own size, where LibreOffice's PDF gives every page the size of the first, and a shape when its layer prints, where LibreOffice's PDF also asks that the screen show the layer (`litho/odg`'s `page-sizes`, `layer-printer` and `layer-view-hidden`). No drawing of this corpus differs from its reference for either: none mixes page sizes, the two shapes of `sd-data/tdf119392_InsertLayer.odg` lie on layers its `PrintableLayers` leaves out, so both sides print an empty page, and the layers of `sd-data/tdf101242_ODF.odg` that state a display hold no shape.

## Expected text

Four references hold no text, or read it apart, where the page shows it. Each keeps an `options.json` naming `expectedText` and the file it names: the page's text, written from the source's runs. The `diff` cell scores litho's text against the file and reads the reference for the pages, layout, links and outline alone (`FEATURES.md`, "Expected text").

| Fixture                                           | What the reference does                                                            |
| ------------------------------------------------- | ---------------------------------------------------------------------------------- |
| `svx/FontWork.odg`                                | Draws the Fontwork as outlines                                                     |
| `svx/FontworkSameLetterHeights.fodg`              | Draws the Fontwork as outlines                                                     |
| `svx/tdf147409_GeomItemHash.odg`                  | Draws the Fontwork as outlines                                                     |
| `xmlsecurity/OpenDocumentSignatures-Workflow.odg` | Sets the letters of a word apart, which PDF.js reads as spaces: `XSecCon tr oller` |
