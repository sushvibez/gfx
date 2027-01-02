package workbench

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// The main menu has the place of the project's name in the title bar while it
// is open: the button at the left opens it, or Alt.

// menuBar is the open main menu. Its titles can show without a menu under
// them: after Alt.
type menuBar struct {
	menus []Menu
	at    int
	field *ui.InputState // that had the keyboard before
}

const (
	barPad  = 10   // beside a title
	barFree = 285  // at the right of the title bar: run, search, settings, the window's buttons
	barWide = 1000 // a window under this shows no name of what to run beside the titles
)

func (s *Workbench) topMenus() []Menu {
	before := []Menu{{"File", s.fileMenu}, {"Edit", s.editMenu}}
	after := []Menu{{"Window", s.windowMenu}, {"Help", s.helpMenu}}
	if s.tools[GitID] != nil {
		after = append([]Menu{{"Git", s.gitMenu}}, after...)
	}
	if s.runs != nil {
		after = append([]Menu{{runTitle, s.runTopMenu}}, after...)
	}
	h := s.panes[s.frontTab()]
	if h == nil {
		return append(before, after...)
	}
	m, ok := h.pane.(Menuer)
	if !ok {
		return append(before, after...)
	}
	group, own := m.Menus()
	all := slices.Concat(before, own, after)
	need := s.barX()
	for _, m := range all {
		need += s.barWidth(m)
	}
	free := s.w - barFree
	if title, _, _, ok := s.toStart(); ok && s.w >= barWide {
		free -= min(s.textWidth(title), 200) + 60
	}
	if s.runs != nil && s.toStop() != "" {
		free -= railBtn + 4
	}
	if len(own) > 1 && need > free {
		all = slices.Concat(before, []Menu{{group, func() []MenuItem {
			var items []MenuItem
			for _, m := range own {
				items = append(items, MenuItem{Label: m.Title, Items: m.Items()})
			}
			return items
		}}}, after)
	}
	return all
}

// openBar shows the main menu. Its button was pressed, and the first of its
// menus opens too, or else it was Alt.
func (s *Workbench) openBar(pressed bool) {
	s.palette = nil
	s.bar = &menuBar{menus: s.topMenus(), field: s.typingIn(pressed)}
	s.barTo(0, pressed)
}

// barTo goes to a menu, round from the last to the first.
func (s *Workbench) barTo(i int, open bool) {
	b := s.bar
	n := len(b.menus)
	b.at = (i + n) % n
	s.menu = nil
	if open {
		x := s.barX()
		for _, m := range b.menus[:b.at] {
			x += s.barWidth(m)
		}
		s.menu = &menu{items: b.menus[b.at].Items(), x: x, y: titleH - 2, hl: -1}
		if s.runs != nil && b.menus[b.at].Title == runTitle {
			s.menu.again = s.runTopMenu
			s.lookForRuns()
		}
	}
	s.Redraw()
}

// barKey is a key while no menu is open under the titles.
func (s *Workbench) barKey(ev app.KeyEvent) {
	b := s.bar
	switch ev.Key {
	case app.KeyLeft:
		s.barTo(b.at-1, false)
	case app.KeyRight:
		s.barTo(b.at+1, false)
	case app.KeyDown, app.KeyEnter:
		s.barTo(b.at, true)
		s.menu.step(1)
	case app.KeyEscape:
		s.closeMenu()
	}
	// A letter opens the menu that begins with it; where several do, it goes to
	// the next of them, for Down or Enter to open.
	var with []int
	for j := range b.menus {
		i := (b.at + 1 + j) % len(b.menus)
		if first := []rune(b.menus[i].Title)[0]; ev.Rune != 0 && unicode.ToLower(ev.Rune) == unicode.ToLower(first) {
			with = append(with, i)
		}
	}
	switch len(with) {
	case 0:
	case 1:
		s.barTo(with[0], true)
		s.menu.step(1)
	default:
		s.barTo(with[0], false)
	}
}

// menuButton is a press of Alt by itself.
func (s *Workbench) menuButton() {
	switch {
	case s.menu != nil || s.bar != nil:
		s.closeMenu()
	case !s.popup():
		s.openBar(false)
	}
}

// barX is where the titles begin: after the button.
func (s *Workbench) barX() float32 {
	x := float32(10 + railBtn + 8)
	if s.opts.Logo != nil || s.opts.Mark != nil {
		x += 20 + 10
	}
	return x
}

func (s *Workbench) barWidth(m Menu) float32 { return s.textWidth(m.Title) + 2*barPad }

