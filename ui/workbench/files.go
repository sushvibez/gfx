package workbench

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

// files is the Files window: the open folder as a tree. A folder is read
// when it is expanded and not before, one level at a time. Of a file only
// the beginning is read, for its menu, and not in a synced folder, so the
// tree cannot pull content out of one.
type files struct {
	ListPane
	root   *fileNode
	asking bool   // a file is being looked at before the question to delete it
	show   string // what is new, to be selected once its folder has been read
	over   string // the folder that files are dragged over
	carry  carry
	zone   *ui.DivEl // around the list, of the last frame
}

type fileNode struct {
	name, path    string
	dir           bool
	open          bool // expanded
	read, reading bool
	err           string
	kids          []*fileNode
	again         bool // asked for while reading
	pace          pace // of reading it after notices

	mark    mark
	inside  bool // mark is that of something in the folder
	marksOf int  // Workbench.marksNew when it was looked up
}

// readDir is os.ReadDir; a test counts the calls.
var readDir = os.ReadDir

// FilesTool shows the open folder as a tree. SetOpener and FileTool say what
// opens a file, Options.FileIcon what one looks like.
func FilesTool() Tool {
	return Tool{ID: FilesID, Title: "Files", Icon: "files", Slot: dock.Left, Open: true, New: newFiles}
}

func newFiles(c Context) (Pane, error) {
	f := &files{ListPane: NewListPane(c, 24)}
	f.Rows.Build = f.list
	f.Rows.blank = func() []MenuItem { // the free part below stands for the project's folder
		f.Rows.Selected = f.root.path
		return f.rootMenu()
	}
	f.Rows.marked = func(r *Row) bool { // the folder with all that shows of it
		key, _ := r.Key.(string)
		path, _, _ := strings.Cut(key, "\x00")
		return f.over != "" && within(f.over, path)
	}
	f.Rows.drag = f.drag
	f.Rows.several = f.severalRow
	if c.Project != "" {
		f.root = &fileNode{name: filepath.Base(c.Project), path: c.Project, dir: true}
		f.expand(f.root)
	}
	return f, nil
}

// expand opens a folder and reads it the first time.
func (f *files) expand(n *fileNode) {
	n.open = true
	if !n.read {
		f.load(n)
	}
	f.Shell.watchFiles()
	f.Shell.Redraw()
}

// expanded are the folders whose content is in the tree.
func (f *files) expanded() (out []string) {
	var visit func(n *fileNode)
	visit = func(n *fileNode) {
		if n.dir && n.open {
			out = append(out, n.path)
			for _, k := range n.kids {
				visit(k)
			}
		}
	}
	if f.root != nil {
		visit(f.root)
	}
	return out
}

// changed reads these folders again, as far as the tree has them.
func (f *files) changed(folders []string) {
	for _, d := range folders {
		n := f.node(d)
		switch {
		case n == nil || !n.dir:
		case n.open:
			f.Shell.soon(&n.pace, func() { f.load(n) })
		default:
			n.read = false // at its next expansion
		}
	}
}

// node is the tree's entry for a path, nil when it has not been read.
func (f *files) node(path string) *fileNode {
	if f.root == nil {
		return nil
	}
	rel, err := filepath.Rel(f.root.path, path)
	if err != nil || !filepath.IsLocal(rel) {
		return nil
	}
	n := f.root
	if rel == "." {
		return n
	}
	for name := range strings.SplitSeq(rel, string(filepath.Separator)) {
		i := slices.IndexFunc(n.kids, func(k *fileNode) bool { return pathKey(k.name) == pathKey(name) })
		if i < 0 {
			return nil
		}
		n = n.kids[i]
	}
	return n
}

