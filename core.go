// Package swlint is a linter of scientific manuscripts in Markdown: prose, figure legends, field vocabulary and marks
// of language-model text. Rules, limits and their sources stand in rules/base.toml, the profiles and swlint.toml.
package swlint

import (
	"embed"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/dlclark/regexp2"
)

//go:embed rules/*.toml data/llm-excess-words.tsv
var packaged embed.FS

type table = map[string]any

var (
	hidden        = mustCompileWith("%%.*?%%|<!--.*?-->|`[^`\\n]*`|!?\\[\\[[^\\]\\n]*\\]\\]|(?<=\\])\\([^)\\n]*\\)|</?[a-z]+>", regexp2.Singleline)
	placeholder   = mustCompile(`\[X\]|\[[^\]\n]*\bTBD\b[^\]\n]*\]|\*\([^)\n]*\)\*|\(ref\.?\)`)
	sentenceBreak = mustCompile(`(?<=[.!?])(?<!\bFig\.)(?<!\bFigs\.)(?<!\bal\.)(?<!\bvs\.)(?<!\bref\.)(?<!e\.g\.)(?<!i\.e\.)` +
		`\s+(?=[A-Z*¹²³⁴⁵⁶⁷⁸⁹\[]|\d+-[A-Z])`)
	wordToken   = mustCompile(`\S*\w\S*`)
	calloutHead = mustCompile(`(Extended Data |Supplementary )?Fig(s?)\. (?=\d)`)
	calloutItem = anchored(`(\d+)((?:[a-z](?:[–-][a-z])?)(?:,[a-z](?:[–-][a-z])?)*)?(?![a-z])`)
	calloutJoin = anchored(`(?:, | and |–)(?=\d)`)
)

var (
	mergedByID = []string{"term", "phrases"}
	appended   = []string{"known_abbreviations", "accepted", "spelling", "synonyms", "disable"}
)

func mustCompileWith(expression string, options regexp2.RegexOptions) *pattern {
	p, err := compile(expression, options)
	if err != nil {
		panic(err)
	}
	return p
}

// Finding is one result of a check. Line is 0 when the finding has no line.
type Finding struct {
	Path     string
	Line     int
	Severity string
	Rule     string
	Message  string
	Excerpt  string
	Match    string
}

type term struct {
	id, severity, message, source string
	pattern, also, unless         *pattern
	scopes, files, kinds          []string
	exceptHeading                 string
}

type phraseGroup struct {
	id, severity, source string
	scopes               []string
	replacement          map[string]string
	pattern              *pattern
}

type callout struct {
	kind    string
	number  int
	letters map[rune]bool
	start   int
}

// Text is a text that the spelling and vocabulary checks read. Line is 0 when the text has no line.
type Text struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Rules is the rule table of a project: the built-in rules, the profiles and the configuration file, merged.
type Rules struct {
	Table   table
	terms   []term
	phrases []phraseGroup
}

// Limit gives the value and the source of a limit. A limit that no layer defines is infinite: its check never fires.
func (r *Rules) Limit(name string) (float64, string) {
	entry, found := sub(r.Table, "limit")[name].(table)
	if !found {
		return math.Inf(1), ""
	}
	return number(entry["value"]), text(entry["source"])
}

func (r *Rules) structure(name string) (any, string) {
	entry, found := sub(r.Table, "structure")[name].(table)
	if !found {
		fail("no [structure.%s] in the rules", name)
	}
	return entry["value"], text(entry["source"])
}

func sub(t table, key string) table {
	found, _ := t[key].(table)
	return found
}

func list(value any) []any {
	found, _ := value.([]any)
	return found
}

func texts(value any) []string {
	items := list(value)
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = text(item)
	}
	return out
}

func text(value any) string {
	found, _ := value.(string)
	return found
}

func number(value any) float64 {
	switch n := value.(type) {
	case int64:
		return float64(n)
	case float64:
		return n
	}
	return math.NaN()
}

// plain makes each array of a decoded TOML file a []any, so that the layers merge the same way.
func plain(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			v[key] = plain(item)
		}
		return v
	case []map[string]any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = plain(item)
		}
		return out
	case []any:
		for i, item := range v {
			v[i] = plain(item)
		}
		return v
	}
	return value
}

