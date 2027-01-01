# libreoffice/xlsb corpus fixtures

Binary workbooks ([MS-XLSB]) scored by the `diff` feature (see `FEATURES.md`): LibreOffice's Calc test workbooks of that format at the commit `LIBREOFFICE_CORE_COMMIT` pins, of which only the list and the hashes are committed. The corpus works as `libreoffice/xlsx` does, whose `FIXTURES.md` documents its files, its steps and its rules of selection, but for its references: Microsoft Graph converts no `.xlsb`.

`corpus update` reads the `.xlsb` files at the top of `sc/qa/unit/data/xlsb`, whose ID is `sc/<file>`, of `sc/qa/unit/data/xlsb/pivot-table`, `pivot-table/<file>`, and of `sc/qa/unit/uicalc/data`, `uicalc/<file>`. It keeps nine, and beside them the two `.xlsx` workbooks of `sc/qa/unit/data/xlsx` the options below name.

## Twins

Where LibreOffice holds the same workbook as `.xlsx`, `options/<fixture ID with / written __>/options.json` names it under `reference_of`, and Excel's print of it is the reference of both (`FEATURES.md`, "Twins and litho's own options").

| Fixture                                                                                                                                                                                     | Reference                                                                                                                                           |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| `sc/pivottable_error_item_filter.xlsb`                                                                                                                                                      | `sc/pivottable_error_item_filter.xlsx`, which Excel wrote                                                                                           |
| `sc/universal-content.xlsb`                                                                                                                                                                 | `sc/universal-content.xlsx`, which LibreOffice 3.5 saved: Excel's print of what LibreOffice wrote, weaker evidence than Excel's word on the `.xlsb` |
| `sc/cond_format.xlsb`, `sc/shared_formula.xlsb`, `sc/tdf108017_calcProtection.xlsb`, `sc/tdf151505.xlsb`, `sc/tdf94627.xlsb`, `pivot-table/calcfields.xlsb`, `uicalc/biff12.clipboard.xlsb` | None: LibreOffice holds no other file of the workbook, and `diff` leaves it unscored, saying why                                                    |

LibreOffice core is under the Mozilla Public License 2.0 (`COPYING.MPL`, fetched beside the workbooks); its test documents are downloaded for testing, never committed.
