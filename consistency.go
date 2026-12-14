package swlint

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/dlclark/regexp2"
)

var (
	introduced   = mustCompile(`(?i)(?:termed|called|named|hereafter|henceforth|abbreviated(?: as| to)?|denoted(?: as)?|referred to as),? (?:the )?["“*]*$`)
	notExpansion = anchored(`(?i)(?:Figs?\.|Extended |Supplementary |Table|refs?\.|see |e\.g\.|i\.e\.|\*?[nPq]\*? ?[=<>]|[\d<>=~≈±])`)
	hyphenated   = mustCompile(`[\p{L}\p{N}]+(?:[-–‐‑−][\p{L}\p{N}]+)*`)
	italicSpan   = mustCompile(`(?<![*\w])\*(?![\s*])([^*\n]+?)(?<!\s)\*(?![*\w])`)
	italicTerm   = mustCompile(`\A\p{L}[\p{L}\p{N}]*(?:[-/ ][\p{L}\p{N}]+){0,2}\z`)
	uncertainty  = mustCompile(`(?<![\w.,])\d[\d,]*(?:\.(\d+))?\s?±\s?\d[\d,]*(?:\.(\d+))?(?![\d,]*\.?\d)`)
	valueOfP     = mustCompile(`(?<![\w*])\*?[Pp]\*?\s?[=<>≤]\s?(?:0?\.\d|\d(?:\.\d+)?\s?×\s?10|\d(?:\.\d+)?e-?\d)`)
	valueOfN     = mustCompile(`\*?\b[nN]\*?\s?=\s?\d`)
	testName     = mustCompile(`(?i)\btests?\b|ANOVA|\bmodels?\b|regression|correlation|Wilcoxon|Mann.Whitney|Kruskal|Fisher|permutation|bootstrap|log-rank|\bFDR\b|Benjamini|Bonferroni`)
	threshold    = mustCompile(`(?i)\bconsidered\b|\bthresholds?\b|\bcut-?offs?\b|significance level|\bα\b`)
	tableCaption = anchored(`(?:\*\*)?((?:Extended Data |Supplementary )?Table) (\d+)\*{0,2}\s?[|.:]`)
	tableHead    = mustCompile(`(?<!\w)((?:Extended Data |Supplementary )?Table)(s?) (?=\d)`)
	tableItem    = anchored(`(\d+)(?![\d.]*\d)`)
	tableJoin    = anchored(`(, | and |–)(?=\d)`)
	dashes       = strings.NewReplacer("-", "", "–", "", "‐", "", "‑", "", "−", "")
	greek        = map[string]string{"alpha": "α", "beta": "β", "gamma": "γ", "delta": "δ", "epsilon": "ε", "kappa": "κ", "lambda": "λ",
		"omega": "ω"}
	tableKinds  = []string{"Table", "Extended Data Table", "Supplementary Table"}
	inSequence  = []string{"Table", "Extended Data Table"}
	address     = mustCompile(`\S*(?:://|www\.|@)\S*|\S+\.(?:com|org|edu|net|io|jp|uk|de|ch|gov)\b\S*`)
	sentenceCap = anchored(`((?:(?:[\p{N}\p{Lu}]+|\p{Ll})[-–‐‑−])*)(\p{Lu})\p{Ll}`)
	unit        = mustCompile(`\d\s?$`)
	openBracket = mustCompile(`\([^()]{0,60}(?:, | or )$`)
)

type shortUse struct {
	file            string
	line            int
	paragraph, end  int
	defined         bool
	long            string
	source, excerpt string
}

func (p *Project) knownShort() *pattern {
	known, err := whole(strings.Join(texts(sub(p.Rules.Table, "legend")["known_abbreviations"]), "|"))
	check(err)
	return known
}

