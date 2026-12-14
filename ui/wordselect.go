package ui

import (
	"time"
	"unicode"
)

// Selecting text with the mouse: a press puts the caret down and a drag
// selects from there; a second press in the same place within the
// double-click interval selects the word, a third the line, and a drag
// from either goes on by whole words or lines, always keeping the one it
// started with.

// multiClickSlop is how far apart two presses can be and still count as a
// double click.
const multiClickSlop = 4

// selectDrag is the mouse's selection in a text field: how many presses it
// began with and, for words and lines, the piece it began on.
type selectDrag struct {
	state  *InputState
	clicks int // 1 by character, 2 by word, 3 by line
	at     time.Time
	x, y   float32
	lo, hi int
}

// press starts a selection at caret position pos, for a press at x, y.
func (d *selectDrag) press(s *InputState, pos int, x, y float32) {
	now := nowFn()
	again := d.state == s && d.clicks < 3 && now.Sub(d.at) <= doubleClickInterval &&
		abs32(x-d.x) <= multiClickSlop && abs32(y-d.y) <= multiClickSlop
	if !again {
		d.clicks = 0
	}
	d.clicks++
	d.state, d.at, d.x, d.y = s, now, x, y
	d.lo, d.hi = d.unit(s, pos)
	s.anchor, s.caret = d.lo, d.hi
}

// drag extends the selection to caret position pos.
func (d *selectDrag) drag(s *InputState, pos int) {
	if d.clicks <= 1 {
		s.caret = pos
		return
	}
	// Still on the piece the press selected: a hand is never quite still
	// between the second press and its release.
	if pos >= d.lo && pos <= d.hi {
		s.anchor, s.caret = d.lo, d.hi
		return
	}
	lo, hi := d.unit(s, pos)
	if pos < d.lo {
		s.anchor, s.caret = d.hi, lo
	} else {
		s.anchor, s.caret = d.lo, hi
	}
}

// unit is the piece of text at pos the drag selects by.
func (d *selectDrag) unit(s *InputState, pos int) (lo, hi int) {
	if d.clicks <= 1 {
		return pos, pos
	}
	runes := []rune(s.Text.Get())
	// A masked field selects whole: where a word ended would show.
	if s.secret {
		return 0, len(runes)
	}
	pos = min(max(pos, 0), len(runes))
	if d.clicks == 2 {
		return wordAt(runes, pos)
	}
	for lo = pos; lo > 0 && runes[lo-1] != '\n'; lo-- {
	}
	for hi = pos; hi < len(runes) && runes[hi] != '\n'; hi++ {
	}
	return lo, hi
}

// charClass sorts characters into what a double click takes together.
type charClass uint8

const (
	classPunct charClass = iota
	classWord
	classSpace
	classBreak // a line break: never part of a word or of a run of spaces
)

func classOf(r rune) charClass {
	switch {
	case r == '\n' || r == '\r':
		return classBreak
	case unicode.IsSpace(r):
		return classSpace
	case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
		return classWord
	}
	return classPunct
}

// wordAt is the word at caret position pos: the run of letters, digits and
// underscores on either side of it, or, where there is none, the run of
// spaces or of other characters there. Characters (grapheme clusters) are
// taken whole, by what they begin with.
func wordAt(runes []rune, pos int) (lo, hi int) {
	bounds := clusterBounds(runes)
	if len(bounds) < 2 {
		return 0, len(runes)
	}
	class := func(i int) charClass { return classOf(runes[bounds[i]]) } // of cluster i
	n := len(bounds) - 1
	at := 0 // the cluster after the caret
	for at < n && bounds[at+1] <= pos {
		at++
	}
	// A click on the far half of a word's last letter puts the caret after
	// it, so a word before the caret wins over what is not one after it.
	if at == n || (at > 0 && class(at) != classWord && class(at-1) == classWord) || (class(at) == classBreak && at > 0 && class(at-1) != classBreak) {
		at--
	}
	c := class(at)
	if c == classBreak {
		return pos, pos // an empty line
	}
	a, b := at, at+1
	for a > 0 && class(a-1) == c {
		a--
	}
	for b < n && class(b) == c {
		b++
	}
	return bounds[a], bounds[b]
}
