package ui

import (
	"testing"

	"github.com/sushvibez/gfx/app"
)

// Both controls share the history: every test runs on a field and on a
// text area.
func eachControl(t *testing.T, f func(t *testing.T, s *InputState)) {
	t.Run("field", func(t *testing.T) { f(t, NewInput("")) })
	t.Run("area", func(t *testing.T) { f(t, NewInput("").Multiline()) })
}

func typeText(s *InputState, text string) {
	for _, r := range text {
		key(s, app.KeyEvent{Rune: r})
	}
}

func undo(s *InputState) { key(s, app.KeyEvent{Rune: 'z', Ctrl: true}) }
func redo(s *InputState) { key(s, app.KeyEvent{Rune: 'y', Ctrl: true}) }

// Contiguous typing is one step; undo restores the text and the
// selection, redo the edit; a new edit clears redo.
func TestUndoRedoTransactions(t *testing.T) {
	eachControl(t, func(t *testing.T, s *InputState) {
		typeText(s, "hello")
		key(s, app.KeyEvent{Key: app.KeyLeft}) // the caret moves: the group ends
		key(s, app.KeyEvent{Key: app.KeyRight})
		typeText(s, " world")
		if s.Text.Get() != "hello world" {
			t.Fatalf("typed %q", s.Text.Get())
		}
		// Select "hello" and type over it: one step of its own.
		s.Select(0, 5)
		key(s, app.KeyEvent{Rune: 'J'})
		if s.Text.Get() != "J world" {
			t.Fatalf("over the selection: %q", s.Text.Get())
		}
		undo(s)
		if lo, hi := s.Selection(); s.Text.Get() != "hello world" || lo != 0 || hi != 5 {
			t.Fatalf("undo: %q selection %d..%d, want hello world with hello selected", s.Text.Get(), lo, hi)
		}
		undo(s)
		if s.Text.Get() != "hello" || s.Caret() != 5 {
			t.Fatalf("undo typing: %q caret %d", s.Text.Get(), s.Caret())
		}
		undo(s)
		if s.Text.Get() != "" || s.CanUndo() {
			t.Fatalf("undo all: %q (can undo %v)", s.Text.Get(), s.CanUndo())
		}
		redo(s)
		redo(s)
		if s.Text.Get() != "hello world" || s.Caret() != 11 {
			t.Fatalf("redo: %q caret %d", s.Text.Get(), s.Caret())
		}
		typeText(s, "!") // a new edit
		if s.CanRedo() {
			t.Fatal("a new edit kept the redo stack")
		}
		redo(s)
		if s.Text.Get() != "hello world!" {
			t.Fatalf("redo after a new edit changed the text: %q", s.Text.Get())
		}
		// Contiguous Backspaces are one step.
		for i := 0; i < 6; i++ {
			key(s, app.KeyEvent{Key: app.KeyBackspace})
		}
		undo(s)
		if s.Text.Get() != "hello world!" {
			t.Fatalf("undo the backspaces: %q", s.Text.Get())
		}
	})
}

// Paste and an input method's commit are explicit transactions: never
// merged into the typing around them.
func TestPasteAndCompositionAreTransactions(t *testing.T) {
	SetClipboard(func() string { return "PASTE" }, func(string) {})
	defer SetClipboard(nil, nil)
	eachControl(t, func(t *testing.T, s *InputState) {
		typeText(s, "ab")
		key(s, app.KeyEvent{Rune: 'v', Ctrl: true})
		typeText(s, "cd")
		s.CommitComposition("日本")
		typeText(s, "ef")
		if s.Text.Get() != "abPASTEcd日本ef" {
			t.Fatalf("text %q", s.Text.Get())
		}
		for _, want := range []string{"abPASTEcd日本", "abPASTEcd", "abPASTE", "ab", ""} {
			undo(s)
			if s.Text.Get() != want {
				t.Fatalf("undo: %q, want %q", s.Text.Get(), want)
			}
		}
	})
}

// The edit handler hears undo and redo; the clipboard is touched only by
// copy and cut; a key that changes nothing fires nothing.
func TestUndoHandlersFireOnlyWhenApplicable(t *testing.T) {
	var sets int
	board := ""
	SetClipboard(func() string { return board }, func(v string) { board = v; sets++ })
	defer SetClipboard(nil, nil)
	eachControl(t, func(t *testing.T, s *InputState) {
		edits := 0
		s.OnEdit(func(string) { edits++ })
		undo(s) // nothing to undo
		redo(s)
		if edits != 0 {
			t.Fatalf("an empty undo/redo fired %d edits", edits)
		}
		typeText(s, "abc")
		edits, sets = 0, 0
		s.Select(0, 3)
		key(s, app.KeyEvent{Rune: 'c', Ctrl: true}) // copy: clipboard, no edit, no history
		if sets != 1 || edits != 0 || len(s.hist.undo) != 1 {
			t.Fatalf("copy: %d sets, %d edits, %d steps", sets, edits, len(s.hist.undo))
		}
		undo(s)
		redo(s)
		if edits != 2 || sets != 1 {
			t.Fatalf("undo+redo: %d edits (want 2), %d clipboard sets (want 1)", edits, sets)
		}
		s.Select(0, 3)                              // redo left the caret after the text
		key(s, app.KeyEvent{Rune: 'x', Ctrl: true}) // cut: one clipboard set, one edit
		if sets != 2 || edits != 3 || s.Text.Get() != "" {
			t.Fatalf("cut: %d sets, %d edits, text %q", sets, edits, s.Text.Get())
		}
		undo(s)
		if s.Text.Get() != "abc" || sets != 2 {
			t.Fatalf("undo the cut: %q, %d sets", s.Text.Get(), sets)
		}
		s.SetText("new document")
		if s.CanUndo() || s.CanRedo() {
			t.Fatal("SetText kept the history")
		}
	})
}
