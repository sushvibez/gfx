package ui

import (
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
)

// Text undo and redo (roadmap UI-15), one history per InputState, so a
// single-line field and a text area behave the same.
//
// The rules:
//
//   - Every change to the text from the user is a transaction holding what
//     changed and the caret and selection before and after it. Undo (Ctrl+Z)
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

// transaction is one step of the history. It holds what changed, not the
// texts, which for a long document would be two copies of it a step.
type transaction struct {
	kind string // "type", "delete", or an explicit one ("paste", ...)
	// gap is what happened to the text since the step before (nothing, but
	// for a program that set Text meanwhile), and edit the step itself.
	gap, edit     textDelta
	before, after selSnap
}

// selSnap is the caret and the other end of the selection.
type selSnap struct{ caret, anchor int }

// textDelta turns one text into another: at byte pos, removed becomes
// inserted.
type textDelta struct {
	pos               int
	removed, inserted string
}

// deltaOf is what turns a into b.
func deltaOf(a, b string) textDelta {
	if a == b {
		return textDelta{}
	}
	n := min(len(a), len(b))
	pre := 0
	for pre < n && a[pre] == b[pre] {
		pre++
	}
	post := 0
	for post < n-pre && a[len(a)-1-post] == b[len(b)-1-post] {
		post++
	}
	// Copies: a part of a or b would keep the whole of it in memory.
	return textDelta{pre, strings.Clone(a[pre : len(a)-post]), strings.Clone(b[pre : len(b)-post])}
}

func (d textDelta) apply(a string) string {
	if d.removed == "" && d.inserted == "" {
		return a
	}
	return a[:d.pos] + d.inserted + a[d.pos+len(d.removed):]
}

func (d textDelta) revert(b string) string {
	return textDelta{d.pos, d.inserted, d.removed}.apply(b)
}

// then is d followed by next, when next goes on where d ended, as typing
// and deleting do.
func (d textDelta) then(next textDelta) (both textDelta, ok bool) {
	end := d.pos + len(d.inserted)
	switch {
	case next.pos >= d.pos && next.pos+len(next.removed) <= end: // inside what d put in
		at := next.pos - d.pos
		d.inserted = d.inserted[:at] + next.inserted + d.inserted[at+len(next.removed):]
	case next.pos+len(next.removed) == d.pos && next.inserted == "": // just before it
		d.pos, d.removed = next.pos, next.removed+d.removed
	case next.pos == end && next.inserted == "": // just after it
		d.removed += next.removed
	default:
		return d, false
	}
	return d, true
}

type history struct {
	undo, redo []transaction
	text       string // the text after the last step of undo
	sealed     bool   // the last transaction takes no more typing
}

const maxUndo = 200

func (s *InputState) snap() textSnap { return textSnap{s.Text.Get(), s.caret, s.anchor} }

func (t textSnap) sel() selSnap { return selSnap{t.caret, t.anchor} }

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
	edit := deltaOf(before.text, now.text)
	was := h.text
	h.text = now.text
	if n := len(h.undo); n > 0 && !h.sealed && (kind == "type" || kind == "delete") {
		if t := &h.undo[n-1]; t.kind == kind && t.after == before.sel() && was == before.text {
			both, ok := t.edit.then(edit)
			if !ok { // in a run of one character the place is not certain
				both = deltaOf(t.edit.revert(was), now.text)
			}
			t.edit, t.after = both, now.sel()
			return
		}
	}
	t := transaction{kind: kind, edit: edit, before: before.sel(), after: now.sel()}
	if len(h.undo) > 0 {
		t.gap = deltaOf(was, before.text)
	}
	h.undo = append(h.undo, t)
	if len(h.undo) > maxUndo {
		h.undo = slices.Delete(h.undo, 0, 1)
	}
	h.sealed = kind != "type" && kind != "delete"
}

func (s *InputState) restore(text string, at selSnap) {
	s.Text.Set(text)
	s.caret, s.anchor = at.caret, at.anchor
	if s.onEdit != nil {
		s.onEdit(text)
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
	text := t.edit.revert(h.text)
	h.text = t.gap.revert(text)
	s.restore(text, t.before)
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
	h.text = t.edit.apply(t.gap.apply(h.text))
	s.restore(h.text, t.after)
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
