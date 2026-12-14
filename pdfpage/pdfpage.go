// Package pdfpage reads the first page of a PDF figure: its text spans with font, size, colour and place, its drawn
// paths with stroke and fill, and its bitmaps. Lengths are in points and the origin is the top-left corner of the page.
package pdfpage

import (
	"fmt"
	"math"
	"strings"

	"github.com/ledongthuc/pdf"
)

// Point is a place on the page.
type Point struct{ X, Y float64 }

// Rect is a box on the page; Y0 is its top.
type Rect struct{ X0, Y0, X1, Y1 float64 }

func (r Rect) Width() float64  { return r.X1 - r.X0 }
func (r Rect) Height() float64 { return r.Y1 - r.Y0 }
func (r Rect) Area() float64   { return max(0, r.Width()) * max(0, r.Height()) }

// Grow moves each side outward by d.
func (r Rect) Grow(d float64) Rect { return Rect{r.X0 - d, r.Y0 - d, r.X1 + d, r.Y1 + d} }

// Intersects says whether two boxes share an area.
func (r Rect) Intersects(o Rect) bool { return r.Intersect(o).Area() > 0 }

// Intersect gives the area that two boxes share.
func (r Rect) Intersect(o Rect) Rect {
	return Rect{max(r.X0, o.X0), max(r.Y0, o.Y0), min(r.X1, o.X1), min(r.Y1, o.Y1)}
}

// Contains says whether o lies in r.
func (r Rect) Contains(o Rect) bool {
	return o.X0 >= r.X0 && o.Y0 >= r.Y0 && o.X1 <= r.X1 && o.Y1 <= r.Y1
}

// Holds says whether p lies in r.
func (r Rect) Holds(p Point) bool { return p.X >= r.X0 && p.X <= r.X1 && p.Y >= r.Y0 && p.Y <= r.Y1 }

func (r *Rect) add(p Point) {
	r.X0, r.Y0, r.X1, r.Y1 = min(r.X0, p.X), min(r.Y0, p.Y), max(r.X1, p.X), max(r.Y1, p.Y)
}

// Colour is a colour in red, green and blue, each from 0 to 255.
type Colour [3]uint8

// Hex writes the colour as #rrggbb.
func (c Colour) Hex() string { return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2]) }

// Span is a run of text in one font, size and colour on one line.
type Span struct {
	Text      string
	Font      string // the name without the prefix of a subset
	Size      float64
	Colour    Colour
	Patterned bool // the paint is a pattern or a colour that the reader does not resolve; Colour is then not set
	Box       Rect
	Origin    Point // the start of the baseline
	Direction Point // of the baseline; (1, 0) reads from left to right, (0, -1) from bottom to top
	Line      int
}

// Segment is a part of a path: a line ('l', 2 points), a curve ('c', 4 points) or a rectangle ('r', 2 corners).
type Segment struct {
	Kind   byte
	Points []Point
}

// Path is one painted path. Stroke and Fill are nil when the path has none or when its paint is not a plain colour.
// The line that closes a closed path is not a segment.
type Path struct {
	Stroke, Fill               *Colour
	Width                      float64
	StrokeOpacity, FillOpacity float64
	Dashed, Closed             bool
	Segments                   []Segment
	Box                        Rect
}

// Image is a bitmap as the page shows it.
type Image struct {
	Width, Height int // pixels
	Box           Rect
}

// Page is the first page of a PDF file.
type Page struct {
	Width, Height float64
	FontKinds     []string // Type0, TrueType, Type1, Type3
	Spans         []Span
	Paths         []Path
	Images        []Image
}

var ligatures = strings.NewReplacer("ﬀ", "ff", "ﬁ", "fi", "ﬂ", "fl", "ﬃ", "ffi", "ﬄ", "ffl")

// The limits bound the work on a file that is built to loop: forms that draw themselves, a font with a width for
// each code many times, a page tree that is a circle.
const (
	maxForms  = 2000000
	maxWidths = 1 << 18
	maxLevels = 64
)

type matrix [6]float64

var identity = matrix{1, 0, 0, 1, 0, 0}

func (m matrix) mul(n matrix) matrix {
	return matrix{m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3], m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5]}
}

func (m matrix) at(x, y float64) Point { return Point{x*m[0] + y*m[2] + m[4], x*m[1] + y*m[3] + m[5]} }

