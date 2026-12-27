package workbench

import (
	"strings"

	"github.com/sushvibez/gfx/ui"

	"github.com/sushvibez/gfx/ui/dock"
)

// ---- a tab over the whole window ------------------------------------------

// expand gives a tab's group the room of the tool windows and the other
// groups, or brings those back as they were. A project keeps it while others
// show; the next start does not.
func (s *Workbench) expand(id string) {
	if s.layout.Expanded() {
		s.restore()
		return
	}
	if s.layout.PlaceOf(id) != dock.Main {
		return
	}
	s.layout.Expand(id)
	s.Redraw()
	s.setFocus(id)
}

func (s *Workbench) restore() {
	s.layout.Restore()
	s.Redraw()
	s.focusShown()
}

// expandItem is expand in a tab's menu.
func (s *Workbench) expandItem(id string) MenuItem {
	label := "Expand"
	if s.layout.Expanded() {
		label = "Back to normal size"
	}
	return MenuItem{Label: label, Icon: "max", Keys: s.keymap.Text("tab.expand"), Run: func() { s.expand(id) }}
}

// ---- a name that is edited where it stands -----------------------------------

// nameEdit is the name that is being edited.
type nameEdit struct {
	key   string
	input *ui.InputState
	end   func(kept bool)
}

// EditName begins to edit a name in place: NameField draws the field where
// the name was. keep gets the new one on Enter, or when the user goes
// elsewhere; Esc gives up, and a name that was not changed is not kept. key
// is the caller's for what is named. One name is edited at a time.
func (s *Workbench) EditName(key, name string, keep func(name string)) {
	if s.naming != nil {
		s.naming.end(true)
	}
	in := ui.NewInput(name)
	in.SelectAll()
	in.RequestFocus()
	e := &nameEdit{key: key, input: in}
	e.end = func(kept bool) {
		if s.naming != e {
			return // it lost the keyboard because it ended
		}
		s.naming = nil
		if now := strings.TrimSpace(in.Text.Get()); kept && now != name {
			keep(now)
		}
		s.Redraw()
	}
	leave := func(kept bool) {
		e.end(kept)
		if s.app != nil && s.app.UI != nil {
			s.app.UI.Focus(nil)
		}
	}
	in.OnSubmit(func(string) { leave(true) })
	in.OnCancel(func() { leave(false) })
	// The toolkit tells of this in the middle of a layout.
	in.OnBlur(func(string) { s.Post(func() { e.end(true) }) })
	s.naming = e
	s.Redraw()
}

// NameField is the field for a name that EditName was called for, nil when
// that is not being edited.
func (s *Workbench) NameField(key string, w float32) ui.Element {
	if s.naming == nil || s.naming.key != key {
		return nil
	}
	return ui.Input(s.naming.input, w).SizePx(12).Border(1, s.colors.Accent).Bg(s.colors.Panel)
}
