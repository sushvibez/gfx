package workbench

import (
	"path/filepath"
	"slices"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

// Ids of the ready-made tools.
const (
	FilesID    = "files"
	ProjectsID = "projects"
	ProblemsID = "problems"
	GitID      = "git"
)

// ---- projects -----------------------------------------------------------

type projects struct {
	ListPane
	rest, idle []*openProject // the open ones as they are listed, see openRows
	entered    int
	build      uint64
}

// ProjectsTool lists the open projects and the folders opened before.
func ProjectsTool() Tool {
	return Tool{ID: ProjectsID, Title: "Projects", Icon: "projects", Slot: dock.Left, New: newProjects}
}

func newProjects(c Context) (Pane, error) {
	p := &projects{ListPane: NewListPane(c, 28)}
	p.Rows.Build = p.list
	return p, nil
}

func (s *Workbench) projectRow(path string) Row {
	return Row{Key: path, Avatar: filepath.Base(path), Label: filepath.Base(path), Detail: filepath.Dir(path),
		Open: func() { s.OpenProject(path) }}
}

func (p *projects) list() []Row {
	s := p.Shell
	var out []Row
	if s.win != nil {
		out = p.openRows()
	}
	head := len(out) > 0
	for _, path := range s.recent {
		if s.win != nil && s.win.find(path) != nil {
			continue
		}
		if head {
			head = false
			out = append(out, Row{Heading: true, Label: "Recent"})
		}
		r := s.projectRow(path)
		if s.project != "" && SamePath(path, s.project) {
			r.Chip, r.Detail = "Open", ""
		}
		r.Menu = func() []MenuItem {
			return []MenuItem{{Label: "Open", Icon: "projects", Run: r.Open},
				{Label: "Remove from this list", Icon: "close", Run: func() {
					s.recent = removeRecent(s.recent, path)
					s.saveRecent()
					s.Redraw()
				}}}
		}
		out = append(out, r)
	}
	return out
}

func (p *projects) Actions() []Action {
	if !p.Shell.canPickFolder() {
		return nil
	}
	return []Action{{Icon: "plus", Tip: p.Shell.tipKeys("Open folder", "project.open"), Run: p.Shell.pickFolder}}
}

func (p *projects) View() ui.Element {
	if len(p.Shell.recent) == 0 && len(p.list()) == 0 {
		return p.Shell.offerFolder("No recent projects.", "A project is a folder. The ones you open are listed here.")
	}
	return p.Rows.View(true)
}

// ---- problems -----------------------------------------------------------

// Severity orders problems.
type Severity int

const (
	Info Severity = iota
	Warning
	Error
)

// Problem is one line of the Problems window.
type Problem struct {
	Severity Severity
	Text     string
	Where    string // the file, line or part it is about
	// Open shows it, nil when there is nowhere to go.
	Open func()
}

// Problems is the list behind the Problems window. Each source (a compiler,
// a checker) replaces its own. UI goroutine only.
type Problems struct {
	s       *Workbench
	sources []string
	by      map[string][]Problem
}

// Problems is the list others fill.
func (s *Workbench) Problems() *Problems { return &s.problems }

// Set replaces a source's problems; none removes the source.
func (p *Problems) Set(source string, list []Problem) {
	if p.by == nil {
		p.by = map[string][]Problem{}
	}
	if len(list) == 0 {
		delete(p.by, source)
		p.sources = slices.DeleteFunc(p.sources, func(x string) bool { return x == source })
	} else {
		if p.by[source] == nil {
			p.sources = append(p.sources, source)
		}
		p.by[source] = slices.Clone(list)
	}
	p.s.Redraw()
}

// Counts are the errors and the warnings.
func (p *Problems) Counts() (errors, warnings int) {
	for _, l := range p.by {
		for _, x := range l {
			switch x.Severity {
			case Error:
				errors++
			case Warning:
				warnings++
			}
		}
	}
	return errors, warnings
}

// severityLook is a severity's icon and its colour.
func (s *Workbench) severityLook(x Severity) (icon string, c ui.RGBA) {
	switch x {
	case Error:
		return "error", s.colors.Red
	case Warning:
		return "warning", s.colors.Yellow
	}
	return "info", s.colors.Blue
}

type problemsPane struct{ ListPane }

// ProblemsTool shows what Workbench.Problems holds, with a dot on its icon
// while there are errors or warnings.
func ProblemsTool() Tool {
	return Tool{ID: ProblemsID, Title: "Problems", Icon: "problems", Slot: dock.Bottom, New: newProblems,
		Badge: func(s *Workbench) (Severity, bool) {
			if e, w := s.problems.Counts(); e > 0 {
				return Error, true
			} else if w > 0 {
				return Warning, true
			}
			return Info, false
		}}
}

func newProblems(c Context) (Pane, error) {
	p := &problemsPane{NewListPane(c, 24)}
	p.Rows.Build = p.list
	return p, nil
}

func (p *problemsPane) list() []Row {
	var out []Row
	for _, src := range p.Shell.problems.sources {
		out = append(out, Row{Heading: true, Label: src})
		for i, x := range p.Shell.problems.by[src] {
			r := Row{Key: [2]any{src, i}, Label: x.Text, Detail: x.Where, Open: x.Open}
			r.Icon, r.IconColor = p.Shell.severityLook(x.Severity)
			out = append(out, r)
		}
	}
	return out
}

func (p *problemsPane) View() ui.Element {
	if len(p.Shell.problems.sources) == 0 {
		return p.Shell.Empty("No problems reported.", "", "", nil)
	}
	return p.Rows.View(true)
}
