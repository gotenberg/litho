# litho/odg corpus fixtures

OpenDocument drawings that each lock one construct of a drawing, scored by the `diff` feature (see `FEATURES.md`) against LibreOffice Draw. LibreOffice's own test drawings (`libreoffice/odg`) are few and carry none of the route's options.

Each source is a directory, `sources/<name>/`, holding one flat OpenDocument file, plain XML that lives in git, and optionally `options.json`, the LibreOffice route's form fields it converts with (`fixture.LoadOffice` reads them as for the other Office corpora). Two sources are packages, for what a flat file cannot be: `template`, an `.otg`, and `protected`, encrypted. The references are LibreOffice's, built by `corpus references` with the image `GOTENBERG_IMAGE` in `corpus/versions.env` pins (`gotenberg/gotenberg:9.16.0`, LibreOffice 26.8.3.1) through `/forms/libreoffice/convert`, into the testdata, never committed. The documents draw Liberation Serif and Liberation Sans, which the image and the fixture fonts both carry, and were written by a script for this corpus.

## Pages, masters and layers

| Source                 | Pages | Options         | Exercises                                                                                                                   |
| ---------------------- | ----- | --------------- | --------------------------------------------------------------------------------------------------------------------------- |
| `page-sizes`           | 5     | none            | Pages of A4, A5 landscape, 10 cm square and 60 by 20 cm, each on a master page of its own; a dead end                       |
| `page-long`            | 1     | none            | A page 600 cm wide, past the 200 inches a PDF page measures in points                                                       |
| `page-names`           | 5     | none            | Pages named and unnamed: their bookmarks, and the page-number, page-count and page-name fields                              |
| `page-names-repeated`  | 4     | none            | A name three pages share                                                                                                    |
| `background-area`      | 5     | none            | A background within the margins and over the full page, stated by the master page and by the page, or not stated            |
| `master-shapes`        | 3     | none            | The shapes and the fields of a master page, its empty title and outline placeholders, and its footer and page-number frames |
| `master-unknown`       | 4     | none            | Pages that name a master page the file does not hold                                                                        |
| `layer-display`        | 1     | none            | Shapes on layers of display `always`, `screen` and `none`, on a layer the file does not hold, and in a group                |
| `layer-printer`        | 1     | none            | Shapes on a layer of display `printer`, alone and in a group; a dead end                                                    |
| `layer-view-sets`      | 1     | none            | `VisibleLayers` and `PrintableLayers` of the view settings, both without one layer                                          |
| `layer-view-printable` | 1     | none            | `PrintableLayers` without two layers that `VisibleLayers` names                                                             |
| `layer-view-hidden`    | 1     | none            | `VisibleLayers` without two layers that `PrintableLayers` names; a dead end                                                 |
| `template`             | 2     | none            | A drawing template, packaged                                                                                                |
| `protected`            | 1     | `password: foo` | A package encrypted as ODF 1.3, part 2, 3.4 says: AES-256 under a PBKDF2 key of 100,000 rounds                              |

## Shapes, fills and objects

| Source            | Pages | Exercises                                                                                                                                    |
| ----------------- | ----- | -------------------------------------------------------------------------------------------------------------------------------------------- |
| `shapes-unstyled` | 1     | Each shape element without a style, in a file without default styles                                                                         |
| `shapes-lines`    | 1     | The same shapes with a dashed line, round caps and an arrow                                                                                  |
| `connectors`      | 3     | Standard, line with bends, straight and curved connectors between shapes, at the shapes' own glue points, and free                           |
| `captions`        | 1     | Callouts of the three `draw:caption-type` values                                                                                             |
| `measure-units`   | 2     | Dimension lines in each `draw:unit`, and with none to three decimal places                                                                   |
| `measure-text`    | 2     | The text of a dimension line: `draw:measure-align`, `draw:measure-vertical-align`, `draw:parallel`, `draw:placing`, and lines of every slope |
| `measure-guides`  | 1     | The guides of a dimension line: distance, overhang, gap and lengths, and a value without its unit                                            |
| `transforms`      | 1     | Shapes rotated, skewed, both, and scaled                                                                                                     |
| `groups`          | 1     | Groups in groups, with a rotated shape, and a group that has a style                                                                         |
| `gradients`       | 1     | The six gradient styles, with an angle, a border and an off-center start                                                                     |
| `hatches`         | 1     | Single, double and triple hatches, turned, and over a color                                                                                  |
| `bitmaps`         | 1     | A bitmap fill tiled, stretched and placed once, at its size and at another                                                                   |
| `transparency`    | 1     | Fills and lines at an opacity, and an opacity gradient, over other shapes                                                                    |
| `shadows`         | 1     | Shadows to each side, at an opacity, and blurred                                                                                             |
| `pictures`        | 1     | A picture plain, cropped, mirrored, in gray, at an opacity, and with luminance and contrast                                                  |
| `image-map`       | 1     | Links on two areas of a picture                                                                                                              |
| `links`           | 2     | A link on a shape and on text, and an action on a click                                                                                      |
| `links-pages`     | 2     | Links to another page, on a shape and on text; a dead end                                                                                    |
| `titles`          | 1     | `svg:title` and `svg:desc` on a group, a shape and a picture                                                                                 |
| `table`           | 1     | A table with spanned rows and columns                                                                                                        |
| `chart`           | 1     | A column chart                                                                                                                               |
| `formula`         | 1     | A MathML formula stretched to its frame                                                                                                      |

