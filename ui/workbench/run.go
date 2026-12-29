package workbench

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sushvibez/gfx/core/runs"
	"github.com/sushvibez/gfx/ui"
)

// The Run menu: programs of the project, from a file of configurations in it
// and from what else its files offer (core/runs). The program that uses the
// workbench starts them and shows what they write.
//
// The file may have come with the project. So what is in it runs only after
// the user has seen the command, and again after it has changed.

// Runs is how a program runs what the user chooses.
type Runs struct {
	// File is the configurations' place in a project, with "/":
	// ".name/run.json". It is written only when the user saves there.
	File string
	// Start runs a program. The one with this ID that still runs is ended
	// first.
	Start func(Run)
	Stop  func(id string)
	// Running reports whether the run with that ID goes on.
	Running func(id string) bool
	// Latest is the ID of the run that shows, else of the last one that was
	// started, "" for none. "Run again" and "Stop" are about it.
	Latest func() string
}

// Run is a program that the user wants to run. The values in Program.Env may
// be secrets: they are for the program alone.
type Run struct {
	ID, Title string // ID stays the same for the same thing
	Program   runs.Program
}

// runNotes are what is remembered of a project, outside of it.
type runNotes struct {
	Folder  string   `json:"folder"`
	Chosen  string   `json:"chosen,omitempty"`  // an ID
	Allowed []string `json:"allowed,omitempty"` // runs.Program.Print
	// Values are the variables' that the project's file has no value for, by
	// the configuration's name.
	Values map[string]map[string]string `json:"values,omitempty"`
}

const (
	runTitle     = "Run" // of the menu
	runNotesFile = "runs.json"
	mostAllowed  = 500
)

// runBook is what is known of a project's runs.
type runBook struct {
	Runs
	project string
	notes   runNotes
	file    *runs.File // nil: not read yet
	fileErr error
	found   *runs.Found // nil: not looked for yet
	foundAt time.Time
	stale   bool // something has changed that counts for found
	looking bool
	at      map[string]ranIn // by ID, of what was started
}

type ranIn struct{ title, dir string }

// SetRuns gives the main menu its entry Run, and the start button in the title
// bar the programs of the project.
func (s *Workbench) SetRuns(r Runs) error {
	s.runs = &runBook{Runs: r}
	name := func(what string, id func() string) func() string {
		return func() string {
			if c, ok := runs.Parse(id()); ok {
				return what + " \"" + oneLine(c.Title(), 40) + "\""
			}
			return what
		}
	}
	chosen := func() string { return s.book().notes.Chosen }
	inProject := func() bool { return s.project != "" }
	noFolder := func() string { return "Open a folder first" }
	start := name("Run", chosen)
	var errs []error
	for _, c := range []Command{
		{ID: "run.start", Title: "Run...", Icon: "play", Keys: "Shift+F10", Reserved: true, Enabled: inProject, Why: noFolder,
			title: func() string {
				if chosen() == "" {
					return "Run..."
				}
				return start()
			},
			Run: func() {
				if id := chosen(); id != "" {
					s.StartRun(id)
				} else {
					s.openRuns(true)
				}
			}},
		{ID: "run.again", Title: "Run again", title: name("Run again", r.Latest), Icon: "refresh", Keys: "Ctrl+F5", Reserved: true,
			Enabled: func() bool { return r.Latest() != "" }, Why: func() string { return "Nothing has been run" }, Run: func() { s.StartRun(r.Latest()) }},
		{ID: "run.stop", Title: "Stop", title: name("Stop", s.toStop), Icon: "stop", Keys: "Ctrl+F2", Reserved: true,
			Enabled: func() bool { return s.toStop() != "" }, Why: func() string { return "Nothing is running" }, Run: func() { r.Stop(s.toStop()) }},
		{ID: "run.edit", Title: "Edit configurations...", Icon: "settings", Enabled: inProject, Why: noFolder, Run: func() { s.editRuns("", "") }},
	} {
		errs = append(errs, s.AddCommand(c))
	}
	return errors.Join(errs...)
}

// toStop is the run that Stop ends: the one that shows, or the chosen one.
func (s *Workbench) toStop() string {
	b := s.book()
	for _, id := range []string{b.Latest(), b.notes.Chosen} {
		if id != "" && b.Running(id) {
			return id
		}
	}
	return ""
}

// book is what is known of this project's runs.
func (s *Workbench) book() *runBook {
	b := s.runs
	if b.project != s.project {
		*b = runBook{Runs: b.Runs, project: s.project}
		notes, err := s.cfg.runNotes(s.project)
		if err != nil {
			s.Say("What was run here before could not be read: " + err.Error())
		}
		b.notes = notes
	}
	return b
}

