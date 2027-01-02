package workbench

import (
	"github.com/sushvibez/gfx/ui"
)

// The Edit menu. Its first entries work on what had the keyboard when the main
// menu was opened: a text field, else the pane, and with a pane that has
// nothing to edit the tab in front. Their keys are not commands: a field, a
// pane and a terminal each take them themselves.

// typingIn is the text field that has the keyboard. pressed: the menu was
// opened by a press, which has just taken the keyboard from the field.
func (s *Workbench) typingIn(pressed bool) *ui.InputState {
	if pressed {
		return s.pressedIn
	}
	if s.app == nil || s.app.UI == nil {
		return nil
	}
	return s.app.UI.FocusedField()
}

// editor is the pane that the Edit menu works on, with its id.
func (s *Workbench) editor() (Editor, string) {
	for _, id := range []string{s.focus, s.frontTab()} {
		if h := s.panes[id]; id != "" && h != nil {
			if e, ok := h.pane.(Editor); ok {
				return e, id
			}
		}
	}
	return nil, ""
}

func (s *Workbench) editMenu() []MenuItem {
	var field *ui.InputState
	if s.bar != nil {
		field = s.bar.field
	}
	pane, id := s.editor()
	own, _ := pane.(interface{ EditKey(ui.EditAction) string }) // it has other keys
	if field != nil {
		own = nil
	}
	tree := s.tree()
	line := func(label, keys string, a ui.EditAction, why string) MenuItem {
		if tree != nil && field == nil { // files, not text
			switch l := tree.all(); {
			case a == ui.EditPaste:
				return tree.pasteItem()
			case a == ui.EditCopy && len(l) > 0:
				return MenuItem{Label: label, Keys: keys, Run: func() { tree.copyOut(l) }}
			case a == ui.EditCut && len(l) > 0 && l[0] != tree.root:
				return MenuItem{Label: label, Keys: keys, Run: func() { tree.cutOut(l) }}
			case a == ui.EditUndo && s.lastMove != nil:
				return s.undoMoveItem()
			}
		}
		var run func()
		if field != nil {
			run = field.EditAction(a)
		}
		// What a field doesn't have, such as "Find...", the pane may.
		if run != nil {
			do := run
			run = func() { do(); field.RequestFocus(); s.Redraw() }
		} else if pane != nil && (field == nil || a >= ui.EditFind) {
			if do := pane.EditAction(a); do != nil {
				run = func() { s.setFocus(id); do(); s.Redraw() }
			}
		}
		if own != nil {
			keys = own.EditKey(a)
		}
		it := MenuItem{Label: label, Keys: keys, Run: run}
		if run == nil {
			it.Disabled, it.Why = true, why
		}
		return it
	}
	const none, noText = "Nothing is selected", "No text here"
	items := []MenuItem{
		line("Undo", "Ctrl+Z", ui.EditUndo, "Nothing to undo"), line("Redo", "Ctrl+Y", ui.EditRedo, "Nothing to redo"), {},
		line("Cut", "Ctrl+X", ui.EditCut, none), line("Copy", "Ctrl+C", ui.EditCopy, none), line("Paste", "Ctrl+V", ui.EditPaste, "Nothing can be typed here"),
		line("Select all", "Ctrl+A", ui.EditSelectAll, noText), {},
		line("Find...", "Ctrl+F", ui.EditFind, noText), line("Replace...", "Ctrl+H", ui.EditReplace, "No text to change here"),
	}
	add := func(ids ...string) {
		for _, id := range ids {
			if c := s.commands[id]; c != nil {
				it := s.commandItem(id)
				if own != nil && !c.Reserved {
					it.Keys = "" // the pane has it
				}
				items = append(items, it)
			}
		}
	}
	add("search.find", "search.replace")
	items = append(items, MenuItem{})
	add("file.goto")
	items = append(items, line("Go to line...", "Ctrl+G", ui.EditGoToLine, noText))
	add("change.next", "change.previous", "change.old")
	if s.commands["notes.add"] != nil {
		items = append(items, MenuItem{})
		add("notes.add")
	}
	for i := range items { // a menu of words: most have no picture
		items[i].Icon = ""
	}
	return items
}
