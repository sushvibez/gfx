package workbench

import (
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	corefiles "github.com/sushvibez/gfx/core/files"
	"github.com/sushvibez/gfx/core/runs"
	"github.com/sushvibez/gfx/ui"
)

// "Edit configurations...": a list, and what the chosen one runs. Nothing is
// written before Save. The value of a variable that is typed here is kept
// outside the project, whose file gets the name alone.

type runEditor struct {
	file   *runs.File
	values map[string]map[string]string
	items  []*runItem
	at     int

	left, right ui.ScrollState
	shows       string // what the line below is about
	line, wrong string // the command, or why there is none
}

// runItem is a configuration in the fields of the window.
type runItem struct {
	was  *runs.Config // as it is in the file, nil for a new one
	bad  *runs.Config // one that can only be taken out
	kind runs.Kind

	name, what, args, folder *ui.InputState
	env                      []*runVar
}

type runVar struct {
	name, value *ui.InputState
	inFile      string // the value that the file has
	has         bool   // it has one
	shown       bool
}

// editRuns opens the window, with that configuration in front if there is one,
// and says what is wrong if something is.
func (s *Workbench) editRuns(name, wrong string) {
	if s.runs == nil || s.project == "" {
		return
	}
	b := s.book()
	f, err := runs.Read(b.path())
	if err != nil {
		s.Ask("The configurations can't be read", err.Error()+"\nNothing is written into that file until it can be read.", "Open the file",
			func() { s.OpenFile(b.path()) })
		return
	}
	notes := b.notes
	if s.cfg.dir != "" {
		if notes, err = s.cfg.runNotes(s.project); err != nil {
			s.runError(runNotesFile, err)
			return
		}
	}
	e := &runEditor{file: f, values: notes.Values}
	for i := range f.Configs {
		c := f.Configs[i]
		if c.Bad != "" {
			e.items = append(e.items, &runItem{bad: &c})
			continue
		}
		it := e.item(c)
		it.was = &c
		if e.items = append(e.items, it); c.Name == name || name == "" && c.ID() == notes.Chosen {
			e.at = i
		}
	}
	if len(e.items) == 0 {
		e.add(runs.Config{Kind: runs.Command})
	}
	s.Ask("Run configurations", "", "Save", nil)
	d := s.dialog
	d.both, d.typing, d.wide, d.wrong = true, true, true, wrong
	d.runs = e
	d.view = func(w float32) ui.Element { return s.runEditor(e, w) }
	d.check = func() string { return s.saveRuns(e) }
	d.run = func() {}
	s.lookForRuns()
}

// item puts a configuration into fields.
func (e *runEditor) item(c runs.Config) *runItem {
	it := &runItem{kind: c.Kind, name: ui.NewInput(c.Name), what: ui.NewInput(c.What), args: ui.NewInput(c.Args), folder: ui.NewInput(c.Folder)}
	for _, v := range c.Env {
		x := &runVar{name: ui.NewInput(v.Name), value: ui.NewInput(v.Value), inFile: v.Value, has: !v.Elsewhere}
		if own, ok := e.values[c.Name][v.Name]; ok && v.Elsewhere {
			x.value.SetText(own)
		}
		it.env = append(it.env, x)
	}
	return it
}

// add makes a new one, with a name that no other has.
func (e *runEditor) add(c runs.Config) {
	base := "New"
	if c.What != "" {
		base = c.Title()
	}
	c.Name = base
	for n := 2; slices.ContainsFunc(e.items, func(i *runItem) bool { return i.title() == c.Name }); n++ {
		c.Name = fmt.Sprint(base, " ", n)
	}
	e.items = append(e.items, e.item(c))
	e.at = len(e.items) - 1
	e.right = ui.ScrollState{}
}

func (i *runItem) title() string {
	if i.bad != nil {
		if i.bad.Name == "" {
			return "Without a name"
		}
		return i.bad.Name
	}
	return strings.TrimSpace(i.name.Text.Get())
}