## Text

| Source            | Pages | Exercises                                                                                                       |
| ----------------- | ----- | --------------------------------------------------------------------------------------------------------------- |
| `text-anchors`    | 1     | Text wrapped in a custom shape, at each vertical and horizontal place                                           |
| `text-rectangles` | 1     | A line longer than its rectangle, at each horizontal place                                                      |
| `text-autogrow`   | 1     | Rectangles that grow with their text, in height or width, or do not                                             |
| `text-fit`        | 1     | Text stretched, shrunk and scaled to its shape                                                                  |
| `text-contour`    | 1     | Text that follows the outline of its ellipse                                                                    |
| `text-vertical`   | 1     | Text of `style:writing-mode="tb-rl"` in shapes and in a frame                                                   |
| `text-paragraphs` | 1     | Alignment, line height, spans, a tab, a line break, and a bulleted list in a numbered one                       |
| `language`        | 1     | A French text with a German span                                                                                |
| `fixed-fields`    | 1     | Date, time and author fields that keep their value                                                              |
| `locale-fields`   | 1     | `locale: fr-FR`: date and time fields of a drawing that states no language, as `litho/odp`'s source of the name |

## Forms and comments

| Source                 | Pages | Options                   | Exercises                                                                   |
| ---------------------- | ----- | ------------------------- | --------------------------------------------------------------------------- |
| `form-controls-fields` | 1     | `exportFormFields: true`  | Form controls, each a field but the push button and one that does not print |
| `form-controls-off`    | 1     | `exportFormFields: false` | The same controls drawn with their values                                   |
| `comments`             | 2     | none                      | Two comments of a page, which print nothing                                 |
| `comments-annotations` | 2     | `comments: annotations`   | The same comments, each a Text annotation at its place                      |

## How the rig was proven

Each of the 62 references handed to the cell as litho's conversion scores 1 on pages, outline, layout and strict, and clears the bar of text F1 but for the two that name an expected text. All score 1 on links but `links-pages`, a dead end.

## Accepted disagreements

- `page-names-repeated`: LibreOffice gives the bookmarks of three pages one name; litho numbers them, `Plan`, `Plan (2)`, `Plan (3)`, so each names one page (outline recall 0.500).

## Expected text

Two references hold text PDF.js reads apart from the page. Each source names `expectedText` in its `options.json`, beside a file `expected-text.txt` holding the page's text (`FEATURES.md`, "Expected text"):

| Source       | What PDF.js reads of the reference                                        |
| ------------ | ------------------------------------------------------------------------- |
| `transforms` | The letters of the turned and skewed words as items of their own          |
| `shadows`    | The text of each shape twice: its shadow, which the shape covers, is text |

## Dead ends

Four sources fail `diff` for a reason no converter faithful to Draw's page can act on (`FEATURES.md`, "Dead ends"). The scores in parentheses are those of litho's conversion.

| Source              | Kind      | What the reference does, and the evidence                                                                                                                                                                               |
| ------------------- | --------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `page-sizes`        | reference | LibreOffice gives every page the size of the first and draws the page scaled into it; litho keeps the size each page layout states (pages 0.4)                                                                          |
| `layer-printer`     | reference | LibreOffice's print command (`soffice --print-to-file`) prints the shapes of a layer of display `printer`, as its layer dialog says; its PDF export leaves them out, since the screen does not show them (layout 0.336) |
| `layer-view-hidden` | reference | The print command prints the layers `PrintableLayers` names; the PDF export leaves out those that `VisibleLayers` does not name (layout 0.471)                                                                          |
| `links-pages`       | rig       | LibreOffice links the shape to `file:///tmp/<UUID>/<UUID>/<UUID>.fodg#Two`, the file the route saves the upload at; litho links it to the page (link recall 0.5)                                                        |

## The caller's paper

Draw applies neither the route's paper nor its landscape to a drawing: it prints each page at its own size. litho follows its own rule, the same in every format: the caller's paper is every page, and a page of the drawing is scaled down to fit it, never up, and centered. As in `litho/odp`, a source that asks for a paper names a twin as its `reference_of`, a drawing whose pages are the paper and whose frames, text and insets are the source's, scaled by the fit and moved to where the centered page lies. The rule itself, the one slides follow, is locked by `TestConvert_SlidesFitThePaper` in `pkg/pdf/convert_pagesetup_test.go`.

| Source                                                              | Options                              | Exercises                                   |
| ------------------------------------------------------------------- | ------------------------------------ | ------------------------------------------- |
| `wide-drawing-paper`, twin `wide-drawing-paper-ref`                 | `paperWidth: 8.5`, `paperHeight: 11` | A4 landscape pages scaled to Letter         |
| `portrait-drawing-landscape`, twin `portrait-drawing-landscape-ref` | `landscape`                          | A4 portrait pages fitted to the page turned |

## Paper documents

`corpus build` generates one drawing per page size from the committed `paper-drawing` into the testdata (`odgPaperDocs` in `cmd/corpus/papers.go`, `papers/<name>/`), never committed. `paper-drawing` is A4 landscape; each generated drawing changes the page layout alone.

| Fixture                | Count | Page size                                                                                       |
| ---------------------- | ----- | ----------------------------------------------------------------------------------------------- |
| `paper-drawing-<size>` | 9     | A0, A3, A4, A5, B5 (ISO), Letter, Legal and Tabloid in portrait, and a DL envelope in landscape |
