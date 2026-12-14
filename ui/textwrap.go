package ui

import (
	"slices"
	"sort"
	"strings"

	"github.com/sushvibez/gfx/render"
)

// areaWrap is a text area's wrapped text, kept between paints: the lines
// WrapLines gives for the text at a width in a font. It is laid out again
// when one of those changes, and when only the text did, only the
// paragraphs (the text between line breaks) that the edit touched.
//
// The renderer measures whole strings and remembers each one it is asked
// about, so a line is found by a few prefixes near where the runes' own
// advances say it ends, and where the runes inside it fall (TextLine.Xs) is
// measured only for the lines the caret moves to or the pointer hits.
type areaWrap struct {
	r    *render.Renderer2D
	font *render.Font
	w    float32
	text string

	lines []TextLine
	at    []byteSpan // where each line is in text

	// Advances of single runes in font, for the guess: ASCII by value (0 is
	// not measured yet, as a width of 0 is cheap to ask for again).
	ascii [128]float32
	adv   map[rune]float32

	// Scratch for the paragraph being wrapped: its runes and the byte each
	// starts at (one more, for its end).
	rs  []rune
	off []int
}

type byteSpan struct{ start, end int }

// layout returns text's lines, wrapping what changed since the last call.
// The slice is the cache's own: the next call may change it.
func (a *areaWrap) layout(r *render.Renderer2D, font *render.Font, w float32, text string) []TextLine {
	if a.r != r || a.font != font {
		a.lines, a.ascii, a.adv = nil, [128]float32{}, nil
	}
	if a.lines == nil || a.w != w {
		a.r, a.font, a.w, a.text = r, font, w, text
		a.lines, a.at = a.lines[:0], a.at[:0]
		a.lines, a.at, _ = a.wrap(a.lines, a.at, 0, -1, 0)
		return a.lines
	}
	if a.text != text {
		a.edit(text)
	}
	return a.lines
}

// edit re-wraps the paragraphs that differ between the text laid out and
// the new one, and moves the lines after them along.
func (a *areaWrap) edit(text string) {
	old := a.text
	n := min(len(old), len(text))
	pre := 0
	for pre < n && old[pre] == text[pre] {
		pre++
	}
	suf := 0
	for suf < n-pre && old[len(old)-1-suf] == text[len(text)-1-suf] {
		suf++
	}
	// From the start of the paragraph the first difference is in, to the
	// first paragraph that starts, line break before it included, in what
	// both texts end with.
	from := strings.LastIndexByte(text[:pre], '\n') + 1
	i0 := a.lineFrom(from)
	i1, to, moved := len(a.lines), -1, 0
	if nl := strings.IndexByte(text[len(text)-suf:], '\n'); nl >= 0 {
		to = len(text) - suf + nl + 1
		moved = len(text) - len(old)
		i1 = a.lineFrom(to - moved)
	}
	a.text = text
	lines, at, next := a.wrap(nil, nil, from, to, a.lines[i0].Start)
	if i1 < len(a.lines) {
		shift := next - a.lines[i1].Start
		for i := i1; i < len(a.lines); i++ {
			a.lines[i].Start += shift
			a.lines[i].End += shift
			a.at[i].start += moved
			a.at[i].end += moved
		}
	}
	a.lines = slices.Replace(a.lines, i0, i1, lines...)
	a.at = slices.Replace(a.at, i0, i1, at...)
}

// lineFrom is the first line starting at byte b or after it.
func (a *areaWrap) lineFrom(b int) int {
	return sort.Search(len(a.at), func(i int) bool { return a.at[i].start >= b })
}

// wrap appends the lines of the paragraphs from byte from, where rune
// number pos is, up to the one that starts at byte to (-1: to the end of
// the text). It returns the rune number it stopped at.
func (a *areaWrap) wrap(lines []TextLine, at []byteSpan, from, to, pos int) ([]TextLine, []byteSpan, int) {
	for from != to {
		nl := strings.IndexByte(a.text[from:], '\n')
		last := nl < 0
		para := a.text[from:]
		if !last {
			para = para[:nl]
		}
		a.rs, a.off = a.rs[:0], a.off[:0]
		for i, c := range para {
			a.rs, a.off = append(a.rs, c), append(a.off, i)
		}
		a.off = append(a.off, len(para))
		add := func(start, end int) {
			lines = append(lines, TextLine{Start: pos + start, End: pos + end})
			at = append(at, byteSpan{from + a.off[start], from + a.off[end]})
		}
		n := len(a.rs)
		var bounds []int
		for start := 0; ; {
			over := start + a.fit(para, start)
			if over == n {
				add(start, n)
				break
			}
			if bounds == nil {
				bounds = clusterBounds(a.rs)
			}
			end, next := breakLine(a.rs, bounds, start, over)
			add(start, end)
			if start = next; start == n {
				// Broken after the paragraph's last character: WrapLines
				// gives the line break a line of its own.
				if !last {
					add(n, n)
				}
				break
			}
		}
		pos += n
		if last {
			break
		}
		pos++
		from += nl + 1
	}
	return lines, at, pos
}

// fit is how many of the paragraph's runes from start fit in the width: at
// least one, unless there is none.
func (a *areaWrap) fit(para string, start int) int {
	n := len(a.rs) - start
	if n <= 1 {
		return n
	}
	guess, sum := 0, float32(0)
	for guess < n {
		if sum += a.advance(a.rs[start+guess]); sum > a.w {
			break
		}
		guess++
	}
	return longestFit(n, guess, func(k int) bool {
		return k == 1 || a.width(para[a.off[start]:a.off[start+k]]) <= a.w
	})
}

func (a *areaWrap) width(s string) float32 {
	w, _ := a.r.MeasureText(a.font, s)
	return w
}

// advance is a rune's width by itself.
func (a *areaWrap) advance(c rune) float32 {
	if c >= 0 && int(c) < len(a.ascii) {
		if a.ascii[c] == 0 {
			a.ascii[c] = a.width(string(c))
		}
		return a.ascii[c]
	}
	w, ok := a.adv[c]
	if !ok {
		w = a.width(string(c))
		if a.adv == nil {
			a.adv = map[rune]float32{}
		}
		a.adv[c] = w
	}
	return w
}

// line is line i's text.
func (a *areaWrap) line(i int) string { return a.text[a.at[i].start:a.at[i].end] }

// x is where rune boundary k of line i falls from the line's left edge.
func (a *areaWrap) x(i, k int) float32 {
	if xs := a.lines[i].Xs; xs != nil {
		return xs[k]
	}
	s := a.line(i)
	for b := range s {
		if k == 0 {
			return a.width(s[:b])
		}
		k--
	}
	return a.width(s)
}

// xs is every x of line i (TextLine.Xs).
func (a *areaWrap) xs(i int) []float32 {
	s := a.line(i)
	xs := make([]float32, 0, a.lines[i].End-a.lines[i].Start+1)
	for b := range s {
		xs = append(xs, a.width(s[:b]))
	}
	return append(xs, a.width(s))
}