// config is what the fields say. A value that differs from the file's is the
// user's own.
func (i *runItem) config() (c runs.Config, own map[string]string) {
	if i.was != nil {
		c = *i.was // with what the file says beside
	}
	text := func(f *ui.InputState) string { return strings.TrimSpace(f.Text.Get()) }
	c.Name, c.Kind, c.What, c.Args = text(i.name), i.kind, text(i.what), text(i.args)
	c.Folder = strings.TrimSuffix(filepath.ToSlash(text(i.folder)), "/")
	if c.Folder == "." {
		c.Folder = ""
	}
	c.Env = nil
	own = map[string]string{}
	for _, v := range i.env {
		x := runs.Var{Name: text(v.name), Value: v.value.Text.Get()}
		if x.Name == "" && x.Value == "" {
			continue
		}
		if !v.has || x.Value != v.inFile {
			if x.Value != "" {
				own[x.Name] = x.Value
			}
			x.Value, x.Elsewhere = "", true
		}
		c.Env = append(c.Env, x)
	}
	slices.SortStableFunc(c.Env, func(a, b runs.Var) int { return strings.Compare(a.Name, b.Name) })
	return c, own
}

// changed: the file has to be written for it.
func (i *runItem) changed(c runs.Config) bool {
	if i.was == nil {
		return true
	}
	a, b := *i.was, c
	return a.Name != b.Name || a.Kind != b.Kind || a.What != b.What || a.Args != b.Args || a.Folder != b.Folder ||
		len(a.Env)+len(b.Env) > 0 && !reflect.DeepEqual(a.Env, b.Env)
}

// saveRuns is the button Save. What it says is wrong.
func (s *Workbench) saveRuns(e *runEditor) string {
	b := s.book()
	var list []runs.Config
	values := map[string]map[string]string{} // also of those in another branch of the project
	maps.Copy(values, e.values)
	for _, c := range e.file.Configs {
		if c.Bad == "" {
			delete(values, c.Name)
		}
	}
	news := len(e.items) != len(e.file.Configs)
	var seen []runs.Config // changed here, so the user knows them
	renamed := ""          // what the chosen one is called now
	for n, it := range e.items {
		if it.bad != nil {
			list = append(list, *it.bad)
			continue
		}
		c, own := it.config()
		why := c.Check()
		switch {
		case c.Name == "":
			why = "It needs a name."
		case why != "":
		case slices.ContainsFunc(list, func(o runs.Config) bool { return o.Bad == "" && o.Name == c.Name }):
			why = "Another one has this name."
		}
		if why != "" {
			e.at = n
			return why
		}
		list = append(list, c)
		if len(own) > 0 {
			values[c.Name] = own
		}
		if it.changed(c) {
			news = true
			if s.knownRun(it, c, e.values) {
				seen = append(seen, c)
			}
		}
		if it.was != nil && it.was.ID() == b.notes.Chosen {
			renamed = c.ID()
		}
	}
	if news {
		was := e.file.Configs
		e.file.Configs = list
		if err := e.file.Write(); err != nil {
			e.file.Configs = was
			if errors.Is(err, corefiles.ErrChanged) {
				return "The file was changed meanwhile, perhaps by an agent. Close this window and open it again: it shows the change then."
			}
			return "It could not be saved: " + err.Error()
		}
	}
	err := s.noteRun(func(n *runNotes) {
		n.Values = values
		if renamed != "" {
			n.Chosen = renamed
		} else if strings.HasPrefix(n.Chosen, "=") {
			n.Chosen = "" // it was taken out
		}
		if it := e.current(); n.Chosen == "" && it != nil && it.bad == nil && it.was == nil {
			c, _ := it.config()
			n.Chosen = c.ID()
		}
		for _, c := range seen {
			// A value that is missing does not matter for this.
			p, _ := c.Resolve(s.project, exec.LookPath, lookEnv(values[c.Name]))
			n.allow(p.Print())
		}
	})
	if err != nil {
		return "The project's file is saved, but not your values and which one is chosen: " + err.Error()
	}
	s.lookForRuns()
	return ""
}

// knownRun reports whether Save counts as the yes to running it. Values that
// came with the file can be out of sight in the window: then the question
// comes, unless it was answered for what it was before.
func (s *Workbench) knownRun(it *runItem, c runs.Config, values map[string]map[string]string) bool {
	if it.was == nil || !slices.ContainsFunc(c.Env, func(v runs.Var) bool { return !v.Elsewhere }) {
		return true
	}
	p, _ := it.was.Resolve(s.project, exec.LookPath, lookEnv(values[it.was.Name]))
	return p.Print() != "" && slices.Contains(s.book().notes.Allowed, p.Print())
}

