// Package keys decides who gets a key press in a window of panes: the
// window's own shortcuts, the focused pane or the interface toolkit. A
// focused terminal or 3D view gets every key except a small reserved set,
// so that Ctrl+C, Escape, Tab and the rest mean what they mean there.
//
// It is not the ui package's Keymap, which binds actions to elements inside
// one interface.
package keys

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// Binding is one key sequence of an action.
type Binding struct {
	Action string
	Keys   string // as shown: "Ctrl+Shift+P"
	// Reserved bindings work whatever has focus, a terminal included.
	Reserved bool
	combo    ui.KeyCombo
}

// Map is the set of bindings. No two actions share a sequence.
type Map struct{ list []Binding }

// Bind gives an action a key sequence. It fails, and changes nothing, when
// the text is not a sequence or another action has it.
func (m *Map) Bind(action, seq string, reserved bool) error {
	c, ok := ui.ParseKeySequence(seq)
	if !ok {
		return fmt.Errorf("%q is not a key sequence", seq)
	}
	for _, b := range m.list {
		if b.combo == c {
			if b.Action == action {
				return nil
			}
			return fmt.Errorf("%s is already used by %q", seq, b.Action)
		}
	}
	m.list = append(m.list, Binding{action, seq, reserved, c})
	return nil
}

// Unbind removes an action's sequences.
func (m *Map) Unbind(action string) {
	m.list = slices.DeleteFunc(m.list, func(b Binding) bool { return b.Action == action })
}

// Text is an action's sequences for a menu: the first one, or "".
func (m *Map) Text(action string) string {
	for _, b := range m.list {
		if b.Action == action {
			return b.Keys
		}
	}
	return ""
}

// Reserved lists the sequences a focused pane never sees.
func (m *Map) Reserved() []Binding {
	return slices.DeleteFunc(slices.Clone(m.list), func(b Binding) bool { return !b.Reserved })
}

// Override replaces bindings with the user's (action to sequences; an
// empty list unbinds). It returns one message per entry it could not use.
func (m *Map) Override(user map[string][]string) []string {
	var problems []string
	actions := make([]string, 0, len(user))
	reserved := map[string]bool{}
	for a := range user {
		actions = append(actions, a)
	}
	slices.Sort(actions)
	// All of them give up their keys first, so two actions can swap.
	for _, b := range m.list {
		if _, ok := user[b.Action]; ok && b.Reserved {
			reserved[b.Action] = true
		}
	}
	for _, a := range actions {
		m.Unbind(a)
	}
	for _, a := range actions {
		for _, seq := range user[a] {
			if err := m.Bind(a, seq, reserved[a]); err != nil {
				problems = append(problems, fmt.Sprintf("Shortcut for %s: %v", a, err))
			}
		}
	}
	return problems
}

func (m *Map) find(ev app.KeyEvent) (Binding, bool) {
	// An exact match before one that lets Shift pass (a shifted symbol).
	var loose *Binding
	for i, b := range m.list {
		if b.combo.Matches(ev) {
			if b.combo.Shift == ev.Shift {
				return b, true
			}
			loose = &m.list[i]
		}
	}
	if loose != nil {
		return *loose, true
	}
	return Binding{}, false
}

// Focus is what has the keyboard when a key arrives.
type Focus struct {
	// Popup: a menu, the command palette or a dialog is open. It sees
	// every key first, and what it leaves goes to the toolkit.
	Popup func(app.KeyEvent) bool
	// TextField: a text field has the caret.
	TextField bool
	// Pane is the focused pane's HandleKey, or nil.
	Pane func(app.KeyEvent) bool
	// Do runs an action of the window, reporting false when it cannot run now.
	Do func(action string) bool
}

// dest is who took a key press.
type dest int

const (
	toToolkit dest = iota
	toWindow
	toPane
)

// Router sends each key to one place, and its release after it.
type Router struct {
	Map  *Map
	held map[physical]dest
}

// physical identifies a key for pairing a release with its press.
type physical struct {
	key  app.Key
	rune rune
}

func keyOf(ev app.KeyEvent) physical {
	r := ev.Rune
	if s := []rune(strings.ToLower(string(r))); len(s) == 1 {
		r = s[0]
	}
	return physical{ev.Key, r}
}

// Route delivers a key and reports whether it was used; false means the
// toolkit should have it.
func (r *Router) Route(ev app.KeyEvent, f Focus) bool {
	if r.held == nil {
		r.held = map[physical]dest{}
	}
	k := keyOf(ev)
	if !ev.Down {
		d := r.held[k]
		delete(r.held, k)
		if d == toPane && f.Pane != nil {
			f.Pane(ev)
		}
		return d != toToolkit
	}
	d := r.press(ev, f)
	r.held[k] = d
	return d != toToolkit
}

func (r *Router) press(ev app.KeyEvent, f Focus) dest {
	if f.Popup != nil {
		if f.Popup(ev) {
			return toWindow
		}
		return toToolkit
	}
	b, bound := r.Map.find(ev)
	if bound && b.Reserved && f.Do(b.Action) {
		return toWindow
	}
	if f.TextField && textKey(ev) {
		return toToolkit
	}
	if f.Pane != nil && f.Pane(ev) {
		return toPane
	}
	if bound && !b.Reserved && f.Do(b.Action) {
		return toWindow
	}
	return toToolkit
}

// textKey reports whether a text field uses the key itself: typing, moving
// the caret, and the clipboard and undo shortcuts.
func textKey(ev app.KeyEvent) bool {
	if ev.Alt && !ev.Ctrl {
		return false
	}
	if ev.Ctrl && !ev.Alt {
		if strings.ContainsRune("acvxyzACVXYZ", ev.Rune) && ev.Rune != 0 {
			return true
		}
		switch ev.Key {
		case app.KeyLeft, app.KeyRight, app.KeyHome, app.KeyEnd, app.KeyBackspace, app.KeyDelete:
			return true
		}
		return false
	}
	return ev.Rune != 0 || ev.Key != app.KeyNone && ev.Key < app.KeyF1
}