// barView is the titles. They are above the menus' own layer, so that the
// pointer can go from one to the next.
func (s *Workbench) barView() ui.Element {
	c, b := s.colors, s.bar
	row := ui.Div().Row().H(titleH).ItemsCenter()
	for i, m := range b.menus {
		el := ui.Div().Row().Size(s.barWidth(m), railBtn).Rounded(6).JustifyCenter().ItemsCenter().HoverBg(c.Hover).
			Access(ui.Access{Role: ui.RoleMenuItem, Name: m.Title, Checked: -1, Expanded: -1, Selected: i == b.at}).
			Children(s.text(m.Title, c.Text)).
			OnClick(func() {
				if s.menu != nil && i == b.at {
					s.closeMenu()
					return
				}
				s.barTo(i, true)
			}).
			OnHoverMove(func(float32, float32) {
				if s.pointing && i != b.at {
					s.barTo(i, s.menu != nil)
				}
			})
		if i == b.at {
			el.Bg(c.Press)
		}
		row.Children(el)
	}
	var dismiss func()
	if s.menu == nil {
		dismiss = s.closeMenu
	}
	return ui.PositionedModal(row, s.barX(), 0, ui.RGBA{}, dismiss)
}

// ---- what is in it ----------------------------------------------------------------

// line is a command in a menu under another name.
func (s *Workbench) line(id, label string) MenuItem {
	it := s.commandItem(id)
	it.Label = label
	return it
}

func (s *Workbench) fileMenu() []MenuItem {
	recent := MenuItem{Label: "Recent projects", Icon: "projects"}
	if recent.Items = s.recentItems(); len(recent.Items) == 0 {
		recent.Disabled, recent.Why = true, "None yet"
	} else {
		recent.Items = append(recent.Items, MenuItem{}, MenuItem{Label: "Clear the list", Run: s.clearRecent})
	}
	project := []MenuItem{s.commandItem("project.close")}
	if s.commands["project.rename"] != nil {
		project = append(project, s.commandItem("project.rename"))
	}
	return slices.Concat([]MenuItem{
		{Label: "New", Icon: "plus", Items: []MenuItem{s.line("file.new", "File..."), s.line("file.newFolder", "Folder..."), s.line("project.new", "Project...")}},
		{Label: "Open", Icon: "files", Items: []MenuItem{s.line("file.open", "File..."), s.line("project.open", "Project...")}},
		recent, {},
	}, project, []MenuItem{{},
		s.commandItem("file.save"), s.commandItem("file.saveAll"), {},
		s.commandItem("settings"),
		{Label: "Properties", Icon: "info", Items: []MenuItem{s.commandItem("project.properties"), s.commandItem("properties")}}, {},
		s.commandItem("export"), s.commandItem("print"), {},
		s.commandItem("app.quit"),
	})
}

// clearRecent forgets the projects that are not open.
func (s *Workbench) clearRecent() {
	s.recent = slices.DeleteFunc(slices.Clone(s.recent), func(p string) bool { return !s.isOpen(p) })
	s.saveRecent()
	s.Redraw()
}

// othersThan are the tabs beside one that can be closed.
func (s *Workbench) othersThan(id string) []string {
	g := s.layout.GroupOf(id)
	if g == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(g.Tabs), func(t string) bool { return t == id || s.fixed(t) })
}

// openTabs lists every tab, a group after the other, to go to one.
func (s *Workbench) openTabs() MenuItem {
	it := MenuItem{Label: "Open tabs", Icon: "files"}
	for _, g := range s.layout.Groups() {
		if len(it.Items) > 0 && len(g.Tabs) > 0 {
			it.Items = append(it.Items, MenuItem{})
		}
		for _, id := range g.Tabs {
			it.Items = append(it.Items, MenuItem{Label: s.title(id), Icon: s.iconOf(id), Detail: s.placeOf(id), Checked: id == g.Active, Run: func() { s.Open(id) }})
		}
	}
	if len(it.Items) == 0 {
		it.Disabled, it.Why = true, "None is open"
	}
	return it
}

func (s *Workbench) windowMenu() []MenuItem {
	top := []MenuItem{{Label: "Tool windows", Icon: "splitR", Items: s.toolsMenu()[1:]}, s.commandItem("layout.hideTools")}
	for _, id := range s.opts.WindowMenu {
		if s.commands[id] != nil {
			top = append(top, s.commandItem(id))
		}
	}
	return append(top, []MenuItem{{},
		s.openTabs(), s.commandItem("tab.next"), s.commandItem("tab.previous"), {},
		s.commandItem("tab.expand"), s.commandItem("tab.splitRight"), s.commandItem("tab.splitDown"), s.commandItem("page.both"), {},
		s.commandItem("tab.close"), s.commandItem("tab.closeOthers"), s.commandItem("tab.closeAll"), {},
		s.commandItem("project.next"), s.commandItem("project.previous"), {},
		s.commandItem("themes"), s.commandItem("layout.reset"),
	}...)
}

