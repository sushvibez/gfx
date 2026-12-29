package workbench

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/codeview"
)

// Property is a line of what there is to say about something. One without a
// Name is a remark over the whole width.
type Property struct{ Name, Value string }

// Describer is a Pane that knows more about what it shows than its file's
// size and dates. show may be called at once, and again when there is more,
// on the UI goroutine: each time with all of it. With a method Kind() string
// it also says what it shows in a word ("Drawing", for "Drawing properties"),
// which Options.FileKind does for files.
type Describer interface {
	Properties(show func([]Property))
}

// SetDescriber says what there is to say about files with an extension
// (".kind"), whether they are open or chosen in the file tree. A pane that is
// a Describer speaks for itself.
func (s *Workbench) SetDescriber(ext string, describe func(path string, show func([]Property))) {
	s.describers[ext] = describe
}

// properties is the open window of properties.
type properties struct {
	file, more []Property
	left       atomic.Bool // the user has closed it
	scroll     ui.ScrollState
}

// fileKind is the word for a file before "properties".
func (s *Workbench) fileKind(path string) string {
	if of := s.opts.FileKind; of != nil && path != "" {
		if k := of(filepath.Base(path)); k != "" {
			return k
		}
	}
	return "File"
}

// propertiesTitle is the name of the command Properties for what it is about
// now.
func (s *Workbench) propertiesTitle() string {
	what, _ := s.subject()
	if what == "" {
		what = "File"
	}
	return what + " properties"
}

// subject is what the command Properties is about: what it is ("File"), ""
// for nothing, and what shows them.
func (s *Workbench) subject() (what string, show func()) {
	if h := s.panes[FilesID]; h != nil && s.focus == FilesID {
		if f, ok := h.pane.(*files); ok {
			path, _ := f.Rows.Selected.(string)
			if n := f.node(path); path != "" && n != nil {
				return f.properties(n)
			}
		}
	}
	for _, id := range []string{s.focus, s.frontTab()} {
		h := s.panes[id]
		if h == nil || h.pane == nil {
			continue
		}
		d, _ := h.pane.(Describer)
		if path := s.fileOf(id); d != nil || path != "" {
			what := s.fileKind(path)
			if k, ok := h.pane.(interface{ Kind() string }); ok {
				what = k.Kind()
			}
			return what, func() { s.showProperties(what, s.title(id), path, d) }
		}
	}
	return "", nil
}

func (f *files) properties(n *fileNode) (what string, show func()) {
	if what = "Folder"; !n.dir {
		what = f.Shell.fileKind(n.path)
	}
	return what, func() { f.Shell.showProperties(what, n.name, n.path, nil) }
}

// propertiesItem is the last line of a file's or a folder's menu.
func (f *files) propertiesItem(n *fileNode) MenuItem {
	what, show := f.properties(n)
	return MenuItem{Label: what + " properties...", Icon: "info", Run: show}
}

func (s *Workbench) showSelected() {
	if _, show := s.subject(); show != nil {
		show()
	}
}

// Branch is the branch that the project is on, as last read for the file tree
// or the Git window; "" when there is none or it has not been read.
func (s *Workbench) Branch() string {
	if s.git.branch == "detached" {
		return ""
	}
	return s.git.branch
}

func (s *Workbench) projectProperties() {
	d := s.showProperties("Project", filepath.Base(s.project), s.project, nil)
	if g := s.git; g.branch != "" {
		branch := g.branch
		if g.upstream != "" {
			branch += ", follows " + g.upstream
		}
		d.more = append(d.more, Property{"Branch", branch})
	}
}

// showProperties opens the window for a file or a folder ("" for neither),
// and what a pane adds to it. what is the word for it: "File".
func (s *Workbench) showProperties(what, name, path string, d Describer) *properties {
	p := &properties{file: []Property{{"Name", name}}}
	s.Ask(what+" properties", "", "Close", func() { p.left.Store(true) })
	s.dialog.view = func(w float32) ui.Element { return s.propertyRows(p, w) }
	s.dialog.undo = func() { p.left.Store(true) }
	if path != "" {
		p.file = append(p.file, Property{"Path", path})
		s.background(func() func() {
			st, err := os.Stat(path)
			return func() {
				switch {
				case err != nil:
					p.file = append(p.file, Property{"", reason(err)})
				case st.IsDir():
					p.file = append(p.file, Property{"Changed", when(st.ModTime())})
					s.measure(p, path)
				default:
					p.file = append(p.file, Property{"Kind", kindName(path)}, Property{"Size", exactSize(st.Size())}, Property{"Changed", when(st.ModTime())})
					if t, ok := created(st); ok {
						p.file = append(p.file, Property{"Made", when(t)})
					}
				}
			}
		})
	}
	show := func(l []Property) { p.more = l; s.Redraw() }
	if d != nil {
		d.Properties(show)
	} else if f := s.describers[strings.ToLower(filepath.Ext(path))]; f != nil {
		f(path, show)
	}
	return p
}