func isAlphanumeric(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// longForm gives the words before a bracket that an abbreviation stands for: the shortest run of words that holds the
// letters of the abbreviation in order, with its first letter at the start of a word (Schwartz and Hearst, 2003).
func longForm(short string, before []rune) string {
	fields := strings.Fields(string(before))
	fields = fields[max(0, len(fields)-min(len([]rune(short))+5, 2*len([]rune(short)))):]
	words := []rune(strings.Join(fields, " "))
	lower := []rune(strings.ToLower(string(words)))
	letters := []rune(strings.ToLower(short))
	at := len(lower) - 1
	for i := len(letters) - 1; i >= 0; i-- {
		for at >= 0 && (lower[at] != letters[i] || (i == 0 && at > 0 && isAlphanumeric(lower[at-1]))) {
			at--
		}
		if at < 0 {
			return ""
		}
		at--
	}
	found := strings.TrimLeft(string(words[at+1:]), `"“*(`)
	if len(strings.Fields(found)) < 2 && len([]rune(found)) <= len(letters)+2 {
		return ""
	}
	return found
}

func subsequence(letters, of string) bool {
	rest := []rune(strings.ToLower(letters))
	for _, r := range strings.ToLower(of) {
		if len(rest) > 0 && r == rest[0] {
			rest = rest[1:]
		}
	}
	return len(rest) == 0
}

// defines says whether an abbreviation is defined where it stands: "long form (AB)", "AB (long form)" or after a word
// such as "termed". For the first form it also gives the long form.
func defines(source []rune, m match, short string) (bool, string) {
	after := string(source[m.end:min(len(source), m.end+4)])
	if m.start > 0 && source[m.start-1] == '(' && (strings.HasPrefix(after, " or ") || (after != "" && strings.ContainsAny(after[:1], "),;:"))) {
		return true, longForm(short, source[:m.start-1])
	}
	if strings.HasPrefix(after, ")") && openBracket.has(source[max(0, m.start-64):m.start]) {
		return true, ""
	}
	if strings.HasPrefix(string(source[m.end:min(len(source), m.end+2)]), " (") {
		inside := source[m.end+2:]
		if stop := slices.Index(inside, ')'); stop > 0 {
			if _, other := notExpansion.from(inside, 0); !other && subsequence(short, string(inside[:stop])) {
				return true, ""
			}
		}
	}
	return introduced.has(source[max(0, m.start-40):m.start]), ""
}

// abbreviationFindings checks the abbreviations of the text: each is defined where it is first used, and the long form
// does not come back after the definition. The abstract stands alone; the other parts are read in their order.
func (p *Project) abbreviationFindings(files []string) []Finding {
	known := p.knownShort()
	var alone, rest []string
	for _, part := range p.Parts {
		if part.Kind == "abstract" {
			alone = append(alone, part.File)
		} else {
			rest = append(rest, part.File)
		}
	}
	var out []Finding
	for _, group := range [][]string{alone, rest} {
		type block struct {
			file string
			paragraphText
		}
		var blocks []block
		for _, file := range group {
			for _, b := range body(p.paragraphs(file)) {
				blocks = append(blocks, block{file, b})
			}
		}
		var order []string
		uses := map[string][]shortUse{}
		for i, b := range blocks {
			for _, m := range abbreviation.all(b.text) {
				short := m.group(b.text, 1)
				if known.has([]rune(short)) || len(short) > 7 || strings.ContainsAny(short, "0123456789") {
					continue
				}
				if uses[short] == nil {
					order = append(order, short)
				}
				defined, long := defines(b.text, m, short)
				uses[short] = append(uses[short], shortUse{b.file, lineAt(b.line, b.text, m.start), i, m.end, defined, long,
					m.text(b.text), excerpt(b.text, m.start, m.end, 32)})
			}
		}
		for _, short := range order {
			first := uses[short][0]
			at := slices.IndexFunc(uses[short], func(u shortUse) bool { return u.defined })
			if at < 0 && slices.Contains(files, first.file) {
				out = append(out, Finding{first.file, first.line, "info", "abbreviation-undefined", fmt.Sprintf("%s is not defined (%d "+
					"use%s): write the full term at the first use, or add a name that needs no definition to [legend] "+
					"known_abbreviations in swlint.toml (5 published papers leave 7 to 34 undefined, mostly names of tools, "+
					"databases and reagents)", short, len(uses[short]), plural(len(uses[short]))), first.excerpt, first.source})
			}
			if at > 0 && slices.Contains(files, first.file) {
				definition := uses[short][at]
				out = append(out, Finding{first.file, first.line, "warn", "abbreviation-first-use", fmt.Sprintf("%s is used before its "+
					"definition (%s:%d): define it at the first use", short, definition.file, definition.line), first.excerpt, first.source})
			}
			var original *shortUse
			for i, u := range uses[short] {
				switch {
				case !u.defined || u.long == "" || strings.Contains(u.long, short):
				case original == nil:
					original = &uses[short][i]
				case slices.Contains(files, u.file):
					out = append(out, Finding{u.file, u.line, "error", "duplicate-abbreviation", fmt.Sprintf("%s is defined again "+
						"(first definition: %s:%d): define an abbreviation one time, at its first use", short, original.file, original.line),
						u.excerpt, u.source})
				}
			}
			if at < 0 || uses[short][at].long == "" {
				continue
			}
			definition := uses[short][at]
			words := strings.Fields(definition.long)
			for i, word := range words {
				words[i] = regexp2.Escape(word)
			}
			again, err := compile(`(?i)\b`+strings.Join(words, `[\s-]+`)+`\b`, regexp2.None)
			check(err)
			for i := definition.paragraph; i < len(blocks); i++ {
				b := blocks[i]
				if !slices.Contains(files, b.file) {
					continue
				}
				for _, m := range again.all(b.text) {
					if (i == definition.paragraph && m.start < definition.end) || follows(b.text[m.end:], short) {
						continue
					}
					out = append(out, Finding{b.file, lineAt(b.line, b.text, m.start), "info", "abbreviation-expanded", fmt.Sprintf(
						"%s is defined (%s:%d): use the abbreviation after its definition", short, definition.file, definition.line),
						excerpt(b.text, m.start, m.end, 32), m.text(b.text)})
				}
			}
		}
	}
	return out
}

// follows says whether a bracket that holds the abbreviation comes directly after a position.
func follows(after []rune, short string) bool {
	rest, found := strings.CutPrefix(string(after), " (")
	if !found {
		return false
	}
	inside, _, closed := strings.Cut(rest, ")")
	return closed && strings.Contains(inside, short)
}

type tableUse struct {
	file   string
	line   int
	kind   string
	number int
}

func tableCallouts(source []rune, file string, line int) []tableUse {
	var out []tableUse
	for _, start := range tableHead.all(source) {
		position, last, ranged := start.end, 0, false
		for {
			item, found := tableItem.from(source, position)
			if !found {
				break
			}
			number, _ := strconv.Atoi(item.group(source, 1))
			first := number
			if ranged && last < number {
				first = last + 1
			}
			for n := first; n <= number; n++ {
				out = append(out, tableUse{file, lineAt(line, source, start.start), start.group(source, 1), n})
			}
			if start.group(source, 2) == "" {
				break
			}
			join, found := tableJoin.from(source, item.end)
			if !found {
				break
			}
			position, last, ranged = join.end, number, join.group(source, 1) == "–"
		}
	}
	return out
}

// tableFindings checks the tables: each kind is cited in sequence and without a gap, each table with a caption is cited,
// and each cited table of a kind that has captions has one.
func (p *Project) tableFindings(files []string) []Finding {
	var cited, captions []tableUse
	for _, part := range p.Parts {
		for _, b := range body(p.paragraphs(part.File)) {
			if _, caption := tableCaption.from(b.text, 0); !caption {
				cited = append(cited, tableCallouts(b.text, part.File, b.line)...)
			}
		}
	}
	var sources []string
	for _, part := range p.Parts {
		sources = append(sources, part.File)
	}
	for _, file := range append(sources, p.LegendFiles...) {
		for i, row := range lines(string(blank(hidden, []rune(p.read(file))))) {
			if title, found := tableCaption.from([]rune(row), 0); found {
				number, _ := strconv.Atoi(title.group([]rune(row), 2))
				captions = append(captions, tableUse{file, i + 1, title.group([]rune(row), 1), number})
			}
		}
	}
	var out []Finding
	for _, kind := range tableKinds {
		var order []int
		first := map[int]tableUse{}
		for _, c := range cited {
			if _, seen := first[c.number]; c.kind == kind && !seen {
				first[c.number] = c
				order = append(order, c.number)
			}
		}
		for i, number := range order {
			earliest := 0
			for _, later := range order[i+1:] {
				if later < number && (earliest == 0 || later < earliest) {
					earliest = later
				}
			}
			if earliest > 0 && slices.Contains(inSequence, kind) {
				out = append(out, Finding{first[number].file, first[number].line, "warn", "table-callout-order", fmt.Sprintf("%s %d is "+
					"cited before %s %d: number the tables in the order of their first citation (%s)", kind, number, kind, earliest,
					text(sub(p.Rules.Table, "table")["sequence_source"])), "", ""})
			}
		}
		if len(order) > 0 {
			highest := slices.Max(order)
			var gaps []string
			for n := 1; n < highest; n++ {
				if _, seen := first[n]; !seen {
					gaps = append(gaps, strconv.Itoa(n))
				}
			}
			if len(gaps) > 0 {
				out = append(out, Finding{first[highest].file, first[highest].line, "warn", "table-number-gap", fmt.Sprintf("%s %d is "+
					"cited, %s %s is not", kind, highest, kind, strings.Join(gaps, ", ")), "", ""})
			}
		}
		titled := map[int]bool{}
		for _, c := range captions {
			if c.kind != kind {
				continue
			}
			titled[c.number] = true
			if _, seen := first[c.number]; !seen {
				out = append(out, Finding{c.file, c.line, "warn", "table-not-cited", fmt.Sprintf("%s %d is not cited in the text", kind,
					c.number), "", ""})
			}
		}
		for _, number := range order {
			if len(titled) > 0 && !titled[number] {
				out = append(out, Finding{first[number].file, first[number].line, "warn", "callout-no-table", fmt.Sprintf("%s %d has no "+
					"caption (a line that starts with **%s %d |)", kind, number, kind, number), "", ""})
			}
		}
	}
	return slices.DeleteFunc(out, func(f Finding) bool { return !slices.Contains(files, f.Path) })
}

// statisticFindings checks each paragraph with a P value: it names the test and n, or cites a figure or a table whose
// legend does. A sentence that sets a significance threshold is not a report of a P value.
func (p *Project) statisticFindings(files []string) []Finding {
	var out []Finding
	for _, file := range files {
		for _, b := range body(p.paragraphs(file)) {
			var reported []sentence
			for _, s := range sentences(b.text) {
				if valueOfP.has(s.text) && !threshold.has(s.text) {
					reported = append(reported, s)
				}
			}
			if len(reported) == 0 || calloutHead.has(b.text) || tableHead.has(b.text) {
				continue
			}
			var missing []string
			if !testName.has(b.text) {
				missing = append(missing, "a named test")
			}
			if !valueOfN.has(b.text) {
				missing = append(missing, "*n*")
			}
			if len(missing) == 0 {
				continue
			}
			at, _ := valueOfP.from(b.text, reported[0].start)
			out = append(out, Finding{file, lineAt(b.line, b.text, at.start), "warn", "p-value-report", fmt.Sprintf("a *P* value without "+
				"%s in the paragraph, and no figure or table whose legend gives them (Nature reporting summary, statistics: the "+
				"statistical test and the exact sample size are stated)", strings.Join(missing, " and ")),
				excerpt(b.text, at.start, at.end, 32), ""})
		}
	}
	return out
}

type wordUse struct {
	source Text
	runes  []rune
	at     match
}

func (u wordUse) finding(rule, message string) Finding {
	return Finding{u.source.Path, lineAt(u.source.Line, u.runes, u.at.start), "warn", rule, message,
		excerpt(u.runes, u.at.start, u.at.end, 32), u.at.text(u.runes)}
}

func times(count int) string {
	if count == 1 {
		return "once"
	}
	return strconv.Itoa(count) + " times"
}

// ownCase writes a word without the capital that the start of a sentence gives it.
func ownCase(word string) string {
	r := []rune(word)
	if m, found := sentenceCap.from(r, 0); found {
		at := m.groups[2].start
		r[at] = unicode.ToLower(r[at])
	}
	return string(r)
}

func mixedCase(word string) bool {
	return strings.ToLower(word) != word && strings.ToUpper(word) != word
}

func joined(word string) string {
	lower := strings.ToLower(word)
	for name, letter := range greek {
		if rest, found := strings.CutPrefix(lower, name); found && rest != dashes.Replace(rest) && strings.IndexAny(rest, "-–‐‑−") == 0 {
			lower = letter + rest
		}
	}
	return dashes.Replace(lower)
}

// variantFindings finds a word that the texts write in two ways: with and without a hyphen or with two kinds of dash
// (LC–MS, LC-MS, LCMS), or with different capitals inside the word (NetID, NetId). The form with fewer uses is reported.
func variantFindings(read []Text) []Finding {
	type family struct {
		order []string
		uses  map[string][]wordUse
	}
	var order []string
	families := map[string]*family{}
	add := func(key, form string, use wordUse) {
		if families[key] == nil {
			families[key] = &family{uses: map[string][]wordUse{}}
			order = append(order, key)
		}
		f := families[key]
		if f.uses[form] == nil {
			f.order = append(f.order, form)
		}
		f.uses[form] = append(f.uses[form], use)
	}
	for _, t := range read {
		source := blank(address, []rune(t.Text))
		for _, m := range hyphenated.all(source) {
			word := m.text(source)
			if (m.start > 0 && strings.ContainsRune("/._\\", source[m.start-1])) || (m.end < len(source)-1 &&
				strings.ContainsRune("/._\\", source[m.end]) && isAlphanumeric(source[m.end+1])) {
				continue
			}
			letters := 0
			for _, r := range word {
				if unicode.IsLetter(r) {
					letters++
				}
			}
			if letters < 2 {
				continue
			}
			use := wordUse{t, source, m}
			if key := joined(word); len([]rune(key)) >= 4 {
				add("hyphen "+key, strings.ToLower(word), use)
			}
			if !unit.has(source[max(0, m.start-12):m.start]) {
				add("case "+strings.ToLower(word), ownCase(word), use)
			}
		}
	}
	var out []Finding
	for _, key := range order {
		f := families[key]
		if len(f.order) < 2 || (strings.HasPrefix(key, "case ") && !slices.ContainsFunc(f.order, mixedCase)) {
			continue
		}
		most := f.order[0]
		for _, form := range f.order[1:] {
			if len(f.uses[form]) > len(f.uses[most]) {
				most = form
			}
		}
		shown := f.uses[most][0].at.text(f.uses[most][0].runes)
		for _, form := range f.order {
			for _, use := range f.uses[form] {
				if form != most {
					out = append(out, use.finding("term-variant", fmt.Sprintf(`"%s" is written "%s" %s in the text and this way %s: `+
						"use one form", use.at.text(use.runes), shown, times(len(f.uses[most])), times(len(f.uses[form])))))
				}
			}
		}
	}
	return out
}

// italicFindings finds a term that is italic in most places and roman in the others, for example a gene symbol. It reads
// Markdown only: the text of a figure file has no marks of italics.
func italicFindings(rules *Rules, read []Text) []Finding {
	share, source := rules.Limit("italic_share")
	var order []string
	italic := map[string]int{}
	roman := make([][]rune, len(read))
	for i, t := range read {
		runes := []rune(t.Text)
		for _, m := range italicSpan.all(runes) {
			term := m.group(runes, 1)
			if len([]rune(term)) < 2 || !italicTerm.has([]rune(term)) {
				continue
			}
			if italic[term] == 0 {
				order = append(order, term)
			}
			italic[term]++
		}
		roman[i] = blank(italicSpan, runes)
	}
	var out []Finding
	for _, term := range order {
		plain, err := compile(`(?<![\w*])`+regexp2.Escape(term)+`(?![\w*])`, regexp2.None)
		check(err)
		var uses []wordUse
		for i, t := range read {
			for _, m := range plain.all(roman[i]) {
				uses = append(uses, wordUse{t, roman[i], m})
			}
		}
		if len(uses) == 0 || float64(italic[term]) < share*float64(italic[term]+len(uses)) {
			continue
		}
		for _, use := range uses {
			out = append(out, use.finding("italic-consistency", fmt.Sprintf(`"%s" is italic in %d of %d places: write *%s*, unless `+
				"this use names a different thing, such as the protein of a gene (%s)", term, italic[term], italic[term]+len(uses), term,
				source)))
		}
	}
	return out
}

// synonymFindings checks the families of [[synonyms]]: the text uses one name of each family.
func synonymFindings(rules *Rules, read []Text) []Finding {
	var out []Finding
	for _, item := range list(rules.Table["synonyms"]) {
		family := item.(table)
		var uses [][]wordUse
		most := 0
		for i, form := range texts(family["forms"]) {
			compiled, err := compile(form, regexp2.IgnoreCase)
			check(err)
			uses = append(uses, nil)
			for _, t := range read {
				source := []rune(t.Text)
				for _, m := range compiled.all(source) {
					uses[i] = append(uses[i], wordUse{t, source, m})
				}
			}
			if len(uses[i]) > len(uses[most]) {
				most = i
			}
		}
		if len(uses) == 0 || len(uses[most]) == 0 {
			continue
		}
		reference := uses[most][0]
		for i, found := range uses {
			for _, use := range found {
				if i != most {
					out = append(out, use.finding("term-consistency", fmt.Sprintf(`"%s": the text has "%s" %s: use one name (%s)`,
						use.at.text(use.runes), reference.at.text(reference.runes), times(len(uses[most])), text(family["source"]))))
				}
			}
		}
	}
	return out
}

// uncertaintyFindings checks "value ± spread": the two numbers have the same count of decimal places.
func uncertaintyFindings(read []Text) []Finding {
	var out []Finding
	for _, t := range read {
		source := []rune(t.Text)
		for _, m := range uncertainty.all(source) {
			if len(m.group(source, 1)) != len(m.group(source, 2)) {
				out = append(out, wordUse{t, source, m}.finding("uncertainty-digits", "a value and its spread take the same count of "+
					"decimal places (JCGM 100:2008, Guide to the expression of uncertainty in measurement, 7.2.6: round a value to be "+
					"consistent with its uncertainty)"))
			}
		}
	}
	return out
}
