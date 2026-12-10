package swlint

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/dlclark/regexp2"
)

var (
	headingLine = anchored(`(#{1,6}) +(.+)`)
	listItem    = anchored(`\s*([-*+]|\d+\.) +\S`)
	citation    = mustCompile(`et al\.|\[\d+\]|\^\d+(,\d+)*\^`)
)

const ruleLine = "---"

type paragraph struct {
	line      int
	heading   string
	text      []rune
	isHeading bool
}

type cited struct {
	file string
	line int
	callout
}

type figureKey struct {
	kind   string
	number int
}

// figures holds the legends by kind and number, in the order of the legend files.
type figures struct {
	order []figureKey
	by    map[figureKey]*Legend
}

// paragraphs gives the paragraphs and headings of a part. Front matter and the text from the first stop heading on are
// left out. In an abstract file with two or more horizontal rules, the abstract is the text between the first two.
func (p *Project) paragraphs(file string) []paragraph {
	rows := strings.Split(string(blank(hidden, []rune(p.read(file)))), "\n")
	first := 0
	if rows[0] == ruleLine {
		end := slices.Index(rows[1:], ruleLine)
		if end < 0 {
			fail("%s: the front matter has no closing ---", file)
		}
		first = end + 2
	}
	stops := texts(sub(p.Rules.Table, "markdown")["stop_headings"])
	for i, stop := range stops {
		stops[i] = regexp2.Escape(stop)
	}
	stopHeading := anchored(`#{1,6} +(` + strings.Join(stops, "|") + `)\b`)
	last := len(rows)
	for i := first; i < len(rows); i++ {
		if _, found := stopHeading.from([]rune(rows[i]), 0); found {
			last = i
			break
		}
	}
	if kind, _ := p.kindOf(file); kind == "abstract" {
		var fence []int
		for i := first; i < last; i++ {
			if strings.TrimSpace(rows[i]) == ruleLine {
				fence = append(fence, i)
			}
		}
		if len(fence) >= 2 {
			first, last = fence[0]+1, fence[1]
		}
	}
	var out []paragraph
	heading, start := "", -1
	closeAt := func(stop int) {
		if start >= 0 {
			out = append(out, paragraph{start + 1, heading, []rune(strings.Join(rows[start:stop], "\n")), false})
			start = -1
		}
	}
	for i := first; i < last; i++ {
		row := []rune(rows[i])
		title, isTitle := headingLine.from(row, 0)
		if isTitle || strings.TrimSpace(rows[i]) == "" || strings.HasPrefix(rows[i], ">") || strings.TrimSpace(rows[i]) == ruleLine {
			closeAt(i)
			if isTitle && len(title.group(row, 1)) > 1 {
				heading = strings.TrimSpace(title.group(row, 2))
				out = append(out, paragraph{i + 1, heading, []rune(title.group(row, 2)), true})
			}
		} else if start < 0 {
			start = i
		}
	}
	closeAt(last)
	return out
}

func leftTrimmed(source []rune) string { return strings.TrimLeftFunc(string(source), isSpace) }

func body(parts []paragraph) []paragraphText {
	var out []paragraphText
	for _, p := range parts {
		if !p.isHeading && !strings.HasPrefix(leftTrimmed(p.text), "|") {
			out = append(out, paragraphText{p.line, blank(placeholder, p.text)})
		}
	}
	return out
}

