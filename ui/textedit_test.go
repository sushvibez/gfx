package ui

import (
	"testing"

	"github.com/sushvibez/gfx/app"
)

// The character fixtures: each text, the characters a reader counts in
// it.
var clusterFixtures = []struct {
	name  string
	text  string
	chars []string
}{
	{"ascii", "abc", []string{"a", "b", "c"}},
	{"combining accent", "café!", []string{"c", "a", "f", "é", "!"}},
	{"skin tone", "a👍🏽b", []string{"a", "👍🏽", "b"}},
	{"zwj family", "x👩‍💻y", []string{"x", "👩‍💻", "y"}},
	{"flags", "🇯🇵🇫🇷", []string{"🇯🇵", "🇫🇷"}},
	{"variation selector", "☺️.", []string{"☺️", "."}},
	{"hangul jamo marks", "ậz", []string{"ậ", "z"}},
}

func key(s *InputState, ev app.KeyEvent) { ev.Down = true; s.Key(ev) }

// The caret steps over whole characters, Backspace and Delete remove
// whole characters.
func TestCaretMovesByCharacter(t *testing.T) {
	for _, f := range clusterFixtures {
		s := NewInput(f.text)
		key(s, app.KeyEvent{Key: app.KeyHome})
		pos := 0
		for i, ch := range f.chars {
			key(s, app.KeyEvent{Key: app.KeyRight})
			pos += len([]rune(ch))
			if s.Caret() != pos {
				t.Fatalf("%s: after %d Rights the caret is at %d, want %d", f.name, i+1, s.Caret(), pos)
			}
		}
		for i := len(f.chars) - 1; i >= 0; i-- {
			key(s, app.KeyEvent{Key: app.KeyBackspace})
			want := ""
			for _, c := range f.chars[:i] {
				want += c
			}
			if got := s.Text.Get(); got != want {
				t.Fatalf("%s: Backspace left %q, want %q", f.name, got, want)
			}
		}
		s.SetText(f.text)
		key(s, app.KeyEvent{Key: app.KeyHome})
		key(s, app.KeyEvent{Key: app.KeyDelete})
		rest := ""
		for _, c := range f.chars[1:] {
			rest += c
		}
		if s.Text.Get() != rest {
			t.Fatalf("%s: Delete left %q, want %q", f.name, s.Text.Get(), rest)
		}
	}
}

// A multi-code-point edit replaces exactly the selected range: a
// selection that splits a character is widened to it, and the text on
// either side is untouched.
func TestMultiCodePointEditReplacesSelection(t *testing.T) {
	s := NewInput("a👍🏽b👩‍💻c")
	// Select from inside 👍🏽 (rune 2, between the thumb and its tone) to
	// inside 👩‍💻 (rune 5): widened to both whole characters.
	s.Select(2, 5)
	if got := s.SelectedText(); got != "👍🏽b👩‍💻" {
		t.Fatalf("selected %q", got)
	}
	if !s.ReplaceSelection("🇯🇵é") {
		t.Fatal("the replacement was refused")
	}
	if got := s.Text.Get(); got != "a🇯🇵éc" {
		t.Fatalf("after the replacement: %q", got)
	}
	if lo, hi := s.Selection(); lo != hi || lo != len([]rune("a🇯🇵é")) {
		t.Fatalf("caret at %d..%d, want after the insert", lo, hi)
	}
	// Typing over a selection replaces exactly it too.
	s.Select(1, 3) // the flag
	key(s, app.KeyEvent{Rune: 'Z'})
	if got := s.Text.Get(); got != "aZéc" {
		t.Fatalf("typing over the flag: %q", got)
	}
	// Shift+Left twice from the end selects c and then the whole é.
	key(s, app.KeyEvent{Key: app.KeyEnd})
	key(s, app.KeyEvent{Key: app.KeyLeft, Shift: true})
	key(s, app.KeyEvent{Key: app.KeyLeft, Shift: true})
	if got := s.SelectedText(); got != "éc" {
		t.Fatalf("Shift+Left twice selects %q", got)
	}
	// A validator refusing the result leaves everything as it was.
	s.Accept(func(v string) bool { return len(v) < 4 })
	if s.ReplaceSelection("long text") || s.Text.Get() != "aZéc" || s.SelectedText() != "éc" {
		t.Fatalf("a refused replacement changed the field: %q / %q", s.Text.Get(), s.SelectedText())
	}
}

// Copy returns the displayed selection, cut removes it, paste replaces
// the selection — all through the installed clipboard hooks; a password
// field neither copies nor cuts (the documented policy) but pastes.
func TestClipboardHooksAndPasswordPolicy(t *testing.T) {
	var board string
	var sets int
	SetClipboard(func() string { return board }, func(v string) { board = v; sets++ })
	defer SetClipboard(nil, nil)

	s := NewInput("héllo wörld")
	u := New(nil, nil, func() Element { return Input(s, 200) })
	u.Layout(300, 100)
	s.Select(6, 11)
	key(s, app.KeyEvent{Rune: 'c', Ctrl: true})
	if board != "wörld" || sets != 1 {
		t.Fatalf("copy put %q (%d sets)", board, sets)
	}
	s.Select(0, 1)
	key(s, app.KeyEvent{Rune: 'x', Ctrl: true})
	if board != "h" || s.Text.Get() != "éllo wörld" {
		t.Fatalf("cut: clipboard %q, text %q", board, s.Text.Get())
	}
	board = "line one\nline two"
	s.Select(0, 4)
	key(s, app.KeyEvent{Rune: 'v', Ctrl: true})
	if got := s.Text.Get(); got != "line one line two wörld" {
		t.Fatalf("paste: %q", got)
	}

	pw := NewInput("hunter2")
	u2 := New(nil, nil, func() Element { return Input(pw, 200).Echo('•') })
	u2.Layout(300, 100)
	board, sets = "kept", 0
	pw.Select(0, 7)
	if pw.SelectedText() != "" {
		t.Fatalf("a password's SelectedText is %q", pw.SelectedText())
	}
	key(pw, app.KeyEvent{Rune: 'c', Ctrl: true})
	key(pw, app.KeyEvent{Rune: 'x', Ctrl: true})
	if board != "kept" || sets != 0 || pw.Text.Get() != "hunter2" {
		t.Fatalf("password copy/cut: clipboard %q (%d sets), text %q", board, sets, pw.Text.Get())
	}
	key(pw, app.KeyEvent{Rune: 'v', Ctrl: true}) // paste replaces the selection
	if pw.Text.Get() != "kept" {
		t.Fatalf("password paste: %q", pw.Text.Get())
	}
}
