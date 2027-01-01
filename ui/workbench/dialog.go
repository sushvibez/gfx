package workbench

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// dialog is the open modal: a question, or the folder picker.
type dialog struct {
	title, text, yes string // a line of the text can be listed
	run              func()
	// undo takes back what the dialog has already done, when it is cancelled.
	undo func()
	// others are more answers that also go ahead ("Don't save"); Cancel is
	// always there.
	others []Choice
	// careful: Enter cancels, unless the user has gone to the other button,
	// which is chosen then.
	careful, chosen bool

	// check is asked before run: what is wrong shows, and the dialog stays.
	check func() string
	wrong string

	folder   *folderPick
	view     func(width float32) ui.Element // something to read, with only one button
	both     bool                           // view has Cancel too
	single   bool                           // the text has only one button
	typing   bool                           // view has a text field, which gets the keys
	key      func(app.Key) bool             // of view, before anything else
	line     *ui.InputState                 // of Prompt
	more     func(width float32) ui.Element // below the text
	settings *settingsView
	wide     bool           // view has much in it
	runs     *runEditor     // that view shows
	ask      []askPart      // that view shows
	scroll   ui.ScrollState // of ask
}

// listed begins a line of a dialog's text that is one of a list.
const listed = "\t"

// Prompt asks for a line of text, which starts as value; run gets it when
// the button that says yes is pressed, or Enter.
func (s *Workbench) Prompt(title, text, value, yes string, run func(string)) {
	in := ui.NewInput(value)
	in.SelectAll()
	s.Ask(title, text, yes, func() { run(strings.TrimSpace(in.Text.Get())) })
	s.dialog.line = in
}

// PromptValid is Prompt for a line that can be wrong: check says what is, and
// the question stays with that until it says "".
func (s *Workbench) PromptValid(title, text, value, yes string, check func(string) string, run func(string)) {
	s.Prompt(title, text, value, yes, run)
	d := s.dialog
	d.check = func() string { return check(strings.TrimSpace(d.line.Text.Get())) }
}

// Ask puts a question; run answers yes, whose button says yes.
func (s *Workbench) Ask(title, text, yes string, run func()) {
	s.menu, s.bar, s.palette = nil, nil, nil
	s.dialog = &dialog{title: title, text: text, yes: yes, run: run}
	s.Redraw()
}

// AskCareful is Ask for what can't simply be undone: Cancel is what Enter
// does, and Tab or an arrow goes to the other button.
func (s *Workbench) AskCareful(title, text, yes string, run func()) {
	s.Ask(title, text, yes, run)
	s.dialog.careful = true
}

// Choice is an answer to a question: its button and what it does.
type Choice struct {
	Label string
	Run   func()
}

// Choose puts a question with several answers that all go ahead, beside
// Cancel, which does nothing. Enter gives the first.
func (s *Workbench) Choose(title, text string, first Choice, others ...Choice) {
	s.Ask(title, text, first.Label, first.Run)
	s.dialog.others = others
}

func (s *Workbench) closeDialog() {
	s.dialog = nil
	if s.app != nil && s.app.UI != nil {
		s.app.UI.Focus(nil)
	}
	s.Redraw()
}

// cancelDialog is Esc, Cancel and a click beside the dialog.
func (s *Workbench) cancelDialog() {
	d := s.dialog
	s.closeDialog()
	if d != nil && d.undo != nil {
		d.undo()
	}
}

func (s *Workbench) acceptDialog() {
	d := s.dialog
	if d.folder != nil {
		path := strings.TrimSpace(d.folder.input.Text.Get())
		if path == "" {
			return
		}
		s.closeDialog()
		d.folder.run(path)
		return
	}
	if d.check != nil {
		if d.wrong = d.check(); d.wrong != "" {
			s.Redraw()
			return
		}
	}
	s.closeDialog()
	d.run()
}

