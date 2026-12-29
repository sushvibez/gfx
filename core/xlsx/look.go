package xlsx

import (
	"context"
	"math"
	"strconv"
	"strings"
)

// Color is 0xFFRRGGBB, or 0 where the file sets none.
type Color uint32

// Look is how a cell is coloured, as on a white page. White behind a cell and
// the workbook's usual text colour count as none.
type Look struct{ Fill, Ink Color }

// Span are cells beside each other with one look.
type Span struct {
	From, To int32 // columns, with both
	Look
}

// Paint are the colours of a row, also of its empty cells. Those that come
// from rules (conditional formatting) are not among them: see Sheet.Rules.
type Paint struct {
	Spans []Span // in their order
	Rest  Look   // of the cells that no span has, if All
	All   bool
}

// At is the look of a cell. ok is false where that of its column counts.
func (p Paint) At(col int) (l Look, ok bool) {
	lo, hi := 0, len(p.Spans)
	for lo < hi {
		if mid := (lo + hi) / 2; int(p.Spans[mid].To) < col {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(p.Spans) && int(p.Spans[lo].From) <= col {
		return p.Spans[lo].Look, true
	}
	return p.Rest, p.All
}

// add puts a cell after the others.
func (p *Paint) add(col int32, l Look) {
	if n := len(p.Spans); n > 0 {
		last := &p.Spans[n-1]
		if col <= last.To { // twice, or out of order, which only a broken file has
			return
		}
		if last.Look == l && last.To == col-1 {
			last.To = col
			return
		}
	}
	p.Spans = append(p.Spans, Span{col, col, l})
}

// look is what a style looks like.
func (b *Book) look(style int) Look {
	if style >= 0 && style < len(b.looks) {
		return b.looks[style]
	}
	return Look{}
}

// The colours that a file names by numbers, if it has no others.
var indexed = [64]uint32{
	0x000000, 0xFFFFFF, 0xFF0000, 0x00FF00, 0x0000FF, 0xFFFF00, 0xFF00FF, 0x00FFFF,
	0x000000, 0xFFFFFF, 0xFF0000, 0x00FF00, 0x0000FF, 0xFFFF00, 0xFF00FF, 0x00FFFF,
	0x800000, 0x008000, 0x000080, 0x808000, 0x800080, 0x008080, 0xC0C0C0, 0x808080,
	0x9999FF, 0x993366, 0xFFFFCC, 0xCCFFFF, 0x660066, 0xFF8080, 0x0066CC, 0xCCCCFF,
	0x000080, 0xFF00FF, 0xFFFF00, 0x00FFFF, 0x800080, 0x800000, 0x008080, 0x0000FF,
	0x00CCFF, 0xCCFFFF, 0xCCFFCC, 0xFFFF99, 0x99CCFF, 0xFF99CC, 0xCC99FF, 0xFFCC99,
	0x3366FF, 0x33CCCC, 0x99CC00, 0xFFCC00, 0xFF9900, 0xFF6600, 0x666699, 0x969696,
	0x003366, 0x339966, 0x003300, 0x333300, 0x993300, 0x993366, 0x333399, 0x333333,
}

// palette is what the colours in the styles refer to.
type palette struct {
	theme   []Color // in the order that numbers count them
	indexed []Color
}

func hexColor(s string) Color {
	if len(s) == 8 { // the first two are of no use: many programs write 00
		s = s[2:]
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil || len(s) != 6 {
		return 0
	}
	return 0xFF000000 | Color(n)
}

// color reads a tag such as <color rgb="FF00AA00"/>.
func (p *palette) color(a attrs) Color {
	c := Color(0)
	if s := a.get("rgb"); s != "" {
		c = hexColor(s)
	} else if n, err := strconv.Atoi(a.get("theme")); err == nil {
		if n >= 0 && n < len(p.theme) {
			c = p.theme[n]
		}
	} else if n, err := strconv.Atoi(a.get("indexed")); err == nil && n >= 0 {
		if n < len(p.indexed) {
			c = p.indexed[n]
		} else if n < len(indexed) {
			c = 0xFF000000 | Color(indexed[n])
		}
	}
	if t, err := strconv.ParseFloat(a.get("tint"), 64); err == nil && c != 0 && t >= -1 && t <= 1 {
		c = tinted(c, t)
	}
	return c
}

// tinted makes a colour darker (t < 0) or lighter, in its lightness only.
func tinted(c Color, t float64) Color {
	r, g, b := float64(c>>16&255)/255, float64(c>>8&255)/255, float64(c&255)/255
	hi, lo := max(r, g, b), min(r, g, b)
	l := (hi + lo) / 2
	to := l * (1 + t)
	if t > 0 {
		to = l*(1-t) + t
	}
	// With the same hue and saturation each part is as far from the
	// lightness, by the room that there is around it.
	k := 0.0
	if room := 1 - math.Abs(2*l-1); room > 0 {
		k = (1 - math.Abs(2*to-1)) / room
	}
	part := func(v float64) Color { return Color(math.Round(min(max(to+(v-l)*k, 0), 1) * 255)) }
	return 0xFF000000 | part(r)<<16 | part(g)<<8 | part(b)
}

// readTheme reads the names' colours. Numbers count the light and the dark
// ones the other way round than they stand in the file.
func (b *Book) readTheme(ctx context.Context, part string) ([]Color, error) {
	f := b.file(part)
	if f == nil {
		return nil, nil
	}
	names := []string{"lt1", "dk1", "lt2", "dk2", "accent1", "accent2", "accent3", "accent4", "accent5", "accent6", "hlink", "folHlink"}
	out := make([]Color, len(names))
	at, in := -1, false
	err := walk(ctx, f, func(tag string, a attrs) error {
		switch {
		case tag == "clrScheme":
			in = true
		case !in:
		case tag == "srgbClr" && at >= 0:
			out[at] = hexColor(a.get("val"))
		case tag == "sysClr" && at >= 0:
			out[at] = hexColor(a.get("lastClr"))
		default:
			for i, n := range names {
				if n == tag {
					at = i
				}
			}
		}
		return nil
	}, func(tag string) error {
		if tag == "clrScheme" {
			in = false
		}
		return nil
	}, nil)
	return out, err
}

// styles gathers the colours in the part with the styles.
type styles struct {
	palette
	fonts, fills []Color
	part         string // the list that is being read
	solid        bool
}

func (s *styles) open(tag string, a attrs) {
	switch tag {
	case "fonts", "fills", "indexedColors", "cellXfs", "dxfs":
		s.part = tag
	}
	switch {
	case s.part == "indexedColors" && tag == "rgbColor" && len(s.indexed) < len(indexed):
		s.indexed = append(s.indexed, hexColor(a.get("rgb")))
	case s.part == "fonts" && tag == "font" && len(s.fonts) < maxStyles:
		s.fonts = append(s.fonts, 0)
	case s.part == "fonts" && tag == "color" && len(s.fonts) > 0:
		s.fonts[len(s.fonts)-1] = s.color(a)
	case s.part == "fills" && tag == "fill" && len(s.fills) < maxStyles:
		s.fills = append(s.fills, 0)
		s.solid = false
	case s.part == "fills" && tag == "patternFill":
		s.solid = a.get("patternType") == "solid"
	case s.part == "fills" && tag == "fgColor" && s.solid && len(s.fills) > 0:
		s.fills[len(s.fills)-1] = s.color(a)
	}
}

func (s *styles) close(tag string) {
	if tag == s.part {
		s.part = ""
	}
}

// look is that of a style by its numbers of a font and a fill.
func (s *styles) look(a attrs) Look {
	of := func(list []Color, name string) Color {
		if n, err := strconv.Atoi(strings.TrimSpace(a.get(name))); err == nil && n >= 0 && n < len(list) {
			return list[n]
		}
		return 0
	}
	l := Look{of(s.fills, "fillId"), of(s.fonts, "fontId")}
	if l.Fill == 0xFFFFFFFF {
		l.Fill = 0
	}
	if l.Ink == 0xFF000000 || len(s.fonts) > 0 && l.Ink == s.fonts[0] {
		l.Ink = 0
	}
	return l
}
