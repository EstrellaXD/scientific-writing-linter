package swlint

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/dlclark/regexp2"
)

var (
	legendStart    = anchored(`\*\*(Extended Data |Supplementary )?Fig\. \d+ \|`)
	legendHead     = anchored(`\*\*((?:Extended Data |Supplementary )?Fig)\. (\d+) \|`)
	panelLetter    = mustCompile(`(–)?\*\*([a-z])\*\*`)
	abbreviation   = mustCompile(`(?<![\w/^+−–-])([A-Z]{2,}[A-Z0-9]*)s?(?![\w^])`)
	namedTest      = mustCompile(`(?i)\btest\b|\bmodel\b|ANOVA`)
	sided          = mustCompile(`(?i)\b(one|two)-(sided|tailed)\b`)
	spread         = mustCompile(`(?i)s\.d\.|s\.e\.m\.|confidence interval|quartile|\brange\b`)
	definition     = mustCompile(`(?:(?<=[.;] )|(?<=\n))([A-Z]{2,}[A-Z0-9]*), ([A-Za-z*][^;.\n]*)`)
	pValue         = mustCompile(`\*P\*`)
	errorBars      = mustCompile(`(?i)\berror bars?\b`)
	countedFigures = map[string]string{"Fig": "main_figures", "Extended Data Fig": "extended_data_figures"}
)

// Legend is the legend block of a legend file: the first block that starts with **Fig. 1 | Title.** and ends at a
// blank line. Panel entries are bold lower-case letters (**a**, Text).
type Legend struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Number  int      `json:"number"`
	Path    string   `json:"path"`
	Line    int      `json:"line"`
	Text    string   `json:"text"`
	Letters []string `json:"letters"`
	text    []rune
	letters map[rune]bool
}

// Label names the figure as the text cites it, for example "Extended Data Fig. 3".
func (l *Legend) Label() string { return fmt.Sprintf("%s. %d", l.Kind, l.Number) }

func (p *Project) legends() []*Legend {
	var out []*Legend
	for _, path := range p.LegendFiles {
		rows := lines(p.read(path))
		start := slices.IndexFunc(rows, func(row string) bool {
			_, found := legendStart.from([]rune(row), 0)
			return found
		})
		if start < 0 {
			fail("%s: no legend block (a line that starts with **Fig. 1 | ...)", path)
		}
		stop := len(rows)
		for i := start; i < len(rows); i++ {
			if strings.TrimSpace(rows[i]) == "" {
				stop = i
				break
			}
		}
		source := blank(hidden, []rune(strings.Join(rows[start:stop], "\n")))
		title, _ := legendHead.from(source, 0)
		count, _ := strconv.Atoi(title.group(source, 2))
		letters := map[rune]bool{}
		sorted := []string{}
		for _, m := range panelLetter.all(source) {
			if letter := source[m.groups[2].start]; !letters[letter] {
				letters[letter] = true
				sorted = append(sorted, string(letter))
			}
		}
		sort.Strings(sorted)
		out = append(out, &Legend{LegendName(path), title.group(source, 1), count, path, start + 1, string(source), sorted, source, letters})
	}
	return out
}

// LegendName is the name that selects a legend file on the command line: the file name without its extension, or the
// name of its folder when the file is legend.md.
func LegendName(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if name == "legend" {
		return filepath.Base(filepath.Dir(path))
	}
	return name
}

func calloutFindings(source []rune, path string, line int, known *figures) []Finding {
	var out []Finding
	for _, c := range callouts(source) {
		legend := known.by[figureKey{c.kind, c.number}]
		where := lineAt(line, source, c.start)
		if legend == nil {
			out = append(out, Finding{path, where, "error", "callout-no-figure", fmt.Sprintf("%s. %d has no legend file", c.kind, c.number),
				excerpt(source, c.start, c.start+24, 8), ""})
			continue
		}
		var missing []string
		for letter := range c.letters {
			if !legend.letters[letter] {
				missing = append(missing, string(letter))
			}
		}
		if sort.Strings(missing); len(missing) > 0 {
			panels := strings.Join(legend.Letters, "")
			if panels == "" {
				panels = "no panel letters"
			}
			out = append(out, Finding{path, where, "error", "callout-no-panel", fmt.Sprintf("%s has no panel %s (legend of %s: %s)",
				legend.Label(), strings.Join(missing, ", "), legend.Name, panels), excerpt(source, c.start, c.start+24, 8), ""})
		}
	}
	return out
}