func (s *Workbench) helpMenu() []MenuItem {
	items := []MenuItem{s.commandItem("palette"), s.commandItem("help.keys"), {}}
	for _, id := range s.opts.Menu {
		if s.commands[id] != nil {
			items = append(items, s.commandItem(id))
		} else if id == "" && items[len(items)-1].Label != "" {
			items = append(items, MenuItem{})
		}
	}
	return append(items, s.commandItem("help.about"))
}

// ---- saving -------------------------------------------------------------------------

// frontTab is the pane that a command of the menu is about: the one with the
// keyboard when it is a tab, else the tab that shows.
func (s *Workbench) frontTab() string {
	if s.layout.GroupOf(s.focus) != nil {
		return s.focus
	}
	return s.layout.Current().Active
}

// toSave is what Save does now: for the pane with the keyboard if it has
// something unsaved, else for the tab that shows. nil when there is nothing.
func (s *Workbench) toSave() func() {
	for _, id := range []string{s.focus, s.frontTab()} {
		if id == "" {
			continue
		}
		if h := s.panes[id]; h != nil {
			if f, ok := h.pane.(*filePane); ok { // it saves beside the window, and may ask
				if f.toSave() {
					return f.save
				}
				continue
			}
		}
		if keep, _ := s.keepers(id); len(keep) > 0 {
			return func() { s.saveKeepers(keep) }
		}
	}
	return nil
}

func (s *Workbench) allKeepers() (keep []Keeper) {
	list := []*Workbench{s}
	if s.win != nil {
		list = s.win.Workbenches()
	}
	for _, wb := range list {
		k, _ := wb.keepers("")
		keep = append(keep, k...)
	}
	return keep
}

// saveKeepers saves what it can and names the rest.
func (s *Workbench) saveKeepers(keep []Keeper) {
	var failed []string
	for _, k := range keep {
		if err := k.Save(); err != nil {
			failed = append(failed, err.Error())
		}
	}
	if len(failed) > 0 {
		s.Say("Not saved: " + strings.Join(failed, " "))
	}
	s.Redraw()
}

// ---- opening ------------------------------------------------------------------------

// pickFile is the system's file chooser; tests put their own here.
var pickFile = func(w *app.Window, o app.FileDialogOptions) (string, bool, error) {
	if w == nil {
		return "", false, app.ErrNoFileDialog
	}
	return w.OpenFile(o)
}

// chooseFile asks for a file and opens it. Where the system has no chooser,
// its path is typed.
func (s *Workbench) chooseFile() {
	var win *app.Window
	if s.app != nil {
		win = s.app.Win
	}
	if s.choosing {
		return // the dialog is on its way
	}
	s.choosing = true
	o := app.FileDialogOptions{Title: "Open file", Dir: s.newIn()}
	s.background(func() func() {
		path, ok, err := pickFile(win, o)
		return func() {
			s.choosing = false
			s.choseFile(path, ok, err)
		}
	})
}

// ChooseFile asks for a file for a tool, which gets its path: nothing opens. Where the
// system has no chooser, its path is typed. If the user chooses none, chosen is not called.
func (s *Workbench) ChooseFile(o app.FileDialogOptions, chosen func(path string)) {
	var win *app.Window
	if s.app != nil {
		win = s.app.Win
	}
	if s.choosing {
		return // the dialog is on its way
	}
	s.choosing = true
	if o.Dir == "" {
		o.Dir = s.newIn()
	}
	s.background(func() func() {
		path, ok, err := pickFile(win, o)
		return func() {
			s.choosing = false
			if err == nil {
				if ok {
					chosen(path)
				}
				return
			}
			s.Prompt(o.Title, "The whole path of the file, or its path in the project.", "", "Choose", func(p string) {
				if p == "" {
					return
				}
				if !filepath.IsAbs(p) {
					p = filepath.Join(s.project, p)
				}
				chosen(p)
			})
		}
	})
}

func (s *Workbench) choseFile(path string, ok bool, err error) {
	switch {
	case err != nil:
		s.Prompt("Open file", "The whole path of the file, or its path in the project.", "", "Open", func(p string) {
			if p != "" {
				if !filepath.IsAbs(p) {
					p = filepath.Join(s.project, p)
				}
				s.openNamed(p)
			}
		})
	case ok:
		s.openNamed(path)
	}
}
