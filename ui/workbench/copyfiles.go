package workbench

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	disk "github.com/sushvibez/gfx/core/files"
	"github.com/sushvibez/gfx/ui"
)

// Files and folders that are copied into the tree: pasted, or dropped on it.
// It is always a copy. First all of it is looked at, then every question is
// asked, and only then something is written: in a folder with a name of its
// own beside the place, from where each comes to its name when it is whole.

// staging begins the name of that folder. The tree doesn't show it.
const staging = ".copying-"

// copying is one copy, from the paste to its report.
type copying struct {
	s     *Workbench
	to    string // the folder
	cut   bool   // the source was cut, which is not done here
	moves bool   // it is a move: see moving
	items []*copyItem

	began time.Time
	total int64
	done  atomic.Int64
	name  atomic.Pointer[string] // what is being copied, nil while it is looked at
	stop  atomic.Bool
	ended chan struct{} // closed once nothing half copied is left

	// Of the goroutine that copies, until the report.
	told     time.Time
	placed   []string
	failed   []string // lines: what, and why
	notes    []string // what went another way than was asked for
	replaced bool
	full     bool
}

type copyItem struct {
	from  string
	size  int64
	clash *clash
	do    copyHow
	asked bool
}

type copyHow uint8

const (
	keepBoth copyHow = iota // under another name if there is one already
	replaceOld
	skipNew
)

// clash is what has the name already.
type clash struct {
	path     string
	new, old fs.FileInfo
	never    string // why it can't be replaced, "" if it can
}

// ---- the clipboard -----------------------------------------------------------

// ownClip reports that files are copied within the program only: a window
// that is not on the screen stays away from the user's clipboard, and not
// every system has files on it.
func (s *Workbench) ownClip() bool {
	return !app.HasFileClipboard || s.app == nil || s.app.Win == nil
}

func (s *Workbench) clipFiles() (paths []string, cut bool) {
	if s.ownClip() {
		return s.clip.paths, s.clip.cut
	}
	return app.FilesOnClipboard()
}

// toClipboard puts files and folders there, for a copy.
func (f *files) toClipboard(l []*fileNode) bool {
	s := f.Shell
	if s.ownClip() {
		s.clip.paths, s.clip.cut = pathsOf(l), false
		s.clip.count++
	} else if err := app.SetClipboardFiles(pathsOf(l)); err != nil {
		s.Say("Could not copy " + things(l) + ": " + err.Error() + ".")
		return false
	}
	s.cut = nil
	s.Redraw()
	return true
}

// copyOut puts files and folders on the clipboard.
func (f *files) copyOut(l []*fileNode) {
	s := f.Shell
	if !f.toClipboard(l) {
		return
	}
	where := "into a folder here"
	if app.HasFileClipboard {
		where += ", or in another program"
	}
	s.Say("Copied " + things(l) + ". " + itThey(len(l)) + " can be pasted " + where + ".")
}

func noClipFiles() string {
	if app.HasFileClipboard {
		return "No files on the clipboard"
	}
	return "Nothing was copied here, and files from other programs can't be pasted yet"
}

func (f *files) paste() {
	s := f.Shell
	to, why := f.pasteTo()
	if why != "" {
		s.Say(why + ".")
		return
	}
	if from := s.cutPaths(); from != nil {
		s.moveInto(to, from)
		return
	}
	paths, cut := s.clipFiles()
	if len(paths) == 0 {
		s.Say(noClipFiles() + ". Only files and folders can be pasted into the tree.")
		return
	}
	s.copyInto(to, paths, cut)
}

func (f *files) pasteItem() MenuItem {
	it := MenuItem{Label: "Paste", Keys: "Ctrl+V", Run: f.paste}
	if paths, _ := f.Shell.clipFiles(); len(paths) == 0 {
		it.Disabled, it.Why = true, noClipFiles()
	} else if c := f.Shell.copying; c != nil {
		it.Disabled, it.Why = true, c.already()
	} else if _, why := f.pasteTo(); why != "" {
		it.Disabled, it.Why = true, why
	}
	return it
}

