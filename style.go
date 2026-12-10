package swlint

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

var (
	aside      = mustCompile(`\((?:[^()]*\b(?:Figs?\.|et al\.|Methods|Supplementary (?:Note|Table|Fig)\w*)[^()]*|[^()]*\b(?:19|20)\d\d[a-z]?)\)`)
	clauseMark = mustCompile(`[;:]|,\s+(?:and|but|which|whereas|while|although|because|so)\b|\b(?:which|whereas|although|because)\b`)
	hedge      = mustCompile(`(?i)\b(?:suggests?|suggested|may|might|could|possibly|perhaps|putative|likely|potentially|seems?|appears?)\b`)
	opener     = anchored(`[*_]*(\w+)`)
	transition = anchored(`[*_]*(?:Additionally|Moreover|Furthermore|Notably|Importantly|Interestingly|Crucially|Remarkably|Consequently|` +
		`Significantly|Overall|Ultimately|In conclusion|In summary|In essence|In addition|Taken together|Collectively),`)
	numberToken = mustCompile(`(?<![\w.,+:−–-])\d[\d,.]*(?![\w:-])`)
	repeatable  = []string{"We", "It", "This", "These", "Our", "They"}
	methodKinds = []string{"methods", "supplement"}
)

// Sentence is one sentence of a part: its line, its text with single spaces, and its words without citation asides.
type Sentence struct {
	Line  int
	Text  string
	Words int
}

// Profile is the sentence-length profile of a part.
type Profile struct {
	Sentences int
	Median    float64
	P90       int
	Longest   int
	Over40    float64
}

type paragraphText struct {
	line int
	text []rune
}

func split(source []rune, firstLine int) []Sentence {
	var out []Sentence
	for _, s := range sentences(source) {
		words := wordCount([]rune(aside.replace(string(s.text), " ")))
		if words > 0 {
			out = append(out, Sentence{lineAt(firstLine, source, s.start), squeeze(string(s.text)), words})
		}
	}
	return out
}

func numbers(source []rune) []string {
	return numberToken.strings([]rune(aside.replace(string(source), " ")))
}

func profile(paragraphs []paragraphText) Profile {
	var lengths []int
	for _, p := range paragraphs {
		for _, s := range split(p.text, 0) {
			lengths = append(lengths, s.Words)
		}
	}
	sort.Ints(lengths)
	count := len(lengths)
	median := float64(lengths[count/2])
	if count%2 == 0 {
		median = float64(lengths[count/2-1]+lengths[count/2]) / 2
	}
	over := 0
	for _, n := range lengths {
		if n > 40 {
			over++
		}
	}
	return Profile{count, median, lengths[min(count-1, int(0.9*float64(count)))], lengths[count-1], float64(over) / float64(count)}
}

type published struct {
	name           string
	median, over40 [2]float64
}

// reference gives the sentence profile of published papers for a part kind; a supplement is measured against Methods.
func reference(rules *Rules, kind string) published {
	if slices.Contains(methodKinds, kind) {
		kind = "methods"
	}
	entry := sub(sub(sub(rules.Table, "reference"), "part"), kind)
	median, over := list(entry["median"]), list(entry["over_40"])
	if len(median) != 2 || len(over) != 2 {
		fail("no [reference.part.%s] with median and over_40 in the rules", kind)
	}
	return published{text(entry["name"]), [2]float64{number(median[0]), number(median[1])}, [2]float64{number(over[0]), number(over[1])}}
}

