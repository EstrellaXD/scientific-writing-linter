# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.4.1] - 2026-12-14

### Added

- The scope `canvas` checks the figure file of each legend (`figure.pdf` beside the legend file): the page size, the text (fonts, sizes, colours, clipped and overlapping labels, sentences on the figure), the panel letters and titles, the drawn marks (stroke widths, pure black, colours outside the palette, axes that are not on one line, bitmaps and their resolution) and pathway drawings. The command reads the PDF itself and needs no other program.
- The package `pdfpage` reads the text spans, the drawn paths and the bitmaps of a PDF page.
- The scope `legend` compares each legend with its figure: `hero-page-stale` finds a published page that holds an older legend, and `legend-number` finds a number that is only in the legend.
- `duplicate-abbreviation` finds an abbreviation that the text or one legend defines more than one time.
- The profile `leaf` holds the figure style of the LEAF manuscript.
- `latin-roman` (profile `nature`) finds Latin terms in italics: in vivo, in vitro, et al.

### Fixed

- The vocabulary check reads words with accented letters as one word, and skips the author names of author-year citations.
