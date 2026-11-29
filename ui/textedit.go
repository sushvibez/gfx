package ui

import "unicode"

// Committed-text editing (roadmap UI-14): the caret, the selection, paste
// and the clipboard work on what a reader sees as one character, and a
// password field does not give its text away.
//
// The rules:
//
//   - The caret and both ends of a selection sit on character boundaries:
//     a base character with the marks, variation selectors, skin-tone
//     modifiers and zero-width-joined parts that follow it is one
//     character ("é" as e + U+0301, "👍🏽", "👩‍💻"), as is a pair of
//     regional indicators (a flag). Left/Right, Backspace and Delete step
//     over a whole character; Select snaps outward to boundaries.
//   - An edit replaces exactly the selected range: ReplaceSelection, a
//     typed character and a paste remove the selection's runes and insert
//     theirs, and nothing on either side changes.
//   - SelectedText is the displayed selection's text. Copy (Ctrl+C) puts
//     it on the clipboard; Cut does so and deletes it; Paste inserts the
//     clipboard (line breaks folded to spaces in a single-line field),
//     through the hooks SetClipboard installed.
//   - Policy for a masked field (Echo: a password): copy and cut do
//     nothing and SelectedText is empty — the clipboard keeps what it had
//     and the secret never leaves the field (Qt's rule). Paste works.

// clusterExtends reports whether r continues the character before it.
func clusterExtends(prev, r rune) bool {
	switch {
	case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Me, r), unicode.Is(unicode.Mc, r):
		return true
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF: // variation selectors
		return true
	case r >= 0x1F3FB && r <= 0x1F3FF: // skin-tone modifiers
		return true
	case r == 0x200D || prev == 0x200D: // a zero-width joiner and what it joins
		return true
	case r >= 0xE0020 && r <= 0xE007F: // tag characters (subdivision flags)
		return true
	}
	return false
}

func regional(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// clusterBounds lists the character boundaries of runes: 0, …, len.
func clusterBounds(runes []rune) []int {
	b := []int{0}
	ri := 0 // regional indicators in the current run
	for i := 1; i < len(runes); i++ {
		r, prev := runes[i], runes[i-1]
		if regional(prev) {
			ri++
		} else {
			ri = 0
		}
		if clusterExtends(prev, r) || regional(r) && regional(prev) && ri%2 == 1 {
			continue
		}
		b = append(b, i)
	}
	if len(runes) > 0 {
		b = append(b, len(runes))
	}
	return b
}

// prevBoundary is the boundary before i (0 at the start).
func prevBoundary(runes []rune, i int) int {
	bs := clusterBounds(runes)
	p := 0
	for _, b := range bs {
		if b >= i {
			break
		}
		p = b
	}
	return p
}

// nextBoundary is the boundary after i (len at the end).
func nextBoundary(runes []rune, i int) int {
	for _, b := range clusterBounds(runes) {
		if b > i {
			return b
		}
	}
	return len(runes)
}

// snapDown/snapUp move i to the boundary at or before / at or after it.
func snapDown(runes []rune, i int) int {
	p := 0
	for _, b := range clusterBounds(runes) {
		if b > i {
			break
		}
		p = b
	}
	return p
}

func snapUp(runes []rune, i int) int {
	for _, b := range clusterBounds(runes) {
		if b >= i {
			return b
		}
	}
	return len(runes)
}

// Caret is the caret position in runes.
func (s *InputState) Caret() int { return s.caret }

// ReplaceSelection replaces the selected range with text as one committed
// edit (through the validator, the length cap and the edit handler); the
// caret ends after the inserted text. It reports whether the edit went in.
func (s *InputState) ReplaceSelection(text string) bool {
	before := s.snap()
	ok := s.replaceSelection(text)
	s.record(before, "replace")
	return ok
}

func (s *InputState) replaceSelection(text string) bool {
	runes := []rune(s.Text.Get())
	lo, hi := s.selRange()
	lo, hi = min(lo, len(runes)), min(hi, len(runes))
	ins := []rune(text)
	out := append(append(append([]rune(nil), runes[:lo]...), ins...), runes[hi:]...)
	return s.commit(string(out), lo+len(ins))
}
