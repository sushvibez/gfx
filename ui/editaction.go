package ui

import "github.com/sushvibez/gfx/app"

// EditAction is what an Edit menu does to whatever has the keyboard. What
// can be edited has a method
//
//	EditAction(EditAction) func()
//
// that gives what the action does there now, or nil while it can't be done.
type EditAction uint8

const (
	EditUndo EditAction = iota
	EditRedo
	EditCut
	EditCopy
	EditPaste
	EditSelectAll
	EditFind
	EditReplace
	EditGoToLine
)

// Key is the usual shortcut of the action.
func (a EditAction) Key() app.KeyEvent {
	return app.KeyEvent{Down: true, Ctrl: true, Rune: rune("zyxcvafhg"[a])}
}

// EditAction makes a text field one that an Edit menu works on.
func (s *InputState) EditAction(a EditAction) func() {
	on := false
	switch a {
	case EditUndo:
		on = s.CanUndo()
	case EditRedo:
		on = s.CanRedo()
	case EditCut, EditCopy:
		on = s.SelectedText() != "" // none of a password
	case EditPaste:
		on = true
	case EditSelectAll:
		on = s.Text.Get() != ""
	}
	if !on {
		return nil
	}
	return func() { s.Key(a.Key()) }
}

// FocusedField is the text field that holds the keyboard, nil for none.
func (u *UI) FocusedField() *InputState { return u.ctx.focus }
