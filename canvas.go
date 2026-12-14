package swlint

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"golang.org/x/text/unicode/norm"

	"github.com/EstrellaXD/scientific-writing-linter/pdfpage"
)

const (
	pointsPerMM  = 72 / 25.4
	scriptShrink = 0.75
	// panelLetterPt is the size from which a bold single letter is a panel letter.
	panelLetterPt = 6.9
	canvasFile    = "figure.pdf"
)

var (
	tickLabel      = mustCompile(`\A[−–+-]?[\d.,]+(%|×)?\z`)
	resultNumber   = mustCompile(`\d\s?(×|%)|\d-fold`)
	finiteVerb     = mustCompile(`\b(is|are|was|were|has|have|had|does|did|can|cannot|keeps|lowers|loses|recovers|exceeds|outperforms|improves|reduces|remains|detects|finds|gives|makes|needs|reaches)\b`)
	lowerLetter    = mustCompile(`\A[a-z]\z`)
	wordOfLegend   = mustCompile(`[A-Za-z]{3,}`)
	legendNumber   = mustCompile(`(?<![\w.,+:−–-])\d[\d,.]*`)
	drawnNumber    = mustCompile(`\d[\d,.]*\d|\d`)
	figureCallout  = mustCompile(`Figs?\. \d+[a-z]?(?:[–,][a-z])*`)
	legendMarkup   = mustCompile(`[*^~]`)
	pageLegendHead = mustCompile(`((?:Extended Data |Supplementary )?Fig)\. (\d+) \|`)
)

// canvasSpan is a text span of a figure file. script marks a superscript or a subscript: a span that stands beside
// a span of a larger size.
type canvasSpan struct {
	pdfpage.Span
	script bool
}

func (s canvasSpan) bold() bool { return strings.Contains(s.Font, "Bold") }
func (s canvasSpan) italic() bool {
	return strings.Contains(s.Font, "Oblique") || strings.Contains(s.Font, "Italic")
}

// inkBox is the box of the letters without the room for descenders; only upright and quarter-turned text has one.
func (s canvasSpan) inkBox() (pdfpage.Rect, bool) {
	height := 0.72 * s.Size
	switch {
	case s.Direction.X > 0.99:
		return pdfpage.Rect{X0: s.Box.X0, Y0: s.Origin.Y - height, X1: s.Box.X1, Y1: s.Origin.Y}, true
	case s.Direction.X < -0.99:
		return pdfpage.Rect{X0: s.Box.X0, Y0: s.Origin.Y, X1: s.Box.X1, Y1: s.Origin.Y + height}, true
	case s.Direction.Y < -0.99:
		return pdfpage.Rect{X0: s.Origin.X - height, Y0: s.Box.Y0, X1: s.Origin.X, Y1: s.Box.Y1}, true
	case s.Direction.Y > 0.99:
		return pdfpage.Rect{X0: s.Origin.X, Y0: s.Box.Y0, X1: s.Origin.X + height, Y1: s.Box.Y1}, true
	}
	return pdfpage.Rect{}, false
}

type canvas struct {
	path  string // from the root of the project
	page  *pdfpage.Page
	spans []canvasSpan
}

func (c *canvas) rect() pdfpage.Rect { return pdfpage.Rect{X1: c.page.Width, Y1: c.page.Height} }

// lineTexts gives the text of each line, with ^ before a superscript or a subscript.
func (c *canvas) lineTexts() []string {
	var order []int
	lines := map[int]*strings.Builder{}
	for _, s := range c.spans {
		line := lines[s.Line]
		if line == nil {
			line = &strings.Builder{}
			lines[s.Line] = line
			order = append(order, s.Line)
		} else if !s.script {
			line.WriteString(" ")
		}
		if s.script {
			line.WriteString("^")
		}
		line.WriteString(s.Text)
	}
	seen := map[string]bool{}
	var out []string
	for _, index := range order {
		if text := lines[index].String(); !seen[text] {
			seen[text] = true
			out = append(out, text)
		}
	}
	return out
}