func (f *files) load(n *fileNode) {
	if n.reading {
		n.again = true
		return
	}
	n.reading = true
	path := n.path
	f.Shell.background(func() func() {
		began := time.Now()
		des, err := readDir(path)
		kids := make([]*fileNode, 0, len(des))
		repos, looked := map[string][]string{}, 0
		for _, d := range des {
			if d.Name() == ".git" {
				continue
			}
			if d.IsDir() && looked < maxProbe {
				looked++
				if p := filepath.Join(path, d.Name()); repoAt(p) {
					repos[p] = gitDirs(p)
				}
			}
			kids = append(kids, &fileNode{name: d.Name(), path: filepath.Join(path, d.Name()), dir: d.IsDir()})
		}
		slices.SortFunc(kids, byName)
		took := time.Since(began)
		return func() {
			n.pace.rest(8 * took)
			if n.path != path { // it was moved meanwhile
				n.reading, n.again = false, false
				f.load(n)
				return
			}
			if err != nil { // what was in it stays for its return
				n.read, n.reading, n.err = true, false, "Could not read this folder: "+err.Error()
				if n.again {
					n.again = false
					f.load(n)
				}
				return
			}
			old := map[string]*fileNode{}
			for _, k := range n.kids {
				old[k.name] = k
			}
			for i, k := range kids { // a refresh keeps what was expanded
				if o := old[k.name]; o != nil && o.dir == k.dir {
					kids[i] = o
				}
			}
			n.kids, n.read, n.reading, n.err = kids, true, false, ""
			if f.root != nil && within(f.Shell.project, n.path) {
				f.Shell.foundRepos(n.path, repos)
			}
			if n.again {
				n.again = false
				f.load(n)
				return
			}
			f.shown(n)
		}
	})
}

// byName sorts folders first.
func byName(a, b *fileNode) int {
	if a.dir != b.dir {
		if a.dir {
			return -1
		}
		return 1
	}
	return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
}

// refresh reads the expanded folders again; the others at their next
// expansion.
func (f *files) refresh() {
	if f.root != nil && f.root.reading {
		f.root.again = true
		return
	}
	var visit func(n *fileNode)
	visit = func(n *fileNode) {
		if !n.open {
			n.read = false
			return
		}
		for _, k := range n.kids {
			if k.dir {
				visit(k)
			}
		}
		f.load(n)
	}
	if f.root != nil {
		visit(f.root)
	}
	f.Shell.Redraw()
}

// FilesChanged has the Files tool read the project's expanded folders
// again: a program calls it after it has written there.
func (s *Workbench) FilesChanged() {
	if h := s.panes[FilesID]; h != nil {
		if f, ok := h.pane.(*files); ok {
			f.refresh()
		}
	}
}

func (f *files) collapse() {
	var visit func(n *fileNode)
	visit = func(n *fileNode) {
		for _, k := range n.kids {
			k.open = false
			visit(k)
		}
	}
	if f.root != nil {
		visit(f.root)
	}
	f.Shell.Redraw()
}

