package swlint

import (
	"fmt"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/dlclark/regexp2"
)

const matchTimeout = 5 * time.Second

// failure carries an error through the checks to the public functions, which return it.
type failure struct{ err error }

func fail(format string, arguments ...any) {
	panic(failure{fmt.Errorf(format, arguments...)})
}

func check(err error) {
	if err != nil {
		panic(failure{err})
	}
}

func recovered(err *error) {
	if r := recover(); r != nil {
		f, ok := r.(failure)
		if !ok {
			panic(r)
		}
		*err = f.err
	}
}

// parallel runs work for each index on all processors and gives the results in the order of the indices.
func parallel[T any](count int, work func(int) T) []T {
	out := make([]T, count)
	var group sync.WaitGroup
	var once sync.Once
	var stopped any
	free := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i := range count {
		group.Go(func() {
			free <- struct{}{}
			defer func() {
				<-free
				if r := recover(); r != nil {
					once.Do(func() { stopped = r })
				}
			}()
			out[i] = work(i)
		})
	}
	group.Wait()
	if stopped != nil {
		panic(stopped)
	}
	return out
}

// pattern is a regular expression of the rule files. Positions are counted in characters, as the rule files expect.
type pattern struct{ re *regexp2.Regexp }

type group struct {
	start, end int
	found      bool
}

type match struct {
	start, end int
	groups     []group
}

func (m match) text(source []rune) string { return string(source[m.start:m.end]) }

func (m match) group(source []rune, number int) string {
	g := m.groups[number]
	if !g.found {
		return ""
	}
	return string(source[g.start:g.end])
}

const (
	wordClass   = `\p{L}\p{N}_`
	boundary    = `(?:(?<=[` + wordClass + `])(?![` + wordClass + `])|(?<![` + wordClass + `])(?=[` + wordClass + `]))`
	notBoundary = `(?:(?<=[` + wordClass + `])(?=[` + wordClass + `])|(?<![` + wordClass + `])(?![` + wordClass + `]))`
)

