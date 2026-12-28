package ui

import (
	"testing"

	"github.com/sushvibez/gfx/app"
)

func TestFieldEditActions(t *testing.T) {
	was, wasGet := clipboardSet, clipboardGet
	defer func() { clipboardSet, clipboardGet = was, wasGet }()
	clip := ""
	clipboardSet, clipboardGet = func(s string) { clip = s }, func() string { return clip }

	s := NewInput("")
	can := func(want string) {
		t.Helper()
		got := ""
		for a := EditUndo; a <= EditGoToLine; a++ {
			if s.EditAction(a) != nil {
				got += string(a.Key().Rune)
			}
		}
		if got != want {
			t.Errorf("%q can do %q, want %q", s.Text.Get(), got, want)
		}
	}
	can("v")
	for _, q := range "one" {
		s.Key(app.KeyEvent{Down: true, Rune: q})
	}
	can("zva")
	s.EditAction(EditSelectAll)()
	can("zxcva")
	s.EditAction(EditCut)()
	if s.Text.Get() != "" || clip != "one" {
		t.Errorf("cut left %q, copied %q", s.Text.Get(), clip)
	}
	s.EditAction(EditPaste)()
	s.EditAction(EditUndo)()
	can("zyv")
	s.EditAction(EditRedo)()
	if s.Text.Get() != "one" {
		t.Errorf("%q", s.Text.Get())
	}
}