func decode(source string) (table, toml.MetaData, error) {
	var out table
	meta, err := toml.Decode(source, &out)
	if err != nil {
		return nil, meta, err
	}
	if out == nil {
		out = table{}
	}
	return plain(out).(table), meta, nil
}

func builtin(name string) (table, error) {
	data, err := packaged.ReadFile("rules/" + name + ".toml")
	if err != nil {
		return nil, fmt.Errorf("no rule profile %q", name)
	}
	out, _, err := decode(string(data))
	return out, err
}

func merge(base, layer table) table {
	out := maps.Clone(base)
	if out == nil {
		out = table{}
	}
	for key, value := range layer {
		old, had := out[key]
		oldTable, oldIsTable := old.(table)
		newTable, newIsTable := value.(table)
		switch {
		case had && slices.Contains(mergedByID, key):
			replaced := map[string]bool{}
			for _, entry := range list(value) {
				replaced[text(entry.(table)["id"])] = true
			}
			var kept []any
			for _, entry := range list(old) {
				if !replaced[text(entry.(table)["id"])] {
					kept = append(kept, entry)
				}
			}
			out[key] = append(kept, list(value)...)
		case had && slices.Contains(appended, key):
			out[key] = append(slices.Clone(list(old)), list(value)...)
		case oldIsTable && newIsTable:
			out[key] = merge(oldTable, newTable)
		default:
			out[key] = value
		}
	}
	return out
}

func compileRules(layers []table) (*Rules, error) {
	merged := table{}
	for _, layer := range layers {
		merged = merge(merged, layer)
	}
	disabled := texts(merged["disable"])
	rules := &Rules{Table: merged}
	for _, item := range list(merged["term"]) {
		t := item.(table)
		id := text(t["id"])
		if slices.Contains(disabled, id) {
			continue
		}
		made := term{id: id, severity: text(t["severity"]), message: text(t["message"]), source: text(t["source"]),
			scopes: texts(t["scopes"]), files: texts(t["files"]), kinds: texts(t["kinds"]), exceptHeading: text(t["except_heading"])}
		for key, target := range map[string]**pattern{"pattern": &made.pattern, "also": &made.also, "unless": &made.unless} {
			expression, given := t[key].(string)
			if !given {
				continue
			}
			compiled, err := compile(expression, regexp2.None)
			if err != nil {
				return nil, fmt.Errorf("rule %s, %s: %w", id, key, err)
			}
			*target = compiled
		}
		if made.pattern == nil {
			return nil, fmt.Errorf("rule %s has no pattern", id)
		}
		rules.terms = append(rules.terms, made)
	}
	for _, item := range list(merged["phrases"]) {
		g := item.(table)
		id := text(g["id"])
		if slices.Contains(disabled, id) {
			continue
		}
		made := phraseGroup{id: id, severity: text(g["severity"]), source: text(g["source"]), scopes: texts(g["scopes"]),
			replacement: map[string]string{}}
		var phrases []string
		for _, pair := range list(g["pairs"]) {
			words := texts(pair)
			made.replacement[strings.ToLower(words[0])] = words[1]
			phrases = append(phrases, words[0])
		}
		sort.SliceStable(phrases, func(i, j int) bool { return len([]rune(phrases[i])) > len([]rune(phrases[j])) })
		for i, phrase := range phrases {
			phrases[i] = regexp2.Escape(phrase)
		}
		compiled, err := compile(`(?i)\b(?:`+strings.Join(phrases, "|")+`)\b`, regexp2.None)
		if err != nil {
			return nil, fmt.Errorf("phrases %s: %w", id, err)
		}
		made.pattern = compiled
		rules.phrases = append(rules.phrases, made)
	}
	return rules, nil
}

type sentence struct {
	start int
	text  []rune
}

func sentences(source []rune) []sentence {
	var out []sentence
	start := 0
	for _, stop := range sentenceBreak.all(source) {
		out = append(out, sentence{start, source[start:stop.start]})
		start = stop.end
	}
	return append(out, sentence{start, source[start:]})
}