func (f *files) list() []Row {
	var out []Row
	cut := map[string]bool{}
	for _, p := range f.Shell.cutPaths() {
		cut[pathKey(p)] = true
	}
	var visit func(n *fileNode, depth int, faded bool)
	visit = func(n *fileNode, depth int, faded bool) {
		faded = faded || len(cut) > 0 && cut[pathKey(n.path)]
		r := Row{Depth: depth, Label: n.name, Key: n.path, Icon: f.icon(n), Expandable: n.dir, Expanded: n.dir && n.open, Faded: faded}
		if n.dir {
			r.Toggle = func() {
				if n.open {
					n.open = false
					f.Shell.Redraw()
				} else {
					f.expand(n)
				}
			}
			r.Menu = func() []MenuItem {
				if n.path == f.root.path {
					return f.rootMenu()
				}
				return slices.Concat([]MenuItem{{Label: "Open as project", Icon: "projects", Run: func() { f.Shell.OpenProject(n.path) }},
					{Label: "Show its history", Icon: "git", Disabled: f.Shell.tools[GitID] == nil, Run: func() { f.Shell.ShowHistory(n.path) }}, {}},
					f.newItems(), []MenuItem{{}}, f.copyItems(n), []MenuItem{f.renameItem(n), f.deleteItem(n), {}, f.propertiesItem(n)})
			}
		} else {
			r.Open = func() { f.Shell.OpenFile(n.path) }
			r.Menu = func() []MenuItem {
				items := []MenuItem{{Label: "Open", Run: r.Open}}
				if f.Shell.tools[FileID] != nil && !f.Shell.textless(n.path) && hasText(n.path) {
					items = append(items, MenuItem{Label: "Open as text", Icon: "code", Run: func() { f.Shell.OpenAsText(n.path) }})
				}
				items = append(items, MenuItem{Label: "Show its history", Icon: "git", Disabled: f.Shell.tools[GitID] == nil, Run: func() { f.Shell.ShowHistory(n.path) }})
				if m, _ := f.Shell.markOf(n.path, false); (m == markChanged || m == markConflict) && f.Shell.tools[DiffID] != nil {
					if _, _, ok := f.Shell.repoPlace(n.path); ok {
						items = append(items, MenuItem{Label: "Compare with the last commit", Icon: "diff", Run: func() { f.Shell.CompareLast(n.path) }})
					}
				}
				items = append(items, MenuItem{})
				return slices.Concat(items, f.Shell.outsideItems(n.path), []MenuItem{{}}, f.newItems(), []MenuItem{{}},
					f.copyItems(n), []MenuItem{f.renameItem(n), f.deleteItem(n), {}, f.propertiesItem(n)})
			}
		}
		if one := r.Menu; n != f.root {
			r.Menu = func() []MenuItem {
				if l := f.allWith(n); len(l) > 1 {
					return f.forSeveral(l, one())
				}
				return one()
			}
		}
		if depth == 0 {
			r.Detail = filepath.Dir(n.path)
		}
		if n.marksOf != f.Shell.marksNew {
			n.marksOf = f.Shell.marksNew
			n.mark, n.inside = f.Shell.markOf(n.path, n.dir)
		}
		if n.mark != markNone {
			col := n.mark.color(ui.RGBA{}, f.Shell)
			if r.State = markSay[n.mark].word; n.inside {
				r.Dot, r.State = col, r.State+" files in it"
			} else {
				r.Mark, r.LabelColor = markSay[n.mark].letter, col
			}
		}
		out = append(out, r)
		if !r.Expanded {
			return
		}
		switch {
		case n.err != "":
			out = append(out, Row{Depth: depth + 1, Icon: "warning", IconColor: f.Shell.colors.Yellow, Label: n.err, LabelColor: f.Shell.colors.Muted, Key: n.path + "\x00error"})
			return
		case n.reading && !n.read:
			out = append(out, Row{Depth: depth + 1, Label: "Reading...", LabelColor: f.Shell.colors.Faint, Key: n.path + "\x00reading"})
		case len(n.kids) == 0:
			out = append(out, Row{Depth: depth + 1, Label: "Empty folder", LabelColor: f.Shell.colors.Faint, Key: n.path + "\x00empty", Menu: func() []MenuItem {
				return append(f.newItems(), MenuItem{}, f.pasteItem())
			}})
		}
		for _, k := range n.kids {
			if !f.Shell.half(k.path) {
				visit(k, depth+1, faded)
			}
		}
	}
	if f.root != nil {
		visit(f.root, 0, false)
	}
	return out
}

// newItems make something new in the chosen folder, or beside the file.
func (f *files) newItems() []MenuItem {
	return []MenuItem{f.Shell.commandItem("file.new"), f.Shell.commandItem("file.newFolder")}
}

func (f *files) rootMenu() []MenuItem {
	return slices.Concat(f.newItems(), []MenuItem{{}}, f.copyItems(f.root), []MenuItem{f.Shell.commandItem("project.properties")})
}

