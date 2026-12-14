package swlint

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

const minPapers = 2

var (
	letters  = mustCompile(`[\p{L}\p{M}]+`)
	italic   = mustCompile(`(?<!\*)\*[^*\n]+\*(?!\*)`)
	authors  = mustCompile(`\([^()]*\b(?:19|20)\d\d[a-z]?\)`)
	compound = mustCompile(`(yl|ate|ine|ol|one|ose|ase|ide|ene|ane|ium|oic|oyl|amide|aldehyde|ic)s?$`)
	endings  = [][2]string{{"ies", "y"}, {"es", ""}, {"s", ""}, {"ed", ""}, {"ed", "e"}, {"d", ""}, {"ing", ""}, {"ing", "e"},
		{"ly", ""}, {"ally", "al"}, {"er", ""}, {"er", "e"}, {"est", ""}, {"ise", "ize"}, {"ised", "ized"}, {"ising", "izing"},
		{"isation", "ization"}, {"our", "or"}, {"lled", "led"}, {"lling", "ling"}, {"yse", "yze"}, {"ysed", "yzed"}, {"tre", "ter"},
		{"", "s"}, {"", "ed"}, {"", "d"}, {"", "ing"}, {"e", "ing"}, {"", "ly"}}
)

type loaded struct {
	name   string
	papers int
	words  map[string]int
}

// load reads the dictionaries: for each word, the number of papers of the source that use it.
func (p *Project) load() []loaded {
	var out []loaded
	for _, d := range p.dictionaries {
		data, err := os.ReadFile(d.path)
		check(err)
		rows := lines(newlines(data))
		if len(rows) == 0 || len(strings.Fields(rows[0])) < 2 {
			fail("%s: no header line with the number of papers", d.path)
		}
		papers, err := strconv.Atoi(strings.Fields(rows[0])[1])
		check(err)
		words := make(map[string]int, len(rows))
		for _, row := range rows[1:] {
			columns := strings.Split(row, "\t")
			if len(columns) != 3 {
				fail("%s: a row without word, papers and uses: %q", d.path, row)
			}
			count, err := strconv.Atoi(columns[1])
			check(err)
			words[columns[0]] = count
		}
		out = append(out, loaded{d.name, papers, words})
	}
	return out
}

func forms(word string) []string {
	out := []string{word}
	for _, e := range endings {
		ending, replacement := e[0], e[1]
		if strings.HasSuffix(word, ending) && len(word)-len(ending) >= 3 {
			stem := word[:len(word)-len(ending)]
			out = append(out, stem+replacement)
			if (ending == "ed" || ending == "ing") && len(stem) > 3 && stem[len(stem)-1] == stem[len(stem)-2] {
				out = append(out, stem[:len(stem)-1])
			}
		}
	}
	return out
}

func acceptedWords(rules *Rules, section string) map[string]bool {
	out := map[string]bool{}
	for _, group := range list(sub(rules.Table, section)["accepted"]) {
		for _, word := range texts(group.(table)["words"]) {
			out[word] = true
		}
	}
	return out
}

type seenWord struct {
	path, word string
	source     Text
	runes      []rune
	at         match
	papers     int
	count      int
}

type seenWords struct {
	order []*seenWord
	by    map[[2]string]*seenWord
}

func (s *seenWords) count(source Text, runes []rune, at match, word string, papers int) {
	key := [2]string{source.Path, word}
	found := s.by[key]
	if found == nil {
		found = &seenWord{source.Path, word, source, runes, at, papers, 0}
		s.by[key] = found
		s.order = append(s.order, found)
	}
	found.count++
}