// canvasOf reads the figure file that stands beside a legend file; nil when the folder has none. A file that does
// not read gives a finding in place of the canvas.
func (p *Project) canvasOf(legend *Legend) (*canvas, []Finding) {
	path := filepath.Join(filepath.Dir(legend.Path), canvasFile)
	if _, err := os.Stat(filepath.Join(p.Root, path)); err != nil {
		return nil, nil
	}
	page, err := pdfpage.Read(filepath.Join(p.Root, path))
	if err != nil {
		return nil, []Finding{{filepath.ToSlash(path), 0, "error", "canvas-unreadable", "the figure file does not read: " + err.Error(), "", ""}}
	}
	spans := make([]canvasSpan, len(page.Spans))
	for i, s := range page.Spans {
		spans[i].Span = s
	}
	for grown := true; grown; {
		grown = false
		for i := range spans {
			if spans[i].script {
				continue
			}
			reach := spans[i].Box.Grow(2)
			for j := range spans {
				if j != i && reach.Intersects(spans[j].Box) && (spans[i].Size <= scriptShrink*spans[j].Size ||
					(spans[j].script && math.Abs(spans[i].Size-spans[j].Size) < 0.1)) {
					spans[i].script, grown = true, true
					break
				}
			}
		}
	}
	return &canvas{filepath.ToSlash(path), page, spans}, nil
}

// value gives the value and the source of a limit that is not a number; found is false when no layer defines it.
func (r *Rules) value(name string) (value any, source string, found bool) {
	entry, found := sub(r.Table, "limit")[name].(table)
	if !found {
		return nil, "", false
	}
	return entry["value"], text(entry["source"]), true
}

func colourOf(hex string) pdfpage.Colour {
	var c pdfpage.Colour
	_, err := fmt.Sscanf(strings.TrimPrefix(hex, "#"), "%02x%02x%02x", &c[0], &c[1], &c[2])
	check(err)
	return c
}

func (r *Rules) colours(name string) ([]pdfpage.Colour, string) {
	value, source, _ := r.value(name)
	var out []pdfpage.Colour
	for _, hex := range texts(value) {
		out = append(out, colourOf(hex))
	}
	return out, source
}

func near(a, b pdfpage.Colour, tolerance int) bool {
	for i := range a {
		if d := int(a[i]) - int(b[i]); d > tolerance || d < -tolerance {
			return false
		}
	}
	return true
}

func chroma(c pdfpage.Colour) int { return int(max(c[0], c[1], c[2])) - int(min(c[0], c[1], c[2])) }

// grouped is one finding for the labels that break one rule, with six of them as examples.
func grouped[S ~[]canvasSpan](path, severity, rule, message string, spans S) Finding {
	var examples []string
	for _, s := range spans {
		if !slices.Contains(examples, s.Text) {
			examples = append(examples, s.Text)
		}
	}
	more := ""
	if len(examples) > 6 {
		more = fmt.Sprintf(" (+%d more)", len(examples)-6)
	}
	return Finding{path, 0, severity, rule, fmt.Sprintf("%d labels: %s", len(spans), message), strings.Join(examples[:min(6, len(examples))], " | ") + more, ""}
}

func keep(spans []canvasSpan, wanted func(canvasSpan) bool) []canvasSpan {
	var out []canvasSpan
	for _, s := range spans {
		if wanted(s) {
			out = append(out, s)
		}
	}
	return out
}

// canvasFindings checks the text of the figure file of each legend, and gives the lines of the figures for the word
// checks that read all texts.
func (p *Project) canvasFindings(legends []*Legend) ([]Finding, []Text) {
	var found []Finding
	var read []Text
	for _, legend := range legends {
		c, unread := p.canvasOf(legend)
		found = append(found, unread...)
		if c == nil {
			continue
		}
		found = append(found, p.textFindings(c, legend)...)
		found = append(found, p.markFindings(c)...)
		found = append(found, p.pathwayFindings(c)...)
		for _, line := range c.lineTexts() {
			read = append(read, Text{c.path, 0, line})
		}
	}
	return found, read
}