// copyItems are what the tree's menus have about copying, and a line.
func (f *files) copyItems(n *fileNode) []MenuItem {
	items := []MenuItem{{Label: "Copy", Keys: "Ctrl+C", Run: func() { f.copyOut([]*fileNode{n}) }}, f.pasteItem(),
		{Label: "Copy the path", Run: func() { copyText(n.path) }}}
	if n != f.root {
		items = append([]MenuItem{{Label: "Cut", Keys: "Ctrl+X", Run: func() { f.cutOut([]*fileNode{n}) }}}, items...)
	}
	if f.Shell.lastMove != nil {
		items = append(items, f.Shell.undoMoveItem())
	} else if p := f.Shell.pasted; p != nil {
		it := MenuItem{Label: "Undo the paste...", Keys: "Ctrl+Z", Run: f.Shell.askUnpaste}
		if !hasBin(p.paths[0]) {
			it.Disabled, it.Why = true, "There is no "+binName()+" for this place"
		}
		items = append(items, it)
	}
	return append(items, MenuItem{})
}

// tree is the Files pane while it has the keyboard, else nil.
func (s *Workbench) tree() *files {
	if h := s.panes[s.focus]; h != nil {
		if f, ok := h.pane.(*files); ok && f.root != nil {
			return f
		}
	}
	return nil
}

// ---- dropping -----------------------------------------------------------------

// dropZone takes files that are dragged from another program: into the folder
// that they are over, or that of the file there, or the project's.
func (f *files) dropZone(list ui.Element) ui.Element {
	s := f.Shell
	zone := ui.DropZone(list, nil).Accept(func(v any) bool {
		_, ok := v.(ui.Files)
		return ok && s.dialog == nil
	}).OnFilesOver(func(paths ui.Files, _, y float32) bool {
		f.over = ""
		if len(paths) > 0 && s.copying == nil {
			f.over = f.folderAt(y)
		}
		s.Redraw()
		return f.over != ""
	}).OnDropAt(func(v any, _, y float32) {
		f.over = ""
		s.copyInto(f.folderAt(y), v.(ui.Files), false)
	})
	f.zone = ui.Div().Grow().CrossFill().Shrink().AnchorMode().Children(ui.Anchored(zone, "", ui.Anchors{Fill: "parent"}))
	return f.zone
}

// rowAt is the row at a height in the list, -1 for none.
func (f *files) rowAt(y float32) int {
	if i := int((y + f.Rows.list.Scroll().Y) / f.Rows.h); y >= 0 && i < len(f.Rows.rows) {
		return i
	}
	return -1
}

func (f *files) folderAt(y float32) string {
	if i := f.rowAt(y); i >= 0 {
		key, _ := f.Rows.rows[i].Key.(string)
		key, _, _ = strings.Cut(key, "\x00")
		if n := f.node(key); n != nil && n.dir {
			return n.path
		} else if n != nil {
			return filepath.Dir(n.path)
		}
	}
	return f.root.path
}

// ---- before it -----------------------------------------------------------------

// half reports whether a path is where something is being copied.
func (s *Workbench) half(path string) bool {
	return s.copying != nil && strings.HasPrefix(filepath.Base(path), staging)
}

// whenFree runs f when the project is in front and no question is open.
func (s *Workbench) whenFree(f func()) {
	if s.hidden || s.dialog != nil {
		s.later = append(s.later, f)
		return
	}
	f()
}

func (c *copying) already() string {
	if c.moves {
		return "Files are being moved"
	}
	return "Files are being copied"
}

// copyInto copies files and folders into a folder.
func (s *Workbench) copyInto(to string, paths []string, cut bool) {
	if s.copying != nil {
		s.Say(s.copying.already() + " already. Wait for that, or stop it first.")
		return
	}
	c := &copying{s: s, to: to, cut: cut, began: time.Now(), ended: make(chan struct{})}
	s.copying = c
	s.background(func() func() {
		c.look(paths)
		return func() {
			if s.copying != c {
				return // the project is closed
			}
			if c.stop.Load() {
				s.copying = nil
				s.Say("Stopped. Nothing was copied.")
				return
			}
			c.ask()
		}
	})
}