func (c config) runNotes(project string) (runNotes, error) {
	var list []runNotes
	err := c.read(runNotesFile, &list)
	for _, n := range list {
		if SamePath(n.Folder, project) {
			return n, err
		}
	}
	return runNotes{Folder: project}, err
}

// noteRun changes what is remembered of the project. Another window may have
// changed it too.
func (s *Workbench) noteRun(change func(n *runNotes)) error {
	var list []runNotes
	if err := s.cfg.read(runNotesFile, &list); err != nil {
		return err
	}
	b := s.book()
	now := b.notes // without a settings folder it is all there is
	for _, n := range list {
		if SamePath(n.Folder, s.project) {
			now = n
		}
	}
	now.Folder = s.project
	change(&now)
	b.notes = now
	list = slices.DeleteFunc(list, func(n runNotes) bool { return SamePath(n.Folder, s.project) })
	return s.cfg.write(runNotesFile, append(list, now))
}

func (s *Workbench) keepRun(change func(n *runNotes)) {
	if err := s.noteRun(change); err != nil {
		s.Say("It could not be remembered: " + err.Error())
	}
}

func (n *runNotes) allow(print string) {
	if print != "" && !slices.Contains(n.Allowed, print) {
		n.Allowed = append(n.Allowed, print)
		n.Allowed = n.Allowed[max(len(n.Allowed)-mostAllowed, 0):]
	}
}

// moveRunNotes has them follow a folder that was renamed.
func (c config) moveRunNotes(from, to string) error {
	var list []runNotes
	if err := c.read(runNotesFile, &list); err != nil {
		return err
	}
	news := false
	var out []runNotes
	for _, n := range list {
		if now, ok := Moved(n.Folder, from, to); ok {
			n.Folder, news = now, true
			out = slices.DeleteFunc(out, func(o runNotes) bool { return SamePath(o.Folder, now) })
		} else if slices.ContainsFunc(out, func(o runNotes) bool { return SamePath(o.Folder, n.Folder) }) {
			continue // for another folder, which is gone
		}
		out = append(out, n)
	}
	if !news {
		return nil
	}
	return c.write(runNotesFile, out)
}

// ---- what there is to run -----------------------------------------------------------

func (b *runBook) path() string { return filepath.Join(b.project, filepath.FromSlash(b.File)) }

// lookForRuns reads the project's file, and looks through the others where
// that has not been done or something has changed. An open list then shows what
// is new.
func (s *Workbench) lookForRuns() {
	b := s.book()
	if s.project == "" || b.looking {
		return
	}
	b.looking = true
	look := b.found == nil || b.stale || time.Since(b.foundAt) > time.Minute
	synced := cloudSynced(s.project, cloudRoots())
	project, path := b.project, b.path()
	s.background(func() func() {
		f, err := runs.Read(path)
		var found runs.Found
		if look && !synced { // reading a file there can make the sync client fetch it
			ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
			found, _ = runs.Suggest(ctx, project)
			stop()
		}
		return func() {
			b.looking = false
			if b.project != project {
				return
			}
			b.file, b.fileErr = f, err
			if look {
				b.found, b.foundAt, b.stale = &found, time.Now(), false
			}
			if m := s.menu; m != nil && m.again != nil {
				m.items, m.sub, m.hl = m.again(), nil, min(m.hl, 0)
			}
			s.Redraw()
		}
	})
}

// runItems lists what can be run. pick is what happens to it.
func (s *Workbench) runItems(pick func(id string)) (own, found []MenuItem) {
	b := s.book()
	item := func(c runs.Config, title string) MenuItem {
		id := c.ID()
		it := MenuItem{Label: oneLine(title, 60), Icon: "play", Checked: id == b.notes.Chosen, Run: func() { pick(id) }}
		if c.Bad != "" {
			it.Disabled, it.Why = true, c.Bad
		} else if b.Running(id) {
			it.Detail = "running"
		}
		return it
	}
	if b.fileErr != nil {
		own = append(own, MenuItem{Label: filepath.Base(b.File) + " can't be read", Icon: "warning", Run: func() { s.runError(b.File, b.fileErr) }})
	} else if b.file != nil {
		for _, c := range b.file.Configs {
			title := c.Name
			if title == "" {
				title = "Without a name"
			}
			own = append(own, item(c, title))
		}
	}
	if b.found == nil {
		return own, []MenuItem{{Label: "Looking through the project...", Disabled: true, Run: func() {}}}
	}
	for _, g := range []struct {
		title string
		list  []runs.Config
	}{{"Go programs", b.found.Go}, {"npm scripts", b.found.NPM}, {"Make targets", b.found.Make}} {
		it := MenuItem{Label: g.title, Icon: "code"}
		for _, c := range g.list {
			it.Items = append(it.Items, item(c, c.Title()))
		}
		if len(it.Items) > 0 {
			found = append(found, it)
		}
	}
	return own, found
}

