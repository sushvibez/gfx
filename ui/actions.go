package ui

import (
	"fmt"

	"github.com/sushvibez/gfx/app"
)

// Scoped actions (roadmap UI-09): commands a part of the UI offers ("the
// outliner's Delete", "the editor's Select All"), bound to keys through a
// Keymap that can be changed at run time, and dispatched along focus.
//
// The rules:
//
//   - DivEl.Action registers a handler for a named action on that
//     element's subtree. It is in scope while focus is inside the subtree
//     (or nothing has focus at all).
//   - A Keymap maps action names to key sequences. Keymap.Bind replaces an
//     action's sequences: the old ones no longer trigger it.
//   - A key goes to the innermost scope first. A handler returns whether
//     it acted; one that declines (returns false) passes the key outward,
//     and the first ancestor handler for an action bound to the same key
//     runs, once. A handler that acts stops the key there.
//   - A focused text field keeps its text commands: printable characters,
//     the editing and caret keys, and Ctrl+A/C/X/V/Z/Y reach the field, not
//     an action bound to the same key. Other keys (Ctrl+S, F5, Escape) go
//     to the actions as usual.

// Keymap binds action names to key sequences.
type Keymap struct {
	seqs map[string][]KeyCombo
}

// NewKeymap returns an empty keymap.
func NewKeymap() *Keymap { return &Keymap{seqs: map[string][]KeyCombo{}} }

// Bind sets the sequences that trigger an action ("Ctrl+D", "Delete"),
// replacing any it had; none unbinds it.
func (k *Keymap) Bind(action string, seqs ...string) error {
	var cs []KeyCombo
	for _, s := range seqs {
		c, ok := ParseKeySequence(s)
		if !ok {
			return fmt.Errorf("ui: action %q: %q is not a key sequence", action, s)
		}
		cs = append(cs, c)
	}
	if len(cs) == 0 {
		delete(k.seqs, action)
	} else {
		k.seqs[action] = cs
	}
	return nil
}

// Bound reports whether ev presses one of an action's sequences.
func (k *Keymap) Bound(action string, ev app.KeyEvent) bool {
	if k == nil {
		return false
	}
	for _, c := range k.seqs[action] {
		if c.Matches(ev) {
			return true
		}
	}
	return false
}

type actionHandler struct {
	name string
	fn   func() bool
}

// Action registers fn for the named action on this element's subtree. fn
// reports whether it acted; false passes the key to an enclosing scope.
func (d *DivEl) Action(name string, fn func() bool) *DivEl {
	d.rr().actions = append(d.ro().actions, actionHandler{name, fn})
	if m := d.setMeta(); m.id == "" && !m.scope {
		m.actionScope = true // so its focus range is recorded (focus.go)
	}
	return d
}

// SetKeymap installs the keymap actions are dispatched through.
func (u *UI) SetKeymap(k *Keymap) { u.keymap = k }

// Keymap is the installed keymap (nil when none).
func (u *UI) Keymap() *Keymap { return u.keymap }

// textCommand reports whether a focused text field handles ev itself.
func textCommand(ev app.KeyEvent) bool {
	if ev.Ctrl || ev.Alt {
		if ev.Alt {
			return false
		}
		switch ev.Rune {
		case 'a', 'A', 'c', 'C', 'x', 'X', 'v', 'V', 'z', 'Z', 'y', 'Y':
			return true
		}
		switch ev.Key {
		case app.KeyLeft, app.KeyRight, app.KeyHome, app.KeyEnd, app.KeyBackspace, app.KeyDelete:
			return true // word moves and deletes
		}
		return false
	}
	if ev.Rune != 0 {
		return true
	}
	switch ev.Key {
	case app.KeyBackspace, app.KeyDelete, app.KeyLeft, app.KeyRight, app.KeyUp, app.KeyDown, app.KeyHome, app.KeyEnd, app.KeyEnter:
		return true
	}
	return false
}

// dispatchAction runs the innermost in-scope action bound to ev that
// acts, reporting whether one did.
func (u *UI) dispatchAction(ev app.KeyEvent) bool {
	if u.keymap == nil || len(u.ctx.actionScopes) == 0 || !ev.Down {
		return false
	}
	if _, typing := u.focusedEl().(*InputEl); typing && textCommand(ev) {
		return false
	}
	// Scopes in layout order are outer before inner; walk them back to
	// front so the innermost containing focus goes first.
	for i := len(u.ctx.actionScopes) - 1; i >= 0; i-- {
		d := u.ctx.actionScopes[i]
		if u.focusIdx >= 0 && (u.focusIdx < d.fm.start || u.focusIdx >= d.fm.end) {
			continue
		}
		for _, a := range d.ro().actions {
			if u.keymap.Bound(a.name, ev) {
				u.offered = true
				if a.fn() {
					return true
				}
			}
		}
	}
	return false
}
