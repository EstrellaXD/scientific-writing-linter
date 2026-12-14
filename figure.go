package swlint

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/EstrellaXD/scientific-writing-linter/pdfpage"
)

const axisMinMM = 10

var (
	msLevel            = mustCompile(`\bMS[1-3]\b`)
	anyLetter          = mustCompile(`\A[A-Za-z]\z`)
	organelle          = mustCompile(`(?i)\b(mitochondri\w*|matrix|peroxisom\w*|nucleus|endoplasmic\s+reticulum|lysosom\w*|golgi|chloroplast)\b`)
	outsideCompartment = mustCompile(`(?i)\b(cytosol\w*|cytoplasm\w*|extracellular|serum|plasma|intermembrane)\b`)
	transportLabel     = mustCompile(`(?i)\b(SLC\d+\w*|CACT|MPC\d?|MCT\d?|ANT\d?|CIC|OGC|AGC\d?|GLUT\d?|LAT\d?|SNAT\d?|VDAC\d?|TOM\d*|TIM\d*|PEX\d*|` +
		`ABC[A-G]\d+|transporters?|carriers?|shuttles?|diffusion|channels?|pumps?|porins?|exchangers?|symporters?|antiporters?|import|export)\b`)
	membraneLabel  = mustCompile(`(?i)\b(mitochondri\w*|matrix|peroxisom\w*|nucleus|cytosol\w*|cytoplasm\w*|membrane|IMM|OMM|envelope|bilayer|intermembrane)\b`)
	acylCoA        = mustCompile(`(?i)\b[A-Za-z0-9-]+-CoA\b`)
	innerOrganelle = mustCompile(`(?i)mitochondri|matrix|peroxisom`)
)

// frame is the L of one axes: the corner where the x axis and the y axis meet, and their far ends.
type frame struct{ x0, y0, x1, y1 float64 }

// frames finds the axes: a dark horizontal stroke and a dark vertical stroke, each one line, that meet at their
// lower-left ends.
func frames(stroked []pdfpage.Path) []frame {
	type line struct{ a, b, at float64 }
	var horizontal, vertical []line
	for _, d := range stroked {
		if len(d.Segments) != 1 || d.Segments[0].Kind != 'l' || int(d.Stroke[0])+int(d.Stroke[1])+int(d.Stroke[2]) > 306 {
			continue
		}
		a, b := d.Segments[0].Points[0], d.Segments[0].Points[1]
		switch {
		case math.Abs(a.Y-b.Y) < 0.05 && math.Abs(a.X-b.X) >= axisMinMM*pointsPerMM:
			horizontal = append(horizontal, line{min(a.X, b.X), max(a.X, b.X), a.Y})
		case math.Abs(a.X-b.X) < 0.05 && math.Abs(a.Y-b.Y) >= axisMinMM*pointsPerMM:
			vertical = append(vertical, line{min(a.Y, b.Y), max(a.Y, b.Y), a.X})
		}
	}
	var out []frame
	for _, h := range horizontal {
		for _, v := range vertical {
			if math.Abs(h.a-v.at) < 0.5 && math.Abs(h.at-v.b) < 0.5 {
				out = append(out, frame{h.a, h.at, h.b, v.a})
			}
		}
	}
	return out
}

func overlapShare(a0, a1, b0, b1 float64) float64 {
	return (min(a1, b1) - max(a0, b0)) / min(a1-a0, b1-b0)
}

// isTint says whether a colour is base, or base mixed with white: a translucent mark that a program made opaque.
func isTint(colour, base pdfpage.Colour, reach float64) bool {
	share := math.Inf(-1)
	for i := range base {
		if base[i] < 255 {
			share = max(share, (255-float64(colour[i]))/(255-float64(base[i])))
		}
	}
	if math.IsInf(share, -1) {
		return float64(min(colour[0], colour[1], colour[2])) >= 255-reach
	}
	if share > 1+reach/255 {
		return false
	}
	for i := range base {
		if math.Abs(255-share*(255-float64(base[i]))-float64(colour[i])) > reach {
			return false
		}
	}
	return true
}

