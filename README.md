# scientific-writing-linter

A linter for scientific manuscripts written in Markdown. It checks the prose, the figure legends, the vocabulary and the
marks of text from a language model. Each rule and each limit names its source: a journal guide, a writing course, or a
measurement on published papers.

The linter is one command, `swlint`, written in Go. It needs no runtime. Versions to 0.2.2 were a Python package; the rule
files and `swlint.toml` have the same format in both.

## Install

Download the command for your system from the [releases](https://github.com/EstrellaXD/scientific-writing-linter/releases),
or build it with Go:

```sh
go install github.com/EstrellaXD/scientific-writing-linter/cmd/swlint@latest
```

## Use

Without a configuration file, name the Markdown files. Each file is one part of the manuscript. The linter reads the kind
of the part from the file name (`abstract`, `introduction`, `results`, `discussion`, `methods`, `supplement`); a file with
none of these words is checked as Results.

```sh
swlint draft.md                         # general rules
swlint abstract.md results.md --profile nature
swlint draft.md --slop                  # only the marks of language-model text
swlint draft.md --select 'ai-*' sentence-length
swlint draft.md --errors                # hide warnings and notes
swlint draft.md --json                  # the findings as one JSON object, each with its matched text
```

With a `swlint.toml` in the manuscript folder (or a folder above the working directory), run `swlint` with no argument.
A scope (`prose`, `legend`, `canvas`) limits the checks. A part or a legend name limits the files.

```sh
swlint                      # all parts and legends
swlint prose results.md     # one scope, one part
swlint legend fig2          # one legend
swlint canvas fig2          # the figure file of one legend
```

The output has one line for each finding (`examples/draft.md`, expected output in `examples/expected.txt`), a count for each rule, and a table of the sentence lengths of each part against
published papers. The exit status is 1 when an error is found.

```
examples/draft.md:5: error [range-hyphen] en dash in a numeric range: 3–5 (house style of the Nature journals: ...)  «The activity fell 3-5 fold between»
examples/draft.md:5: warn [hedge-stack] one hedge is enough (Duke Scientific Writing Resource, lesson 3: ...)  «which may possibly reflect»
examples/draft.md:7: warn [ai-false-contrast] contrast with a claim that nobody made ("not just X, but Y"): state Y (...)
```

## What it checks

| Group | Rules |
|---|---|
| Sentences and paragraphs | sentence length, clause joints, hedges in one sentence, repeated openers, paragraph length, numbers in one paragraph, median sentence length against published papers |
| Wording | wordy phrases, nominalisations, empty openers, complex words, redundant pairs, intensifiers, promotional words, expletive openers, stacked hedges, vague modifiers |
| Precision of claims | vague words (`vague-*`, `bare-this`), judgements without a number, author beliefs, priority claims, categorical claims, a problem out of proportion to the result, an unposed gap, own work that starts inside a paragraph of the Introduction, "significant" without a statistic, qualified significance ("trend toward", "marginally significant") |
| Register | informal words, direct questions, informal connectors, two-word negatives, "over" for "more than", "less" for "fewer" |
| Typography | en dash in numeric ranges, a space between number and unit, unit symbols of the SI (`unit-symbol`), a zero before the decimal point, thousands, percent sign, statistic symbols, code notation of powers of ten, a value and its spread with the same decimal places (`uncertainty-digits`) |
| Consistency | one spelling (British or American, -ise or -ize), one form of a word (`term-variant`: LC–MS and LCMS, NetID and NetId), one name of each family of `[[synonyms]]` (`term-consistency`), a term that is italic in most places and roman in the others, such as a gene symbol (`italic-consistency`) |
| Abbreviations | an abbreviation that is used before its definition (`abbreviation-first-use`) or has none (`abbreviation-undefined`, a note), the long form after the definition (`abbreviation-expanded`, a note), a second definition in the text or in one legend (`duplicate-abbreviation`). The abstract stands alone; the other parts are read in their order |
| Statistics in the text | a *P* value in a paragraph that names no test or no *n* and cites no figure or table (`p-value-report`), *P* = 0.000, a threshold in place of the exact *P* value and a lower-case *p* (profile `nature`) |
| Structure | lists in the body, one-paragraph abstract without citations, the order of the abstract (field, problem, "here we show", meaning; profile `nature`), word limits, figure callouts in sequence, callouts against the legends, tables (cited in sequence and without a gap, each table with a caption cited, each cited table with a caption) |
| Legends | length, title, sentence length, panel order, undefined abbreviations, abbreviations with two definitions, statistics (named test, sidedness, exact *n* and *P*, error bars) |
| Language-model text | stock phrases and constructions (`ai-*`), chatbot residue (assistant phrases, citation tokens, tracking links, template placeholders), words in excess use since 2023 (`llm-vocabulary`), transition adverbs as sentence openers, em dashes |
| Field vocabulary | words that no paper of your field dictionary uses (`field-vocabulary`), words that few papers use (`rare-word`) |

`--slop` selects the group "Language-model text". The table of excess words comes from Kobak et al. (Science Advances 2025):
for each style word, the frequency in the PubMed abstracts of 2024 divided by the frequency projected from 2021 and 2022.
A word at 3 times its expected frequency gives a warning.

### Figure files

The scope `canvas` reads the figure file of each legend: `figure.pdf` in the folder of the legend file. The command reads
the PDF itself: the text with its font, size, colour and place, the drawn paths and the bitmaps. It needs no other program.
A folder without `figure.pdf` is not checked.

| Group | Rules |
|---|---|
| Page | width and height against the journal (`figure-width`, `page-height`) |
| Text | no text layer (`canvas-no-text`), Type 3 fonts (`font-type3`), the font family (`font-family`), sizes (`text-size`), black and grey text (`text-colour`), bold labels (`bold-label`), *m/z* in italics (`mz-italic`), MS levels without a superscript (`ms-level`), text outside the page (`text-clipped`), labels that overlap (`text-overlap`), a sentence on the figure (`canvas-sentence`), and the word rules that name the scope `canvas` |
| Panels | the panel letters against the legend (`panel-letters`), their size (`letter-size`) and their baselines (`letters-aligned`), a panel title that is a sentence (`panel-title`) |
| Marks | strokes below the minimum width (`stroke-min`), marks in pure black (`stroke-black`), colours that are not in the palette (`off-palette`), axes of one row or column that are not on one line (`axis-aligned`), bitmaps and their resolution (`raster-image`, `raster-dpi`) |
| Pathway drawings | an arrow across a membrane without a transporter label (`pathway-transport`), an enzyme label on a membrane (`pathway-membrane-enzyme`), an acyl-CoA that crosses a membrane directly (`pathway-impermeant-cross`), an unknown step without a dashed line (`pathway-unknown-style`); on with `[canvas] pathway = true` |

The scope `legend` also compares each legend with its figure. `hero-page-stale` finds a published page (`[canvas] pages`, a
glob of PDF files that show a figure with its legend) that holds an older legend. `legend-number` finds a number that is only
in the legend: not on the figure, in the manuscript text, in a file of `[canvas] number_sources` or in the notes of the
legend file.

The values of a house style are limits, so a rule without its limit does not fire: `figure_fonts`, `figure_ink`,
`figure_palette`, `figure_palette_tolerance`, `bold_label_words`, `bold_label_colours`, `text_min_pt`, `label_pt`,
`text_max_pt`, `panel_title_pt`, `letter_pt`, `stroke_min_pt`, `raster_dpi`. `[canvas] comparators` names the labels that
may be grey, `[[canvas.font_exception]]` allows a second font in one figure (`figure` is the name of its folder), and
`[canvas] sentence_abbreviations` lists the endings that do not close a sentence.

## Rules and their layers

The rules are TOML tables in three layers. A later layer adds entries, or replaces the entry with the same `id` or name.

1. `rules/base.toml`: rules for scientific prose in general. Always active. The command holds this file and the profiles.
2. A profile. `rules/nature.toml` holds the formatting guide of the Nature journals, the Nature statistics checklist and the
   Article limits of Nature Biotechnology. Select it with `profiles = ["nature"]` or `--profile nature`.
   `rules/leaf.toml` holds the figure style of the LEAF manuscript (one font, one black, the palette, the pathway rules);
   name it after the journal: `profiles = ["nature", "leaf"]`.
3. `swlint.toml`: the rules of your manuscript, read at each run.

A limit that no layer defines is not checked. A new word rule, phrase pair, limit or accepted word needs no code: add it to
`swlint.toml`. `disable` turns off a rule by its name. `swlint_version` names the oldest version of the command that the
file works with.

```toml
swlint_version = "0.4.0"
profiles = ["nature"]
disable = ["em-dash", "respectively"]

[parts]
"abstract.md" = "abstract"
"introduction.md" = "introduction"
"results.md" = "results"
"discussion.md" = "discussion"
"methods.md" = "methods"

[legends]
files = ["figures/fig*.md"]

[markdown]
stop_headings = ["References", "Draft history"]

[limit.abstract_words]
value = 200
source = "journal X, guide for authors"

[legend]
known_abbreviations = ["NMR", 'PXD\d+']

[vocabulary]
dictionaries = { field = "lint/vocabulary.tsv", library = "lint/vocabulary-zotero.tsv" }
queries = ['proteomics[Title/Abstract] AND "Nat Methods"[Journal] AND 2018:2026[pdat]']

[[vocabulary.accepted]]
words = ["hypomorph"]
source = "technical term"

[[term]]
id = "old-gene-name"
pattern = '\bGENE1\b'
scopes = ["prose", "legend"]
severity = "error"
message = 'write "GENE2"'
source = "decision of 2026-05-01"

[[phrases]]
id = "lab-words"
severity = "warn"
scopes = ["prose"]
source = "lab style sheet"
pairs = [["spiked in", "added"]]

[[synonyms]]
forms = ['\bmethylmalonate\b', '\bmethylmalonic acid\b']
source = "one name for each compound"
```

`[legend] known_abbreviations` names the abbreviations that need no definition, in the text and in the legends. Each entry of
`[[synonyms]]` is a family of patterns for one thing: the text keeps the name with the most uses. A table caption is a line
that starts with `**Table 1 |`, `**Extended Data Table 1 |` or `**Supplementary Table 1 |`, in a part or a legend file.

A term has a regular expression (`pattern`), the scopes that it reads (`prose`, `legend`, `file` for the complete file with
comments), a severity (`error`, `warn`, `info`), a message and a source. Optional keys: `also` (a second pattern that the
same sentence must match), `unless` (a pattern that the same sentence must not match), `kinds` and `files` (limit the rule to part kinds or files), `except_heading` (a section that
the rule skips).

The patterns have the syntax of Python's `re` module, with lookbehind and lookahead. `\w` and `\b` count letters, all
numbers (also ¹ and ½) and the underscore as word characters. A pattern that runs longer than 5 seconds on one text stops
the run with an error.

## Markdown conventions

- YAML front matter is skipped. Obsidian comments (`%% ... %%`), HTML comments, inline code, wikilinks, link targets and
  block quotes are not checked.
- The text from the first stop heading on (`References`, `Bibliography`, or your `[markdown] stop_headings`) is not checked.
- In an abstract file with two or more horizontal rules (`---`), the abstract is the text between the first two.
- `[X]`, `[... TBD ...]` and `*( ... )*` are open placeholders. They give a note and are left out of the other checks.
- A legend is the first block of a legend file that starts with `**Fig. 1 | Title.**` (or `**Extended Data Fig. 1 |`,
  `**Supplementary Fig. 1 |`) and ends at a blank line. Panel entries are bold letters: `**a**, Text.`
- The name of a legend is its file name without the extension (`fig2.md` is `fig2`). A file `legend.md` takes the name of
  its folder (`figures/fig2/legend.md` is `fig2`).

## Field vocabulary

A field dictionary holds the words that at least two papers of a set use. The linter warns on a word of the abstract, the
main text or a legend that no dictionary holds. `[vocabulary] dictionaries` names the files; without it the check is off.

The commands that build the dictionaries and the excess-word table are in the Python release 0.2.2 until they are written
in Go. The dictionary files have the same format.

```sh
uvx --from git+https://github.com/EstrellaXD/scientific-writing-linter@v0.2.2 swlint vocabulary fetch papers/   # full text from PubMed Central for the [vocabulary] queries
uvx --from git+https://github.com/EstrellaXD/scientific-writing-linter@v0.2.2 swlint vocabulary build papers/   # writes the dictionary "field"
uvx --from git+https://github.com/EstrellaXD/scientific-writing-linter@v0.2.2 swlint vocabulary zotero ~/Zotero # writes the dictionary "library" from the text that Zotero extracted from your PDFs
```

## Calibration

The sentence and paragraph limits of `base.toml` come from eight papers in Nature Methods, Nature Biotechnology, Nature
Communications and Nature (PMC8733904, PMC9262714, PMC8926923, PMC13090125, PMC13368584, PMC10336130, PMC12216001,
PMC11374699). To measure another set, download the JATS full text from Europe PMC
(`https://www.ebi.ac.uk/europepmc/webservices/rest/<PMCID>/fullTextXML`) as `PMC*.xml` into one folder and run
`swlint calibrate <folder>` of the Python release 0.2.2 (see above). Put the measured ranges into `[limit.*]` and `[reference.part.*]` of your `swlint.toml`.

## Checks of your own

A Go program imports the package and gets the findings as values:

```go
import swlint "github.com/EstrellaXD/scientific-writing-linter"

project, err := swlint.Load("manuscript/swlint.toml")
findings, err := project.Collect([]string{"prose"}, []string{"results.md"}, nil)
```

A program in another language runs the command. Three interfaces serve checks that the linter does not hold:

```sh
swlint export                      # JSON: the parts with their paragraphs, the legends and the merged rule table
swlint terms canvas < texts.json   # the word rules of a scope on your texts: [{"path": "fig1.pdf", "line": null, "text": "..."}]
swlint --extra extra.json          # joins your results to the report
```

`extra.json` holds `scopes` (the names of your scopes, which then are valid targets of the command line), `findings`
(`path`, `line`, `severity`, `rule`, `message`, `excerpt`, `match`) and `texts` (`path`, `line`, `text`). The texts also go
through the spelling and vocabulary checks. A rule of `swlint.toml` can name your scope in its `scopes`.

## Licence

MIT. The excess-word table is derived from data under the MIT License; see `THIRD-PARTY.md`.