func styleFindings(rules *Rules, path, kind string, paragraphs []paragraphText) []Finding {
	methods := slices.Contains(methodKinds, kind)
	prefix := ""
	if methods {
		prefix = "methods_"
	}
	warnWords, warnSource := rules.Limit(prefix + "sentence_words")
	maxWords, maxSource := rules.Limit(prefix + "sentence_words_max")
	paragraphWords, paragraphSource := rules.Limit("paragraph_words")
	paragraphNumbers, numbersSource := rules.Limit("paragraph_numbers")
	clauseMarks, clauseSource := rules.Limit("sentence_clause_marks")
	hedges, hedgeSource := rules.Limit("hedges_per_sentence")
	openers, openerSource := rules.Limit("repeated_openers")
	var out []Finding
	var run []string
	var all, opened []Sentence

	for _, p := range paragraphs {
		parts := split(p.text, p.line)
		all = append(all, parts...)
		first := ""
		if len(parts) > 0 {
			first = head(parts[0].Text, 70)
		}
		total := 0
		for _, s := range parts {
			total += s.Words
		}
		if float64(total) > paragraphWords {
			out = append(out, Finding{path, p.line, "warn", "paragraph-length", fmt.Sprintf("%d words in %d sentences, more than %s: "+
				"divide the paragraph (%s)", total, len(parts), general(paragraphWords), paragraphSource), first, ""})
		}
		if found := numbers(p.text); !methods && float64(len(found)) > paragraphNumbers {
			out = append(out, Finding{path, p.line, "warn", "paragraph-numbers", fmt.Sprintf("%d numbers in one paragraph, more than "+
				"%s (%s)", len(found), general(paragraphNumbers), numbersSource), first, ""})
		}
		for _, s := range parts {
			shown := head(s.Text, 110)
			source := []rune(s.Text)
			if float64(s.Words) > maxWords {
				out = append(out, Finding{path, s.Line, "error", "sentence-length", fmt.Sprintf("%d words, limit %s: divide the "+
					"sentence (%s)", s.Words, general(maxWords), maxSource), shown, ""})
			} else if float64(s.Words) > warnWords {
				out = append(out, Finding{path, s.Line, "warn", "sentence-length", fmt.Sprintf("%d words, more than %s (%s)",
					s.Words, general(warnWords), warnSource), shown, ""})
			}
			marks := len(clauseMark.all([]rune(aside.replace(s.Text, " "))))
			if float64(marks) >= clauseMarks && float64(s.Words) > warnWords*0.75 {
				out = append(out, Finding{path, s.Line, "warn", "sentence-clauses", fmt.Sprintf("%d clause joints (; : which, whereas, "+
					"and ...) in %d words: divide the sentence (%s)", marks, s.Words, clauseSource), shown, ""})
			}
			if found := hedge.strings(source); float64(len(found)) > hedges {
				out = append(out, Finding{path, s.Line, "warn", "hedge-count", fmt.Sprintf("%d hedges in one sentence (%s): %s",
					len(found), strings.Join(found, ", "), hedgeSource), shown, ""})
			}
			start := ""
			if m, found := opener.from(source, 0); found {
				start = m.group(source, 1)
			}
			if len(run) > 0 && run[len(run)-1] == start {
				run = append(run, start)
			} else {
				run = []string{start}
			}
			if slices.Contains(repeatable, start) && float64(len(run)) == openers {
				out = append(out, Finding{path, s.Line, "warn", "repeated-opener", fmt.Sprintf(`%d sentences in a row start with "%s" (%s)`,
					len(run), start, openerSource), head(s.Text, 70), ""})
			}
			if _, found := transition.from(source, 0); found {
				opened = append(opened, s)
			}
		}
	}

	if len(all) == 0 {
		return out
	}
	share, shareSource := rules.Limit("transition_opener_share")
	measured := profile(paragraphs)
	if len(opened) >= 3 && float64(len(opened)) > share*float64(measured.Sentences) {
		out = append(out, Finding{path, 0, "warn", "transition-openers", fmt.Sprintf("%d of %d sentences start with a transition adverb "+
			"and a comma (Additionally, Moreover, Notably ...), more than %s (%s)", len(opened), measured.Sentences, percent(share),
			shareSource), head(opened[0].Text, 70), ""})
	}
	known := reference(rules, kind)
	source := text(sub(rules.Table, "reference")["source"])
	if measured.Median > known.median[1] {
		out = append(out, Finding{path, 0, "warn", "sentence-median", fmt.Sprintf("median sentence %s words; published %s: %s to %s (%s)",
			general(measured.Median), known.name, general(known.median[0]), general(known.median[1]), source), "", ""})
	}
	if measured.Over40 > known.over40[1] {
		out = append(out, Finding{path, 0, "warn", "long-sentence-share", fmt.Sprintf("%s of the sentences are longer than 40 words; "+
			"published %s: %s to %s (%s)", percent(measured.Over40), known.name, percent(known.over40[0]), percent(known.over40[1]),
			source), "", ""})
	}
	return out
}

func finite(value float64) bool { return !math.IsInf(value, 0) && !math.IsNaN(value) }