// look finds out what there is to copy and what is in the way.
func (c *copying) look(paths []string) {
	real, err := filepath.EvalSymlinks(c.to)
	if err != nil {
		c.miss(filepath.Base(c.to), whyNot(err))
		return
	}
	for _, p := range paths {
		p = filepath.Clean(p)
		st, err := os.Lstat(p)
		name := filepath.Base(p)
		switch {
		case !filepath.IsAbs(p) || filepath.Dir(p) == p:
			c.miss(p, "A whole drive can't be copied.")
			continue
		case err != nil:
			c.miss(name, whyNot(err))
			continue
		case app.IsLink(p, st):
			c.miss(name, aLink)
			continue
		case badName(name) != "":
			c.miss(name, badName(name))
			continue
		case !st.IsDir() && !disk.Plain(st):
			c.miss(name, noFile)
			continue
		case st.IsDir() && below(st, real):
			c.miss(name, "A folder can't be copied into itself.")
			continue
		}
		it := &copyItem{from: p, size: c.measure(p, st)}
		c.total += it.size
		at := filepath.Join(c.to, name)
		if old, err := os.Lstat(at); err == nil && !os.SameFile(old, st) {
			it.clash = &clash{path: at, new: st, old: old, never: neverReplaced(at, p, old, st)}
		}
		c.items = append(c.items, it)
	}
}

const (
	aLink  = "It is a link, and links are not copied."
	noFile = "It is no file that can be copied."

	sourceInIt = "What is to be copied is in it."
)

func (c *copying) miss(what, why string) { c.failed = append(c.failed, what+": "+why) }

// below reports whether a path is a folder or in it, by whatever names.
func below(dir fs.FileInfo, path string) bool {
	for {
		if st, err := os.Stat(path); err == nil && os.SameFile(st, dir) {
			return true
		}
		up := filepath.Dir(path)
		if up == path {
			return false
		}
		path = up
	}
}

// measure is how much there is to copy.
func (c *copying) measure(path string, st fs.FileInfo) (n int64) {
	if !st.IsDir() {
		return st.Size()
	}
	filepath.WalkDir(path, func(_ string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			if st, err := e.Info(); err == nil {
				n += st.Size()
			}
		}
		c.tick()
		if c.stop.Load() {
			return fs.SkipAll
		}
		return nil
	})
	return n
}

// neverReplaced says why what is there has to stay. What goes, goes to the
// bin, so there has to be one.
func neverReplaced(path, from string, old, new fs.FileInfo) string {
	switch {
	case app.IsLink(path, old):
		return "It is a link."
	case strings.EqualFold(filepath.Base(path), ".git"):
		return "It has the history of the project."
	case old.IsDir() && !new.IsDir():
		return "It is a folder, and the new one is a file."
	case !old.IsDir() && new.IsDir():
		return "It is a file, and the new one is a folder."
	case old.IsDir() && below(old, filepath.Dir(from)):
		return sourceInIt
	case !hasBin(path):
		return "There is no " + binName() + " for this place."
	}
	return ""
}

// ask puts the next question, or begins to copy when there is none left.
func (c *copying) ask() {
	i := slices.IndexFunc(c.items, func(it *copyItem) bool { return it.clash != nil && !it.asked })
	if i < 0 {
		c.start()
		return
	}
	c.s.whenFree(func() { c.question(c.items[i]) })
}

func (c *copying) question(it *copyItem) {
	s, x := c.s, it.clash
	more := 0
	for _, o := range c.items {
		if o != it && o.clash != nil && !o.asked {
			more++
		}
	}
	name := filepath.Base(x.path)
	if x.never == "" {
		_, x.never = s.openBelow(x.path)
	}
	lines := []string{"In " + s.shortPath(c.to) + ".", listed + "There now: " + described(x.old), listed + "To be copied: " + described(x.new),
		"With Keep both, the new one gets a number after its name."}
	switch {
	case x.never != "":
		lines = append(lines, "It can't be replaced. "+x.never)
	case x.old.IsDir():
		lines = append(lines, "With Replace, the folder there now goes to the "+binName()+", with all that is in it. The two are not put together.")
	default:
		lines = append(lines, "With Replace, the one there now goes to the "+binName()+".")
	}
	all := &core.Property[bool]{}
	answer := func(how copyHow) func() {
		return func() {
			it.do, it.asked = how, true
			for _, o := range c.items {
				if !all.Get() || o.clash == nil || o.asked {
					continue
				}
				o.do, o.asked = how, true
				if how == replaceOld {
					if _, unsaved := s.openBelow(o.clash.path); o.clash.never != "" || unsaved != "" {
						o.do = keepBoth
					}
				}
			}
			c.ask()
		}
	}
	others := []Choice{{Label: "Replace", Run: answer(replaceOld)}, {Label: "Skip", Run: answer(skipNew)}}
	if x.never != "" {
		others = others[1:]
	}
	s.Choose(name+" is there already", strings.Join(lines, "\n"), Choice{Label: "Keep both", Run: answer(keepBoth)}, others...)
	s.dialog.undo = func() {
		s.copying = nil
		s.Say("Nothing was copied.")
	}
	if more > 0 {
		same := fmt.Sprintf("Do the same for the other %d that are there already", more)
		if more == 1 {
			same = "Do the same for the other one that is there already"
		}
		s.dialog.more = func(w float32) ui.Element {
			return s.switchRow(all, same,
				"One that can't be replaced is kept, and the new one gets a number.", w, func(bool) {})
		}
	}
}