func (m matrix) scale() float64 { return math.Sqrt(math.Abs(m[0]*m[3] - m[1]*m[2])) }

type font struct {
	name, kind      string
	wide            bool
	encoding        pdf.TextEncoding
	widths          map[int]float64
	width           float64
	ascent, descent float64
}

type paint struct {
	colour *Colour
	space  string
}

type state struct {
	ctm                        matrix
	fill, stroke               paint
	fillOpacity, strokeOpacity float64
	lineWidth                  float64
	dashed                     bool
	font                       *font
	size, charSpace, wordSpace float64
	stretch, leading, rise     float64
}

type glyph struct {
	text       string
	start, end Point // of the advance, in PDF space
	size       float64
	font       *font
	colour     Colour
	patterned  bool
	direction  Point
}

type reader struct {
	fonts  map[string]*font
	kinds  map[string]bool
	glyphs []glyph
	paths  []Path
	images []Image
	flip   func(Point) Point
	depth  int
	forms  int
}

func number(v pdf.Value) float64 { return v.Float64() }

func plain(components []float64) *Colour {
	level := func(v float64) uint8 { return uint8(math.Round(255 * max(0, min(1, v)))) }
	switch len(components) {
	case 1:
		return &Colour{level(components[0]), level(components[0]), level(components[0])}
	case 3:
		return &Colour{level(components[0]), level(components[1]), level(components[2])}
	case 4:
		black := 1 - components[3]
		return &Colour{level((1 - components[0]) * black), level((1 - components[1]) * black), level((1 - components[2]) * black)}
	}
	return nil
}

func matrixOf(v pdf.Value) (matrix, bool) {
	if v.Len() != 6 {
		return identity, false
	}
	var m matrix
	for i := range m {
		m[i] = number(v.Index(i))
	}
	return m, true
}

func (r *reader) fontOf(resources pdf.Value, name string) *font {
	v := resources.Key("Font").Key(name)
	key := v.String()
	if f := r.fonts[key]; f != nil {
		return f
	}
	described := pdf.Font{V: v}
	f := &font{name: v.Key("BaseFont").Name(), kind: v.Key("Subtype").Name(), encoding: described.Encoder(), widths: map[int]float64{},
		width: 1000, ascent: 0.8, descent: -0.2}
	if len(f.name) > 7 && f.name[6] == '+' {
		f.name = f.name[7:]
	}
	r.kinds[f.kind] = true
	descriptor := v.Key("FontDescriptor")
	if f.kind == "Type0" {
		f.wide = true
		descendant := v.Key("DescendantFonts").Index(0)
		descriptor = descendant.Key("FontDescriptor")
		if width := descendant.Key("DW"); width.Kind() != pdf.Null {
			f.width = number(width)
		}
		listed := descendant.Key("W")
		for i := 0; i+1 < listed.Len() && len(f.widths) < maxWidths; {
			first := int(listed.Index(i).Int64())
			if next := listed.Index(i + 1); next.Kind() == pdf.Array {
				for k := 0; k < next.Len(); k++ {
					f.widths[first+k] = number(next.Index(k))
				}
				i += 2
			} else {
				for code := first; code <= int(next.Int64()) && code-first < 1<<16 && len(f.widths) < maxWidths; code++ {
					f.widths[code] = number(listed.Index(i + 2))
				}
				i += 3
			}
		}
	} else {
		first := int(v.Key("FirstChar").Int64())
		listed := v.Key("Widths")
		for k := 0; k < listed.Len(); k++ {
			f.widths[first+k] = number(listed.Index(k))
		}
		f.width = number(descriptor.Key("MissingWidth"))
	}
	if ascent := number(descriptor.Key("Ascent")); ascent != 0 {
		f.ascent = ascent / 1000
	}
	if descent := number(descriptor.Key("Descent")); descent != 0 {
		f.descent = descent / 1000
	}
	r.fonts[key] = f
	return f
}

func components(space pdf.Value) string {
	if space.Kind() == pdf.Name {
		return space.Name()
	}
	if space.Kind() == pdf.Array {
		return space.Index(0).Name()
	}
	return ""
}