// markFindings checks the drawn marks of a figure file: the stroke widths, the colours, the alignment of the axes
// and the bitmaps.
func (p *Project) markFindings(c *canvas) []Finding {
	rules, path := p.Rules, c.path
	var out []Finding
	add := func(severity, rule, message, excerpt string) {
		out = append(out, Finding{path, 0, severity, rule, message, excerpt, ""})
	}
	var stroked []pdfpage.Path
	for _, d := range c.page.Paths {
		if d.Stroke != nil && d.StrokeOpacity != 0 {
			stroked = append(stroked, d)
		}
	}

	if minStroke, source := rules.Limit("stroke_min_pt"); !math.IsInf(minStroke, 1) {
		thin := map[float64]int{}
		total := 0
		for _, d := range stroked {
			if d.Width < minStroke-0.005 {
				thin[math.Round(d.Width*100)/100]++
				total++
			}
		}
		if total > 0 {
			widths := make([]float64, 0, len(thin))
			for width := range thin {
				widths = append(widths, width)
			}
			sort.Float64s(widths)
			listed := make([]string, len(widths))
			for i, width := range widths {
				listed[i] = fmt.Sprintf("%s pt ×%d", general(width), thin[width])
			}
			add("error", "stroke-min", fmt.Sprintf("%d strokes thinner than %s pt (%s)", total, general(minStroke), source), strings.Join(listed, ", "))
		}
	}

	colours := map[pdfpage.Colour]int{}
	var order []pdfpage.Colour
	for _, d := range c.page.Paths {
		for _, colour := range []*pdfpage.Colour{d.Stroke, d.Fill} {
			if colour != nil {
				if colours[*colour] == 0 {
					order = append(order, *colour)
				}
				colours[*colour]++
			}
		}
	}
	if value, source, set := rules.value("figure_ink"); set && colours[pdfpage.Colour{}] > 0 {
		add("warn", "stroke-black", fmt.Sprintf("%d marks in #000000: the figure black is %s (%s)", colours[pdfpage.Colour{}], text(value), source), "")
	}
	if palette, source := rules.colours("figure_palette"); len(palette) > 0 {
		reach, _ := rules.Limit("figure_palette_tolerance")
		if math.IsInf(reach, 1) {
			reach = 0
		}
		var off []pdfpage.Colour
		total := 0
		for _, colour := range order {
			if chroma(colour) > 10 && !slices.ContainsFunc(palette, func(base pdfpage.Colour) bool { return isTint(colour, base, reach) }) {
				off = append(off, colour)
				total += colours[colour]
			}
		}
		if len(off) > 0 {
			sort.SliceStable(off, func(i, j int) bool { return colours[off[i]] > colours[off[j]] })
			listed := make([]string, 0, 8)
			for _, colour := range off[:min(8, len(off))] {
				listed = append(listed, fmt.Sprintf("%s ×%d", colour.Hex(), colours[colour]))
			}
			more := ""
			if len(off) > 8 {
				more = fmt.Sprintf(" (+%d more)", len(off)-8)
			}
			add("warn", "off-palette", fmt.Sprintf("%d marks in %d colours that are not a palette colour, a tint of one or a grey (%s)", total,
				len(off), source), strings.Join(listed, ", ")+more)
		}
	}

	if tolerance, _ := rules.Limit("axis_align_tolerance_mm"); !math.IsInf(tolerance, 1) {
		window, _ := rules.Limit("axis_align_window_mm")
		tolerance, window = tolerance*pointsPerMM, window*pointsPerMM
		axes := frames(stroked)
		for i, a := range axes {
			for _, b := range axes[i+1:] {
				sameRow := overlapShare(a.y1, a.y0, b.y1, b.y0) >= 0.5 && overlapShare(a.x0, a.x1, b.x0, b.x1) <= 0
				sameColumn := overlapShare(a.x0, a.x1, b.x0, b.x1) >= 0.5 && overlapShare(a.y1, a.y0, b.y1, b.y0) <= 0
				if apart := math.Abs(a.y0 - b.y0); sameRow && apart > tolerance && apart <= window {
					add("warn", "axis-aligned", fmt.Sprintf("x axes of one row are %.2f mm apart: the axes that start at x = %.0f mm and x = %.0f mm",
						apart/pointsPerMM, a.x0/pointsPerMM, b.x0/pointsPerMM), "")
				}
				if apart := math.Abs(a.x0 - b.x0); sameColumn && apart > tolerance && apart <= window {
					add("warn", "axis-aligned", fmt.Sprintf("y axes of one column are %.2f mm apart: the axes that end at y = %.0f mm and y = %.0f mm "+
						"from the top", apart/pointsPerMM, a.y0/pointsPerMM, b.y0/pointsPerMM), "")
				}
			}
		}
	}

	if minPixels, _ := rules.Limit("raster_min_px"); !math.IsInf(minPixels, 1) {
		minDPI, dpiSource := rules.Limit("raster_dpi")
		type size struct{ width, height int }
		var sizes []size
		lowest := map[size]float64{}
		count := map[size]int{}
		for _, image := range c.page.Images {
			if float64(min(image.Width, image.Height)) < minPixels || image.Box.Area() == 0 {
				continue
			}
			key := size{image.Width, image.Height}
			dpi := float64(image.Width) / (image.Box.Width() / 72)
			if count[key] == 0 {
				sizes = append(sizes, key)
				lowest[key] = dpi
			}
			count[key]++
			lowest[key] = min(lowest[key], dpi)
		}
		if len(sizes) > 0 {
			var listed, low []string
			total := 0
			for _, key := range sizes {
				total += count[key]
				listed = append(listed, fmt.Sprintf("%d × %d px ×%d at %.0f dpi", key.width, key.height, count[key], lowest[key]))
				if !math.IsInf(minDPI, 1) && lowest[key] < minDPI-1 {
					low = append(low, fmt.Sprintf("%d × %d px at %.0f dpi", key.width, key.height, lowest[key]))
				}
			}
			add("warn", "raster-image", fmt.Sprintf("%d embedded bitmaps: only a data matrix or a photograph is a bitmap; a panel stays vector "+
				"(Nature final-submission guide: do not rasterize line art or text)", total), strings.Join(listed, ", "))
			if len(low) > 0 {
				add("error", "raster-dpi", fmt.Sprintf("%d bitmaps below %s dpi (%s)", len(low), general(minDPI), dpiSource), strings.Join(low, ", "))
			}
		}
	}
	return out
}