func sentenceAt(source []rune, position int) []rune {
	for _, s := range sentences(source) {
		if s.start <= position && position <= s.start+len(s.text) {
			return s.text
		}
	}
	return nil
}

func wordCount(source []rune) int { return len(wordToken.all(source)) }

func termFindings(rules *Rules, scope string, source []rune, path string, line int, heading, kind string) []Finding {
	var out []Finding
	for _, t := range rules.terms {
		if !slices.Contains(t.scopes, scope) || (len(t.files) > 0 && !slices.Contains(t.files, path)) ||
			(len(t.kinds) > 0 && !slices.Contains(t.kinds, kind)) {
			continue
		}
		if t.exceptHeading != "" && t.exceptHeading == heading {
			continue
		}
		for _, m := range t.pattern.all(source) {
			if t.also != nil || t.unless != nil {
				around := sentenceAt(source, m.start)
				if (t.also != nil && !t.also.has(around)) || (t.unless != nil && t.unless.has(around)) {
					continue
				}
			}
			out = append(out, Finding{path, lineAt(line, source, m.start), t.severity, t.id,
				fmt.Sprintf("%s (%s)", t.message, t.source), excerpt(source, m.start, m.end, 32), m.text(source)})
		}
	}
	for _, g := range rules.phrases {
		if !slices.Contains(g.scopes, scope) {
			continue
		}
		for _, m := range g.pattern.all(source) {
			found := strings.ToLower(m.text(source))
			out = append(out, Finding{path, lineAt(line, source, m.start), g.severity, g.id,
				fmt.Sprintf(`"%s": %s (%s)`, found, g.replacement[found], g.source), excerpt(source, m.start, m.end, 32), m.text(source)})
		}
	}
	return out
}

func callouts(source []rune) []callout {
	var out []callout
	for _, start := range calloutHead.all(source) {
		position := start.end
		for {
			item, found := calloutItem.from(source, position)
			if !found {
				break
			}
			letters := map[rune]bool{}
			for _, part := range strings.Split(item.group(source, 2), ",") {
				if r := []rune(part); len(r) > 0 {
					for c := r[0]; c <= r[len(r)-1]; c++ {
						letters[c] = true
					}
				}
			}
			count, _ := strconv.Atoi(item.group(source, 1))
			out = append(out, callout{start.group(source, 1) + "Fig", count, letters, start.start})
			if start.group(source, 2) == "" {
				break
			}
			join, found := calloutJoin.from(source, item.end)
			if !found {
				break
			}
			position = join.end
		}
	}
	return out
}

func spellingFindings(rules *Rules, read []Text) []Finding {
	var out []Finding
	type hit struct {
		source Text
		runes  []rune
		at     match
	}
	for _, item := range list(rules.Table["spelling"]) {
		family := item.(table)
		var hits [2][]hit
		for side := range hits {
			var forms []string
			for _, pair := range list(family["variants"]) {
				forms = append(forms, texts(pair)[side])
			}
			compiled, err := compile(strings.Join(forms, "|"), regexp2.IgnoreCase)
			check(err)
			for _, t := range read {
				source := []rune(t.Text)
				for _, m := range compiled.all(source) {
					hits[side] = append(hits[side], hit{t, source, m})
				}
			}
		}
		minority, majority := 0, 0
		if len(hits[1]) < len(hits[0]) {
			minority = 1
		}
		if len(hits[1]) > len(hits[0]) {
			majority = 1
		}
		if len(hits[minority]) == 0 || len(hits[0]) == len(hits[1]) {
			continue
		}
		for _, h := range hits[minority] {
			out = append(out, Finding{h.source.Path, lineAt(h.source.Line, h.runes, h.at.start), "warn", "spelling-consistency",
				fmt.Sprintf("the text is mostly %s (%d against %d words): use one spelling (%s)", texts(family["names"])[majority],
					len(hits[majority]), len(hits[minority]), text(family["source"])),
				excerpt(h.runes, h.at.start, h.at.end, 32), h.at.text(h.runes)})
		}
	}
	return out
}