func (e *runEditor) current() *runItem {
	if e.at < 0 || e.at >= len(e.items) {
		return nil
	}
	return e.items[e.at]
}

func (e *runEditor) remove() {
	if e.current() == nil {
		return
	}
	e.items = slices.Delete(e.items, e.at, e.at+1)
	e.at = max(min(e.at, len(e.items)-1), 0)
}

// ---- drawing ------------------------------------------------------------------------

var runKinds = map[runs.Kind]struct{ title, field, hint, icon string }{
	runs.Go:      {"Go program", "Package", "./cmd/name, or . for the folder itself", "code"},
	runs.NPM:     {"npm script", "Script", "its name in package.json", "code"},
	runs.Make:    {"Make target", "Target", "all", "code"},
	runs.Command: {"Command", "Command", "as in a terminal", "play"},
}

func (s *Workbench) runEditor(e *runEditor, w float32) ui.Element {
	c := s.colors
	left := min(float32(210), w*0.36)
	h := max(min(570, s.h-190), 120)
	list := ui.Div().Col().W(left - 12).Gap(1)
	row := func(icon, title string, tint, text ui.RGBA, on bool, run func()) ui.Element {
		r := ui.Div().Row().W(left-12).H(26).PadXY(8, 0).Gap(7).Rounded(5).ItemsCenter().OnClick(run).
			Access(ui.Access{Role: ui.RoleListItem, Name: title, Checked: -1, Expanded: -1, Selected: on}).
			Children(Icon(icon, 15, tint), s.text(s.elide(title, left-60), text))
		if on {
			return r.Bg(c.PopupRow)
		}
		return r.HoverBg(c.Hover)
	}
	for i, it := range e.items {
		icon, tint, title := "play", c.Green, it.title()
		if it.bad != nil {
			icon, tint = "warning", c.Yellow
		}
		if title == "" {
			title = "Without a name"
		}
		list.Children(row(icon, title, tint, c.Text, i == e.at, func() { e.at = i; e.right = ui.ScrollState{}; s.Redraw() }))
	}
	list.Children(row("plus", "New", c.Icon, c.Text, false, func() { e.add(runs.Config{Kind: runs.Command}); s.Redraw() }))
	if found := s.book().found; found != nil {
		all := slices.Concat(found.Go, found.NPM, found.Make)
		if len(all) > 0 {
			list.Children(ui.Div().Padding(8, 0, 3, 8).Children(ui.Text("Add from the project", c.Muted).SizePx(12)))
		}
		for _, x := range all {
			list.Children(row("plus", string(x.Kind)+" "+x.Title(), c.Faint, c.Muted, false, func() { e.add(x); s.Redraw() }))
		}
	}
	return ui.Div().Row().W(w).H(h).Gap(14).Children(
		ui.Div().Col().Size(left, h).Rounded(6).Border(1, c.PopupLine).Bg(c.Panel).P(4).Clip().
			Children(ui.Scroll(&e.left).W(left-8).H(h-8).BarColor(barColor).Children(list)),
		ui.Scroll(&e.right).W(w-left-14).H(h).BarColor(barColor).Children(s.runFields(e, w-left-14-12)))
}

