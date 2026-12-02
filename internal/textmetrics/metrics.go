// Package textmetrics approximates bpmn-js text rendering without a font
// engine: annotations at Arial 12px (Box, Wrap), and external labels
// exactly as bpmn-js lays them out (ExternalBox, ExternalLines).
package textmetrics

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Standard Helvetica/Arial advance widths in 1/1000 em for ASCII 32..126.
var widths = [95]int{
	278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,
}

const (
	fontSize   = 12.0
	LineHeight = 15.0 // bpmn-js: fontSize 12, lineHeight 1.2, rounded up
)

// RuneWidth returns the approximate advance width of one rune in pixels.
func RuneWidth(r rune) float64 {
	if r >= 32 && r <= 126 {
		return float64(widths[r-32]) / 1000 * fontSize
	}
	// Treat everything else (umlauts, dashes, …) like a medium glyph.
	return 556.0 / 1000 * fontSize
}

// Width returns the approximate width of a single line of text in pixels.
func Width(s string) float64 {
	var w float64
	for _, r := range s {
		w += RuneWidth(r)
	}
	return w
}

// Wrap greedily wraps text at maxWidth pixels, honoring explicit newlines.
// Words longer than maxWidth stay on their own line.
func Wrap(s string, maxWidth float64) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		line := words[0]
		for _, w := range words[1:] {
			if Width(line)+RuneWidth(' ')+Width(w) <= maxWidth {
				line += " " + w
			} else {
				out = append(out, line)
				line = w
			}
		}
		out = append(out, line)
	}
	return out
}

// Box returns the bounding box of text wrapped at maxWidth.
func Box(s string, maxWidth float64) (w, h float64) {
	lines := Wrap(s, maxWidth)
	for _, l := range lines {
		if lw := Width(l); lw > w {
			w = lw
		}
	}
	return w, float64(len(lines)) * LineHeight
}

// External labels (event, gateway and sequence flow names) are laid out by
// bpmn-js itself, whatever bounds the DI carries: on import, BpmnImporter
// .addLabel passes them through TextRenderer.getExternalLabelBounds, which
// lays the text out with diagram-js Text in a fixed box and resizes the
// label to the result, centred on the DI bounds' centre and keeping their
// top. These constants are the ones that layout uses (bpmn-js 17.11.1,
// diagram-js 14.x).
const (
	// ExternalFontSize: TextRenderer DEFAULT_FONT_SIZE 12; the external
	// style uses parseInt(fontSize) - 1. Font family Arial, sans-serif.
	ExternalFontSize = 11.0
	// ExternalLineHeight: diagram-js Text getLineHeight is
	// lineHeight * fontSize, with TextRenderer LINE_HEIGHT_RATIO 1.2.
	ExternalLineHeight = 1.2 * ExternalFontSize
	// ExternalWrap: TextRenderer.getExternalLabelBounds lays out in a box
	// 90 wide (and BpmnRenderer.renderExternalLabel renders in the same
	// box; LabelUtil DEFAULT_LABEL_SIZE.width is 90 too), with diagram-js
	// Text's DEFAULT_BOX_PADDING 0.
	ExternalWrap = 90.0
)

// externalRuneWidths holds Arial advance widths (1/1000 em) for the
// non-ASCII characters labels commonly use; anything else falls back to a
// medium glyph.
var externalRuneWidths = map[rune]int{
	'ä': 556, 'ö': 556, 'ü': 556, 'Ä': 667, 'Ö': 778, 'Ü': 722, 'ß': 611,
	'é': 556, 'è': 556, 'à': 556, '–': 556, '—': 1000, '…': 1000,
	'‘': 222, '’': 222, '“': 333, '”': 333, '\u00a0': 278, '\u00ad': 333,
}