func described(st fs.FileInfo) string {
	when := "changed " + st.ModTime().Format("2 Jan 2006 15:04")
	if st.IsDir() {
		return "a folder, " + when
	}
	return sizeText(st.Size()) + ", " + when
}

// ---- copying --------------------------------------------------------------------

func (c *copying) start() {
	c.items = slices.DeleteFunc(c.items, func(it *copyItem) bool {
		if it.do == skipNew {
			c.total -= it.size
		}
		return it.do == skipNew
	})
	if len(c.items) == 0 {
		c.report()
		return
	}
	c.began = time.Now()
	c.s.writing = c
	c.s.background(func() func() {
		c.copy()
		close(c.ended)
		return func() {
			if c.s.copying == c {
				c.report()
			}
		}
	})
}

// tick has the window show how far it is, now and then.
func (c *copying) tick() {
	if now := time.Now(); now.Sub(c.told) > 100*time.Millisecond && !c.s.opts.Sync {
		c.told = now
		c.s.Post(func() {})
	}
}

func (c *copying) copy() {
	stage := filepath.Join(c.to, fmt.Sprintf("%s%08x", staging, rand.Uint32()))
	if err := os.Mkdir(stage, 0o777); err != nil {
		if c.full = disk.Full(err); !c.full {
			c.miss(filepath.Base(c.to), whyNot(err))
		}
		return
	}
	defer func() {
		if err := os.RemoveAll(stage); err != nil {
			c.miss(filepath.Base(stage), "This folder with what was half copied could not be taken away. "+whyNot(err))
		}
	}()
	for i, it := range c.items {
		at, before := filepath.Join(stage, fmt.Sprint(i)), len(c.failed)
		if err := c.tree(it.from, at, filepath.Base(it.from)); err != nil {
			c.full = disk.Full(err)
			return
		}
		if _, err := os.Lstat(at); err != nil {
			continue // it is among the failed
		}
		if !c.place(it, at, len(c.failed) == before) {
			return
		}
	}
}

// placeFile is replaced in tests.
var placeFile = disk.Place

// place gives what has been copied its name. False ends everything.
func (c *copying) place(it *copyItem, at string, whole bool) bool {
	name := filepath.Base(it.from)
	to, why := filepath.Join(c.to, name), ""
	binned := false // the old one: whatever comes now, the user has to hear of it
	if it.do == replaceOld {
		switch old, err := os.Lstat(to); {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil || !os.SameFile(old, it.clash.old):
			why = "It has changed since the question"
		case !whole:
			why = "Not all of the new one could be copied"
		case heldOpen(to) != "":
			why = "It is in use by a program"
		case moveToBin(to) != nil:
			why = "The " + binName() + " did not take it"
		default:
			c.replaced, binned = true, true
		}
	}
	dir := false
	if st, err := os.Lstat(at); err == nil {
		dir = st.IsDir()
	}
	for i := 1; ; i++ {
		to := filepath.Join(c.to, numbered(name, i, dir))
		err := placeFile(at, to)
		switch {
		case err == nil:
			c.placed = append(c.placed, to)
			if why != "" {
				c.notes = append(c.notes, name+" was not replaced: "+why+". The new one is "+filepath.Base(to)+".")
			} else if binned && i > 1 {
				c.notes = append(c.notes, name+" is in the "+binName()+", but the new one could not take its name. It is "+filepath.Base(to)+".")
			}
			return true
		case errors.Is(err, fs.ErrExist) && i < 10000:
		case binned && i == 1: // that name may be held, and the next one free
		default:
			said := whyNot(err)
			if binned {
				said += " The old one is in the " + binName() + "."
			}
			c.miss(name, said)
			_, gone := os.Stat(c.to)
			return gone == nil
		}
	}
}