func (p *Project) lineup(legends []*Legend) []Finding {
	if len(legends) == 0 {
		return nil
	}
	var out []Finding
	folder := filepath.Dir(legends[0].Path)
	var order []figureKey
	counts := map[figureKey]int{}
	for _, x := range legends {
		key := figureKey{x.Kind, x.Number}
		if counts[key] == 0 {
			order = append(order, key)
		}
		counts[key]++
	}
	for _, key := range order {
		if counts[key] > 1 {
			out = append(out, Finding{folder, 0, "error", "figure-number-duplicate", fmt.Sprintf("%d legends are %s. %d", counts[key],
				key.kind, key.number), "", ""})
		}
	}
	byKind := map[string][]int{}
	var found []string
	for _, key := range order {
		if byKind[key.kind] == nil {
			found = append(found, key.kind)
		}
		byKind[key.kind] = append(byKind[key.kind], key.number)
	}
	sort.Strings(found)
	for _, kind := range found {
		present := byKind[kind]
		sort.Ints(present)
		var gaps, shown []string
		for n := 1; n <= present[len(present)-1]; n++ {
			if !slices.Contains(present, n) {
				gaps = append(gaps, strconv.Itoa(n))
			}
		}
		for _, n := range present {
			shown = append(shown, strconv.Itoa(n))
		}
		if len(gaps) > 0 {
			out = append(out, Finding{folder, 0, "error", "figure-number-gap", fmt.Sprintf("%s. %s missing from the sequence [%s]", kind,
				strings.Join(gaps, ", "), strings.Join(shown, ", ")), "", ""})
		}
		if limit, counted := countedFigures[kind]; counted {
			if most, source := p.Rules.Limit(limit); float64(len(present)) > most {
				out = append(out, Finding{folder, 0, "error", "figure-count", fmt.Sprintf("%d items of kind '%s.', limit %s (%s)",
					len(present), kind, general(most), source), "", ""})
			}
		}
	}
	return out
}

func definitions(legends []*Legend) []Finding {
	type expansion struct {
		words  string
		labels []string
	}
	var order []string
	variants := map[string][]*expansion{}
	for _, legend := range legends {
		for _, m := range definition.all(legend.text) {
			short := m.group(legend.text, 1)
			words := squeeze(strings.NewReplacer("*", "", "^", " ", "~", " ").Replace(m.group(legend.text, 2)))
			if variants[short] == nil {
				order = append(order, short)
			}
			at := slices.IndexFunc(variants[short], func(e *expansion) bool { return e.words == words })
			if at < 0 {
				variants[short] = append(variants[short], &expansion{words: words})
				at = len(variants[short]) - 1
			}
			variants[short][at].labels = append(variants[short][at].labels, legend.Label())
		}
	}
	var out []Finding
	for _, short := range order {
		if len(variants[short]) < 2 {
			continue
		}
		var listing []string
		for _, e := range variants[short] {
			listing = append(listing, fmt.Sprintf(`"%s" in %s`, e.words, strings.Join(e.labels, ", ")))
		}
		out = append(out, Finding{filepath.Dir(legends[0].Path), 0, "warn", "legend-abbreviation-conflict",
			fmt.Sprintf("%s has %d definitions: %s", short, len(variants[short]), strings.Join(listing, "; ")), "", ""})
	}
	return out
}

// repeatedDefinitions finds an abbreviation that one legend defines more than one time: in the text as "long form (AB)"
// and in the list at its end as "AB, long form".
func (p *Project) repeatedDefinitions(legends []*Legend) []Finding {
	known := p.knownShort()
	var out []Finding
	for _, legend := range legends {
		var order []string
		forms := map[string][]string{}
		add := func(short, form string) {
			if known.has([]rune(short)) {
				return
			}
			if forms[short] == nil {
				order = append(order, short)
			}
			forms[short] = append(forms[short], form)
		}
		for _, m := range abbreviation.all(legend.text) {
			short := m.group(legend.text, 1)
			if defined, long := defines(legend.text, m, short); defined && long != "" {
				add(short, "in the text")
			}
		}
		for _, m := range definition.all(legend.text) {
			add(m.group(legend.text, 1), "in the list")
		}
		for _, short := range order {
			if len(forms[short]) > 1 {
				out = append(out, Finding{legend.Path, legend.Line, "warn", "duplicate-abbreviation", fmt.Sprintf("%s is defined %d "+
					"times in this legend (%s): define an abbreviation one time in a legend", short, len(forms[short]),
					strings.Join(forms[short], ", ")), "", short})
			}
		}
	}
	return out
}

