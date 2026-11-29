package ui

import "github.com/sushvibez/gfx/app"

// Text undo and redo (roadmap UI-15), one history per InputState, so a
// single-line field and a text area behave the same.
//
// The rules:
//
//   - Every change to the text from the user is a transaction holding the
//     text, caret and selection before and after it. Undo (Ctrl+Z)
//     restores the before state, text and selection both; Redo (Ctrl+Y or
//     Ctrl+Shift+Z) restores the after state.
//   - Contiguous typing is one transaction: characters typed one after
//     another at the caret, with nothing else in between, undo together.
//     So are contiguous Backspaces or Deletes. Moving the caret, any other
//     edit or an undo ends the group.
//   - Paste, cut, ReplaceSelection and CommitComposition (an input
//     method's committed text) are each a transaction of their own, never
//     merged with typing.
//   - A new edit after an undo clears the redo stack.
//   - Undo and redo change the text, so the edit handler (OnEdit) hears
//     them; they never touch the clipboard. A key that changes nothing
//     (an undo with nothing to undo, a copy) fires no handler and records
//     nothing. SetText starts a new history.

type textSnap struct {
	text          string
	caret, anchor int
}

type transaction struct {
	kind          string // "type", "delete", or an explicit one ("paste", ...)
	before, after textSnap
}

type history struct {
	undo, redo []transaction
	sealed     bool // the last transaction takes no more typing
}

const maxUndo = 200

func (s *InputState) snap() textSnap { return textSnap{s.Text.Get(), s.caret, s.anchor} }

// record adds the change from before to now as a transaction of kind,
// merging contiguous typing or deleting into the previous one.
func (s *InputState) record(before textSnap, kind string) {
	now := s.snap()
	if now.text == before.text {
		if now.caret != before.caret || now.anchor != before.anchor {
			s.hist.sealed = true // the caret moved: the next typing starts a new step
		}
		return
	}
	h := &s.hist
	h.redo = nil
	if n := len(h.undo); n > 0 && !h.sealed && (kind == "type" || kind == "delete") &&
		h.undo[n-1].kind == kind && h.undo[n-1].after == before {
		h.undo[n-1].after = now
		return
	}
	h.undo = append(h.undo, transaction{kind: kind, before: before, after: now})
	if len(h.undo) > maxUndo {
		h.undo = h.undo[1:]
	}
	h.sealed = kind != "type" && kind != "delete"
}

func (s *InputState) restore(t textSnap) {
	s.Text.Set(t.text)
	s.caret, s.anchor = t.caret, t.anchor
	if s.onEdit != nil {
		s.onEdit(t.text)
	}
}

// Undo reverts the last transaction and reports whether there was one.
func (s *InputState) Undo() bool {
	h := &s.hist
	if len(h.undo) == 0 {
		return false
	}
	t := h.undo[len(h.undo)-1]
	h.undo = h.undo[:len(h.undo)-1]
	h.redo = append(h.redo, t)
	h.sealed = true
	s.restore(t.before)
	return true
}

// Redo re-applies the last undone transaction and reports whether there
// was one.
func (s *InputState) Redo() bool {
	h := &s.hist
	if len(h.redo) == 0 {
		return false
	}
	t := h.redo[len(h.redo)-1]
	h.redo = h.redo[:len(h.redo)-1]
	h.undo = append(h.undo, t)
	h.sealed = true
	s.restore(t.after)
	return true
}

// CanUndo and CanRedo report whether Undo and Redo would do something.
func (s *InputState) CanUndo() bool { return len(s.hist.undo) > 0 }
func (s *InputState) CanRedo() bool { return len(s.hist.redo) > 0 }

// CommitComposition inserts an input method's committed text over the
// selection as one transaction.
func (s *InputState) CommitComposition(text string) bool {
	before := s.snap()
	ok := s.replaceSelection(text)
	s.record(before, "compose")
	return ok
}

// editKind classifies a key for the history.
func (s *InputState) editKind(ev app.KeyEvent) string {
	switch {
	case ev.Ctrl && !ev.Alt && (ev.Rune == 'v' || ev.Rune == 'V'):
		return "paste"
	case ev.Ctrl && !ev.Alt && (ev.Rune == 'x' || ev.Rune == 'X'):
		return "cut"
	case s.hasSelection():
		return "replace" // typing or deleting over a selection: a step of its own
	case !ev.Ctrl && (ev.Key == app.KeyBackspace || ev.Key == app.KeyDelete):
		return "delete"
	case ev.Key == app.KeyNone && ev.Rune >= ' ' && (!ev.Ctrl || ev.Alt),
		ev.Key == app.KeyEnter && s.multiline:
		return "type"
	}
	return "edit"
}

// Key applies one key to the field: undo and redo, else the edit, which
// is recorded in the history.
func (s *InputState) Key(ev app.KeyEvent) {
	if ev.Down && ev.Ctrl && !ev.Alt {
		switch {
		case (ev.Rune == 'z' || ev.Rune == 'Z') && !ev.Shift:
			s.Undo()
			return
		case ev.Rune == 'y' || ev.Rune == 'Y', (ev.Rune == 'z' || ev.Rune == 'Z') && ev.Shift:
			s.Redo()
			return
		}
	}
	if !ev.Down {
		return
	}
	before, kind := s.snap(), s.editKind(ev)
	s.keyEdit(ev)
	s.record(before, kind)
}
