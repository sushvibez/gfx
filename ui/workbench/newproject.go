package workbench

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/git"
)

// NewProjects makes "New project" more than an empty folder: the user chooses
// what it begins with and whether it is a Git repository, and something can
// be started in it with a text that is made from the choices.
type NewProjects struct {
	// Kinds are what a project can begin with; the first is chosen at first.
	Kinds []ProjectKind
	// Goal is the question for what the user wants to make, "" for none.
	Goal string

	// Start begins something in the project once it is open, with the text
	// that the user has seen and may have changed. It is only called when
	// the user has switched it on. StartTitle and StartWhy are the switch's.
	Start                func(s *Workbench, text string)
	StartTitle, StartWhy string
	// Text is what Start gets, before the user changes it.
	Text func(name string, k ProjectKind, goal string) string
	// MaxText is how many characters it may have, 0: any number.
	MaxText int
}

// ProjectKind is something that a project can begin with.
type ProjectKind struct {
	Name, About string
	// Make puts files into the new, empty folder; nil leaves it empty. It
	// runs beside the window.
	Make func(dir, name string) error
	// Open is the file to open then, in the folder, "" for none.
	Open func(name string) string
}

// newForm is the dialog's content.
type newForm struct {
	in         string // the folder that the project's goes into
	kind       int
	git, start core.Property[bool]
	noGit      string // why there can't be a repository
	name, goal *ui.InputState
	text       *ui.InputState
	made       string // what text was made last: another one is the user's
	scroll     ui.ScrollState
}

// inRepo is the repository that a folder is in, "" for none. Only names are
// looked at.
func inRepo(dir string) string {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}

func (s *Workbench) newProjectForm(in string) {
	o := s.opts.NewProjects
	f := &newForm{name: ui.NewInput(""), goal: ui.NewInput(""), text: ui.NewInput("").Multiline()}
	if _, err := exec.LookPath("git"); err != nil {
		f.noGit = "Git was not found."
	}
	f.put(in)
	s.Ask("New project", "", "Create", nil)
	d := s.dialog
	d.both, d.typing = true, true
	d.view = func(w float32) ui.Element { return s.newProjectView(f, w) }
	path := func() string { return filepath.Join(f.in, strings.TrimSpace(f.name.Text.Get())) }
	d.check = func() string {
		if why := badName(strings.TrimSpace(f.name.Text.Get())); why != "" {
			return why
		}
		if why := free(path()); why != "" {
			return why
		}
		if f.start.Get() {
			s.fillText(f)
			n := utf8.RuneCountInString(f.text.Text.Get())
			if strings.TrimSpace(f.text.Text.Get()) == "" {
				return "There is no text to start with."
			}
			if o.MaxText > 0 && n > o.MaxText {
				return "The text is too long. Put the rest into a file of the project."
			}
		}
		if err := os.Mkdir(path(), 0o777); err != nil {
			return "It could not be made. " + notMade(err)
		}
		d.run = func() { s.makeProject(path(), f) }
		return ""
	}
}

// put chooses the folder that the project's goes into.
func (f *newForm) put(in string) {
	f.in = in
	f.git.Set(f.noGit == "" && inRepo(in) == "")
}

// fillText makes the text anew from the choices, unless the user has changed
// it.
func (s *Workbench) fillText(f *newForm) {
	o := s.opts.NewProjects
	if o.Text == nil || f.text.Text.Get() != f.made {
		return
	}
	var k ProjectKind
	if len(o.Kinds) > 0 {
		k = o.Kinds[f.kind]
	}
	if t := o.Text(strings.TrimSpace(f.name.Text.Get()), k, strings.TrimSpace(f.goal.Text.Get())); t != f.made {
		f.made = t
		f.text.SetText(t)
	}
}

// makeProject fills the new folder and opens it.
func (s *Workbench) makeProject(path string, f *newForm) {
	o := s.opts.NewProjects
	name := filepath.Base(path)
	var k ProjectKind
	if len(o.Kinds) > 0 {
		k = o.Kinds[f.kind]
	}
	repo, start, text := f.git.Get(), f.start.Get(), strings.TrimSpace(f.text.Text.Get())
	s.Say("Making " + name + "...")
	s.background(func() func() {
		var err error
		if k.Make != nil {
			err = k.Make(path, name)
		}
		if repo {
			if e := (git.Repo{Dir: path}).Init(); e != nil {
				err = errors.Join(err, errors.New("Git could not make its repository: "+e.Error()))
			}
		}
		return func() {
			s.OpenProject(path)
			now := s
			if s.win != nil {
				now = s.win.Current()
			}
			if !SamePath(now.project, path) {
				return // it says why itself
			}
			now.Say(name + " is made.")
			if k.Open != nil && err == nil {
				if file := k.Open(name); file != "" {
					now.OpenFile(filepath.Join(path, file))
				}
			}
			if err != nil {
				why := "The folder is there and open, but not all of it could be made:\n" + err.Error()
				if start {
					why += "\nNothing has been started in it."
				}
				now.Ask(name, why, "OK", func() {})
				now.dialog.single = true
				return
			}
			if start {
				o.Start(now, text)
			}
		}
	})
}