func (r *reader) run(content, resources pdf.Value, g state) {
	var saved []state
	var text, textLine matrix
	var segments []Segment
	var start, at Point
	var clip, closed bool
	box := func() Rect {
		out := Rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		for _, s := range segments {
			for _, p := range s.Points {
				out.add(p)
			}
		}
		return out
	}
	painted := func(stroke, fill bool) {
		if len(segments) > 0 && !clip {
			p := Path{Width: g.lineWidth * g.ctm.scale(), StrokeOpacity: g.strokeOpacity, FillOpacity: g.fillOpacity, Dashed: g.dashed,
				Closed: closed, Segments: segments, Box: box()}
			if stroke {
				p.Stroke = g.stroke.colour
			}
			if fill {
				p.Fill = g.fill.colour
			}
			if (stroke && g.stroke.space != "Pattern") || (fill && g.fill.space != "Pattern") {
				r.paths = append(r.paths, p)
			}
		}
		segments, clip, closed = nil, false, false
	}
	place := func(x, y float64) Point { return r.flip(g.ctm.at(x, y)) }
	show := func(raw string) {
		if g.font == nil {
			return
		}
		step := 1
		if g.font.wide {
			step = 2
		}
		for i := 0; i+step <= len(raw); i += step {
			code := int(raw[i])
			if step == 2 {
				code = code<<8 | int(raw[i+1])
			}
			width, listed := g.font.widths[code]
			if !listed {
				width = g.font.width
			}
			advance := (width/1000*g.size + g.charSpace) * g.stretch
			if step == 1 && code == 32 {
				advance += g.wordSpace * g.stretch
			}
			full := matrix{1, 0, 0, 1, 0, g.rise}.mul(text).mul(g.ctm)
			length := math.Hypot(full[0], full[1])
			colour := Colour{}
			if g.fill.colour != nil {
				colour = *g.fill.colour
			}
			if length > 0 {
				r.glyphs = append(r.glyphs, glyph{ligatures.Replace(g.font.encoding.Decode(raw[i : i+step])), full.at(0, 0), full.at(advance, 0),
					g.size * math.Hypot(full[2], full[3]), g.font, colour, g.fill.colour == nil, Point{full[0] / length, full[1] / length}})
			}
			text = matrix{1, 0, 0, 1, advance, 0}.mul(text)
		}
	}
	pdf.Interpret(content, func(stack *pdf.Stack, op string) {
		args := make([]pdf.Value, stack.Len())
		for i := len(args) - 1; i >= 0; i-- {
			args[i] = stack.Pop()
		}
		var floats []float64
		for _, a := range args {
			if a.Kind() == pdf.Integer || a.Kind() == pdf.Real {
				floats = append(floats, number(a))
			}
		}
		last := func() pdf.Value {
			if len(args) == 0 {
				return pdf.Value{}
			}
			return args[len(args)-1]
		}
		switch op {
		case "q":
			saved = append(saved, g)
		case "Q":
			if len(saved) > 0 {
				g, saved = saved[len(saved)-1], saved[:len(saved)-1]
			}
		case "cm":
			if len(floats) == 6 {
				g.ctm = matrix(floats).mul(g.ctm)
			}
		case "w":
			if len(floats) == 1 {
				g.lineWidth = floats[0]
			}
		case "d":
			g.dashed = len(args) == 2 && args[0].Len() > 0
		case "gs":
			set := resources.Key("ExtGState").Key(last().Name())
			if v := set.Key("CA"); v.Kind() != pdf.Null {
				g.strokeOpacity = number(v)
			}
			if v := set.Key("ca"); v.Kind() != pdf.Null {
				g.fillOpacity = number(v)
			}
			if v := set.Key("LW"); v.Kind() != pdf.Null {
				g.lineWidth = number(v)
			}
			if v := set.Key("D"); v.Kind() == pdf.Array {
				g.dashed = v.Index(0).Len() > 0
			}
		case "cs", "CS":
			name := last().Name()
			if listed := resources.Key("ColorSpace").Key(name); listed.Kind() != pdf.Null {
				name = components(listed)
			}
			black := paint{&Colour{}, name}
			if name == "Pattern" {
				black.colour = nil
			}
			if op == "cs" {
				g.fill = black
			} else {
				g.stroke = black
			}
		case "g", "rg", "k":
			g.fill = paint{plain(floats), "Device"}
		case "G", "RG", "K":
			g.stroke = paint{plain(floats), "Device"}
		case "sc", "scn":
			g.fill.colour = nil
			if g.fill.space != "Pattern" && g.fill.space != "Separation" && g.fill.space != "Indexed" && g.fill.space != "DeviceN" {
				g.fill.colour = plain(floats)
			}
		case "SC", "SCN":
			g.stroke.colour = nil
			if g.stroke.space != "Pattern" && g.stroke.space != "Separation" && g.stroke.space != "Indexed" && g.stroke.space != "DeviceN" {
				g.stroke.colour = plain(floats)
			}
		case "m":
			if len(floats) == 2 {
				start = place(floats[0], floats[1])
				at = start
			}
		case "l":
			if len(floats) == 2 {
				if to := place(floats[0], floats[1]); math.Hypot(to.X-at.X, to.Y-at.Y) > 1e-4 {
					segments = append(segments, Segment{'l', []Point{at, to}})
					at = to
				}
			}
		case "c", "v", "y":
			if (op == "c" && len(floats) == 6) || (op != "c" && len(floats) == 4) {
				var one, two Point
				to := place(floats[len(floats)-2], floats[len(floats)-1])
				switch op {
				case "c":
					one, two = place(floats[0], floats[1]), place(floats[2], floats[3])
				case "v":
					one, two = at, place(floats[0], floats[1])
				case "y":
					one, two = place(floats[0], floats[1]), to
				}
				segments = append(segments, Segment{'c', []Point{at, one, two, to}})
				at = to
			}
		case "h":
			at, closed = start, true
		case "re":
			if len(floats) == 4 {
				x, y, w, h := floats[0], floats[1], floats[2], floats[3]
				corners := []Point{place(x, y), place(x+w, y), place(x+w, y+h), place(x, y+h)}
				if corners[0].X == corners[3].X || corners[0].Y == corners[3].Y {
					both := Rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
					for _, p := range corners {
						both.add(p)
					}
					segments = append(segments, Segment{'r', []Point{{both.X0, both.Y0}, {both.X1, both.Y1}}})
				} else {
					for i := range corners {
						segments = append(segments, Segment{'l', []Point{corners[i], corners[(i+1)%4]}})
					}
				}
				start, at, closed = corners[0], corners[0], true
			}
		case "W", "W*":
			clip = true
		case "n":
			painted(false, false)
		case "S":
			painted(true, false)
		case "s":
			closed = true
			painted(true, false)
		case "f", "F", "f*":
			painted(false, true)
		case "B", "B*":
			painted(true, true)
		case "b", "b*":
			closed = true
			painted(true, true)
		case "BT":
			text, textLine = identity, identity
		case "Tf":
			if len(args) == 2 {
				g.font, g.size = r.fontOf(resources, args[0].Name()), number(args[1])
			}
		case "Tc":
			g.charSpace = number(last())
		case "Tw":
			g.wordSpace = number(last())
		case "Tz":
			g.stretch = number(last()) / 100
		case "TL":
			g.leading = number(last())
		case "Ts":
			g.rise = number(last())
		case "Td", "TD":
			if len(floats) == 2 {
				if op == "TD" {
					g.leading = -floats[1]
				}
				textLine = matrix{1, 0, 0, 1, floats[0], floats[1]}.mul(textLine)
				text = textLine
			}
		case "Tm":
			if len(floats) == 6 {
				text, textLine = matrix(floats), matrix(floats)
			}
		case "T*":
			textLine = matrix{1, 0, 0, 1, 0, -g.leading}.mul(textLine)
			text = textLine
		case "Tj":
			show(last().RawString())
		case "'", "\"":
			if op == "\"" && len(floats) == 2 {
				g.wordSpace, g.charSpace = floats[0], floats[1]
			}
			textLine = matrix{1, 0, 0, 1, 0, -g.leading}.mul(textLine)
			text = textLine
			show(last().RawString())
		case "TJ":
			parts := last()
			for i := 0; i < parts.Len(); i++ {
				if part := parts.Index(i); part.Kind() == pdf.String {
					show(part.RawString())
				} else {
					text = matrix{1, 0, 0, 1, -number(part) / 1000 * g.size * g.stretch, 0}.mul(text)
				}
			}
		case "Do":
			object := resources.Key("XObject").Key(last().Name())
			switch object.Key("Subtype").Name() {
			case "Image":
				shown := Rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
				for _, corner := range [][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}} {
					shown.add(place(corner[0], corner[1]))
				}
				r.images = append(r.images, Image{int(object.Key("Width").Int64()), int(object.Key("Height").Int64()), shown})
			case "Form":
				if r.forms++; r.depth >= 32 || r.forms > maxForms {
					return
				}
				inner := g
				if m, given := matrixOf(object.Key("Matrix")); given {
					inner.ctm = m.mul(g.ctm)
				}
				own := object.Key("Resources")
				if own.Kind() != pdf.Dict {
					own = resources
				}
				r.depth++
				r.run(object, own, inner)
				r.depth--
			}
		}
	})
}

