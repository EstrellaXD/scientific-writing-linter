package swlint

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Version is the version of the linter. swlint.toml may name the version it needs (swlint_version).
const Version = "0.4.1"

// Scopes are the groups of checks: the text of the parts and the figure legends.
var Scopes = []string{"prose", "legend", "canvas"}

// Slop are the rules that mark text from a language model.
var Slop = []string{"ai-*", "llm-vocabulary", "transition-openers", "em-dash"}

var rank = map[string]int{"error": 0, "warn": 1, "info": 2}

// Extra holds the results of checks that the package does not hold, for example of the text of figure files: the
// names of their scopes, their findings, and the texts that the spelling and vocabulary checks also read.
type Extra struct {
	Scopes   []string  `json:"scopes"`
	Findings []Finding `json:"findings"`
	Texts    []Text    `json:"texts"`
}

// Collect runs the checks of the scopes and gives the findings in the order of the checks. names limits the parts
// and the legends; with no name, all of them are checked. extra may be nil.
func (p *Project) Collect(scopes, names []string, extra *Extra) (found []Finding, err error) {
	defer recovered(&err)
	legends := p.legends()
	var known *figures
	if len(legends) > 0 {
		known = &figures{by: map[figureKey]*Legend{}}
		for _, x := range legends {
			key := figureKey{x.Kind, x.Number}
			if known.by[key] == nil {
				known.order = append(known.order, key)
			}
			known.by[key] = x
		}
	}
	var parts []string
	for _, part := range p.Parts {
		if len(names) == 0 || slices.Contains(names, part.File) {
			parts = append(parts, part.File)
		}
	}
	var selected []*Legend
	for _, x := range legends {
		if len(names) == 0 || slices.Contains(names, x.Name) {
			selected = append(selected, x)
		}
	}
	var read []Text
	if slices.Contains(scopes, "prose") {
		found = append(found, p.proseFindings(parts, known)...)
		found = append(found, p.statisticFindings(parts)...)
		found = append(found, p.abbreviationFindings(parts)...)
		found = append(found, p.tableFindings(parts)...)
		for _, file := range parts {
			for _, part := range p.paragraphs(file) {
				read = append(read, Text{file, part.line, string(part.text)})
			}
		}
	}
	if slices.Contains(scopes, "legend") {
		found = append(found, p.legendFindings(selected, known)...)
		found = append(found, p.repeatedDefinitions(selected)...)
		found = append(found, p.captionFindings(selected)...)
		for _, x := range selected {
			read = append(read, Text{x.Path, x.Line, x.Text})
		}
		if len(names) == 0 {
			found = append(found, p.lineup(legends)...)
			found = append(found, definitions(legends)...)
		}
	}
	found = append(found, italicFindings(p.Rules, read)...)
	if slices.Contains(scopes, "canvas") {
		drawn, lines := p.canvasFindings(selected)
		found = append(found, drawn...)
		read = append(read, lines...)
	}
	if extra != nil {
		found = append(found, extra.Findings...)
		read = append(read, extra.Texts...)
	}
	var mainText []Text
	for _, t := range read {
		kind, listed := p.kindOf(t.Path)
		if !listed {
			kind = defaultKind
		}
		if slices.Contains(bodyKinds, kind) {
			mainText = append(mainText, t)
		}
	}
	found = append(found, spellingFindings(p.Rules, read)...)
	found = append(found, variantFindings(read)...)
	found = append(found, synonymFindings(p.Rules, read)...)
	found = append(found, uncertaintyFindings(read)...)
	found = append(found, p.vocabularyFindings(mainText)...)
	found = append(found, p.llmFindings(read)...)
	disabled := texts(p.Rules.Table["disable"])
	return slices.DeleteFunc(found, func(f Finding) bool { return slices.Contains(disabled, f.Rule) }), nil
}

// Select keeps the findings whose rule matches one of the patterns, for example "ai-*".
func Select(found []Finding, patterns []string) []Finding {
	var out []Finding
	for _, f := range found {
		if slices.ContainsFunc(patterns, func(pattern string) bool {
			matched, _ := path.Match(pattern, f.Rule)
			return matched
		}) {
			out = append(out, f)
		}
	}
	return out
}

// Sorted gives the findings by file, line, severity and rule.
func Sorted(found []Finding) []Finding {
	out := slices.Clone(found)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if rank[a.Severity] != rank[b.Severity] {
			return rank[a.Severity] < rank[b.Severity]
		}
		return a.Rule < b.Rule
	})
	return out
}

type wireFinding struct {
	Path     string `json:"path"`
	Line     *int   `json:"line"`
	Severity string `json:"severity"`
	Rule     string `json:"rule"`
	Message  string `json:"message"`
	Excerpt  string `json:"excerpt"`
	Match    string `json:"match"`
}

// MarshalJSON writes a finding as the JSON report has it: lower-case names, and null for a finding without a line.
func (f Finding) MarshalJSON() ([]byte, error) {
	var line *int
	if f.Line > 0 {
		line = &f.Line
	}
	return json.Marshal(wireFinding{f.Path, line, f.Severity, f.Rule, f.Message, f.Excerpt, f.Match})
}

// UnmarshalJSON reads a finding of a JSON report.
func (f *Finding) UnmarshalJSON(data []byte) error {
	var read wireFinding
	if err := json.Unmarshal(data, &read); err != nil {
		return err
	}
	*f = Finding{Path: read.Path, Severity: read.Severity, Rule: read.Rule, Message: read.Message, Excerpt: read.Excerpt, Match: read.Match}
	if read.Line != nil {
		f.Line = *read.Line
	}
	if _, known := rank[f.Severity]; !known {
		return fmt.Errorf("a finding of rule %q has the severity %q; choose from error, warn, info", f.Rule, f.Severity)
	}
	return nil
}

