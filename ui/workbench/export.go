package workbench

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// Exporter is a Pane whose content can be written in other forms.
type Exporter interface {
	// Exports lists them. Without any, why says the reason in a few words
	// ("Needs the converter"), "" for the usual one.
	Exports() (list []Export, why string)
}

// Export is a form that a pane's content can be written in.
type Export struct {
	Label  string // "STEP: the exact shape"
	Ext    string // ".step"; "" when it is a folder with several files
	Suffix string // of the name before Ext: "-positions"
	// Run writes it to a path that the user has confirmed. It may go on in
	// the background; done, on the UI goroutine, says how it ended: an
	// error, or what there is to know about the result, "" for nothing.
	Run func(path string, done func(note string, err error))
}

type exportPick struct {
	list []Export
	at   int
	in   *ui.InputState
	base string // the path without its end
	note string // about the path
}

func (e *exportPick) end() string { return e.list[e.at].Suffix + e.list[e.at].Ext }

// SetExporter says how files with an extension (".kind") can be exported, for
// panes that show one (Filer) and are no Exporter. list and why are as there.
func (s *Workbench) SetExporter(ext string, exports func(path string) (list []Export, why string)) {
	s.exporters[ext] = exports
}

// exports are those of the pane with the keyboard, or else of the tab in
// front, whose id it returns.
func (s *Workbench) exports() (id string, list []Export, why string) {
	for _, id := range []string{s.focus, s.frontTab()} {
		h := s.panes[id]
		if h == nil || h.pane == nil {
			continue
		}
		var w string
		if x, ok := h.pane.(Exporter); ok {
			list, w = x.Exports()
		} else if path := s.fileOf(id); path != "" {
			if f := s.exporters[strings.ToLower(filepath.Ext(path))]; f != nil {
				list, w = f(path)
			}
		}
		if len(list) > 0 {
			return id, list, ""
		}
		if why == "" {
			why = w
		}
	}
	if why == "" {
		if why = s.opts.NoExport; why == "" {
			why = "Nothing here to export"
		}
	}
	return "", nil, why
}

func (s *Workbench) export() {
	id, list, _ := s.exports()
	if len(list) == 0 {
		return
	}
	source := s.fileOf(id)
	base := strings.TrimSuffix(source, filepath.Ext(source))
	if source == "" {
		base = filepath.Join(s.project, s.title(id))
	}
	e := &exportPick{list: list, base: base, in: ui.NewInput(base + list[0].Suffix + list[0].Ext)}
	e.in.OnEdit(func(string) { s.lookAtExport(e) })
	s.Ask("Export "+s.title(id), "", "Export", nil)
	d := s.dialog
	d.view = func(w float32) ui.Element { return s.exportView(e, w) }
	d.both, d.typing = true, true
	d.key = func(k app.Key) bool {
		switch k {
		case app.KeyUp:
			s.pickExport(e, max(e.at-1, 0))
		case app.KeyDown:
			s.pickExport(e, min(e.at+1, len(list)-1))
		default:
			return false
		}
		return true
	}
	d.check = func() string {
		path := s.exportPath(e)
		x := e.list[e.at]
		st, err := os.Stat(path)
		switch {
		case strings.TrimSpace(e.in.Text.Get()) == "":
			return "It needs a path."
		case source != "" && SamePath(path, source):
			return "That is the file itself."
		case err == nil && x.Ext != "" && st.IsDir():
			return "That is a folder."
		case err == nil && x.Ext == "" && !st.IsDir():
			return "That is a file. This export needs a folder."
		}
		if st, err := os.Stat(filepath.Dir(path)); err != nil || !st.IsDir() {
			return "There is no folder " + filepath.Dir(path) + "."
		}
		d.run = func() {
			s.Say("Exporting " + filepath.Base(path) + "...")
			x.Run(path, func(note string, err error) { s.exported(path, note, err) })
		}
		return ""
	}
	s.lookAtExport(e)
}

func (s *Workbench) exported(path, note string, err error) {
	name := filepath.Base(path)
	switch {
	case err != nil:
		s.tell(name+" is not exported", err.Error())
	case note != "":
		s.tell(name+" is exported, with a remark", note)
	default:
		s.Say(name + " is exported.")
	}
	s.FilesChanged()
}

// tell is something that the user has to read, with one button. While they
// are at something else it is a line in the status bar.
func (s *Workbench) tell(title, text string) {
	if s.hidden || s.popup() {
		s.Say(title + ": " + text)
		return
	}
	s.Ask(title, text, "Close", func() {})
	s.dialog.single = true
}

func (s *Workbench) exportPath(e *exportPick) string {
	path := strings.TrimSpace(e.in.Text.Get())
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.project, path)
	}
	return filepath.Clean(path)
}

// pickExport takes another form: the path's end follows, unless the user has
// given it one of their own.
func (s *Workbench) pickExport(e *exportPick, i int) {
	old := e.end()
	e.at = i
	if path := e.in.Text.Get(); strings.HasSuffix(path, old) {
		e.in.SetText(strings.TrimSuffix(path, old) + e.end())
	}
	s.lookAtExport(e)
}

// lookAtExport says what would be replaced.
func (s *Workbench) lookAtExport(e *exportPick) {
	e.note = ""
	if st, err := os.Lstat(s.exportPath(e)); err == nil {
		if e.note = filepath.Base(s.exportPath(e)) + " is there already and will be replaced."; st.IsDir() {
			e.note = "The files go into the folder " + filepath.Base(s.exportPath(e)) + ". Those with the same names in it are replaced."
		}
	}
	s.Redraw()
}

func (s *Workbench) exportView(e *exportPick, w float32) ui.Element {
	c := s.colors
	col := ui.Div().Col().W(w).Gap(2)
	for i, x := range e.list {
		on, icon := int8(0), ui.Element(ui.Div().Size(16, 16))
		if i == e.at {
			on, icon = 1, Icon("check", 16, c.Text)
		}
		row := ui.Div().Row().Size(w, 28).PadXY(8, 0).Gap(8).Rounded(5).ItemsCenter().OnClick(func() { s.pickExport(e, i) }).
			Access(ui.Access{Role: ui.RoleRadio, Name: x.Label, Checked: on, Expanded: -1}).
			Children(icon, s.text(s.elide(x.Label, w-48), c.Text))
		if i == e.at {
			row.Bg(c.PopupRow)
		} else {
			row.HoverBg(c.Hover)
		}
		col.Children(row)
	}
	col.Children(ui.Div().H(8), s.text(map[bool]string{true: "To this folder", false: "To this file"}[e.list[e.at].Ext == ""], c.Muted), ui.Div().H(2),
		ui.Input(e.in, w).SizePx(fontPx).Border(1, c.Outline).Bg(c.Panel).Focus())
	if e.note != "" {
		col.Children(ui.Div().H(4), ui.Wrapped(e.note, c.Yellow, w).SizePx(12))
	}
	return col
}