// spans joins the glyphs into lines and spans, as a reader of the page sees them: a glyph goes on with the line of the
// glyph before it when it stands on the same baseline and less than 0.8 of the text size after it.
func (r *reader) spans() []Span {
	var out []Span
	line := -1
	var before, first *glyph
	for i := range r.glyphs {
		c := &r.glyphs[i]
		joined, gap := false, false
		if before != nil && math.Abs(c.direction.X-before.direction.X) < 0.01 && math.Abs(c.direction.Y-before.direction.Y) < 0.01 {
			dx, dy := c.start.X-before.end.X, c.start.Y-before.end.Y
			along, across := dx*before.direction.X+dy*before.direction.Y, math.Abs(dy*before.direction.X-dx*before.direction.Y)
			size := max(c.size, before.size)
			joined = across < 0.45*size && along > -0.5*size && along < 0.8*size
			gap = joined && along > 0.15*size
		}
		if !joined {
			line++
		}
		up := Point{-c.direction.Y, c.direction.X}
		corners := Rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		for _, end := range []Point{c.start, c.end} {
			for _, height := range []float64{c.font.descent * c.size, c.font.ascent * c.size} {
				corners.add(r.flip(Point{end.X + up.X*height, end.Y + up.Y*height}))
			}
		}
		if n := len(out) - 1; joined && first.font == c.font && math.Abs(out[n].Size-c.size) < 0.01 && out[n].Colour == c.colour &&
			out[n].Patterned == c.patterned {
			if gap && !strings.HasSuffix(out[n].Text, " ") && c.text != " " {
				out[n].Text += " "
			}
			out[n].Text += c.text
			out[n].Box.add(Point{corners.X0, corners.Y0})
			out[n].Box.add(Point{corners.X1, corners.Y1})
		} else {
			out = append(out, Span{c.text, c.font.name, c.size, c.colour, c.patterned, corners, r.flip(c.start),
				Point{c.direction.X, -c.direction.Y}, line})
			first = c
		}
		before = c
	}
	kept := out[:0]
	for _, s := range out {
		if s.Text = strings.TrimSpace(s.Text); s.Text != "" {
			kept = append(kept, s)
		}
	}
	return kept
}