// Terms runs the word rules of a scope on each text and gives the findings of each.
func (p *Project) Terms(scope string, read []Text) (found [][]Finding, err error) {
	defer recovered(&err)
	return parallel(len(read), func(i int) []Finding {
		out := termFindings(p.Rules, scope, []rune(read[i].Text), read[i].Path, read[i].Line, "", "")
		if out == nil {
			out = []Finding{}
		}
		return out
	}), nil
}

// Export gives the project as other programs need it for their own checks: the parts with the paragraphs that the
// style checks read, the legends, and the merged rule table.
func (p *Project) Export() (out map[string]any, err error) {
	defer recovered(&err)
	bodies := map[string][]Text{}
	for _, part := range p.Parts {
		bodies[part.File] = []Text{}
		for _, b := range body(p.paragraphs(part.File)) {
			bodies[part.File] = append(bodies[part.File], Text{part.File, b.line, string(b.text)})
		}
	}
	legends := p.legends()
	if legends == nil {
		legends = []*Legend{}
	}
	return map[string]any{"version": Version, "root": p.Root, "parts": p.Parts, "bodies": bodies, "legends": legends,
		"rules": p.Rules.Table}, nil
}

// WriteJSON prints the findings as one JSON object, each with its matched text.
func WriteJSON(out io.Writer, shown []Finding) error {
	if shown == nil {
		shown = []Finding{}
	}
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(map[string][]Finding{"findings": Sorted(shown)})
}

func tally(found []Finding, severity string) (int, []string) {
	var order []string
	counts := map[string]int{}
	total := 0
	for _, f := range found {
		if f.Severity != severity {
			continue
		}
		if counts[f.Rule] == 0 {
			order = append(order, f.Rule)
		}
		counts[f.Rule]++
		total++
	}
	sort.SliceStable(order, func(i, j int) bool { return counts[order[i]] > counts[order[j]] })
	for i, rule := range order {
		order[i] = rule + " " + strconv.Itoa(counts[rule])
	}
	return total, order
}

func pad(value string, width int) string {
	return strings.Repeat(" ", max(0, width-len([]rune(value)))) + value
}

func padRight(value string, width int) string {
	return value + strings.Repeat(" ", max(0, width-len([]rune(value))))
}

// WriteText prints the report for a reader: the findings shown, the counts of all findings, and the sentence table of
// the parts that were checked.
func (p *Project) WriteText(out io.Writer, found, shown []Finding, scopes, names []string) (err error) {
	defer recovered(&err)
	folder, err := os.Getwd()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(folder); err == nil {
		folder = resolved
	}
	for _, f := range Sorted(shown) {
		where, err := filepath.Rel(folder, filepath.Join(p.Root, f.Path))
		if err != nil {
			where = filepath.Join(p.Root, f.Path)
		}
		if f.Line > 0 {
			where += ":" + strconv.Itoa(f.Line)
		}
		end := ""
		if f.Excerpt != "" {
			end = "  «" + f.Excerpt + "»"
		}
		fmt.Fprintf(out, "%s: %s [%s] %s%s\n", where, f.Severity, f.Rule, f.Message, end)
	}
	errors, errorRules := tally(found, "error")
	warnings, warnRules := tally(found, "warn")
	notes, _ := tally(found, "info")
	fmt.Fprintf(out, "\n%d errors, %d warnings, %d notes\n", errors, warnings, notes)
	if len(errorRules) > 0 {
		fmt.Fprintf(out, "  error: %s\n", strings.Join(errorRules, ", "))
	}
	if len(warnRules) > 0 {
		fmt.Fprintf(out, "  warn: %s\n", strings.Join(warnRules, ", "))
	}
	if !slices.Contains(scopes, "prose") {
		return nil
	}
	header := false
	for _, part := range p.Parts {
		if len(names) > 0 && !slices.Contains(names, part.File) {
			continue
		}
		bodies := body(p.paragraphs(part.File))
		words, measured := 0, false
		for _, b := range bodies {
			words += wordCount(b.text)
			measured = measured || len(split(b.text, 0)) > 0
		}
		if !measured {
			continue
		}
		if !header {
			fmt.Fprintln(out, "\nWords per sentence     sentences  median  90th pct  longest  over 40 words   published median  published over 40")
			header = true
		}
		found, known := profile(bodies), reference(p.Rules, part.Kind)
		fmt.Fprintf(out, "%s %9d %s %9d %8d %s   %s to %s %s to %s   %s words\n", padRight(head(part.File, 22), 22), found.Sentences,
			pad(general(found.Median), 7), found.P90, found.Longest, pad(percent(found.Over40), 14), pad(general(known.median[0]), 8),
			padRight(general(known.median[1]), 5), pad(percent(known.over40[0]), 8), percent(known.over40[1]), thousands(strconv.Itoa(words)))
	}
	if header {
		fmt.Fprintf(out, "published: %s\n", text(sub(p.Rules.Table, "reference")["source"]))
	}
	return nil
}

// HasError says whether a finding is an error: the command then ends with status 1.
func HasError(found []Finding) bool {
	return slices.ContainsFunc(found, func(f Finding) bool { return f.Severity == "error" })
}