func (s *Workbench) dialogKey(ev app.KeyEvent) bool {
	d := s.dialog
	if d.key != nil && ev.Down && d.key(ev.Key) {
		return true
	}
	switch ev.Key {
	case app.KeyEscape:
		s.cancelDialog()
	case app.KeyEnter:
		if d.typing && s.newLine(ev) {
			return false
		}
		if d.careful && !d.chosen {
			s.cancelDialog()
			break
		}
		s.acceptDialog()
	case app.KeyTab, app.KeyLeft, app.KeyRight:
		if d.careful {
			if ev.Down {
				d.chosen = !d.chosen
				s.Redraw()
			}
			break
		}
		fallthrough
	default:
		return d.folder == nil && d.line == nil && !d.typing // the field takes the rest
	}
	return true
}

func (s *Workbench) dialogView() ui.Element {
	c, d := s.colors, s.dialog
	w := min(440, s.w-24)
	if d.settings != nil {
		w = min(960, s.w-24)
	}
	if d.folder != nil || d.view != nil || len(d.others) > 1 {
		w = min(560, s.w-24)
	}
	if d.wide {
		w = min(820, s.w-24)
	}
	// All buttons are in sight: in a wider box, or else below each other.
	need := 28 + s.textWidth(d.yes) + 8 + 28 + s.textWidth("Cancel")
	for _, x := range d.others {
		need += 8 + 28 + s.textWidth(x.Label)
	}
	w = max(w, min(need+36, s.w-24))
	stacked := need > w-36
	box := ui.Div().Col().W(w).P(18).Gap(12).Rounded(10).Bg(c.Popup).Border(1, c.PopupLine).Shadow(28, 0, 10, ui.RGBA{A: 0.45})
	box.Children(s.heading(d.title))
	switch {
	case d.settings != nil:
		box.Children(s.settingsPages(d.settings, w-36))
	case d.folder != nil:
		s.folderView(box, d.folder, w-36)
	case d.view != nil:
		box.Children(d.view(w - 36))
	default:
		var list *ui.DivEl // the lines of a list are close together
		for _, line := range strings.Split(d.text, "\n") {
			item, ok := strings.CutPrefix(line, listed)
			switch {
			case line == "": // the parts have room between them anyhow
			case !ok:
				list = nil
				box.Children(ui.Wrapped(line, c.Muted, w-36).SizePx(fontPx))
			default:
				if list == nil {
					list = ui.Div().Col().Gap(3).Padding(0, 0, 0, 12)
					box.Children(list)
				}
				list.Children(ui.Wrapped(item, c.Text, w-48).SizePx(fontPx))
			}
		}
	}
	if d.line != nil {
		box.Children(ui.Input(d.line, w-36).SizePx(fontPx).Border(1, c.Outline).Bg(c.Panel).Focus())
	}
	if d.more != nil {
		box.Children(d.more(w - 36))
	}
	if d.wrong != "" {
		box.Children(ui.Div().Role(ui.RoleStaticText, d.wrong).Children(ui.Wrapped(d.wrong, c.Red, w-36).SizePx(fontPx)))
	}
	filled := func(label string, run func()) *ui.DivEl {
		return ui.Div().Row().H(28).PadXY(14, 0).Rounded(5).ItemsCenter().Bg(c.Accent).OnClick(run).
			Role(ui.RoleButton, label).Children(s.text(label, c.OnAccent))
	}
	yes := filled(d.yes, s.acceptDialog)
	row := ui.Div().Row().Gap(8).Padding(4, 0, 0, 0).Children(ui.Div().Grow())
	if stacked {
		row = ui.Div().Col().Gap(8).Padding(4, 0, 0, 0)
	}
	switch {
	case d.view != nil && !d.both || d.single:
	case d.careful && !d.chosen:
		row.Children(filled("Cancel", s.cancelDialog))
		yes = s.outlineButton("", d.yes, s.acceptDialog)
	default:
		row.Children(s.outlineButton("", "Cancel", s.cancelDialog))
	}
	for i := len(d.others) - 1; i >= 0; i-- { // the first is next to yes
		x := d.others[i]
		row.Children(s.outlineButton("", x.Label, func() { s.closeDialog(); x.Run() }))
	}
	box.Children(row.Children(yes))
	return ui.Modal(box, c.Shade, s.cancelDialog)
}

// ---- folder picker ------------------------------------------------------

// folderPick is the workbench's folder picker: the toolkit has a system dialog
// for files only. It lists one folder at a time, and only when asked to go
// there.
type folderPick struct {
	input *ui.InputState
	dir   string
	names []string
	err   string
	run   func(path string)
	list  ui.ListState
}