func (p *Project) vocabularyFindings(read []Text) []Finding {
	dictionaries := p.load()
	if len(dictionaries) == 0 {
		return nil
	}
	total := 0
	var sizes []string
	for _, d := range dictionaries {
		total += d.papers
		sizes = append(sizes, fmt.Sprintf("%d %s papers", d.papers, d.name))
	}
	rareShare, rareSource := p.Rules.Limit("rare_word_share")
	accepted := acceptedWords(p.Rules, "vocabulary")
	seen := seenWords{by: map[[2]string]*seenWord{}}
	for _, t := range read {
		original := []rune(t.Text)
		source := blank(authors, blank(italic, original))
		for _, m := range letters.all(source) {
			token := m.text(source)
			variants := forms(token)
			if len(token) < 4 || !lowercase(token) || compound.has([]rune(token)) ||
				slices.ContainsFunc(variants, func(form string) bool { return accepted[form] }) {
				continue
			}
			papers := 0
			for _, form := range variants {
				uses := 0
				for _, d := range dictionaries {
					uses += d.words[form]
				}
				papers = max(papers, uses)
			}
			if float64(papers) < rareShare*float64(total) {
				seen.count(t, original, m, token, papers)
			}
		}
	}
	var out []Finding
	for _, w := range seen.order {
		where, shown := lineAt(w.source.Line, w.runes, w.at.start), excerpt(w.runes, w.at.start, w.at.end, 32)
		if w.papers > 0 {
			out = append(out, Finding{w.path, where, "info", "rare-word", fmt.Sprintf(`"%s" (%d×): %d of %d papers use it, fewer than `+
				"%s (%s)", w.word, w.count, w.papers, total, percent(rareShare), rareSource), shown, w.word})
		} else {
			out = append(out, Finding{w.path, where, "warn", "field-vocabulary", fmt.Sprintf(`"%s" (%d×): fewer than %d of %s use it. `+
				"Use the word of the field, or add it to [vocabulary] accepted in swlint.toml", w.word, w.count, minPapers,
				strings.Join(sizes, " and ")), shown, w.word})
		}
	}
	return out
}

func (p *Project) llmFindings(read []Text) []Finding {
	dictionaries := p.load()
	total := 0
	for _, d := range dictionaries {
		total += d.papers
	}
	ratios := map[string]float64{}
	for _, row := range p.llmRows()[1:] {
		columns := strings.Split(row, "\t")
		if len(columns) != 3 {
			fail("the table of language-model words has a row without word, ratio and class: %q", row)
		}
		ratio, err := strconv.ParseFloat(columns[1], 64)
		check(err)
		ratios[columns[0]] = ratio
	}
	warnRatio, source := p.Rules.Limit("llm_excess_ratio")
	noteRatio, _ := p.Rules.Limit("llm_excess_ratio_note")
	fieldShare, _ := p.Rules.Limit("llm_excess_field_share")
	accepted := acceptedWords(p.Rules, "llm_vocabulary")
	seen := seenWords{by: map[[2]string]*seenWord{}}
	for _, t := range read {
		runes := []rune(t.Text)
		for _, m := range letters.all(runes) {
			word := strings.ToLower(m.text(runes))
			if ratio, listed := ratios[word]; listed && ratio >= noteRatio && !accepted[word] {
				seen.count(t, runes, m, word, 0)
			}
		}
	}
	var out []Finding
	for _, w := range seen.order {
		papers := 0
		for _, d := range dictionaries {
			papers += d.words[w.word]
		}
		ratio := ratios[w.word]
		if ratio < warnRatio && float64(papers) >= fieldShare*float64(total) {
			continue
		}
		usage, severity := "", "info"
		if total > 0 {
			usage = fmt.Sprintf("; %d of %d dictionary papers use it", papers, total)
		}
		if ratio >= warnRatio {
			severity = "warn"
		}
		out = append(out, Finding{w.path, lineAt(w.source.Line, w.runes, w.at.start), severity, "llm-vocabulary",
			fmt.Sprintf(`"%s" (%d×): %.1f times its expected frequency in the PubMed abstracts of 2024, a mark of text from a language `+
				"model%s. Use a plain word, or add it to [llm_vocabulary] accepted in swlint.toml (%s)", w.word, w.count, ratio, usage, source),
			excerpt(w.runes, w.at.start, w.at.end, 32), w.at.text(w.runes)})
	}
	return out
}