// numbered is a name's i-th form: "a.txt", "a (2).txt".
func numbered(name string, i int, dir bool) string {
	if i == 1 {
		return name
	}
	ext := filepath.Ext(name)
	if dir || ext == name {
		ext = ""
	}
	return fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext)
}

// tree copies a file or a folder. What can't be copied is noted, and the rest
// goes on; an error is what ends everything.
func (c *copying) tree(from, to, name string) error {
	if c.stop.Load() {
		return disk.ErrStopped
	}
	c.name.Store(&name)
	c.tick()
	st, err := os.Lstat(from)
	switch {
	case err != nil:
		c.miss(name, whyNot(err))
		return nil
	case badName(filepath.Base(from)) != "":
		c.miss(name, badName(filepath.Base(from)))
		return nil
	case app.IsLink(from, st):
		c.miss(name, aLink)
		return nil
	case st.IsDir():
		if err := os.Mkdir(to, 0o777); err != nil {
			return c.fail(name, err)
		}
		des, err := os.ReadDir(from)
		if err != nil {
			c.miss(name, whyNot(err))
		}
		for _, d := range des {
			if err := c.tree(filepath.Join(from, d.Name()), filepath.Join(to, d.Name()), filepath.Join(name, d.Name())); err != nil {
				return err
			}
		}
		if runtime.GOOS != "windows" {
			os.Chmod(to, st.Mode().Perm()|0o700)
		}
		return nil
	case !disk.Plain(st):
		c.miss(name, noFile)
		return nil
	}
	before := c.done.Load()
	err = disk.Copy(from, to, func(n int64) bool {
		c.done.Store(before + n)
		c.tick()
		return !c.stop.Load()
	})
	c.done.Store(before + st.Size())
	if err != nil {
		return c.fail(name, err)
	}
	return nil
}

func (c *copying) fail(name string, err error) error {
	if errors.Is(err, disk.ErrStopped) || disk.Full(err) {
		return err
	}
	c.miss(name, whyNot(err))
	return nil
}

// whyNot is why something could not be copied.
func whyNot(err error) string {
	const sharing, locked, tooLong = syscall.Errno(32), syscall.Errno(33), syscall.Errno(206)
	win := runtime.GOOS == "windows"
	switch {
	case win && (errors.Is(err, sharing) || errors.Is(err, locked)):
		return "Another program keeps it to itself."
	case win && errors.Is(err, tooLong) || errors.Is(err, syscall.ENAMETOOLONG):
		return "Its name or its path is too long."
	case errors.Is(err, fs.ErrPermission):
		return "You have no right to read it or to write there, or another program keeps it to itself."
	}
	if l := new(os.LinkError); errors.As(err, &l) {
		err = l.Err
	}
	return reason(err)
}

// ---- after it ---------------------------------------------------------------------

// pasted is what the last copy has put into the project.
type pasted struct {
	paths    []string
	replaced bool
}

// mostNamed is how many names a question or a report lists.
const mostNamed = 12

func listNames(lines []string) string {
	var b strings.Builder
	for i, l := range lines {
		if i == mostNamed {
			fmt.Fprintf(&b, "\n%sand %d more", listed, len(lines)-i)
			break
		}
		b.WriteString("\n" + listed + l)
	}
	return b.String()
}

func (c *copying) report() {
	s := c.s
	s.copying, s.writing = nil, nil
	n := len(c.placed)
	what := count(n, "item")
	if n == 1 {
		what = filepath.Base(c.placed[0])
	}
	text := "Copied " + what + " into " + s.shortPath(c.to) + "."
	if n == 0 {
		text = "Nothing was copied."
	} else {
		s.pasted, s.lastMove = &pasted{paths: c.placed, replaced: c.replaced}, nil
		s.showInTree(c.placed[0])
	}
	if c.cut && n > 0 {
		text += " What was cut stays where it was."
	}
	switch {
	case c.full:
		text = "There is no room left on the drive. " + text
	case c.stop.Load():
		text = "Stopped. " + text
	}
	s.Refresh()
	if len(c.failed)+len(c.notes) == 0 && !c.full {
		s.Say(text)
		return
	}
	title := "Not everything could be copied"
	switch {
	case c.full:
		title = "There is no room left"
	case len(c.failed) == 0:
		title = "Copied, but not all as you wanted"
	case n == 0:
		title = "It could not be copied"
	}
	s.whenFree(func() {
		s.Ask(title, text+listNames(append(c.failed, c.notes...)), "Close", func() {})
		s.dialog.single = true
	})
}