// chooseRun is what the start button runs from now on.
func (s *Workbench) chooseRun(id string) {
	s.keepRun(func(n *runNotes) { n.Chosen = id })
	s.Redraw()
}

// startCommands are the other things that can be started.
func (s *Workbench) startCommands(item func(id string, c *Command) MenuItem) (out []MenuItem) {
	for _, id := range s.cmdOrder {
		if c := s.commands[id]; c.Runner {
			out = append(out, item(id, c))
		}
	}
	return out
}

// runTopMenu is Run in the main menu.
func (s *Workbench) runTopMenu() []MenuItem {
	own, found := s.runItems(s.StartRun)
	list := MenuItem{Label: "Configurations", Icon: "play", Items: own}
	if len(own) == 0 {
		list.Disabled, list.Why = true, "None yet"
	}
	return slices.Concat([]MenuItem{s.commandItem("run.start"), s.commandItem("run.again"), s.commandItem("run.stop"), {}, list}, found,
		[]MenuItem{{}, s.commandItem("run.edit"), {}},
		s.startCommands(func(id string, _ *Command) MenuItem { return s.commandItem(id) }))
}

// runList is the start button's: a choice there does not start anything,
// unless now is set.
func (s *Workbench) runList(now bool) []MenuItem {
	pick := func(id string) {
		if s.chooseRun(id); now {
			s.StartRun(id)
		}
	}
	own, found := s.runItems(pick)
	items := append([]MenuItem{{Label: "Run"}}, append(own, found...)...)
	if now {
		return append(items, MenuItem{}, s.commandItem("run.edit"))
	}
	none := s.book().notes.Chosen == ""
	items = append(append(items, MenuItem{}), s.startCommands(func(id string, c *Command) MenuItem {
		return MenuItem{Label: c.Title, Icon: c.Icon, Checked: none && id == s.runner, Run: func() { s.runner = id; s.chooseRun("") }}
	})...)
	return append(items, MenuItem{}, s.commandItem("run.edit"))
}

// openRuns shows the list under the start button.
func (s *Workbench) openRuns(now bool) {
	x := s.w / 2
	if s.runPill != nil {
		x = s.runPill.Rect().X
	}
	s.openRunList(x, titleH-2, now)
}

func (s *Workbench) runMenu(x, y float32) {
	if s.runs != nil && s.project != "" {
		s.openRunList(x, y, false)
		return
	}
	items := s.startCommands(func(id string, c *Command) MenuItem {
		return MenuItem{Label: c.Title, Icon: c.Icon, Checked: id == s.runner, Run: func() { s.runner = id; s.Redraw() }}
	})
	s.OpenMenu(x, y, append([]MenuItem{{Label: "Run"}}, items...))
}

func (s *Workbench) openRunList(x, y float32, now bool) {
	again := func() []MenuItem { return s.runList(now) }
	s.OpenMenu(x, y, again())
	s.menu.again = again
	s.lookForRuns()
}

// ---- running ------------------------------------------------------------------------

// StartRun runs a configuration of the project, by the ID of a Run. It is the
// only way to one: the user is asked here about what the project's files want
// to run and what was not run before.
func (s *Workbench) StartRun(id string) {
	if s.runs == nil || s.project == "" {
		return
	}
	b := s.book()
	c, ok := runs.Parse(id)
	if !ok {
		return
	}
	project, path := b.project, b.path()
	s.background(func() func() {
		var err error
		if c.Name != "" {
			var f *runs.File
			if f, err = runs.Read(path); err == nil {
				if x := f.Named(c.Name); x != nil {
					c = *x
				} else {
					i := slices.IndexFunc(f.Configs, func(x runs.Config) bool { return x.Name == c.Name })
					if err = errors.New("There is no such configuration in " + b.File + " any more."); i >= 0 {
						err = errors.New(f.Configs[i].Bad)
					}
				}
			}
		}
		notes, noted := s.cfg.runNotes(project)
		if s.cfg.dir == "" {
			notes = b.notes
		}
		var p runs.Program
		if err == nil {
			err = noted // the values are there
		}
		if err == nil {
			p, err = c.Resolve(project, exec.LookPath, lookEnv(notes.Values[c.Name]))
		}
		return func() {
			if s.project != project {
				return
			}
			run := Run{ID: id, Title: oneLine(c.Title(), 60), Program: p}
			var missing *runs.MissingError
			switch {
			case errors.As(err, &missing):
				s.editRuns(c.Name, err.Error()+" Fill it in here: it stays on this PC.")
			case err != nil:
				s.runError(run.Title, err)
			case !slices.Contains(notes.Allowed, p.Print()):
				s.askRun(run, c)
			default:
				s.startRun(run)
			}
		}
	})
}