// Read reads the first page of a PDF file.
func Read(path string) (page *Page, err error) {
	defer func() {
		if r := recover(); r != nil {
			page, err = nil, fmt.Errorf("%s: %v", path, r)
		}
	}()
	file, document, err := pdf.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer file.Close()
	first := document.Page(1)
	inherited := func(key string) pdf.Value {
		for v, level := first.V, 0; v.Kind() == pdf.Dict && level < maxLevels; v, level = v.Key("Parent"), level+1 {
			if found := v.Key(key); found.Kind() != pdf.Null {
				return found
			}
		}
		return pdf.Value{}
	}
	media := inherited("MediaBox")
	if crop := inherited("CropBox"); crop.Len() == 4 {
		media = crop
	}
	if media.Len() != 4 {
		return nil, fmt.Errorf("%s: the first page has no size", path)
	}
	left, bottom, right, top := number(media.Index(0)), number(media.Index(1)), number(media.Index(2)), number(media.Index(3))
	r := &reader{fonts: map[string]*font{}, kinds: map[string]bool{}, flip: func(p Point) Point { return Point{p.X - left, top - p.Y} }}
	r.run(first.V.Key("Contents"), inherited("Resources"), state{ctm: identity, fill: paint{&Colour{}, "Device"}, stroke: paint{&Colour{}, "Device"},
		fillOpacity: 1, strokeOpacity: 1, lineWidth: 1, stretch: 1})
	page = &Page{Width: right - left, Height: top - bottom, Spans: r.spans(), Paths: r.paths, Images: r.images}
	for kind := range r.kinds {
		page.FontKinds = append(page.FontKinds, kind)
	}
	return page, nil
}