// copyBar shows below the tree how far a copy is, nil while there is none, or
// not for long.
func (s *Workbench) copyBar() ui.Element {
	c := s.copying
	if c == nil || s.dialog != nil || time.Since(c.began) < copyBarAfter {
		return nil
	}
	w := max(s.partW, 160) - 24
	text, name, doing := "Looking at what there is to copy...", "", "Copying "
	if c.moves {
		text, doing = "Looking at what there is to move...", "Moving "
	}
	part := float32(0)
	if p := c.name.Load(); p != nil {
		name = *p
		text = doing + filepath.Base(name)
		if c.total > 0 {
			part = min(float32(float64(c.done.Load())/float64(c.total)), 1)
		}
	}
	if c.stop.Load() {
		text = "Stopping..."
	}
	line := ui.Div().Row().W(w).Gap(8).ItemsCenter().Children(s.text(s.elide(text, w-80), s.colors.Text), ui.Div().Grow(),
		s.outlineButton("", "Stop", func() { c.stop.Store(true); s.Redraw() }))
	bar := ui.ProgressBar(part, ui.ProgressOpts{Width: w})
	return ui.Div().Col().CrossFill().Padding(8, 12, 12, 12).Gap(8).BorderTop(1, s.colors.Line).Children(s.tip(line, name), bar)
}

// copyBarAfter is how long a copy goes on before it shows; a test can't wait.
var copyBarAfter = 300 * time.Millisecond

// stopCopying ends a copy with the project, and waits for what is half copied
// to be taken away.
func (s *Workbench) stopCopying() {
	if s.copying == nil {
		return
	}
	s.copying.stop.Store(true)
	if c := s.writing; c != nil {
		select {
		case <-c.ended:
		case <-time.After(5 * time.Second):
		}
	}
	s.copying, s.writing = nil, nil
}

// askUnpaste asks whether what was pasted last goes to the bin.
func (s *Workbench) askUnpaste() {
	p := s.pasted
	var left, names []string
	for _, path := range p.paths {
		if _, err := os.Lstat(path); err == nil {
			left, names = append(left, path), append(names, s.shortPath(path))
		}
	}
	switch {
	case len(left) == 0:
		s.pasted = nil
		s.Say("What was pasted is not there any more.")
		return
	case !hasBin(left[0]):
		s.Say("It can't be undone: there is no " + binName() + " for this place.")
		return
	}
	text := "This goes to the " + binName() + ", also with what was changed in it since:" + listNames(names)
	if p.replaced {
		text += "\nWhat it replaced is in the " + binName() + " and stays there."
	}
	for _, path := range left {
		if _, unsaved := s.openBelow(path); unsaved != "" {
			text += "\n" + unsaved + " That tab stays open."
		}
	}
	s.AskCareful("Undo the paste?", text, "To the "+binName(), func() { s.unpaste(left) })
}

func (s *Workbench) unpaste(paths []string) {
	s.background(func() func() {
		var gone, stay, why []string
		for _, p := range paths {
			err := errors.New("It is in use by a program.")
			if heldOpen(p) == "" {
				err = moveToBin(p)
			}
			if err != nil {
				stay, why = append(stay, p), append(why, filepath.Base(p)+": "+whyNot(err))
			} else {
				gone = append(gone, p)
			}
		}
		return func() {
			if s.pasted = nil; len(stay) > 0 {
				s.pasted = &pasted{paths: stay}
			}
			if h := s.panes[FilesID]; h != nil {
				if f, ok := h.pane.(*files); ok {
					for _, p := range gone {
						if n := f.node(p); n != nil {
							f.removed(n)
						}
					}
				}
			}
			s.Refresh()
			if len(stay) == 0 {
				s.Say("What was pasted is in the " + binName() + ".")
				return
			}
			s.whenFree(func() {
				s.Ask("Not everything could be undone", "This is still there:"+listNames(why), "Close", func() {})
				s.dialog.single = true
			})
		}
	})
}
