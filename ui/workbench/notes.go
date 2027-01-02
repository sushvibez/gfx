package workbench

import (
	"fmt"
	"strings"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

// Notes is a pad to write in while something else is at work, one for each
// project: plain text that saves itself in the program's settings folder,
// and that can be sent somewhere in one piece. What was sent is kept below.

// NotesOptions says where notes can go.
type NotesOptions struct {
	Keys string    // the shortcut that opens it
	Slot dock.Slot // the rail its icon is on; Left if empty
	// Docked opens it at that side. Without it, it opens as a tab.
	Docked bool

	// Send is the button's label ("Send to the chat"). Without it nothing
	// can be sent.
	Send string
	// SendHint stands beside the button: what happens then.
	SendHint string
	// Targets are the places a text can be sent to now. With more than one
	// the user chooses from a menu.
	Targets func(*Workbench) []NoteTarget
	// NoTarget is said when there is none.
	NoTarget string
	// Actions are more buttons beside it, those that can be used now.
	Actions func(*Workbench) []NoteAction
	// OpenLink shows what an action has made, also after a restart.
	OpenLink func(*Workbench, NoteLink)
	// Hint stands in the empty pad.
	Hint string
}

// NoteTarget is a place to send a text to.
type NoteTarget struct {
	Name, Detail string
	Icon         string // in the menu, "" for none
	Current      bool   // the one the user worked with last
	// Send takes the text and calls done once, on the UI goroutine, at once
	// or later. After an error the text stays in the pad and the error is
	// shown with an offer to copy it.
	Send func(text string, done func(error))
}

// ToolNotes is the id of the tool that NotesTool makes.
const ToolNotes = "notes"

// NotesTool is the notes pad. It opens from an icon on a rail.
func NotesTool(o NotesOptions) Tool {
	if o.Slot == "" {
		o.Slot = dock.Left
	}
	return Tool{ID: ToolNotes, Title: "Notes", Icon: "notes", Slot: o.Slot, Tab: !o.Docked, Keys: o.Keys, notes: &o,
		New: func(c Context) (Pane, error) { return &notesPane{s: c.Shell, n: c.Shell.pad()}, nil }}
}

const (
	noteRest = 800 * time.Millisecond // typing has stopped
	noteLate = 5 * time.Second        // it has not, but this is long enough
)

// pad is a project's notes. It is there whether or not the pane is.
type pad struct {
	s       *Workbench
	project string
	o       NotesOptions
	file    *noteFile
	state   *ui.InputState

	since   time.Time // the first change that is not saved; zero for none
	timer   *time.Timer
	failed  string // why it is not saved
	notice  string // what the user should know
	refused string // the text that could not be sent, to copy
	sending bool
	menuAt  [2]float32 // below the button

	sent     []sentNote
	ids      int
	sentOpen bool
	scroll   ui.ScrollState

	links      []NoteLink // the latest at the end
	linkScroll ui.ScrollState
	standing   []NoteLink // those of the text standsIn, so as not to look in every frame
	standsIn   *string
}

// pad is the notes of the open project.
func (s *Workbench) pad() *pad {
	if s.notes != nil && s.notes.project == s.project {
		return s.notes
	}
	s.saveNotes()
	n := &pad{s: s, project: s.project, file: s.cfg.notes(s.project), state: ui.NewInput("").Multiline()}
	if t := s.tools[ToolNotes]; t != nil && t.notes != nil {
		n.o = *t.notes
	}
	s.notes = n
	n.state.OnEdit(func(string) { n.changed() })
	n.state.OnBlur(func(string) { n.save() })
	if n.o.Send != "" {
		n.state.OnSubmit(func(string) { n.send(nil) })
	}
	text, err := n.file.read()
	if err != nil {
		n.failed = "The saved notes could not be read: " + err.Error()
	}
	n.file.base = text
	n.state.SetText(text)
	n.readSent()
	n.readLinks()
	return n
}

func (n *pad) readSent() {
	list, err := n.file.history()
	if err != nil {
		n.notice = "What was sent could not be read: " + err.Error()
	}
	if n.file.sent != "" {
		n.sent = nil
		for _, x := range list {
			n.keep(x)
		}
	}
}

func (n *pad) keep(x sentNote) {
	n.ids++
	x.id = n.ids
	n.sent = append(n.sent, x)
	n.sent = n.sent[max(len(n.sent)-sentShown, 0):]
}

// ---- saving -------------------------------------------------------------

func (n *pad) changed() {
	if n.since.IsZero() {
		n.since = time.Now()
	} else if time.Since(n.since) > noteLate {
		n.save()
		return
	}
	if n.timer == nil {
		n.timer = time.AfterFunc(noteRest, func() { n.s.Post(n.save) })
	} else {
		n.timer.Reset(noteRest)
	}
}

// save writes what is not written yet.
func (n *pad) save() {
	if n.since.IsZero() {
		return
	}
	if n.timer != nil {
		n.timer.Stop()
	}
	theirs, err := n.file.save(n.state.Text.Get())
	if theirs {
		n.notice = "Another window changed these notes too. Its text is under Sent."
		n.readSent()
	}
	if err != nil {
		n.failed = "The notes are not saved: " + err.Error()
		n.timer = nil // tried again after the next change, or when it is left
	} else {
		n.failed, n.since = "", time.Time{}
	}
	n.s.Redraw()
}

// refresh takes over what another window has written, unless there is
// something here that is not saved: then save sorts it out.
func (n *pad) refresh() {
	n.readLinks()
	if !n.since.IsZero() || n.sending {
		return
	}
	text, err := n.file.read()
	if err != nil || text == n.file.base {
		return
	}
	n.file.base = text
	at := n.state.Caret()
	if at == len([]rune(n.state.Text.Get())) {
		at = len([]rune(text))
	}
	n.state.SelectAll()
	n.state.ReplaceSelection(text) // Undo brings the old text back
	n.state.Select(at, at)
	if n.timer != nil {
		n.timer.Stop()
	}
	n.since = time.Time{} // it is what is on disk
	n.readSent()
	n.s.Redraw()
}

// saveNotes saves the notes now, if they are not.
func (s *Workbench) saveNotes() {
	if s.notes != nil {
		s.notes.save()
	}
}

// ---- sending ------------------------------------------------------------

// chosen is the selection, or everything if nothing is selected.
func (n *pad) chosen() (text string, from, end int) {
	from, end = n.state.Selection()
	if text = n.state.SelectedText(); strings.TrimSpace(text) == "" {
		text = n.state.Text.Get()
		from, end = 0, len([]rune(text))
	}
	return text, from, end
}

// send sends the selection, or everything, to a target; nil lets the user
// choose if there are several.
func (n *pad) send(to *NoteTarget) {
	s := n.s
	if n.sending {
		return
	}
	n.notice, n.refused = "", ""
	defer func() {
		if s.focus == ToolNotes { // the target has not taken the keyboard
			n.state.RequestFocus() // back from the button
		}
		s.Redraw()
	}()
	text, from, end := n.chosen()
	if strings.TrimSpace(text) == "" {
		n.notice = "There is nothing to send yet."
		return
	}
	if to == nil {
		var list []NoteTarget
		if n.o.Targets != nil {
			list = n.o.Targets(s)
		}
		switch len(list) {
		case 0:
			n.notice = n.o.NoTarget
			if n.notice == "" {
				n.notice = "There is nowhere to send it to."
			}
			return
		case 1:
			to = &list[0]
		default:
			items := []MenuItem{{Label: n.o.Send}}
			for _, t := range list {
				items = append(items, MenuItem{Label: t.Name, Icon: t.Icon, Detail: t.Detail, Checked: t.Current, Run: func() { n.send(&t) }})
			}
			s.OpenMenu(n.menuAt[0], n.menuAt[1], items)
			return
		}
	}
	n.save()
	n.sending = true
	answered := false
	to.Send(strings.Trim(text, "\n"), func(err error) {
		if answered {
			return
		}
		answered, n.sending = true, false
		defer s.Redraw()
		if err != nil {
			n.notice, n.refused = "Not sent. "+err.Error(), text
			s.Say(n.notice)
			if s.focus != ToolNotes {
				s.Open(ToolNotes) // the target came to the front; the reason and the text are here
			}
			return
		}
		x := sentNote{Time: time.Now(), To: to.Name, Text: strings.Trim(text, "\n")}
		if err := n.file.add(x); err != nil {
			n.notice = "It was sent, but could not be kept under Sent, so it stays here: " + err.Error()
			return
		}
		n.keep(x)
		n.take(text, from, end)
		s.Say("Pasted into " + to.Name)
	})
}

// take removes a text that was sent, if the user has not changed it since.
func (n *pad) take(text string, from, end int) {
	all := []rune(n.state.Text.Get())
	if end > len(all) || string(all[from:end]) != text {
		n.notice = "The notes changed while they were sent, so the text stays here."
		return
	}
	n.state.Select(from, end)
	n.state.ReplaceSelection("")
	n.save()
}

// add puts a text at the end.
func (n *pad) add(text string) {
	old := n.state.Text.Get()
	if old != "" && !strings.HasSuffix(old, "\n") {
		text = "\n" + text
	}
	n.state.AppendText(text)
	if !n.state.HasFocus() { // what is typed next goes below it
		end := len([]rune(n.state.Text.Get()))
		n.state.Select(end, end)
	}
	n.save()
}

// AddToNotes puts a text at the end of the project's notes, quoted, below
// the place it is from ("ui/text.go:12-14"), which may be "". It saves them,
// and reports false when the program has no notes.
func (s *Workbench) AddToNotes(where, text string) bool {
	if s.tools[ToolNotes] == nil {
		return false
	}
	var b strings.Builder
	if where != "" {
		b.WriteString(where + "\n")
	}
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	for line := range strings.SplitSeq(strings.Trim(text, "\n"), "\n") {
		b.WriteString(strings.TrimRight("> "+line, " ") + "\n")
	}
	n := s.pad()
	n.add(b.String())
	if n.failed != "" {
		s.Say(n.failed)
	} else {
		s.Say("Added to the notes")
	}
	return true
}

// Selecter is a Pane that text can be selected in: the text, and where it is
// from, for the notes.
type Selecter interface{ Selection() (where, text string) }

// selected is the selection of the pane with the keyboard.
func (s *Workbench) selected() (where, text string) {
	if h := s.panes[s.focus]; h != nil && s.focus != ToolNotes {
		if p, ok := h.pane.(Selecter); ok {
			return p.Selection()
		}
	}
	return "", ""
}

// notesCommand is added with the tool.
func (s *Workbench) notesCommand() Command {
	return Command{ID: "notes.add", Title: "Add selection to notes", Icon: "notes", Keys: "Ctrl+Shift+N", Reserved: true,
		Enabled: func() bool { _, text := s.selected(); return text != "" }, Why: func() string { return "Nothing is selected" },
		Run: func() { s.AddToNotes(s.selected()) }}
}

// ---- the pane -----------------------------------------------------------

type notesPane struct {
	s *Workbench
	n *pad

	x, y   float32 // the pointer
	button *ui.DivEl
	build  uint64
}

func (p *notesPane) ID() string                  { return ToolNotes }
func (p *notesPane) Title() string               { return "Notes" }
func (p *notesPane) HandleKey(app.KeyEvent) bool { return false } // the text field has them

func (p *notesPane) SetFocused(on bool) {
	if on {
		p.n.refresh()
		p.n.state.RequestFocus()
	} else {
		p.n.save()
	}
}

func (p *notesPane) Frame(_ float32, mouse []app.MouseEvent) {
	for _, m := range mouse {
		if m.Kind != app.MouseCancel {
			p.x, p.y = m.X, m.Y
		}
	}
}

// Busy: a last try to save, and the word if it fails.
func (p *notesPane) Busy() string {
	p.n.save()
	if p.n.since.IsZero() {
		return ""
	}
	return p.n.failed
}

func (p *notesPane) Close() error { p.n.save(); return nil }

func (p *notesPane) Status() string {
	switch {
	case p.n.failed != "":
		return p.n.failed
	case !p.n.since.IsZero():
		return "Saves when you stop typing"
	}
	return "Saved"
}

func (p *notesPane) View() ui.Element {
	s, n, c := p.s, p.n, p.s.colors
	if p.build != 0 && p.build+1 < s.build {
		n.refresh() // it was out of sight
	}
	p.build = s.build
	w, h := max(s.partW, 120), max(s.partH, 100)

	bar := ui.Div().Row().W(w).H(42).PadXY(12, 0).Gap(10).ItemsCenter()
	room := w - 24
	acts := p.actions()
	after := "" // what is said beside the buttons
	if n.o.Send != "" {
		label, hint := n.o.Send, n.o.SendHint
		if n.sending {
			label = "Sending..."
		} else if strings.TrimSpace(n.state.SelectedText()) != "" {
			hint = "Only the selected text."
		}
		var b *ui.DivEl
		// The other buttons need the width of an icon at least.
		short, tip := s.elide(label, max(room-46-38*float32(len(acts)), 30)), n.o.SendHint
		b = s.outlineButton("up", short, func() { n.send(nil) }).Role(ui.RoleButton, label)
		if short != label {
			tip = label + ". " + tip
		}
		n.menuAt = [2]float32{12, 100}
		if r := p.button; r != nil {
			n.menuAt = [2]float32{r.Rect().X, r.Rect().Y + r.Rect().H + 4}
		}
		p.button = b
		room -= s.textWidth(short) + 60
		after = hint
		if len(acts) > 0 { // beside another button it would seem to be about that one
			s.tip(b, tip)
			if after == n.o.SendHint {
				after = ""
			}
		}
		bar.Children(b)
	}
	for _, a := range acts {
		// In a narrow panel the icon has to do.
		if wide := s.textWidth(a.Label) + 56; wide <= room {
			bar.Children(s.tip(s.outlineButton(a.Icon, a.Label, func() { n.act(a) }), a.Hint))
			room -= wide
		} else {
			bar.Children(s.button(a.Icon, a.Label, 28, c.Icon, func() { n.act(a) }))
			room -= 38
		}
	}
	if after != "" && room > 60 {
		bar.Children(s.tip(ui.Div().Children(s.text(s.elide(after, room), c.Muted)), after))
	}
	h -= 42

	var note ui.Element
	if text := n.notice; text != "" || n.failed != "" {
		if n.failed != "" {
			text = n.failed
		}
		line := ui.Div().Row().W(w).PadXY(12, 0).H(34).Gap(8).ItemsCenter()
		room := w - 24 - 30
		if n.refused != "" {
			room -= 80
		}
		line.Children(Icon("warning", 16, c.Yellow), s.tip(ui.Div().Children(s.text(s.elide(text, max(room-24, 40)), c.Text)), text), ui.Div().Grow())
		if n.refused != "" {
			line.Children(s.outlineButton("", "Copy", func() { ui.CopyText(n.refused) }))
		}
		if n.failed == "" {
			line.Children(s.button("close", "Hide this message", 24, c.Icon, func() { n.notice, n.refused = "", ""; n.state.RequestFocus(); s.Redraw() }))
		}
		note = line
		h -= 34
	}

	links, lh := p.linksView(w)
	h -= lh

	var below ui.Element
	if len(n.sent) > 0 {
		sh := float32(30)
		if n.sentOpen {
			sh = max(min(h*0.5, 420), 90)
		}
		below = p.sentView(w, sh)
		h -= sh
	}

	area := ui.TextArea(n.state, w-8, max(h-8, 40)).SizePx(fontPx+1).Bg(c.Panel).Border(0, c.Panel).Accent(c.Panel).TextColor(c.Text)
	if n.o.Hint != "" {
		area.Placeholder(s.elide(n.o.Hint, w-40), c.Faint)
	}
	pad := ui.Div().Col().W(w).PadXY(4, 4).Children(area).OnSecondaryClick(func() { s.OpenMenu(p.x, p.y, p.menu()) })
	col := ui.Div().Col().W(w).Children(pad)
	if links != nil {
		col.Children(links)
	}
	if note != nil {
		col.Children(note)
	}
	col.Children(bar)
	if below != nil {
		col.Children(below)
	}
	return col
}

func (p *notesPane) menu() []MenuItem {
	n := p.n
	key := func(r rune) func() {
		return func() {
			n.state.Key(app.KeyEvent{Down: true, Ctrl: true, Rune: r})
			n.state.RequestFocus()
			n.s.Redraw()
		}
	}
	none := n.state.SelectedText() == ""
	items := []MenuItem{{Label: "Cut", Keys: "Ctrl+X", Disabled: none, Run: key('x')}, {Label: "Copy", Keys: "Ctrl+C", Disabled: none, Run: key('c')},
		{Label: "Paste", Keys: "Ctrl+V", Run: key('v')}, {Label: "Select all", Keys: "Ctrl+A", Run: key('a')}, {},
		{Label: "Undo", Keys: "Ctrl+Z", Disabled: !n.state.CanUndo(), Run: key('z')}, {Label: "Redo", Keys: "Ctrl+Y", Disabled: !n.state.CanRedo(), Run: key('y')}}
	acts := p.actions()
	if n.o.Send != "" || len(acts) > 0 {
		items = append(items, MenuItem{})
	}
	if n.o.Send != "" {
		items = append(items, MenuItem{Label: n.o.Send, Keys: "Ctrl+Enter", Run: func() { n.send(nil) }})
	}
	for _, a := range acts {
		items = append(items, MenuItem{Label: a.Label, Icon: a.Icon, Run: func() { n.act(a) }})
	}
	return items
}

func (p *notesPane) actions() []NoteAction {
	if p.n.o.Actions == nil {
		return nil
	}
	return p.n.o.Actions(p.s)
}

// sentView lists what was sent, the latest first.
func (p *notesPane) sentView(w, h float32) ui.Element {
	s, n, c := p.s, p.n, p.s.colors
	icon := "right"
	if n.sentOpen {
		icon = "down"
	}
	head := ui.Div().Row().W(w).H(29).PadXY(10, 0).Gap(4).ItemsCenter().HoverBg(c.Hover).
		OnClick(func() { n.sentOpen = !n.sentOpen; n.state.RequestFocus(); s.Redraw() }).Role(ui.RoleButton, "Sent").
		Children(Icon(icon, 14, c.Muted), s.text(fmt.Sprintf("Sent (%d)", len(n.sent)), c.Muted))
	col := ui.Div().Col().W(w).H(h).Clip().BorderTop(1, c.Line).Children(head)
	if !n.sentOpen {
		return col
	}
	list := ui.Div().Col().W(w).Padding(0, 14, 10, 14).Gap(10)
	for i := len(n.sent) - 1; i >= 0; i-- {
		x := &n.sent[i]
		id := x.id
		at := func() *sentNote { // the list may have moved
			for i := range n.sent {
				if n.sent[i].id == id {
					return &n.sent[i]
				}
			}
			return &sentNote{}
		}
		text, cut := start(x.Text, 6, 500)
		if x.open {
			text = x.Text
		}
		title := x.Time.Local().Format("2 Jan 2006 15:04") + "   " + x.To
		row := ui.Div().Row().W(w-28).H(26).Gap(4).ItemsCenter().
			Children(s.text(s.elide(title, max(w-28-190, 60)), c.Muted), ui.Div().Grow())
		if cut {
			label := "Show all"
			if x.open {
				label = "Show less"
			}
			row.Children(p.link(label, func() { e := at(); e.open = !e.open }))
		}
		row.Children(p.link("Bring back", func() { n.add(at().Text + "\n") }),
			p.link("Copy", func() { ui.CopyText(at().Text) }))
		list.Children(ui.Div().Col().Children(row, ui.Wrapped(text, c.Faint, w-28).SizePx(fontPx)))
	}
	return col.Children(ui.Scroll(&n.scroll).W(w).H(h - 30).AutoHideBar().Children(list))
}

func (p *notesPane) link(label string, run func()) ui.Element {
	c := p.s.colors
	return ui.Div().Row().H(22).PadXY(6, 0).Rounded(4).ItemsCenter().HoverBg(c.Hover).Role(ui.RoleButton, label).
		OnClick(func() { run(); p.n.state.RequestFocus(); p.s.Redraw() }).Children(p.s.text(label, c.Blue))
}

// start is the first lines of a text, and whether that is not all.
func start(text string, lines, runes int) (string, bool) {
	n, breaks := 0, 0
	for i, r := range text {
		if r == '\n' {
			breaks++
		}
		if breaks == lines || n == runes {
			return strings.TrimRight(text[:i], "\n") + " ...", true
		}
		n++
	}
	return text, false
}
