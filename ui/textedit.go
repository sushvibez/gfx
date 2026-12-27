package ui

// Committed-text editing (roadmap UI-14): the caret, the selection, paste
// and the clipboard work on what a reader sees as one character, and a
// password field does not give its text away.
//
// The rules:
//
//   - The caret and both ends of a selection sit on character boundaries:
//     extended grapheme clusters (grapheme.go, UAX #29 at Unicode
//     15.0.0), so a base character with its marks ("é" as e + U+0301),
//     an emoji with its modifier or ZWJ sequence ("👍🏽", "👩‍💻"), a flag
//     and a Hangul syllable of jamo are each one character. Left/Right, Backspace and Delete step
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

// clusterBounds lists the character boundaries of runes: 0, …, len —
// extended grapheme clusters (grapheme.go, roadmap UI-24).
func clusterBounds(runes []rune) []int {
	if len(runes) == 0 {
		return []int{0}
	}
	return graphemeBounds(runes)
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

// AppendText adds text at the end as one committed edit, which Undo takes
// back, and leaves the caret and the selection where they are.
func (s *InputState) AppendText(text string) bool {
	caret, anchor := s.caret, s.anchor
	before := s.snap()
	n := len([]rune(before.text))
	s.caret, s.anchor = n, n
	ok := s.replaceSelection(text)
	s.caret, s.anchor = caret, anchor
	s.record(before, "append")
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