func when(t time.Time) string { return t.Local().Format("2 January 2006, 15:04") }

func exactSize(n int64) string {
	if n < 1<<10 {
		return count(int(n), "byte")
	}
	return sizeText(n) + " (" + groups(n) + " bytes)"
}

// groups writes a number with spaces: 12 345 678.
func groups(n int64) string {
	b := []byte{}
	for i := 0; n > 0 || i == 0; i++ {
		if i > 0 && i%3 == 0 {
			b = append(b, ' ')
		}
		b = append(b, byte('0'+n%10))
		n /= 10
	}
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

// measure counts what is in a folder, without following links. It ends when
// the window is closed.
func (s *Workbench) measure(p *properties, dir string) {
	if cloudSynced(dir, cloudRoots()) {
		p.file = append(p.file, Property{"", "It is synced to a cloud drive, so its content is not counted."})
		return
	}
	at := len(p.file)
	p.file = append(p.file, Property{"Content", "Counting..."})
	s.background(func() func() {
		var files, folders, unread int
		var size int64
		filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			switch {
			case p.left.Load():
				return filepath.SkipAll
			case err != nil:
				unread++
			case path == dir:
			case e.IsDir():
				if cloudSynced(path, cloudRoots()) {
					unread++
					return fs.SkipDir
				}
				folders++
			case e.Type().IsRegular():
				files++
				if st, err := e.Info(); err == nil {
					size += st.Size()
				}
			}
			return nil
		})
		return func() {
			p.file[at].Value = groupedCount(files, "file") + " in " + groupedCount(folders, "folder")
			p.file = append(p.file, Property{"Size", exactSize(size)})
			if unread > 0 {
				p.file = append(p.file, Property{"", count(unread, "folder") + " could not be read and " + map[bool]string{true: "is", false: "are"}[unread == 1] + " not counted."})
			}
		}
	})
}

func groupedCount(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return groups(int64(n)) + " " + noun + "s"
}

func (s *Workbench) propertyRows(p *properties, w float32) ui.Element {
	c := s.colors
	const names = 120
	const bar = 12
	col := ui.Div().Col().W(w - bar).Gap(8)
	for i, l := range [][]Property{p.file, p.more} {
		if len(l) == 0 {
			continue
		}
		if i > 0 && len(p.file) > 0 {
			col.Children(ui.Div().H(1).Bg(c.PopupLine))
		}
		for _, x := range l {
			if x.Name == "" {
				col.Children(ui.Wrapped(x.Value, c.Muted, w-bar).SizePx(fontPx))
				continue
			}
			col.Children(ui.Div().Row().W(w-bar).Gap(8).Role(ui.RoleListItem, x.Name+": "+x.Value).Children(
				ui.Div().W(names).Children(ui.Wrapped(x.Name, c.Muted, names).SizePx(fontPx)),
				ui.Wrapped(s.fold(x.Value, w-bar-names-12), c.Text, w-bar-names-8).SizePx(fontPx)))
		}
	}
	return ui.Scroll(&p.scroll).W(w).FitWindow(90).BarColor(barColor).Children(col)
}

// fold breaks a long path into lines, after a separator where there is one:
// the toolkit breaks at spaces.
func (s *Workbench) fold(t string, w float32) string {
	if !strings.ContainsAny(t, `/\`) {
		return t
	}
	var out strings.Builder
	r := []rune(t)
	for s.textWidth(string(r)) > w {
		n, cut := 1, 0
		for n < len(r) && s.textWidth(string(r[:n+1])) <= w {
			if n++; r[n-1] == '/' || r[n-1] == '\\' {
				cut = n
			}
		}
		if cut > 0 {
			n = cut
		}
		out.WriteString(string(r[:n]) + "\n")
		r = r[n:]
	}
	return out.String() + string(r)
}

// Properties are those of a text.
func (f *filePane) Properties(show func([]Property)) {
	if f.text == nil {
		return
	}
	if d := f.doc; d != nil && f.read && f.err == "" {
		list := []Property{{"Encoding", d.Format().Encoding.String()}, {"Lines", groups(int64(d.Buffer().Text().Lines()))}, {"Line ends", f.ends}}
		if d.Dirty() {
			list = append(list, Property{Value: "It has changes that are not saved: the size is the file's."})
		}
		show(list)
		return
	}
	if t, ok := f.text.Source().(*codeview.Text); ok && f.read && f.err == "" {
		show([]Property{{"Encoding", t.Encoding}, {"Lines", groups(int64(t.Lines()))}})
	}
}