// pathwayFindings checks a drawing of a pathway in more than one compartment: each arrow that crosses a membrane
// names its transporter, and an enzyme does not stand on a membrane.
func (p *Project) pathwayFindings(c *canvas) []Finding {
	if enabled, _ := sub(p.Rules.Table, "canvas")["pathway"].(bool); !enabled {
		return nil
	}
	path, spans, drawings := c.path, c.spans, c.page.Paths
	var out []Finding
	add := func(rule, message, excerpt string) {
		out = append(out, Finding{path, 0, "warn", rule, message, excerpt, ""})
	}
	var all []string
	for _, s := range spans {
		all = append(all, s.Text)
	}
	full := []rune(strings.Join(all, " "))
	if !organelle.has(full) || !outsideCompartment.has(full) {
		return nil
	}
	type compartment struct {
		box   pdfpage.Rect
		label string
	}
	pageArea := c.rect().Area()
	var candidates []compartment
	for _, d := range drawings {
		if d.Box.Width() < 25*pointsPerMM || d.Box.Height() < 15*pointsPerMM || d.Box.Area() > 0.85*pageArea {
			continue
		}
		stroke := d.Stroke != nil && d.StrokeOpacity != 0
		tint := d.Fill != nil && d.FillOpacity != 0 && min(d.Fill[0], d.Fill[1], d.Fill[2]) < 252
		if !(stroke || tint) || (d.Fill == nil && !d.Closed && len(d.Segments) < 4) {
			continue
		}
		for _, s := range spans {
			centre := pdfpage.Point{X: (s.Box.X0 + s.Box.X1) / 2, Y: (s.Box.Y0 + s.Box.Y1) / 2}
			if d.Box.Holds(centre) && organelle.has([]rune(s.Text)) {
				candidates = append(candidates, compartment{d.Box, s.Text})
				break
			}
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].box.Area() > candidates[j].box.Area() })
	var compartments []compartment
	for _, candidate := range candidates {
		if slices.ContainsFunc(candidates, func(other compartment) bool {
			return candidate.box.Contains(other.box) && (other.box.Width() < 0.85*candidate.box.Width() || other.box.Height() < 0.85*candidate.box.Height())
		}) {
			continue
		}
		if !slices.ContainsFunc(compartments, func(outer compartment) bool { return outer.box.Contains(candidate.box) }) {
			compartments = append(compartments, candidate)
		}
	}
	if len(compartments) == 0 {
		return nil
	}
	transport := keep(spans, func(s canvasSpan) bool { return transportLabel.has([]rune(s.Text)) })
	if len(transport) == 0 {
		add("pathway-transport", "multi-compartment schematic names no transporter, shuttle or diffusion step", "")
	}
	for _, comp := range compartments {
		inner, outer := comp.box.Grow(-1.5), comp.box.Grow(1.5)
		straddling := keep(spans, func(s canvasSpan) bool {
			letter := s.bold() && !s.script && anyLetter.has([]rune(s.Text)) && s.Size >= panelLetterPt
			return !s.script && !letter && len([]rune(s.Text)) > 1 && s.Size < panelLetterPt && s.Box.Intersects(outer) && !inner.Contains(s.Box) &&
				comp.box.Intersects(s.Box) && !transportLabel.has([]rune(s.Text)) && !membraneLabel.has([]rune(s.Text))
		})
		if len(straddling) > 0 {
			out = append(out, grouped(path, "warn", "pathway-membrane-enzyme", "straddles "+comp.label+" boundary without naming a transporter",
				straddling))
		}
		var unlabelled []string
		var impermeant []canvasSpan
		for _, d := range drawings {
			if d.Stroke == nil || d.Closed {
				continue
			}
			var points []pdfpage.Point
			for _, segment := range d.Segments {
				if segment.Kind == 'l' || segment.Kind == 'c' {
					points = append(points, segment.Points[0], segment.Points[len(segment.Points)-1])
				}
			}
			if len(points) < 2 || points[0] == points[len(points)-1] {
				continue
			}
			from, to := points[0], points[len(points)-1]
			if math.Hypot(from.X-to.X, from.Y-to.Y) < 8 {
				continue
			}
			if !((inner.Holds(from) && !outer.Holds(to)) || (inner.Holds(to) && !outer.Holds(from))) {
				continue
			}
			around := pdfpage.Rect{X0: min(from.X, to.X), Y0: min(from.Y, to.Y), X1: max(from.X, to.X), Y1: max(from.Y, to.Y)}.Grow(14)
			if len(transport) > 0 && !slices.ContainsFunc(transport, func(s canvasSpan) bool { return around.Intersects(s.Box) }) {
				unlabelled = append(unlabelled, fmt.Sprintf("(%.0f,%.0f)->(%.0f,%.0f) mm", from.X/pointsPerMM, from.Y/pointsPerMM, to.X/pointsPerMM,
					to.Y/pointsPerMM))
			}
			if innerOrganelle.has([]rune(comp.label)) {
				for _, end := range []pdfpage.Point{from, to} {
					beside := pdfpage.Rect{X0: end.X - 12, Y0: end.Y - 8, X1: end.X + 12, Y1: end.Y + 8}
					impermeant = append(impermeant, keep(spans, func(s canvasSpan) bool { return beside.Intersects(s.Box) && acylCoA.has([]rune(s.Text)) })...)
				}
			}
		}
		if len(unlabelled) > 0 {
			add("pathway-transport", fmt.Sprintf("%d cross-membrane arrows have no transporter or carrier label near the boundary", len(unlabelled)),
				strings.Join(unlabelled[:min(4, len(unlabelled))], "; "))
		}
		if len(impermeant) > 0 {
			out = append(out, grouped(path, "warn", "pathway-impermeant-cross", "direct arrow across "+comp.label+
				" boundary touches a membrane-impermeant acyl-CoA", impermeant))
		}
	}
	if slices.ContainsFunc(spans, func(s canvasSpan) bool { return strings.Contains(s.Text, "?") }) &&
		!slices.ContainsFunc(drawings, func(d pdfpage.Path) bool { return d.Dashed }) {
		add("pathway-unknown-style", "multi-compartment schematic marks uncertain steps with '?' but has no dashed strokes", "")
	}
	return out
}