func (s *Workbench) newProjectView(f *newForm, w float32) ui.Element {
	c, o := s.colors, s.opts.NewProjects
	s.fillText(f)
	const gap, bar = 12, 12
	in := w - bar
	field := func(st *ui.InputState) *ui.InputEl {
		return ui.Input(st, in).SizePx(fontPx).Border(1, c.Outline).Bg(c.Panel)
	}
	part := func(title string, els ...ui.Element) ui.Element {
		return ui.Div().Col().W(in).Gap(5).Children(s.text(title, c.Text)).Children(els...)
	}
	col := ui.Div().Col().W(in).Gap(gap)
	col.Children(part("Name", field(f.name).Focus()))

	another := s.outlineButton("files", "Another place...", func() {
		d := s.dialog
		back := func() { s.dialog = d; s.Redraw() }
		s.ChooseFolder("Where the project goes", "Use this folder", f.in, func(dir string) { f.put(dir); back() })
		if s.dialog != d && s.dialog != nil {
			s.dialog.undo = back
		}
	})
	col.Children(part("In the folder", ui.Div().Row().W(in).Gap(8).ItemsCenter().Children(
		ui.Div().W(in-150).Children(ui.Wrapped(s.fold(f.in, in-154), c.Muted, in-150).SizePx(fontPx)), ui.Div().Grow(), another)))

	if len(o.Kinds) > 0 {
		row := ui.Div().Row().Wrap().W(in).Gap(6)
		for i, k := range o.Kinds {
			b := ui.Div().Row().H(28).PadXY(11, 0).Rounded(5).ItemsCenter().Focusable().
				OnClick(func() { f.kind = i; s.Redraw() }).Children(s.text(k.Name, c.Text))
			on := int8(0)
			if i == f.kind {
				on = 1
				b.Bg(c.PopupRow).Border(1, c.Accent)
			} else {
				b.HoverBg(c.Hover).Border(1, c.Outline)
			}
			row.Children(b.Access(ui.Access{Role: ui.RoleRadio, Name: k.Name, Checked: on, Expanded: -1}))
		}
		col.Children(part("It begins with", row, ui.Wrapped(o.Kinds[f.kind].About, c.Muted, in).SizePx(12)))
	}

	why := "\"git init\" in the folder. Nothing is committed."
	if f.noGit != "" {
		why = f.noGit
	} else if r := inRepo(f.in); r != "" {
		why = "The folder is in the repository " + filepath.Base(r) + " already. This makes one of its own in it."
	}
	if f.noGit != "" {
		col.Children(ui.Div().Col().W(in).Gap(2).Children(ui.SwitchOpts{Disabled: true}.Build(&f.git, "Git repository"),
			ui.Div().Padding(0, 0, 0, 48).Children(ui.Wrapped(why, c.Muted, in-50).SizePx(12))))
	} else {
		col.Children(s.switchRow(&f.git, "Git repository", why, in, func(bool) {}))
	}
	if o.Goal != "" {
		col.Children(part(o.Goal, field(f.goal)))
	}
	if o.Start != nil {
		col.Children(s.switchRow(&f.start, o.StartTitle, o.StartWhy, in, func(bool) {}))
		if f.start.Get() {
			col.Children(ui.TextArea(f.text, in, 120).SizePx(fontPx).Border(1, c.Outline).Bg(c.Panel))
		}
	}
	// In a low window it scrolls, so that the buttons stay in it.
	return ui.Scroll(&f.scroll).W(w).FitWindow(170).BarColor(barColor).Children(col)
}

// newLine reports whether Enter belongs to the field with the keyboard: one of
// several lines.
func (s *Workbench) newLine(ev app.KeyEvent) bool {
	return ev.Key == app.KeyEnter && !ev.Ctrl && s.app != nil && s.app.UI != nil && s.app.UI.MultilineFocused()
}