// lookEnv has the user's own values, then those of the environment.
func lookEnv(own map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		if v, ok := own[name]; ok {
			return v, true
		}
		return os.LookupEnv(name)
	}
}

func (s *Workbench) startRun(r Run) {
	if s.book().notes.Chosen != r.ID {
		s.chooseRun(r.ID)
	}
	if s.runs.at == nil {
		s.runs.at = map[string]ranIn{}
	}
	s.runs.at[r.ID] = ranIn{title: r.Title, dir: r.Program.Dir}
	s.runs.Start(r)
	s.Redraw()
}

func (s *Workbench) runError(title string, err error) {
	s.Ask("\""+title+"\" can't be run", err.Error(), "Edit configurations...", func() { s.editRuns("", "") })
}

// askRun shows what would run. Enter is no yes here.
func (s *Workbench) askRun(r Run, c runs.Config) {
	s.AskCareful("Run \""+r.Title+"\"?", "", "Run", func() {
		s.keepRun(func(n *runNotes) { n.allow(r.Program.Print()) })
		s.startRun(r)
	})
	d := s.dialog
	d.both = true
	d.ask = runQuestion(r, c)
	d.view = func(w float32) ui.Element {
		const bar = 12
		col := ui.Div().Col().W(w-bar).Gap(10).Padding(0, 0, 4, 0) // below, for the tails of the last line
		for _, p := range d.ask {
			col.Children(ui.Wrapped(p.say, s.colors.Muted, w-bar).SizePx(fontPx))
			if len(p.lines) > 0 {
				box := ui.Div().Col().W(w-bar).P(9).Gap(4).Rounded(6).Bg(s.colors.Panel).Border(1, s.colors.PopupLine)
				for _, l := range p.lines {
					box.Children(ui.Wrapped(l, s.colors.Text, w-bar-20).SizePx(12).FontFamily(FamilyCode))
				}
				col.Children(box)
			}
		}
		// Around it are the title, the buttons and the edges of the box: 112.
		return ui.Scroll(&d.scroll).W(w).FitWindow(70).BarColor(barColor).Children(col)
	}
}

// askPart is a sentence of a question, with what it is about below it.
type askPart struct {
	say   string
	lines []string
}

func runQuestion(r Run, c runs.Config) []askPart {
	p := r.Program
	out := []askPart{{"This comes from the project's files, and was not run on this PC before. It runs:", []string{p.Line}}}
	if len(p.Also) > 0 {
		out = append(out, askPart{"In package.json that is:", p.Also})
	}
	out = append(out, askPart{"In the folder:", []string{p.Dir}})
	var env, own []string
	for _, v := range c.Env {
		if v.Elsewhere {
			own = append(own, v.Name)
		} else {
			env = append(env, v.Name+"="+v.Value)
		}
	}
	if len(env) > 0 {
		out = append(out, askPart{"With these values from the file:", env})
	}
	if len(own) > 0 {
		out = append(out, askPart{"It also gets your values for:", []string{strings.Join(own, ", ")}})
	}
	return append(out, askPart{"The project's own code runs then, and can do all that you can. This question comes again when the command changes, but not when the code does.", nil})
}

// ---- the title bar -------------------------------------------------------------------

// toStart is what the start button starts: the chosen program, else the chosen
// command. again: it runs already.
func (s *Workbench) toStart() (title, icon string, again, ok bool) {
	if s.runs != nil && s.project != "" {
		b := s.book()
		if c, ok := runs.Parse(b.notes.Chosen); ok {
			return oneLine(c.Title(), 60), "play", b.Running(b.notes.Chosen), true
		}
	}
	if c := s.commands[s.runner]; c != nil {
		return c.Title, c.Icon, false, true
	}
	return "", "", false, false
}