// externalWidth is the width the browser reports for one rendered line at
// the external font size. SVG text collapses runs of whitespace and drops
// leading and trailing whitespace, so they take no room.
func externalWidth(s string) float64 {
	var w float64
	for _, r := range strings.Join(strings.Fields(s), " ") {
		if r >= 32 && r <= 126 {
			w += float64(widths[r-32])
		} else if v, ok := externalRuneWidths[r]; ok {
			w += float64(v)
		} else {
			w += 556
		}
	}
	return w / 1000 * ExternalFontSize
}

// ExternalLines lays an external label out exactly as diagram-js Text
// .layoutText does (layoutNext, shortenLine, semanticShorten): the line
// breaks are bpmn-js's, not a greedy word wrap. It returns the lines and
// their widths.
func ExternalLines(s string) ([]string, []float64) {
	var out []string
	var ws []float64
	lines := splitHardBreaks(s)
	for len(lines) > 0 {
		original := lines[0]
		lines = lines[1:]
		fit := original
		for {
			w := 0.0
			if fit != "" {
				w = externalWidth(fit)
			}
			if fit == " " || fit == "" || w < math.Round(ExternalWrap) || utf16Len(fit) < 2 {
				if utf16Len(fit) < utf16Len(original) {
					rest := strings.TrimSpace(string([]rune(original)[len([]rune(fit)):]))
					lines = append([]string{rest}, lines...)
				}
				out = append(out, fit)
				ws = append(ws, w)
				break
			}
			fit = shortenLine(fit, w, ExternalWrap)
		}
	}
	return out, ws
}

// ExternalBox is the size bpmn-js gives an external label: the widest
// line's width and one line height per line, both rounded up as
// TextRenderer.getExternalLabelBounds does.
func ExternalBox(s string) (w, h float64) {
	lines, ws := ExternalLines(s)
	for _, lw := range ws {
		if lw > w {
			w = lw
		}
	}
	return math.Ceil(w), math.Ceil(float64(len(lines)) * ExternalLineHeight)
}

// splitHardBreaks splits like text.split(/\u00AD?\r?\n/).
func splitHardBreaks(s string) []string {
	s = strings.ReplaceAll(s, "\u00ad\r\n", "\n")
	s = strings.ReplaceAll(s, "\u00ad\n", "\n")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(s, "\n")
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// shortenLine mirrors diagram-js Text shortenLine: estimate how many
// characters fit from the measured width, cut at a space or hyphen within
// that budget, else cut the word.
func shortenLine(line string, width, maxWidth float64) string {
	length := math.Max(float64(utf16Len(line))*(maxWidth/width), 1)
	if s := semanticShorten(line, length); s != "" {
		return s
	}
	r := []rune(line)
	n := int(math.Max(math.Floor(length-1+0.5), 1)) // Math.round
	if n > len(r) {
		n = len(r)
	}
	return string(r[:n])
}

const softBreak = "\u00ad"

// semanticShorten mirrors diagram-js Text semanticShorten: split on
// whitespace, '-' and soft breaks (keeping the separators), and keep parts
// while their character count stays below maxLength.
func semanticShorten(line string, maxLength float64) string {
	var parts []string
	cur := []rune{}
	for _, r := range line {
		if unicode.IsSpace(r) || r == '-' || r == '\u00ad' {
			parts = append(parts, string(cur), string(r))
			cur = cur[:0]
			continue
		}
		cur = append(cur, r)
	}
	parts = append(parts, string(cur))

	var kept []string
	length := 0
	if len(parts) > 1 {
		for _, part := range parts {
			if part == "" { // JS: while ((part = parts.shift())) stops on ""
				break
			}
			if float64(utf16Len(part)+length) < maxLength {
				kept = append(kept, part)
				length += utf16Len(part)
				continue
			}
			if (part == "-" || part == softBreak) && len(kept) > 0 {
				kept = kept[:len(kept)-1]
			}
			break
		}
	}
	if n := len(kept); n > 0 && kept[n-1] == softBreak {
		kept[n-1] = "-"
	}
	return strings.Join(kept, "")
}