func (p *Project) textFindings(c *canvas, legend *Legend) []Finding {
	rules, path, spans := p.Rules, c.path, c.spans
	settings := sub(rules.Table, "canvas")
	var out []Finding
	add := func(severity, rule, message, excerpt string) {
		out = append(out, Finding{path, 0, severity, rule, message, excerpt, ""})
	}
	group := func(severity, rule, message string, members []canvasSpan) {
		if len(members) > 0 {
			out = append(out, grouped(path, severity, rule, message, members))
		}
	}

	if width, source := rules.Limit("figure_width_mm"); c.page.Width/pointsPerMM > width+0.2 {
		add("error", "figure-width", fmt.Sprintf("%.1f mm wide, limit %s mm (%s)", c.page.Width/pointsPerMM, general(width), source), "")
	}
	if height, source := rules.Limit("figure_height_mm"); c.page.Height/pointsPerMM > height+0.2 {
		add("error", "page-height", fmt.Sprintf("%.1f mm high, limit %s mm (%s)", c.page.Height/pointsPerMM, general(height), source), "")
	}
	if len(spans) == 0 {
		add("error", "canvas-no-text", "no text layer: text is outlined or rasterised (Nature artwork guide: keep text editable)", "")
		return out
	}
	if slices.Contains(c.page.FontKinds, "Type3") {
		add("error", "font-type3", "Type 3 font (Nature artwork guide: embed fonts as TrueType 2 or 42)", "")
	}

	if value, source, set := rules.value("figure_fonts"); set {
		allowed := texts(value)
		for _, exception := range list(settings["font_exception"]) {
			if entry, _ := exception.(table); text(entry["figure"]) == legend.Name {
				allowed = append(allowed, text(entry["font"]))
			}
		}
		var order []string
		byFont := map[string][]canvasSpan{}
		for _, s := range spans {
			if !slices.ContainsFunc(allowed, func(family string) bool { return strings.HasPrefix(s.Font, family) }) {
				if byFont[s.Font] == nil {
					order = append(order, s.Font)
				}
				byFont[s.Font] = append(byFont[s.Font], s)
			}
		}
		for _, font := range order {
			group("error", "font-family", fmt.Sprintf("font %s, not %s (%s)", font, strings.Join(texts(value), " or "), source), byFont[font])
		}
	}

	titlePt, _ := rules.Limit("panel_title_pt")
	if math.IsInf(titlePt, 1) {
		titlePt = panelLetterPt
	}
	letter := func(s canvasSpan) bool { return s.bold() && lowerLetter.has([]rune(s.Text)) && s.Size >= titlePt }
	letters := keep(spans, letter)
	{
		onCanvas := map[rune]bool{}
		for _, s := range letters {
			onCanvas[[]rune(s.Text)[0]] = true
		}
		listed := func(set map[rune]bool) string {
			var sorted []string
			for r := range set {
				sorted = append(sorted, string(r))
			}
			sort.Strings(sorted)
			if len(sorted) == 0 {
				return "none"
			}
			return strings.Join(sorted, "")
		}
		if listed(onCanvas) != listed(legend.letters) {
			add("error", "panel-letters", fmt.Sprintf("canvas letters %s, legend letters %s (%s)", listed(onCanvas), listed(legend.letters), legend.Path), "")
		}
	}
	if letterPt, source := rules.Limit("letter_pt"); true {
		group("error", "letter-size", fmt.Sprintf("panel letters above %s pt (%s)", general(letterPt), source),
			keep(letters, func(s canvasSpan) bool { return s.Size > letterPt+0.05 }))
	}

	minPt, minSource := rules.Limit("text_min_pt")
	if math.IsInf(minPt, 1) {
		minPt = 0
	}
	labelPt, labelSource := rules.Limit("label_pt")
	if math.IsInf(labelPt, 1) {
		labelPt = 0
	}
	maxPt, maxSource := rules.Limit("text_max_pt")
	type sizeKey struct {
		severity string
		size     float64
	}
	bySize := map[sizeKey][]canvasSpan{}
	for _, s := range spans {
		if s.script || letter(s) {
			continue
		}
		size := math.Round(s.Size*10) / 10
		if s.Size < minPt-0.05 {
			bySize[sizeKey{"error", size}] = append(bySize[sizeKey{"error", size}], s)
		} else if (s.Size < labelPt-0.05 && !tickLabel.has([]rune(s.Text))) || s.Size > maxPt+0.15 {
			bySize[sizeKey{"warn", size}] = append(bySize[sizeKey{"warn", size}], s)
		}
	}
	keys := make([]sizeKey, 0, len(bySize))
	for key := range bySize {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].size != keys[j].size {
			return keys[i].size < keys[j].size
		}
		return keys[i].severity < keys[j].severity
	})
	for _, key := range keys {
		reason := fmt.Sprintf("above %s pt (%s)", general(maxPt), maxSource)
		if key.severity == "error" {
			reason = fmt.Sprintf("below the %s-pt minimum (%s)", general(minPt), minSource)
		} else if key.size < labelPt {
			reason = fmt.Sprintf("below %s pt and not a numeric tick label (%s)", general(labelPt), labelSource)
		}
		group(key.severity, "text-size", fmt.Sprintf("%s pt, %s", general(key.size), reason), bySize[key])
	}

	if value, source, set := rules.value("figure_ink"); set {
		ink := colourOf(text(value))
		group("error", "text-colour", fmt.Sprintf("#000000 text: the figure black is %s (%s)", text(value), source),
			keep(spans, func(s canvasSpan) bool { return !s.Patterned && s.Colour == pdfpage.Colour{} }))
		comparators := texts(settings["comparators"])
		group("warn", "text-colour", "grey text that is not a comparator label ("+source+": no grey text)", keep(spans, func(s canvasSpan) bool {
			top := max(s.Colour[0], s.Colour[1], s.Colour[2])
			return !s.Patterned && chroma(s.Colour) <= 8 && top > 0 && top < 240 && !near(s.Colour, ink, 2) &&
				!slices.ContainsFunc(comparators, func(name string) bool { return strings.Contains(s.Text, name) })
		}))
	}

	if value, source, set := rules.value("bold_label_words"); set {
		words := texts(value)
		colours, _ := rules.colours("bold_label_colours")
		group("warn", "bold-label", fmt.Sprintf("bold text that is not a %s label or a panel letter (%s)", strings.Join(words, ", "), source),
			keep(spans, func(s canvasSpan) bool {
				return s.bold() && !letter(s) && !slices.ContainsFunc(words, func(word string) bool { return strings.Contains(s.Text, word) }) &&
					!slices.ContainsFunc(colours, func(colour pdfpage.Colour) bool { return near(s.Colour, colour, 24) })
			}))
	}

	group("warn", "mz-italic", "m/z not italic", keep(spans, func(s canvasSpan) bool { return strings.Contains(s.Text, "m/z") && !s.italic() }))
	group("warn", "ms-level", "MS level without a superscript (MS¹, MS², never MS1, MS2)", keep(spans, func(s canvasSpan) bool {
		return msLevel.has([]rune(s.Text))
	}))
	page := c.rect()
	group("error", "text-clipped", "text outside the page", keep(spans, func(s canvasSpan) bool {
		box, upright := s.inkBox()
		if !upright {
			box = s.Box
		}
		return !page.Contains(box)
	}))

	plain := keep(spans, func(s canvasSpan) bool {
		_, upright := s.inkBox()
		return !s.script && len([]rune(s.Text)) > 1 && upright
	})
	for i, a := range plain {
		for _, b := range plain[i+1:] {
			if a.Line == b.Line {
				continue
			}
			first, _ := a.inkBox()
			second, _ := b.inkBox()
			if shared, smaller := first.Intersect(second).Area(), min(first.Area(), second.Area()); smaller > 0 && shared > 0.2*smaller {
				add("warn", "text-overlap", fmt.Sprintf("two labels overlap at %.0f, %.0f mm", a.Box.X0/pointsPerMM, a.Box.Y0/pointsPerMM), a.Text+" | "+b.Text)
			}
		}
	}

	if tolerance, _ := rules.Limit("axis_align_tolerance_mm"); !math.IsInf(tolerance, 1) {
		window, _ := rules.Limit("axis_align_window_mm")
		large := keep(spans, func(s canvasSpan) bool {
			return s.bold() && !s.script && len([]rune(s.Text)) == 1 && anyLetter.has([]rune(s.Text)) && s.Size >= panelLetterPt
		})
		for i, a := range large {
			for _, b := range large[i+1:] {
				if apart := math.Abs(a.Origin.Y - b.Origin.Y); apart > tolerance*pointsPerMM && apart <= window*pointsPerMM {
					add("warn", "letters-aligned", fmt.Sprintf("panel letters %s and %s are in one row but their baselines are %.1f mm apart",
						a.Text, b.Text, apart/pointsPerMM), "")
				}
			}
		}
	}

	for _, s := range letters {
		stop := page.X1
		for _, other := range letters {
			if math.Abs(other.Origin.Y-s.Origin.Y) < 1.5 && other.Box.X0 > s.Box.X0 {
				stop = min(stop, other.Box.X0)
			}
		}
		words := keep(spans, func(w canvasSpan) bool {
			return !w.bold() && math.Abs(w.Origin.Y-s.Origin.Y) < 1.5 && s.Box.X1 <= w.Box.X0 && w.Box.X0 < stop
		})
		if len(words) == 0 {
			continue
		}
		sort.SliceStable(words, func(i, j int) bool { return words[i].Box.X0 < words[j].Box.X0 })
		parts := make([]string, len(words))
		for i, w := range words {
			parts[i] = w.Text
		}
		title := strings.Join(parts, " ")
		var reasons []string
		if strings.HasSuffix(title, ".") {
			reasons = append(reasons, "ends with a full stop")
		}
		if resultNumber.has([]rune(title)) {
			reasons = append(reasons, "holds a result number")
		}
		if finiteVerb.has([]rune(title)) {
			reasons = append(reasons, "is a sentence with a finite verb")
		}
		if len(reasons) > 0 {
			add("warn", "panel-title", fmt.Sprintf("title of panel %s %s: a title is a noun phrase that names what the panel tests", s.Text,
				strings.Join(reasons, " and ")), title)
		}
	}

	endings := texts(settings["sentence_abbreviations"])
	for _, line := range c.lineTexts() {
		out = append(out, termFindings(rules, "canvas", []rune(line), path, 0, "", "")...)
		if len(strings.Fields(line)) >= 5 && strings.HasSuffix(line, ".") &&
			!slices.ContainsFunc(endings, func(ending string) bool { return strings.HasSuffix(line, ending) }) {
			add("warn", "canvas-sentence", "a sentence on the canvas: explanations go to the legend", head(line, 90))
		}
	}
	return out
}

