package render

import (
	"strings"
	"unicode/utf8"
)

// WrapText breaks s into lines that each fit within maxWidth, splitting at
// spaces and honoring explicit newlines; words longer than maxWidth are
// hard-broken by rune, as often as it takes. Greedy line-breaking (the
// common case); Knuth-Plass justification is a later refinement.
//
// Words are found by their place in s, and a line is a piece of s wherever
// its words are one space apart: nothing is copied for ordinary text.
func (r *Renderer2D) WrapText(f *Font, s string, maxWidth float32) []string {
	var lines []string
	for {
		para, rest, more := strings.Cut(s, "\n")
		lines = r.wrapPara(f, para, maxWidth, lines)
		if !more {
			return lines
		}
		s = rest
	}
}

// wrapPara appends the lines of para, which has no newline in it.
func (r *Renderer2D) wrapPara(f *Font, para string, maxWidth float32, lines []string) []string {
	var (
		spaceW     float32 // measured once there are two words
		line       wrapLine
		lineW      float32
		start, end int
	)
	for start = nextWord(para, 0); start < len(para); start = nextWord(para, end) {
		end = wordEnd(para, start)
		ww, _ := r.MeasureText(f, para[start:end])
		if line.n > 0 {
			if spaceW == 0 {
				spaceW, _ = r.MeasureText(f, " ")
			}
			if lineW+spaceW+ww > maxWidth {
				// The running sum adds each word and space on its own,
				// which can total a hair MORE than the same text measured
				// in one piece — and a box sized to exactly its text's
				// width (`width: label.implicitWidth`, the QML idiom) then
				// wraps a line that does fit. Only break once the whole
				// candidate line really is too wide; the check runs only at
				// the margin, so a long paragraph still wraps in one pass.
				cand := line
				cand.add(start, end)
				if cw, _ := r.MeasureText(f, cand.text(para)); cw > maxWidth {
					lines = append(lines, line.text(para))
					line = wrapLine{}
				} else {
					// Re-sync the running sum to the measured line, so the
					// drift does not accumulate across the next words.
					lineW = cw - spaceW - ww
				}
			}
		}
		if line.n == 0 {
			// Hard-break a single word wider than the line.
			for ww > maxWidth {
				n := r.breakWord(f, para[start:end], maxWidth, ww)
				if n == end-start {
					break // one character, too wide on its own
				}
				lines = append(lines, para[start:start+n])
				start += n
				ww, _ = r.MeasureText(f, para[start:end])
			}
			lineW = ww
		} else {
			lineW += spaceW + ww
		}
		line.add(start, end)
	}
	return append(lines, line.text(para))
}

// wrapLine is a line being filled: n words of a paragraph, from byte start
// to byte end of it.
type wrapLine struct {
	start, end, n int
	gaps          bool // some words are more than one space apart, or by a tab
}

func (l *wrapLine) add(start, end int) {
	if l.n == 0 {
		l.start = start
	} else if start != l.end+1 {
		l.gaps = true
	}
	l.end = end
	l.n++
}

// text is the line with its words one space apart.
func (l *wrapLine) text(para string) string {
	s := para[l.start:l.end]
	if !l.gaps && strings.IndexByte(s, '\t') < 0 {
		return s
	}
	return strings.Join(strings.FieldsFunc(s, func(c rune) bool { return c == ' ' || c == '\t' }), " ")
}

// nextWord is where the word at or after byte i starts; len(s) if none.
func nextWord(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

// wordEnd is where the word that starts at byte i ends.
func wordEnd(s string, i int) int {
	if n := strings.IndexAny(s[i:], " \t"); n >= 0 {
		return i + n
	}
	return len(s)
}

// breakWord is how many bytes of word, which is w wide, go on a line of
// maxWidth: the most whole runes that fit, and at least one.
func (r *Renderer2D) breakWord(f *Font, word string, maxWidth, w float32) int {
	_, first := utf8.DecodeRuneInString(word)
	fits := func(n int) bool { pw, _ := r.MeasureText(f, word[:n]); return pw <= maxWidth }
	// lo is kept (it fits, or it is the first rune), hi does not fit. The
	// first look is where the line would end if every rune were as wide.
	lo, hi := first, len(word)
	for at, step := int(float32(len(word))*maxWidth/w), 1; ; step *= 2 {
		at = runeStart(word, min(max(at, lo), hi-1))
		if at <= lo {
			break
		}
		if fits(at) {
			lo, at = at, at+step
		} else {
			hi, at = at, at-step
		}
		if lo > first && hi < len(word) {
			break // both ends found: halve it
		}
	}
	for {
		at := runeStart(word, (lo+hi)/2)
		if at <= lo { // no rune starts in the lower half
			if _, n := utf8.DecodeRuneInString(word[lo:]); lo+n < hi {
				at = lo + n
			} else {
				return lo
			}
		}
		if fits(at) {
			lo = at
		} else {
			hi = at
		}
	}
}

// runeStart is the start of the rune that byte i of s is in.
func runeStart(s string, i int) int {
	for i > 0 && i < len(s) && !utf8.RuneStart(s[i]) {
		i--
	}
	return i
}