// web: the program runs in a browser, which has no folders to open.
const web = runtime.GOOS == "js"

func (s *Workbench) canPickFolder() bool { return !web || s.opts.PickFolder != nil }

// offerFolder is Empty with a button that opens a folder.
func (s *Workbench) offerFolder(title, hint string) ui.Element {
	if !s.canPickFolder() {
		return s.Empty(title, "Folders need the desktop program.", "", nil)
	}
	return s.Empty(title, hint, "Open folder", s.pickFolder)
}

func (s *Workbench) pickFolder() {
	start := s.besideProject()
	if start == "" {
		start, _ = os.Getwd()
	}
	s.ChooseFolder("Open project", "Open", start, s.OpenProject)
}

// ChooseFolder asks for a folder, beginning in start; run gets it when the
// button that says yes is pressed. It need not exist: the user may type.
func (s *Workbench) ChooseFolder(title, yes, start string, run func(path string)) {
	if s.opts.PickFolder != nil {
		if p, ok := s.opts.PickFolder(); ok {
			run(p)
		}
		return
	}
	f := &folderPick{input: ui.NewInput(start), run: run}
	s.menu, s.bar, s.palette = nil, nil, nil
	s.dialog = &dialog{title: title, yes: yes, folder: f}
	s.goFolder(f, start)
}

// goFolder lists a folder's folders.
func (s *Workbench) goFolder(f *folderPick, dir string) {
	f.dir = dir
	f.input.SetText(dir)
	f.names, f.err = nil, ""
	s.Redraw()
	if cloudSynced(dir, cloudRoots()) {
		f.err = "This folder is synced to a cloud drive, so its content is not listed."
		return
	}
	s.background(func() func() {
		des, err := os.ReadDir(dir)
		var names []string
		for _, d := range des {
			if d.IsDir() && !strings.HasPrefix(d.Name(), ".") {
				names = append(names, d.Name())
			}
		}
		slices.SortFunc(names, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
		return func() {
			if f.dir != dir {
				return
			}
			f.names = names
			if err != nil {
				f.err = "Could not read this folder: " + err.Error()
			}
			f.list.SetOffset(0)
		}
	})
}

func (s *Workbench) folderView(box *ui.DivEl, f *folderPick, w float32) {
	c := s.colors
	box.Children(ui.Div().Row().Gap(6).ItemsCenter().Children(
		ui.Input(f.input, w-68).SizePx(fontPx).Border(1, c.Outline).Bg(c.Panel).Focus(),
		s.button("up", "Parent folder", 28, c.Icon, func() {
			if up := filepath.Dir(f.dir); up != f.dir {
				s.goFolder(f, up)
			}
		}),
		s.button("right", "Go to the typed folder", 28, c.Icon, func() { s.goFolder(f, strings.TrimSpace(f.input.Text.Get())) })))
	h := min(280, s.h-220)
	inner := ui.Div().Col().Size(w, h).Rounded(6).Border(1, c.PopupLine).Bg(c.Panel).P(4).Clip()
	switch {
	case f.err != "":
		inner.Children(s.Empty(f.err, "", "", nil))
	case len(f.names) == 0:
		inner.Children(s.Empty("No folders in here.", "", "", nil))
	default:
		inner.Children(ui.List(&f.list, 26, len(f.names), func(i int) ui.Element {
			path := filepath.Join(f.dir, f.names[i])
			row := ui.Div().Row().H(26).PadXY(8, 0).Gap(8).Rounded(5).ItemsCenter().
				OnClick(func() { f.input.SetText(path); s.Redraw() }).OnDoubleClick(func() { s.goFolder(f, path) })
			if f.input.Text.Get() == path {
				row.Bg(c.PopupRow)
			} else {
				row.HoverBg(c.Hover)
			}
			return row.Children(Icon("files", 16, c.Icon), s.text(s.elide(f.names[i], w-60), c.Text))
		}).W(w - 8).H(h - 8))
	}
	box.Children(inner)
	box.Children(ui.Text("Click a folder to choose it, double-click to look inside.", c.Faint).SizePx(12))
}