func (s *Workbench) runFields(e *runEditor, w float32) ui.Element {
	c, it := s.colors, e.current()
	col := ui.Div().Col().W(w).Gap(12)
	small := func(t string) ui.Element { return ui.Wrapped(t, c.Muted, w).SizePx(12) }
	take := s.outlineButton("close", "Remove", func() { e.remove(); s.Redraw() })
	if it == nil {
		return col.Children(small("There is no configuration. \"New\" makes one, or take one from the project's list."))
	}
	if it.bad != nil {
		return col.Children(s.heading(it.title()), small("This one can't be used, and stays in the file as it is: "+it.bad.Bad), ui.Div().Row().Children(take))
	}
	field := func(st *ui.InputState, w float32, hint string) *ui.InputEl {
		f := ui.Input(st, w).SizePx(fontPx).Border(1, c.Outline).Bg(c.Panel)
		if hint != "" {
			f.Placeholder(hint, c.Faint)
		}
		return f
	}
	part := func(title string, els ...ui.Element) ui.Element {
		return ui.Div().Col().W(w).Gap(5).Children(s.text(title, c.Text)).Children(els...)
	}
	kinds := ui.Div().Row().Wrap().W(w).Gap(6)
	for _, k := range runs.Kinds {
		on := int8(0)
		b := ui.Div().Row().H(28).PadXY(11, 0).Rounded(5).ItemsCenter().Focusable().
			OnClick(func() { it.kind = k; s.Redraw() }).Children(s.text(runKinds[k].title, c.Text))
		if k == it.kind {
			on = 1
			b.Bg(c.PopupRow).Border(1, c.Accent)
		} else {
			b.HoverBg(c.Hover).Border(1, c.Outline)
		}
		kinds.Children(b.Access(ui.Access{Role: ui.RoleRadio, Name: runKinds[k].title, Checked: on, Expanded: -1}))
	}
	kind := runKinds[it.kind]
	col.Children(part("Name", ui.Div().Row().W(w).Gap(8).ItemsCenter().Children(field(it.name, w-112, ""), ui.Div().Grow(), take)),
		part("It runs a", kinds), part(kind.field, field(it.what, w, kind.hint)))
	if it.kind != runs.Command {
		col.Children(part("Arguments", field(it.args, w, "with quotes around those that have spaces")))
	}
	col.Children(part("In the folder", field(it.folder, w, "the project's, or one in it")))
	if s.runLine(e, it); e.wrong != "" {
		col.Children(part("The command", small(e.wrong)))
	} else {
		col.Children(part("The command", ui.Div().W(w).P(9).Rounded(6).Bg(c.Panel).Border(1, c.PopupLine).
			Children(ui.Wrapped(e.line, c.Text, w-20).SizePx(12).FontFamily(FamilyCode))))
	}

	env := []ui.Element{}
	for i, v := range it.env {
		value := field(v.value, w-150-14-64-30, "no value on this PC")
		own := !v.has || v.value.Text.Get() != v.inFile
		var side ui.Element = ui.Div().Row().W(64).JustifyCenter().Children(ui.Text("in the file", c.Faint).SizePx(11))
		if own {
			label := "Hide"
			if !v.shown {
				value.Echo('•')
				label = "Show"
			}
			side = ui.Div().Row().Size(64, 26).Rounded(5).JustifyCenter().ItemsCenter().HoverBg(c.Hover).
				OnClick(func() { v.shown = !v.shown; s.Redraw() }).Role(ui.RoleButton, label+" the value").Children(ui.Text(label, c.Blue).SizePx(12))
		}
		env = append(env, ui.Div().Row().W(w).Gap(5).ItemsCenter().Children(field(v.name, 150, "NAME"), value, side,
			s.button("close", "Remove the variable", 26, c.Muted, func() { it.env = slices.Delete(it.env, i, i+1); s.Redraw() }).
				HoverIcon(c.HotRed).HoverBg(c.HotRedBack)))
	}
	env = append(env, ui.Div().Row().Children(s.outlineButton("plus", "Add a variable", func() {
		it.env = append(it.env, &runVar{name: ui.NewInput(""), value: ui.NewInput("")})
		s.Redraw()
	})), small("What you type as a value stays on this PC, not encrypted. "+s.runs.File+" in the project gets the name."))
	return col.Children(part("Environment", env...))
}

// runLine makes the command anew after a change.
func (s *Workbench) runLine(e *runEditor, it *runItem) {
	c, _ := it.config()
	key := strings.Join([]string{string(c.Kind), c.What, c.Args, c.Folder}, "\x00")
	if key == e.shows {
		return
	}
	e.shows, e.line, e.wrong = key, "", ""
	c.Env = nil
	p, err := c.Resolve(s.project, exec.LookPath, lookEnv(nil))
	if err != nil {
		e.wrong = err.Error()
		return
	}
	e.line = strings.Join(append([]string{p.Line}, p.Also...), "\n")
}