func (p *Project) proseFindings(files []string, known *figures) []Finding {
	rules := p.Rules
	listsAllowed, listSource := rules.structure("body_lists")
	tablesAllowed, tableSource := rules.structure("methods_tables")
	subheadingsAllowed, subheadingSource := rules.structure("discussion_subheadings")
	methodsHeadings, methodsSource := rules.structure("methods_headings")
	var out []Finding
	var all []cited
	words := map[string]int{}
	for _, file := range files {
		kind, _ := p.kindOf(file)
		parts := p.paragraphs(file)
		out = append(out, termFindings(rules, "file", []rune(p.read(file)), file, 1, "", kind)...)
		var bodies [][]rune
		for _, part := range parts {
			if !part.isHeading {
				bodies = append(bodies, blank(placeholder, part.text))
			}
		}
		terms := parallel(len(parts), func(i int) []Finding {
			return termFindings(rules, "prose", blank(placeholder, parts[i].text), file, parts[i].line, parts[i].heading, kind)
		})
		for i, part := range parts {
			for _, m := range placeholder.all(part.text) {
				out = append(out, Finding{file, lineAt(part.line, part.text, m.start), "info", "placeholder", "open placeholder",
					m.text(part.text), m.text(part.text)})
			}
			source := blank(placeholder, part.text)
			out = append(out, terms[i]...)
			if known != nil {
				out = append(out, calloutFindings(source, file, part.line, known)...)
			}
			for _, c := range callouts(source) {
				all = append(all, cited{file, lineAt(part.line, source, c.start), c})
			}
			trimmed := strings.TrimFunc(string(source), isSpace)
			if _, isList := listItem.from(source, 0); slices.Contains(bodyKinds, kind) && listsAllowed != true && isList {
				out = append(out, Finding{file, part.line, "error", "list-in-body", fmt.Sprintf("no list in the manuscript body: write "+
					"prose (%s)", listSource), head(trimmed, 60), ""})
			}
			if kind == "methods" && tablesAllowed != true && strings.HasPrefix(leftTrimmed(source), "|") {
				out = append(out, Finding{file, part.line, "warn", "methods-table", fmt.Sprintf("a table in Methods (%s)", tableSource),
					head(trimmed, 60), ""})
			}
			if kind == "discussion" && subheadingsAllowed != true && part.isHeading {
				out = append(out, Finding{file, part.line, "error", "discussion-subheading", fmt.Sprintf("a subheading in the "+
					"Discussion (%s)", subheadingSource), string(source), ""})
			}
		}
		for _, source := range bodies {
			words[file] += wordCount(source)
		}
		out = append(out, styleFindings(rules, file, kind, body(parts))...)
		if kind == "abstract" {
			out = append(out, p.abstractFindings(file, bodies, words[file])...)
		}
		if kind == "methods" {
			var headings []string
			for _, part := range parts {
				if part.isHeading {
					headings = append(headings, strings.ToLower(string(part.text)))
				}
			}
			for _, needed := range texts(methodsHeadings) {
				if !slices.ContainsFunc(headings, func(h string) bool { return strings.Contains(h, needed) }) {
					out = append(out, Finding{file, 0, "error", "methods-section", fmt.Sprintf("no Methods heading with '%s' (%s)",
						needed, methodsSource), "", ""})
				}
			}
		}
	}

	main := p.filesOf(mainKinds...)
	covered := func(wanted, given []string) bool {
		return !slices.ContainsFunc(wanted, func(f string) bool { return !slices.Contains(given, f) })
	}
	if len(main) > 0 && covered(main, files) {
		most, source := rules.Limit("main_text_words")
		total := 0
		var listing []string
		for _, f := range main {
			total += words[f]
			listing = append(listing, f+" "+thousands(strconv.Itoa(words[f])))
		}
		if float64(total) > most {
			at := main[0]
			if results := p.filesOf("results"); len(results) > 0 {
				at = results[0]
			}
			out = append(out, Finding{at, 0, "warn", "main-text-length", fmt.Sprintf("main text %s words (%s), limit %s (%s)",
				thousands(strconv.Itoa(total)), strings.Join(listing, ", "), thousands(fmt.Sprintf("%.0f", most)), source), "", ""})
		}
	}
	var every []string
	for _, part := range p.Parts {
		every = append(every, part.File)
	}
	if known != nil && covered(every, files) && covered(files, every) {
		out = append(out, coverage(all, known, main)...)
	}
	return out
}

