package ui

import (
	"testing"

	"github.com/sushvibez/gfx/app"
)

// editorPage: an editor scope (Select All, Delete, Save) holding an
// outliner scope (its own Delete, which declines when nothing is
// selected) with a row, and a text field.
type editorPage struct {
	field                         *InputState
	outlinerSel                   bool
	selectAll, edDelete, olDelete int
	saves                         int
}

func (p *editorPage) view() Element {
	outliner := Div().Col().Action("outliner.delete", func() bool {
		if !p.outlinerSel {
			return false // nothing selected: let the editor handle it
		}
		p.olDelete++
		return true
	}).Children(Div().Size(80, 20).Focusable().FocusID("row"))
	return Div().Col().
		Action("editor.selectAll", func() bool { p.selectAll++; return true }).
		Action("editor.delete", func() bool { p.edDelete++; return true }).
		Action("editor.save", func() bool { p.saves++; return true }).
		Children(outliner, Input(p.field, 200).FocusID("field"))
}

func editorKeymap(t *testing.T) *Keymap {
	k := NewKeymap()
	for name, seq := range map[string]string{"editor.selectAll": "Ctrl+A", "editor.delete": "Delete", "outliner.delete": "Delete", "editor.save": "Ctrl+S"} {
		if err := k.Bind(name, seq); err != nil {
			t.Fatal(err)
		}
	}
	return k
}

func press(u *UI, ev app.KeyEvent) bool {
	ev.Down = true
	ok := u.Key(ev)
	u.Layout(400, 300)
	return ok
}

// An inner action that declines passes the key out; the ancestor's runs
// once. One that acts stops it.
func TestActionBubblesOnceWhenDeclined(t *testing.T) {
	p := &editorPage{field: NewInput("")}
	u := New(nil, nil, p.view)
	u.SetKeymap(editorKeymap(t))
	u.Layout(400, 300)
	u.FocusID("row")
	press(u, app.KeyEvent{Key: app.KeyDelete})
	if p.olDelete != 0 || p.edDelete != 1 {
		t.Fatalf("declined: outliner %d editor %d, want 0 and 1", p.olDelete, p.edDelete)
	}
	p.outlinerSel = true
	press(u, app.KeyEvent{Key: app.KeyDelete})
	if p.olDelete != 1 || p.edDelete != 1 {
		t.Fatalf("acted: outliner %d editor %d, want the outliner only", p.olDelete, p.edDelete)
	}
	// Out of the outliner's scope (focus in the field), its Delete is not
	// in scope at all — but Delete is a text command there, so the field
	// keeps it and no action runs.
	u.FocusID("field")
	press(u, app.KeyEvent{Key: app.KeyDelete})
	if p.olDelete != 1 || p.edDelete != 1 {
		t.Fatalf("Delete in the field ran an action: outliner %d editor %d", p.olDelete, p.edDelete)
	}
}

// A focused text field keeps its text commands; other keys still reach
// the actions.
func TestTextFieldKeepsTextCommands(t *testing.T) {
	p := &editorPage{field: NewInput("")}
	u := New(nil, nil, p.view)
	u.SetKeymap(editorKeymap(t))
	u.Layout(400, 300)
	u.FocusID("field")
	for _, r := range "abc" {
		press(u, app.KeyEvent{Rune: r})
	}
	press(u, app.KeyEvent{Rune: 'a', Ctrl: true}) // the field's select-all, not the editor's
	press(u, app.KeyEvent{Rune: 'x'})             // replaces the selection
	if got := p.field.Text.Get(); got != "x" {
		t.Fatalf("field = %q, want x (Ctrl+A selected the field's text)", got)
	}
	if p.selectAll != 0 {
		t.Fatalf("the editor's Select All ran %d times from inside the field", p.selectAll)
	}
	press(u, app.KeyEvent{Rune: 's', Ctrl: true}) // not a text command: the editor saves
	if p.saves != 1 {
		t.Fatalf("Ctrl+S in the field saved %d times, want 1", p.saves)
	}
	// Outside the field, Ctrl+A is the editor's.
	u.FocusID("row")
	press(u, app.KeyEvent{Rune: 'a', Ctrl: true})
	if p.selectAll != 1 {
		t.Fatalf("Ctrl+A on the outliner row: select-all %d", p.selectAll)
	}
}

// Rebinding releases the old sequence.
func TestRebindReleasesOldShortcut(t *testing.T) {
	p := &editorPage{field: NewInput("")}
	u := New(nil, nil, p.view)
	km := editorKeymap(t)
	u.SetKeymap(km)
	u.Layout(400, 300)
	u.FocusID("row")
	press(u, app.KeyEvent{Rune: 's', Ctrl: true})
	if err := km.Bind("editor.save", "Ctrl+Shift+S"); err != nil {
		t.Fatal(err)
	}
	press(u, app.KeyEvent{Rune: 's', Ctrl: true})
	if p.saves != 1 {
		t.Fatalf("the old Ctrl+S still saves: %d", p.saves)
	}
	press(u, app.KeyEvent{Rune: 'S', Ctrl: true, Shift: true})
	if p.saves != 2 {
		t.Fatalf("the new Ctrl+Shift+S did not save: %d", p.saves)
	}
	km.Bind("editor.save") // unbound
	press(u, app.KeyEvent{Rune: 'S', Ctrl: true, Shift: true})
	if p.saves != 2 {
		t.Fatal("an unbound action still runs")
	}
	if err := km.Bind("x", "Ctrl+Nope+Q"); err == nil {
		t.Fatal("a bad sequence was accepted")
	}
}