func (f *files) icon(n *fileNode) string {
	if n.dir {
		return "files"
	}
	return f.Shell.fileIcon(n.name)
}

func (s *Workbench) fileIcon(file string) string {
	if own := s.opts.FileIcon; own != nil {
		if name := own(file); name != "" {
			return name
		}
	}
	switch strings.ToLower(filepath.Ext(file)) {
	case ".go", ".rs", ".c", ".h", ".cpp", ".js", ".ts", ".py", ".sh", ".ps1", ".json", ".yml", ".yaml", ".toml", ".xml", ".html", ".css":
		return "code"
	case ".md", ".txt", ".mod", ".sum":
		return "text"
	case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".bmp", ".tif", ".tiff":
		return "image"
	}
	return "file"
}

func (f *files) HandleKey(ev app.KeyEvent) bool {
	if ev.Down && ev.Key == app.KeyDelete && !ev.Ctrl && !ev.Alt && !ev.Shift {
		if l := f.all(); len(l) > 1 {
			f.askDeleteAll(l)
			return true
		} else if f.Rows.isMany() { // a folder and what is in it
			f.askDelete(l[0])
			return true
		}
		n, _ := f.find(f.Rows.Selected)
		if n != nil {
			f.askDelete(n)
		}
		return n != nil
	}
	if ev.Down && !ev.Ctrl && !ev.Alt && !ev.Shift && f.root != nil {
		switch n := f.chosen(); {
		case ev.Key == app.KeyF2 && f.Rows.isMany():
			f.Shell.Say("Only one at a time can be renamed.")
			return true
		case ev.Key == app.KeyEnter && f.Rows.isMany():
			f.Shell.Say("Only one at a time can be opened.")
			return true
		case ev.Key == app.KeyF2 && n != nil:
			f.rename(n)
			return true
		case ev.Key == app.KeyEscape && f.Shell.cutPaths() != nil:
			f.Shell.endCut()
			return true
		case ev.Key == app.KeyEscape && f.Rows.isMany():
			f.Rows.one(f.Rows.Selected)
			f.Shell.Redraw()
			return true
		}
	}
	if ev.Down && ev.Ctrl && !ev.Alt && !ev.Shift && f.root != nil {
		switch l := f.all(); {
		case ev.Rune == 'c' && len(l) > 0:
			f.copyOut(l)
			return true
		case ev.Rune == 'x' && len(l) > 0:
			f.cutOut(l)
			return true
		case ev.Rune == 'z' && f.Shell.lastMove != nil:
			f.Shell.undoMove()
			return true
		case ev.Rune == 'v':
			f.paste()
			return true
		case ev.Rune == 'z' && f.Shell.pasted != nil:
			f.Shell.askUnpaste()
			return true
		}
	}
	return f.ListPane.HandleKey(ev)
}

func (f *files) Actions() []Action {
	if f.root == nil {
		return nil
	}
	acts := []Action{}
	add := func(x Face, run func()) { acts = append(acts, Action{Icon: x.Icon, Tip: x.Name, Run: run}) }
	if f.Shell.git.marks != nil || len(f.Shell.inner.list) > 0 {
		add(FilesButtons[0], f.Shell.openLegend)
	}
	add(FilesButtons[1], f.collapse)
	add(FilesButtons[2], func() {
		f.refresh()
		if f.Shell.git.read {
			f.Shell.refreshGit()
			f.Shell.innerAll()
			f.Shell.findRepos()
		}
	})
	return acts
}

func (f *files) View() ui.Element {
	if f.root == nil {
		return f.Shell.offerFolder("No folder is open.", "Open a folder to see its files.")
	}
	col := ui.Div().Col().Grow().Children(f.dropZone(f.Rows.View(true)))
	if bar := f.Shell.copyBar(); bar != nil {
		col.Children(bar)
	}
	return col
}