func (p *Project) legendFindings(legends []*Legend, known *figures) []Finding {
	rules := p.Rules
	warnWords, warnSource := rules.Limit("legend_words_initial")
	maxWords, maxSource := rules.Limit("legend_words")
	titleLimit, titleSource := rules.Limit("legend_title_words")
	sentenceWords, sentenceSource := rules.Limit("legend_sentence_words")
	sentenceMax, sentenceMaxSource := rules.Limit("legend_sentence_words_max")
	knownShort, err := whole(strings.Join(texts(sub(rules.Table, "legend")["known_abbreviations"]), "|"))
	check(err)
	return slices.Concat(parallel(len(legends), func(i int) []Finding {
		var out []Finding
		legend := legends[i]
		path, line := legend.Path, legend.Line
		for _, m := range placeholder.all(legend.text) {
			out = append(out, Finding{path, lineAt(line, legend.text, m.start), "info", "placeholder", "open placeholder", m.text(legend.text), ""})
		}
		source := blank(placeholder, legend.text)
		out = append(out, termFindings(rules, "legend", source, path, line, "", "")...)
		title, _ := legendHead.from(source, 0)
		out = append(out, calloutFindings(source[title.end:], path, line, known)...)

		titleEnd := indexOf(source, "**", 2)
		if titleEnd < 0 {
			titleEnd = len(source) - 1
		}
		heading := string(source[:titleEnd])
		if !strings.HasSuffix(strings.TrimRightFunc(heading, isSpace), ".") {
			out = append(out, Finding{path, line, "error", "legend-title", "the bold title ends with a full stop (usage of published " +
				"legends in the Nature journals)", tail(string(source[:min(len(source), titleEnd+2)]), 48), ""})
		}

		words := len(strings.Fields(string(source)))
		if float64(words) > maxWords {
			out = append(out, Finding{path, line, "error", "legend-length", fmt.Sprintf("%d words, limit %s (%s)", words, general(maxWords),
				maxSource), "", ""})
		} else if float64(words) > warnWords {
			out = append(out, Finding{path, line, "warn", "legend-length", fmt.Sprintf("%d words, more than %s (%s)", words,
				general(warnWords), warnSource), "", ""})
		}
		titleFields := strings.Fields(heading)
		titleWords := len(titleFields) - slices.Index(titleFields, "|") - 1
		if float64(titleWords) > titleLimit {
			out = append(out, Finding{path, line, "warn", "legend-title", fmt.Sprintf("title of %d words, more than %s (%s)", titleWords,
				general(titleLimit), titleSource), tail(string(source[:min(len(source), titleEnd+2)]), 60), ""})
		}

		for _, s := range split([]rune(strings.ReplaceAll(string(source), ".**", "**.")), line) {
			if float64(s.Words) > sentenceMax {
				out = append(out, Finding{path, s.Line, "error", "legend-sentence-length", fmt.Sprintf("%d words, limit %s: divide the "+
					"sentence (%s)", s.Words, general(sentenceMax), sentenceMaxSource), head(s.Text, 110), ""})
			} else if float64(s.Words) > sentenceWords {
				out = append(out, Finding{path, s.Line, "warn", "legend-sentence-length", fmt.Sprintf("%d words, more than %s (%s)",
					s.Words, general(sentenceWords), sentenceSource), head(s.Text, 110), ""})
			}
		}

		var seen []string
		for _, m := range panelLetter.all(source) {
			if letter := m.group(source, 2); !m.groups[1].found && !slices.Contains(seen, letter) {
				seen = append(seen, letter)
			}
		}
		if !sort.StringsAreSorted(seen) {
			out = append(out, Finding{path, line, "error", "legend-panel-order", fmt.Sprintf("panel letters first appear as %s, not in "+
				"order (Nature formatting guide)", strings.Join(seen, "")), "", ""})
		}
		var absent []string
		if len(legend.Letters) > 0 {
			for c := 'a'; c <= []rune(legend.Letters[len(legend.Letters)-1])[0]; c++ {
				if !legend.letters[c] {
					absent = append(absent, string(c))
				}
			}
		}
		if len(absent) > 0 {
			out = append(out, Finding{path, line, "error", "legend-panel-missing", fmt.Sprintf("no entry for panel %s (Nature formatting "+
				"guide: a short description of each panel)", strings.Join(absent, ", ")), "", ""})
		}

		var undefined []string
		for _, m := range abbreviation.all(source) {
			short := m.group(source, 1)
			if knownShort.has([]rune(short)) || slices.Contains(undefined, short) {
				continue
			}
			escaped := regexp2.Escape(short)
			defined, err := compile(`(?:[.;:] |\n)`+escaped+`s?, |\(`+escaped+`s?[),;]`, regexp2.None)
			check(err)
			if !defined.has(source) {
				undefined = append(undefined, short)
			}
		}
		if sort.Strings(undefined); len(undefined) > 0 {
			out = append(out, Finding{path, line, "warn", "legend-abbreviation", fmt.Sprintf("not defined in this legend: %s (Nature "+
				"Communications formatting sheet: define acronyms and abbreviations in each figure legend)", strings.Join(undefined, ", ")), "", ""})
		}

		if pValue.has(source) {
			if !namedTest.has(source) {
				out = append(out, Finding{path, line, "warn", "legend-statistics", "a P value without a named test (Nature: all statistics " +
					"must be defined in the figure legend)", "", ""})
			} else if !sided.has(source) {
				out = append(out, Finding{path, line, "warn", "legend-statistics", "state whether the test is one- or two-sided (Nature " +
					"statistics checklist)", "", ""})
			}
		}
		if errorBars.has(source) && !spread.has(source) {
			out = append(out, Finding{path, line, "warn", "legend-statistics", "error bars without their definition (Nature: all error " +
				"bars must be defined in the figure legend)", "", ""})
		}
		return out
	})...)
}