// pages reads the published pages of the figures, each a figure with its legend below, and gives them by the label
// of the legend that they show.
func (p *Project) pages() map[string]*pdfpage.Page {
	out := map[string]*pdfpage.Page{}
	pattern := text(sub(p.Rules.Table, "canvas")["pages"])
	if pattern == "" {
		return out
	}
	files, err := doublestar.FilepathGlob(filepath.Join(p.Root, filepath.FromSlash(pattern)))
	check(err)
	for _, file := range files {
		page, err := pdfpage.Read(file)
		if err != nil {
			continue
		}
		var all strings.Builder
		for _, s := range page.Spans {
			all.WriteString(s.Text + " ")
		}
		joined := []rune(all.String())
		if m, found := firstMatch(pageLegendHead, joined); found {
			out[m.group(joined, 1)+". "+m.group(joined, 2)] = page
		}
	}
	return out
}

func firstMatch(p *pattern, source []rune) (match, bool) {
	all := p.all(source)
	if len(all) == 0 {
		return match{}, false
	}
	return all[0], true
}

func numbersOf(source string) map[string]bool {
	out := map[string]bool{}
	clean := []rune(figureCallout.replace(source, " "))
	for _, found := range legendNumber.strings(clean) {
		n := strings.ReplaceAll(strings.TrimRight(found, ".,"), ",", "")
		if len(strings.ReplaceAll(n, ".", "")) >= 2 {
			out[n] = true
		}
	}
	return out
}