func (p *Project) abstractFindings(file string, bodies [][]rune, words int) []Finding {
	most, source := p.Rules.Limit("abstract_words")
	perNumber, densitySource := p.Rules.Limit("abstract_words_per_number")
	rows := make([]string, len(bodies))
	for i, b := range bodies {
		rows[i] = string(b)
	}
	joined := []rune(strings.Join(rows, "\n"))
	var out []Finding
	if float64(words) > most {
		out = append(out, Finding{file, 0, "error", "abstract-length", fmt.Sprintf("%d words, limit %s (%s)", words, general(most), source), "", ""})
	}
	if len(bodies) != 1 {
		out = append(out, Finding{file, 0, "error", "abstract-paragraphs", fmt.Sprintf("%d paragraphs: the abstract is one paragraph",
			len(bodies)), "", ""})
	}
	if citation.has(joined) {
		out = append(out, Finding{file, 0, "error", "abstract-citation", "a citation in the abstract", "", ""})
	}
	if found := numbers(joined); finite(perNumber) && float64(len(found)) > float64(words)/perNumber+1 {
		out = append(out, Finding{file, 0, "warn", "abstract-numbers", fmt.Sprintf("%d numbers in %d words: about one per %s words (%s)",
			len(found), words, general(perNumber), densitySource), strings.Join(found, ", "), ""})
	}
	if result, resultSource := p.Rules.structure("abstract_result_sentence"); text(result) != "" {
		out = append(out, p.summaryShape(file, split(joined, 0), text(result), resultSource)...)
	}
	return out
}

// summaryShape checks the order of an abstract around the sentence that states the main result: field and problem
// before it, meaning after it.
func (p *Project) summaryShape(file string, parts []Sentence, result, source string) []Finding {
	states, err := compile(result, regexp2.None)
	check(err)
	first := slices.IndexFunc(parts, func(s Sentence) bool { return states.has([]rune(s.Text)) })
	if first < 0 {
		return []Finding{{file, 0, "warn", "abstract-main-result", fmt.Sprintf("no sentence states the main result with 'here we show' "+
			"or an equivalent (%s)", source), "", ""}}
	}
	var out []Finding
	sides := []struct {
		name, advice string
		found        int
	}{{"before", "introduce the field and state the problem first", first},
		{"after", "explain the result and give its context", len(parts) - 1 - first}}
	for _, side := range sides {
		least, shapeSource := p.Rules.Limit("abstract_sentences_" + side.name + "_result")
		if finite(least) && float64(side.found) < least {
			out = append(out, Finding{file, 0, "warn", "abstract-shape", fmt.Sprintf("%d sentence%s %s the main-result sentence, fewer "+
				"than %s: %s (%s)", side.found, plural(side.found), side.name, general(least), side.advice, shapeSource),
				head(parts[first].Text, 70), ""})
		}
	}
	problem, problemSource := p.Rules.structure("abstract_problem_words")
	if text(problem) != "" && first > 0 {
		names, err := compile(text(problem), regexp2.None)
		check(err)
		if !slices.ContainsFunc(parts[:first], func(s Sentence) bool { return names.has([]rune(s.Text)) }) {
			out = append(out, Finding{file, 0, "warn", "abstract-problem", fmt.Sprintf("no sentence before the main result states the "+
				"problem (%s)", problemSource), head(parts[first-1].Text, 70), ""})
		}
	}
	return out
}

func coverage(all []cited, known *figures, main []string) []Finding {
	var out []Finding
	for _, kind := range []string{"Fig", "Extended Data Fig"} {
		var order []int
		first := map[int]cited{}
		for _, c := range all {
			if _, seen := first[c.number]; c.kind == kind && slices.Contains(main, c.file) && !seen {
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
			if earliest > 0 {
				out = append(out, Finding{first[number].file, first[number].line, "warn", "callout-order", fmt.Sprintf("%s. %d is cited "+
					"before %s. %d (Nature formatting guide: figures are cited in sequence)", kind, number, kind, earliest), "", ""})
			}
		}
	}
	for _, key := range known.order {
		legend := known.by[key]
		lettered, any := true, false
		seen := map[rune]bool{}
		for _, c := range all {
			if c.kind == key.kind && c.number == key.number {
				any = true
				lettered = lettered && len(c.letters) > 0
				for letter := range c.letters {
					seen[letter] = true
				}
			}
		}
		if !any {
			out = append(out, Finding{legend.Path, legend.Line, "warn", "figure-not-cited", legend.Label() + " is not cited in the text", "", ""})
			continue
		}
		var missing []string
		for letter := range legend.letters {
			if !seen[letter] {
				missing = append(missing, string(letter))
			}
		}
		if sort.Strings(missing); lettered && len(missing) > 0 {
			out = append(out, Finding{legend.Path, legend.Line, "warn", "panel-not-cited", fmt.Sprintf("%s: panel %s is not cited in "+
				"the text", legend.Label(), strings.Join(missing, ", ")), "", ""})
		}
	}
	return out
}