// portable writes a pattern of the rule files for the engine. The rule files count letters, all numbers (also ¹ and ½)
// and the underscore as word characters, and may give a code point with eight digits (\U0001F300); the engine has a
// different word class and reads only four digits.
func portable(expression string) string {
	source := []rune(expression)
	var out strings.Builder
	inClass := false
	for i := 0; i < len(source); i++ {
		r := source[i]
		switch {
		case r == '\\' && i+1 < len(source):
			i++
			switch next := source[i]; {
			case next == 'U' && i+8 < len(source):
				code, err := strconv.ParseInt(string(source[i+1:i+9]), 16, 32)
				if err != nil {
					out.WriteString(`\U`)
					continue
				}
				if i += 8; code <= 0xFFFF {
					fmt.Fprintf(&out, `\u%04X`, code)
				} else {
					out.WriteRune(rune(code))
				}
			case next == 'w' && inClass:
				out.WriteString(wordClass)
			case next == 'w':
				out.WriteString(`[` + wordClass + `]`)
			case next == 'W' && !inClass:
				out.WriteString(`[^` + wordClass + `]`)
			case next == 'b' && !inClass:
				out.WriteString(boundary)
			case next == 'B' && !inClass:
				out.WriteString(notBoundary)
			default:
				out.WriteRune(r)
				out.WriteRune(next)
			}
		case r == '[' && !inClass:
			inClass = true
			out.WriteRune(r)
			if i+1 < len(source) && source[i+1] == '^' {
				i++
				out.WriteRune('^')
			}
			if i+1 < len(source) && source[i+1] == ']' {
				i++
				out.WriteString(`\]`)
			}
		case r == ']' && inClass:
			inClass = false
			out.WriteRune(r)
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

func compile(expression string, options regexp2.RegexOptions) (*pattern, error) {
	re, err := regexp2.Compile(portable(expression), options)
	if err != nil {
		return nil, err
	}
	re.MatchTimeout = matchTimeout
	return &pattern{re}, nil
}

func mustCompile(expression string) *pattern {
	p, err := compile(expression, regexp2.None)
	if err != nil {
		panic(err)
	}
	return p
}

// anchored gives a pattern that matches only at the position where the search starts.
func anchored(expression string) *pattern { return mustCompile(`\G(?:` + expression + `)`) }

func whole(expression string) (*pattern, error) {
	return compile(`\A(?:`+expression+`)\z`, regexp2.None)
}

func convert(m *regexp2.Match) match {
	groups := m.Groups()
	out := match{m.Index, m.Index + m.Length, make([]group, len(groups))}
	for i, g := range groups {
		out.groups[i] = group{g.Index, g.Index + g.Length, len(g.Captures) > 0}
	}
	return out
}

func (p *pattern) from(text []rune, position int) (match, bool) {
	m, err := p.re.FindRunesMatchStartingAt(text, position)
	check(err)
	if m == nil {
		return match{}, false
	}
	return convert(m), true
}

func (p *pattern) has(text []rune) bool {
	_, found := p.from(text, 0)
	return found
}

func (p *pattern) all(text []rune) []match {
	var out []match
	m, err := p.re.FindRunesMatch(text)
	for check(err); m != nil; check(err) {
		out = append(out, convert(m))
		m, err = p.re.FindNextMatch(m)
	}
	return out
}

func (p *pattern) strings(text []rune) []string {
	found := p.all(text)
	out := make([]string, len(found))
	for i, m := range found {
		out[i] = m.text(text)
	}
	return out
}

func (p *pattern) replace(text, with string) string {
	out, err := p.re.Replace(text, with, -1, -1)
	check(err)
	return out
}

// blank puts spaces in the place of each match and keeps the line breaks, so that positions and lines stay.
func blank(p *pattern, text []rune) []rune {
	out := append([]rune(nil), text...)
	for _, m := range p.all(text) {
		for i := m.start; i < m.end; i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	return out
}

func squeeze(text string) string { return strings.Join(strings.Fields(text), " ") }

func excerpt(text []rune, start, end, pad int) string {
	return squeeze(string(text[max(0, start-pad):min(len(text), end+pad)]))
}

// lineAt gives the file line of a position; 0 when the text has no line.
func lineAt(first int, text []rune, position int) int {
	if first == 0 {
		return 0
	}
	for _, r := range text[:position] {
		if r == '\n' {
			first++
		}
	}
	return first
}

func head(text string, count int) string {
	r := []rune(text)
	return string(r[:min(count, len(r))])
}

func tail(text string, count int) string {
	r := []rune(text)
	return string(r[max(0, len(r)-count):])
}

func indexOf(text []rune, part string, from int) int {
	at := strings.Index(string(text[min(from, len(text)):]), part)
	if at < 0 {
		return -1
	}
	return from + len([]rune(string(text[from:])[:at]))
}

// newlines reads a text as the rule files expect it: each line end is one line feed.
func newlines(data []byte) string {
	return strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
}

func lowercase(word string) bool {
	cased := false
	for _, r := range word {
		if unicode.IsUpper(r) || unicode.IsTitle(r) {
			return false
		}
		cased = cased || unicode.IsLower(r)
	}
	return cased
}

func general(value float64) string {
	if math.IsInf(value, 0) {
		return "inf"
	}
	return strconv.FormatFloat(value, 'g', 6, 64)
}

func percent(share float64) string { return fmt.Sprintf("%.0f%%", share*100) }

func thousands(digits string) string {
	var out strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(r)
	}
	return out.String()
}

func plural(count int) string {
	if count == 1 {
		return ""
	}
	return "s"
}

func isSpace(r rune) bool { return unicode.IsSpace(r) }

// lines divides a text at its line ends and gives no empty last line.
func lines(source string) []string {
	rows := strings.Split(strings.NewReplacer("\v", "\n", "\f", "\n", "\x1c", "\n", "\x1d", "\n", "\x1e", "\n", "\u0085", "\n",
		" ", "\n", " ", "\n").Replace(source), "\n")
	if len(rows) > 0 && rows[len(rows)-1] == "" {
		rows = rows[:len(rows)-1]
	}
	return rows
}