// captionFindings compares each legend with its figure: the published page holds the words of the legend, and each
// number of the legend is on the canvas, in the manuscript text, in a listed source file or in the notes of the
// legend file.
func (p *Project) captionFindings(legends []*Legend) []Finding {
	settings := sub(p.Rules.Table, "canvas")
	var out []Finding
	share, shareSource := p.Rules.Limit("hero_page_missing_words")
	var pages map[string]*pdfpage.Page
	if !math.IsInf(share, 1) {
		pages = p.pages()
	}
	inText := map[string]bool{}
	sources, listed := settings["number_sources"]
	if listed {
		for _, part := range p.Parts {
			for _, b := range body(p.paragraphs(part.File)) {
				for n := range numbersOf(string(b.text)) {
					inText[n] = true
				}
			}
		}
		for _, file := range texts(sources) {
			data, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(file)))
			if err != nil {
				out = append(out, Finding{file, 0, "warn", "legend-number", "this file of [canvas] number_sources does not read: the numbers of " +
					"the legends are not checked", "", ""})
				listed = false
				break
			}
			for n := range numbersOf(string(data)) {
				inText[n] = true
			}
		}
	}
	for _, legend := range legends {
		if page := pages[legend.Label()]; page != nil {
			printed := map[string]int{}
			for _, s := range page.Spans {
				for _, word := range wordOfLegend.strings([]rune(norm.NFKC.String(s.Text))) {
					printed[strings.ToLower(word)]++
				}
			}
			var missing []string
			total, absent := 0, 0
			for _, word := range wordOfLegend.strings([]rune(legendMarkup.replace(legend.Text, " "))) {
				total++
				if word = strings.ToLower(word); printed[word] > 0 {
					printed[word]--
				} else {
					absent++
					if !slices.Contains(missing, word) {
						missing = append(missing, word)
					}
				}
			}
			if total > 0 && float64(absent)/float64(total) > share {
				out = append(out, Finding{legend.Path, legend.Line, "error", "hero-page-stale", fmt.Sprintf("%s of the legend words are not on "+
					"the published page of the figure: build the page again (%s)", percent(float64(absent)/float64(total)), shareSource),
					strings.Join(missing[:min(8, len(missing))], ", "), ""})
			}
		}
		if !listed {
			continue
		}
		c, _ := p.canvasOf(legend)
		if c == nil {
			continue
		}
		drawn := map[string]bool{}
		for _, line := range c.lineTexts() {
			for n := range numbersOf(strings.ReplaceAll(line, "^", " ")) {
				drawn[n] = true
			}
			for _, n := range drawnNumber.strings([]rune(line)) {
				drawn[strings.ReplaceAll(n, ",", "")] = true
			}
		}
		rows := lines(p.read(legend.Path))
		last := min(len(rows), legend.Line-1+strings.Count(legend.Text, "\n")+1)
		note := numbersOf(strings.Join(append(slices.Clone(rows[:legend.Line-1]), rows[last:]...), "\n"))
		title, _ := legendHead.from(legend.text, 0)
		var missing []string
		for n := range numbersOf(string(legend.text[title.end:])) {
			if !drawn[n] && !inText[n] && !note[n] {
				missing = append(missing, n)
			}
		}
		sort.Strings(missing)
		if len(missing) > 0 {
			out = append(out, Finding{legend.Path, legend.Line, "warn", "legend-number", fmt.Sprintf("%d numbers are only in the legend, not on "+
				"the canvas, in the manuscript text, in %s or in the notes of this file: give each number a source or write [X]", len(missing),
				strings.Join(texts(sources), ", ")), strings.Join(missing, ", "), ""})
		}
	}
	return out
}
