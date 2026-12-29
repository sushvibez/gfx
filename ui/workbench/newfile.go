package workbench

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// newIn is the folder where a new file goes: the one chosen in the file tree,
// or that of the file chosen there, else the project's.
func (s *Workbench) newIn() string {
	if h := s.panes[FilesID]; h != nil {
		if f, ok := h.pane.(*files); ok && f.root != nil {
			if n := f.chosen(); n != nil {
				if n.dir {
					return n.path
				}
				return filepath.Dir(n.path)
			}
		}
	}
	return s.project
}

// chosen is what is selected in the tree, nil for nothing. "Empty folder" and
// the like stand for the folder they are in.
func (f *files) chosen() *fileNode {
	path, _ := f.Rows.Selected.(string)
	if path, _, _ = strings.Cut(path, "\x00"); path == "" {
		return nil
	}
	return f.node(path)
}

// badName says what is wrong with a name for a new file or folder, "" for
// nothing.
func badName(name string) string {
	bad := "/"
	if runtime.GOOS == "windows" {
		bad = `<>:"/\|?*`
	}
	switch {
	case name == "":
		return "It needs a name."
	case name == "." || name == "..":
		return "That is not a name for it."
	case strings.ContainsAny(name, bad) || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' }):
		return "A name can't have any of these: " + strings.Join(strings.Split(bad, ""), " ")
	case runtime.GOOS == "windows" && (strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ")):
		return "A name can't end with a dot or a space."
	case !filepath.IsLocal(name):
		return "The system keeps that name for itself."
	}
	return ""
}

// free says why nothing new can be made at a path, "" when it can.
func free(path string) string {
	switch _, err := os.Lstat(path); {
	case err == nil:
		return filepath.Base(path) + " is there already."
	case !errors.Is(err, fs.ErrNotExist):
		return "It can't be made there. " + notMade(err)
	}
	return ""
}

// shortPath is a path in the project from its folder on, else the whole one.
func (s *Workbench) shortPath(path string) string {
	if s.project != "" {
		if rel, err := filepath.Rel(filepath.Dir(s.project), path); err == nil && filepath.IsLocal(rel) {
			return rel
		}
	}
	return path
}

func (s *Workbench) newFile() {
	s.newNamed("New file", s.makeFile, func(path string) {
		s.showInTree(path)
		s.OpenFile(path)
	})
}

func (s *Workbench) newFolder() {
	s.newNamed("New folder", func(path string) error { return os.Mkdir(path, 0o777) }, s.showInTree)
}

// newNamed asks for the name of something new in the chosen folder. What is
// there is not touched: make has to refuse then.
func (s *Workbench) newNamed(title string, make func(path string) error, made func(path string)) {
	dir := s.newIn()
	s.Prompt(title, "It is made in "+s.shortPath(dir)+".", "", "Create", nil)
	d := s.dialog
	d.check = func() string {
		name := strings.TrimSpace(d.line.Text.Get())
		if why := badName(name); why != "" {
			return why
		}
		path := filepath.Join(dir, name)
		if why := free(path); why != "" {
			return why
		}
		if err := make(path); err != nil {
			return "It could not be made. " + notMade(err)
		}
		d.run = func() { made(path) }
		return ""
	}
}

// makeFile makes an empty file, or what the program makes of that kind. One
// that is there is not touched.
func (s *Workbench) makeFile(path string) error {
	if f := s.opts.NewFile[strings.ToLower(filepath.Ext(path))]; f != nil {
		return f(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
	if err != nil {
		return err
	}
	return f.Close()
}

// showInTree has the tree read a folder in which something is new, and selects
// that. A new folder is opened.
func (s *Workbench) showInTree(path string) {
	if h := s.panes[FilesID]; h != nil {
		if f, ok := h.pane.(*files); ok {
			if n := f.node(filepath.Dir(path)); n != nil && n.dir {
				for up := f.node(filepath.Dir(n.path)); up != nil && !up.open; up = f.node(filepath.Dir(up.path)) {
					up.open = true
				}
				f.Rows.Selected, f.show = path, path
				n.read = false
				f.expand(n)
			}
		}
	}
}

// shown opens and scrolls to what showInTree waits for, once its folder has
// been read.
func (f *files) shown(in *fileNode) {
	if f.show == "" || filepath.Dir(f.show) != in.path {
		return
	}
	n, picked := f.node(f.show), f.Rows.Selected == f.show
	f.show = ""
	if n == nil || !picked { // it has gone, or the user is at something else
		return
	}
	if n.dir {
		f.expand(n)
	}
	f.Rows.rows = f.list()
	if i := f.Rows.index(); i >= 0 {
		f.Rows.pick(i)
	}
}

// newProject asks for a name, makes a folder of that name and opens it.
func (s *Workbench) newProject() {
	in := s.besideProject()
	if in == "" {
		in, _ = os.UserHomeDir()
	}
	if s.opts.NewProjects != nil {
		s.newProjectForm(in)
		return
	}
	s.newProjectIn(in, "")
}

func (s *Workbench) newProjectIn(in, name string) {
	s.Prompt("New project", "A folder of this name is made in "+in+", and opened.", name, "Create", nil)
	d := s.dialog
	d.others = []Choice{{Label: "Another place...", Run: func() {
		name := strings.TrimSpace(d.line.Text.Get())
		s.ChooseFolder("Where the project goes", "Use this folder", in, func(dir string) { s.newProjectIn(dir, name) })
	}}}
	d.check = func() string {
		name := strings.TrimSpace(d.line.Text.Get())
		if why := badName(name); why != "" {
			return why
		}
		path := filepath.Join(in, name)
		if why := free(path); why != "" {
			return why
		}
		if err := os.Mkdir(path, 0o777); err != nil {
			return "It could not be made. " + notMade(err)
		}
		d.run = func() { s.OpenProject(path) }
		return ""
	}
}

// besideProject is the folder that the open project is in, or the last one,
// "" without any.
func (s *Workbench) besideProject() string {
	switch {
	case s.project != "":
		return filepath.Dir(s.project)
	case len(s.recent) > 0:
		return filepath.Dir(s.recent[0])
	}
	return ""
}

// openNamed opens a file that the user has named. A folder is no file.
func (s *Workbench) openNamed(path string) {
	st, err := os.Stat(path)
	switch {
	case err != nil:
		s.Say("Could not open " + filepath.Base(path) + ": " + reason(err))
	case st.IsDir():
		s.Say(filepath.Base(path) + " is a folder. Open it as a project.")
	default:
		s.OpenFile(path)
	}
}

// notMade is why something could not be written.
func notMade(err error) string {
	if errors.Is(err, fs.ErrPermission) {
		return "You have no right to write there."
	}
	return reason(err)
}
