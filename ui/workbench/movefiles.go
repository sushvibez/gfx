package workbench

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	disk "github.com/sushvibez/gfx/core/files"
	"github.com/sushvibez/gfx/ui"
)

// Files and folders that get another place or name in the project: dragged in
// the tree, cut and pasted, or renamed. It is looked at beside the window. The
// move itself is one short step between two frames, in which all that shows
// the file follows it: so nothing reads or writes at the old place in between.
// To another drive it is a copy, which is compared with the old one before
// that goes to the bin.

// moving is one move, from the drop to its report. It takes the place of a
// copy (Workbench.copying), since only one of them goes on at a time.
type moving struct {
	c       *copying
	s       *Workbench
	of      *moves // it is one of several; nil by itself
	asked   bool   // the user has said what becomes of the clash
	project string
	from    string
	to      string // the whole path, which a number may be added to
	how     moveHow

	st       fs.FileInfo // of from
	clash    *clash
	do       copyHow
	warn     string // what the user has to know before
	number   int
	tries    time.Time // since when it is tried
	replaced bool      // the one that was there is in the bin
	told     bool      // the program's Movers have been told that it begins
	note     string    // what went another way
}

type moveHow uint8

const (
	moveTo   moveHow = iota // another folder
	moveName                // another name in the same one
	moveBack                // the last move undone
)

// lastMove is what Ctrl+Z in the tree puts back.
type lastMove struct {
	from, to string
	st       fs.FileInfo // of what is at to
	replaced bool
	also     []lastMove // those that were moved with it
}

// Mover is a part of the program that has files open or remembers where they
// are, beside the panes of FileTool, which follow by themselves.
type Mover struct {
	// Begin is told before a file or folder of the project gets another
	// place. Whoever keeps a file or a folder in it open lets go of it now:
	// Windows moves nothing that is open. nil: there is nothing to do.
	Begin func(from string)
	// End is told where it is now, before anything else runs: from itself
	// if it stayed. Moved says what became of a path in it.
	End func(from, to string)
}

// OnMove has a part of the program follow the files that the user moves.
func (s *Workbench) OnMove(m Mover) { s.movers = append(s.movers, m) }

// Replaced in tests.
var (
	moveFiles = disk.Move
	moveRest  = 2 * time.Second // how long it is tried while a program looks at the file
)

// ---- before it ------------------------------------------------------------------

// MoveFile moves a file or folder of the project to another path in it, as if
// the user had cut and pasted it: with the same questions.
func (s *Workbench) MoveFile(from, to string) { s.move(from, to, moveTo) }

// move gives a file or folder of the project another path in it.
func (s *Workbench) move(from, to string, how moveHow) {
	if s.copying != nil {
		s.Say(s.copying.already() + " already. Wait for that, or stop it first.")
		return
	}
	c := &copying{s: s, to: filepath.Dir(to), moves: true, began: time.Now(), ended: make(chan struct{})}
	m := &moving{c: c, s: s, project: s.project, from: from, to: to, how: how, number: 1}
	s.copying = c
	s.background(func() func() {
		why := m.look()
		return func() {
			switch {
			case s.copying != c:
				return // the project is closed
			case c.stop.Load():
				m.stay("Stopped. Nothing was moved.")
				return
			case why == "":
				why = m.inTheWay()
			}
			if why != "" {
				m.fail(why)
				return
			}
			m.ask()
		}
	})
}

// look says why it can't be moved, "" when it can, and what has its name.
func (m *moving) look() string {
	st, err := os.Lstat(m.from)
	if err != nil {
		return whyNot(err)
	}
	keepID(st)
	m.st = st
	link := app.IsLink(m.from, st)
	here := SamePath(filepath.Dir(m.from), filepath.Dir(m.to))
	switch {
	case within(m.from, m.project):
		return "It is the project's own folder."
	case !within(m.project, m.from) || !within(m.project, m.to):
		return "Files are moved only within the project. Copy them to take them elsewhere."
	case inGit(m.project, m.from) || inGit(m.project, m.to):
		return "Git keeps the project's history there, and nobody else may change it."
	case badName(filepath.Base(m.to)) != "":
		return badName(filepath.Base(m.to))
	case link && !here:
		return "It is a link. What it points to may depend on its place, so it is not moved."
	case !link && !st.IsDir() && !disk.Plain(st):
		return "It is no file that can be moved."
	}
	for _, dir := range []string{filepath.Dir(m.from), filepath.Dir(m.to)} {
		if x := leadsOut(m.project, dir); x != "" {
			return filepath.Base(x) + " is a link that leads out of the project."
		}
		if st, err := os.Stat(dir); err != nil {
			return whyNot(err)
		} else if !st.IsDir() {
			return filepath.Base(dir) + " is not a folder."
		}
	}
	if st.IsDir() && !link {
		if below(st, filepath.Dir(m.to)) {
			return "A folder can't be moved into itself."
		}
		if x := gitLink(m.from, m.c); x != "" {
			name := "It"
			if !SamePath(x, m.from) {
				name = filepath.Base(x)
			}
			return name + " is a submodule or a worktree. Git keeps its place, so it has to be moved with Git."
		}
	}
	if old, err := os.Lstat(m.to); err == nil && !isItself(m.from, m.to, st, old) {
		m.clash = &clash{path: m.to, new: st, old: old, never: neverReplaced(m.to, m.from, old, st)}
		if m.clash.never == sourceInIt {
			m.clash.never = "What is to be moved is in it."
		}
	}
	if !link {
		if held := heldOpen(m.from); held != "" {
			return m.inUse(held)
		}
	}
	return ""
}

func (m *moving) inUse(file string) string {
	name := "It"
	if rel, err := filepath.Rel(filepath.Dir(m.from), file); err == nil && !SamePath(file, m.from) {
		name = filepath.ToSlash(rel)
	}
	return name + " is in use by a program. Close it there first."
}

// keepID has a FileInfo know which file it is of. On Windows it finds out
// when os.SameFile first asks, and looks at the old path then.
func keepID(st fs.FileInfo) { os.SameFile(st, st) }

// isItself reports whether what is at the new path is the thing itself: its
// name changes in the capitals only, and the system takes both for the same.
func isItself(from, to string, a, b fs.FileInfo) bool {
	return filepath.Dir(from) == filepath.Dir(to) && strings.EqualFold(from, to) && os.SameFile(a, b)
}

// inGit reports whether a path is a .git, or in one.
func inGit(project, path string) bool {
	rel, err := filepath.Rel(project, path)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(strings.Split(filepath.ToSlash(rel), "/"), func(x string) bool { return strings.EqualFold(x, ".git") })
}

// leadsOut is the link on the way to a folder of the project that leads out
// of it, "" without one.
func leadsOut(project, dir string) string {
	root, err := os.Stat(project)
	if err != nil {
		return ""
	}
	for p := dir; within(project, p) && !SamePath(p, project); p = filepath.Dir(p) {
		st, err := os.Lstat(p)
		if err != nil || !app.IsLink(p, st) {
			continue
		}
		to, err := os.Readlink(p)
		if err != nil {
			return p
		}
		if !filepath.IsAbs(to) {
			to = filepath.Join(filepath.Dir(p), to)
		}
		if real, err := filepath.EvalSymlinks(to); err == nil {
			to = real
		}
		if !below(root, to) {
			return p
		}
	}
	return ""
}

// gitLink is the first folder, this one or one in it, that Git knows by its
// place: its .git is a file with a path in it.
func gitLink(dir string, c *copying) (found string) {
	n := 0
	filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		n++
		if c.tick(); c.stop.Load() || n > mostCounted {
			return fs.SkipAll
		}
		if err == nil && strings.EqualFold(e.Name(), ".git") {
			if e.IsDir() {
				return fs.SkipDir
			}
			found = filepath.Dir(p)
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// inTheWay is what the window knows against it. It notes what there is to say
// first.
func (m *moving) inTheWay() string {
	s := m.s
	if s.win != nil {
		for _, p := range s.win.list {
			if p.path != "" && within(m.from, p.path) {
				return filepath.Base(p.path) + " is open as a project. Close that first."
			}
		}
	}
	var warn []string
	if s.opts.Moving != nil {
		never, say := s.opts.Moving(s, m.from)
		if never != "" {
			return never
		}
		if say != "" {
			warn = append(warn, say)
		}
	}
	if x := s.runsIn(m.from); x != "" {
		warn = append(warn, x)
	}
	m.warn = strings.Join(warn, "\n")
	return ""
}

// LosesPlace says what a move does to a program that has the folder as its
// working folder, for Options.Moving.
const LosesPlace = "It may not find its files any more, and Windows may refuse to move the folder."

// runsIn says which programs of the Run menu work in a folder, "" for none.
func (s *Workbench) runsIn(dir string) string {
	if s.runs == nil {
		return ""
	}
	var names []string
	for id, r := range s.runs.at {
		if within(dir, r.dir) && s.runs.Running(id) {
			names = append(names, "\""+r.title+"\"")
		}
	}
	slices.Sort(names)
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0] + " was started in it and still runs. " + LosesPlace
	}
	return strings.Join(names, ", ") + " were started in it and still run. " + LosesPlace
}

// ---- the questions ----------------------------------------------------------------

func (m *moving) ask() {
	s := m.s
	switch {
	case m.clash != nil && m.how == moveBack:
		m.fail("There is another " + filepath.Base(m.to) + " in its old place now.")
	case m.clash != nil:
		s.whenFree(m.question)
	case m.warn != "", m.how == moveTo && !s.set.MoveUnasked:
		s.whenFree(m.confirm)
	default:
		m.begin()
	}
}

func (m *moving) cancelled() { m.stay("Nothing was moved.") }

func (m *moving) confirm() {
	s, name, in := m.s, filepath.Base(m.from), m.s.shortPath(filepath.Dir(m.to))
	title, yes, text := "Move "+name+" to "+in+"?", "Move", "It is in "+s.shortPath(filepath.Dir(m.from))+" now."
	switch m.how {
	case moveName:
		title, yes, text = "Rename "+name+" to "+filepath.Base(m.to)+"?", "Rename", ""
	case moveBack:
		title, yes, text = "Undo the last move?", "Undo", filepath.Base(m.from)+" goes back to "+in+"."
	}
	if m.warn != "" {
		text = strings.TrimSpace(text + "\n" + m.warn)
	}
	never := &core.Property[bool]{}
	s.Ask(title, text, yes, func() {
		if never.Get() {
			s.SetAskMoves(false)
		}
		m.begin()
	})
	s.dialog.undo = m.cancelled
	if m.how == moveTo && !s.set.MoveUnasked {
		s.dialog.more = func(w float32) ui.Element {
			return s.switchRow(never, "Don't ask again", "The settings have it under "+filesPage+". The last move can be undone with Ctrl+Z.", w, func(bool) {})
		}
	}
}

// clashText is what the question about the name says.
func (m *moving) clashText() []string {
	s, x := m.s, m.clash
	if x.never == "" {
		_, x.never = s.openBelow(x.path)
	}
	lines := []string{"In " + s.shortPath(filepath.Dir(m.to)) + ".", listed + "There now: " + described(x.old), listed + "To be moved: " + described(x.new),
		"With Keep both, the moved one gets a number after its name."}
	switch {
	case x.never != "":
		lines = append(lines, "The one there can't be replaced. "+x.never)
	case x.old.IsDir():
		lines = append(lines, "With Replace, the folder there now goes to the "+binName()+", with all that is in it. The two are not put together.")
	default:
		lines = append(lines, "With Replace, the one there now goes to the "+binName()+".")
	}
	return lines
}

func (m *moving) question() {
	s, x := m.s, m.clash
	lines := m.clashText()
	if m.warn != "" {
		lines = append(lines, m.warn)
	}
	var others []Choice
	if x.never == "" {
		others = []Choice{{Label: "Replace", Run: func() { m.do = replaceOld; m.begin() }}}
	}
	s.Choose(filepath.Base(m.to)+" is there already", strings.Join(lines, "\n"), Choice{Label: "Keep both", Run: m.begin}, others...)
	s.dialog.undo = m.cancelled
}

// AskMoves reports whether the user is asked before files are moved in the
// tree.
func (s *Workbench) AskMoves() bool { return !s.set.MoveUnasked }

// SetAskMoves turns that question on or off, and saves it.
func (s *Workbench) SetAskMoves(on bool) {
	set := s.set
	set.MoveUnasked = !on
	s.change(set)
}

// filesPage is the settings' page about the tree.
const filesPage = "Files"

func (s *Workbench) filesSettings() SettingsPage {
	return SettingsPage{Title: filesPage, Settings: []Setting{{
		Title: "Ask before files are moved", Why: "When you drag them in the tree, or cut and paste them there.",
		On: s.AskMoves, Set: s.SetAskMoves}}}
}

// ---- the move ----------------------------------------------------------------------

// begin starts it: what is to be replaced goes first.
func (m *moving) begin() {
	s := m.s
	if s.copying != m.c {
		return
	}
	// Something may have begun to work on it while the question was open.
	if why := m.inTheWay(); why != "" {
		m.fail(why)
		return
	}
	m.c.began, m.tries = time.Now(), time.Now()
	name := filepath.Base(m.from)
	m.c.name.Store(&name)
	m.told = true
	for _, x := range s.movers {
		if x.Begin != nil {
			x.Begin(m.from)
		}
	}
	if m.do != replaceOld || m.clash == nil {
		m.try()
		return
	}
	if _, unsaved := s.openBelow(m.to); unsaved != "" {
		m.fail(unsaved)
		return
	}
	s.background(func() func() {
		why := ""
		switch old, err := os.Lstat(m.to); {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil || !os.SameFile(old, m.clash.old):
			why = "What is there has changed since the question."
		case heldOpen(m.to) != "":
			why = "The one that is there is in use by a program."
		case moveToBin(m.to) != nil:
			why = "The " + binName() + " did not take the one that is there."
		default:
			m.replaced = true
		}
		return func() {
			if why != "" {
				m.fail(why)
				return
			}
			m.try()
		}
	})
}

// try is the move: a rename and all that follows from it, with nothing else
// in between. While a program looks at the file it is tried again a little
// later.
func (m *moving) try() {
	s := m.s
	if s.copying != m.c { // the project was closed
		m.end(m.from)
		return
	}
	if now, err := os.Lstat(m.from); err != nil || !os.SameFile(now, m.st) {
		m.fail("It has changed since, or is not there any more.")
		return
	}
	release, ok := s.hold(m.from)
	if !ok { // it is being saved
		m.later(errors.New("It is being read or written."))
		return
	}
	for {
		to := filepath.Join(filepath.Dir(m.to), numbered(filepath.Base(m.to), m.number, m.st.IsDir()))
		err := moveFiles(m.from, to)
		if errors.Is(err, fs.ErrExist) && m.clash != nil && m.do == keepBoth && m.number < 10000 {
			m.number++
			continue
		}
		if err == nil {
			release(to)
			s.moved(m.from, to)
			m.done(to, m.st)
			return
		}
		release(m.from)
		switch {
		case errors.Is(err, fs.ErrExist):
			m.fail("There is a " + filepath.Base(to) + " there by now.")
		case disk.OtherDrive(err):
			m.across()
		case disk.Busy(err):
			m.later(err)
		default:
			m.fail(whyNot(err))
		}
		return
	}
}

func (m *moving) later(err error) {
	if time.Since(m.tries) > moveRest {
		m.fail(whyNot(err))
		return
	}
	m.s.background(func() func() {
		time.Sleep(40 * time.Millisecond)
		return m.try
	})
}

// hold keeps the documents of a file, or of all in a folder, from their
// files. false: one is being read or written.
func (s *Workbench) hold(from string) (release func(to string), ok bool) {
	type held struct {
		path    string
		release func(string)
	}
	var list []held
	release = func(to string) {
		for _, x := range list {
			now, _ := Moved(x.path, from, to)
			x.release(now)
		}
	}
	for id, p := range s.openFiles() {
		if !within(from, p) || s.panes[id] == nil {
			continue
		}
		if f, _ := s.panes[id].pane.(*filePane); f != nil && f.doc != nil {
			r, ok := f.doc.HoldFile()
			if !ok {
				release(from)
				return nil, false
			}
			list = append(list, held{p, r})
		}
	}
	return release, true
}

// ---- to another drive ----------------------------------------------------------------

// across copies it, looks whether the copy is the same, has the tabs follow,
// and then puts the old one into the bin. Until then nothing is taken away.
func (m *moving) across() {
	s, c := m.s, m.c
	if !hasBin(m.from) {
		m.fail("The folder is on another drive, and there is no " + binName() + " here for the old one.")
		return
	}
	s.writing = c
	s.background(func() func() {
		c.total = c.measure(m.from, m.st)
		to, why := m.copyAcross()
		close(c.ended)
		return func() {
			if s.copying != c {
				return // both are there
			}
			s.writing = nil
			switch {
			case why == "" && !s.sameOpen(m.from, to):
				if err := moveToBin(to); err != nil {
					why = "The copy is still there: " + s.shortPath(to) + "."
				}
				fallthrough
			case why != "":
				if c.stop.Load() {
					m.stay("Stopped. Nothing was moved.")
					return
				}
				m.fail(strings.TrimSpace(cmp.Or(why, changedMeanwhile) + listNames(c.failed)))
				return
			}
			m.leave(to)
		}
	})
}

const changedMeanwhile = "It was changed while it was copied to the other drive."

// copyAcross makes the copy. It is there under its name only once it is whole.
func (m *moving) copyAcross() (to, why string) {
	c := m.c
	stage := filepath.Join(c.to, fmt.Sprintf("%s%08x", staging, rand.Uint32()))
	if err := os.Mkdir(stage, 0o777); err != nil {
		return "", whyNot(err)
	}
	defer func() {
		if err := os.RemoveAll(stage); err != nil {
			c.miss(filepath.Base(stage), "This folder with what was half copied could not be taken away. "+whyNot(err))
		}
	}()
	at := filepath.Join(stage, "0")
	switch err := c.tree(m.from, at, filepath.Base(m.from)); {
	case disk.Full(err):
		return "", "There is no room left on the other drive."
	case err != nil:
		return "", whyNot(err)
	case len(c.failed) > 0:
		return "", "It goes to another drive, and not all of it could be copied:"
	case !sameTree(m.from, at, true, c):
		return "", changedMeanwhile
	}
	for ; ; m.number++ {
		to = filepath.Join(c.to, numbered(filepath.Base(m.to), m.number, m.st.IsDir()))
		err := placeFile(at, to)
		switch {
		case err == nil:
			return to, ""
		case errors.Is(err, fs.ErrExist) && m.clash != nil && m.do == keepBoth && m.number < 10000:
		default:
			return "", whyNot(err)
		}
	}
}

// sameOpen reports whether the files in tabs are the same at both places: one
// may have been saved while it was copied.
func (s *Workbench) sameOpen(from, to string) bool {
	for _, p := range s.openFiles() {
		if now, ok := Moved(p, from, to); ok {
			a, errA := os.Stat(p)
			b, errB := os.Stat(now)
			if errA != nil || errB != nil || !sameStamp(a, b) {
				return false
			}
		}
	}
	return true
}

// leave has the tabs go to the copy, and the old one to the bin.
func (m *moving) leave(to string) {
	s := m.s
	release, ok := s.hold(m.from)
	if !ok {
		s.background(func() func() {
			time.Sleep(40 * time.Millisecond)
			return func() {
				if s.copying == m.c {
					m.leave(to)
				}
			}
		})
		return
	}
	release(to)
	s.moved(m.from, to)
	st, err := os.Lstat(to)
	if err == nil {
		keepID(st)
	}
	s.background(func() func() {
		why := ""
		switch {
		case !sameTree(m.from, to, false, m.c):
			why = "it was changed meanwhile"
		case heldOpen(m.from) != "":
			why = "it is in use by a program"
		default:
			if err := moveToBin(m.from); err != nil {
				why = "the " + binName() + " did not take it"
			}
		}
		return func() {
			if s.copying != m.c {
				return
			}
			if why != "" {
				m.note = "It was copied to the other drive, but the old one is still in " + s.shortPath(filepath.Dir(m.from)) + ": " + why + "."
				st = nil // it can't be put back over that
			}
			m.done(to, st)
		}
	})
}

func sameStamp(a, b fs.FileInfo) bool { // some drives count time in steps of two seconds
	return a.Size() == b.Size() && a.ModTime().Sub(b.ModTime()).Abs() <= 2*time.Second
}

// sameTree compares a file or folder with its copy: what there is, sizes and
// times, and with contents these too.
func sameTree(a, b string, contents bool, c *copying) bool {
	c.tick()
	x, errX := os.Lstat(a)
	y, errY := os.Lstat(b)
	switch {
	case errX != nil || errY != nil || x.IsDir() != y.IsDir() || contents && c.stop.Load():
		return false
	case !x.IsDir():
		return sameStamp(x, y) && (!contents || sameContents(a, b, c))
	}
	l, errX := os.ReadDir(a)
	k, errY := os.ReadDir(b)
	if errX != nil || errY != nil || len(l) != len(k) {
		return false
	}
	for i := range l {
		if l[i].Name() != k[i].Name() || !sameTree(filepath.Join(a, l[i].Name()), filepath.Join(b, k[i].Name()), contents, c) {
			return false
		}
	}
	return true
}

func sameContents(a, b string, c *copying) bool {
	f, err := disk.Open(a)
	if err != nil {
		return false
	}
	defer f.Close()
	g, err := disk.Open(b)
	if err != nil {
		return false
	}
	defer g.Close()
	x, y := make([]byte, 1<<20), make([]byte, 1<<20)
	for {
		n, errF := io.ReadFull(f, x)
		k, errG := io.ReadFull(g, y)
		if n != k || string(x[:n]) != string(y[:k]) || c.stop.Load() {
			return false
		}
		if errF != nil || errG != nil {
			end := func(err error) bool { return err == io.EOF || err == io.ErrUnexpectedEOF }
			return end(errF) && end(errG)
		}
		c.tick()
	}
}

// ---- after it -----------------------------------------------------------------------

// end tells the Movers where it is, and lets the next one begin.
func (m *moving) end(at string) {
	if m.told {
		m.told = false
		for _, x := range m.s.movers {
			if x.End != nil {
				x.End(m.from, at)
			}
		}
	}
	if m.s.copying == m.c {
		if m.s.writing = nil; m.of == nil {
			m.s.copying = nil
		}
	}
}

// stay ends it with nothing moved.
func (m *moving) stay(say string) {
	m.end(m.from)
	if m.of != nil {
		m.of.stopped = true
		m.of.next()
		return
	}
	m.s.Say(say)
}

func (m *moving) fail(why string) {
	s, name := m.s, filepath.Base(m.from)
	m.end(m.from)
	if m.of != nil {
		m.of.over(m, "", why, nil)
		return
	}
	title := name + " was not moved"
	switch m.how {
	case moveName:
		title = name + " was not renamed"
	case moveBack:
		title = "The move can't be undone"
	}
	if m.replaced {
		why += "\nThe " + filepath.Base(m.to) + " that was there is in the " + binName() + "."
	}
	s.Refresh()
	s.whenFree(func() {
		s.Ask(title, why, "Close", func() {})
		s.dialog.single = true
	})
}

// done reports it. st is of what is there now, nil when it can't be undone.
func (m *moving) done(to string, st fs.FileInfo) {
	s, name := m.s, filepath.Base(m.from)
	m.end(to)
	var undo *lastMove
	if m.how != moveBack && st != nil {
		undo = &lastMove{from: m.from, to: to, st: st, replaced: m.replaced}
	}
	if m.of != nil {
		m.of.over(m, to, "", undo)
		return
	}
	s.pasted, s.lastMove = nil, undo
	in := s.shortPath(filepath.Dir(to))
	text := "Moved " + name + " to " + in
	switch {
	case m.how == moveName:
		text = "Renamed " + name + " to " + filepath.Base(to)
	case m.how == moveBack:
		text = filepath.Base(to) + " is back in " + in
	case m.number > 1:
		text += " as " + filepath.Base(to)
	}
	text += "."
	if m.replaced {
		text += " The one that was there is in the " + binName() + "."
	}
	s.Refresh()
	if m.note == "" {
		s.Say(text)
		return
	}
	s.whenFree(func() {
		s.Ask("The old one is still there", m.note, "Close", func() {})
		s.dialog.single = true
	})
}

// stuck says why it can't be put back, "" when it can.
func (l *lastMove) stuck() string {
	st, err := os.Lstat(l.to)
	switch {
	case err != nil:
		return "it is not where it was moved to."
	case !os.SameFile(st, l.st):
		return "there is another one in its place now."
	}
	if dir, err := os.Stat(filepath.Dir(l.from)); err != nil || !dir.IsDir() {
		return "the folder it was in is not there any more."
	}
	if old, err := os.Lstat(l.from); err == nil && !isItself(l.to, l.from, st, old) {
		return "there is another " + filepath.Base(l.from) + " in its old place now."
	}
	return ""
}

// undoMove puts the last move back, unless something else is there by now.
func (s *Workbench) undoMove() {
	l := s.lastMove
	if l == nil {
		return
	}
	if len(l.also) > 0 {
		if s.copying != nil {
			s.Say(s.copying.already() + " already. Wait for that, or stop it first.")
			return
		}
		var list [][2]string
		var failed []string
		for _, x := range append([]lastMove{*l}, l.also...) {
			if why := x.stuck(); why != "" {
				failed = append(failed, filepath.Base(x.to)+": "+why)
			} else {
				list = append(list, [2]string{x.to, x.from})
			}
		}
		s.lastMove = nil
		s.moveAll(list, moveBack, failed)
		return
	}
	if why := l.stuck(); why != "" {
		s.lastMove = nil
		s.Say("The move of " + filepath.Base(l.to) + " can't be undone: " + why)
		return
	}
	s.move(l.to, l.from, moveBack)
}

func (s *Workbench) undoMoveItem() MenuItem {
	name := filepath.Base(s.lastMove.to)
	if n := len(s.lastMove.also); n > 0 {
		name = fmt.Sprintf("%d items", n+1)
	}
	return MenuItem{Label: "Undo the move of " + name, Keys: "Ctrl+Z", Run: s.undoMove}
}

// ---- what follows ---------------------------------------------------------------------

// moved has everything in the window that knows a file by its place follow
// it, at once: before the watcher's notices, which are about both places.
func (s *Workbench) moved(from, to string) {
	open := s.openFiles()
	ids := make([]string, 0, len(open))
	for id := range open {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		now, ok := Moved(open[id], from, to)
		if kind, _ := kindOf(id); !ok || kind != FileID {
			continue // others follow by themselves, see Mover
		}
		next := s.fileID(now)
		if next != id {
			if _, unsaved := s.keepers(next); unsaved != "" {
				continue // its file is in the bin, and its text is only here
			}
			if err := s.closePane(next); err != nil {
				s.Say(err.Error())
			}
			s.renamePane(id, next)
		}
		if h := s.panes[next]; h != nil {
			if f, ok := h.pane.(*filePane); ok {
				s.rememberOrigin(open[id], now)
				f.follow(next, now)
			}
		}
	}
	for k, commit := range maps.Clone(s.since) {
		if now, ok := Moved(k, pathKey(from), pathKey(to)); ok {
			delete(s.since, k)
			s.since[pathKey(now)] = commit
		}
	}
	for i, rel := range s.names.recent {
		if now, ok := Moved(filepath.Join(s.project, filepath.FromSlash(rel)), from, to); ok {
			s.names.recent[i] = s.relative(now)
		}
	}
	if s.cut != nil && slices.ContainsFunc(s.cut.paths, func(p string) bool { return within(from, p) }) {
		s.endCut()
	}
	if h := s.panes[FilesID]; h != nil {
		if f, ok := h.pane.(*files); ok {
			f.moved(from, to)
		}
	}
	if st, err := os.Stat(to); err == nil && st.IsDir() && s.win != nil { // settings of projects in it
		if err := s.win.ProjectMoved(from, to); err != nil {
			s.Say("Could not take the settings of the folder along: " + err.Error())
		}
	}
	s.layoutChanged()
}

// renamePane gives a pane another id, with all that is known under it.
func (s *Workbench) renamePane(id, to string) {
	if h := s.panes[id]; h != nil {
		delete(s.panes, id)
		s.panes[to] = h
	}
	s.layout.Rename(id, to)
	if s.focus == id {
		s.focus = to
	}
	for _, l := range [][]string{s.focusWas, s.framed} {
		for i := range l {
			if l[i] == id {
				l[i] = to
			}
		}
	}
	if s.asked[id] {
		delete(s.asked, id)
		s.asked[to] = true
	}
	if was, ok := s.lent[id]; ok {
		delete(s.lent, id)
		s.lent[to] = was
	}
	for k, was := range s.lent {
		if was == id {
			s.lent[k] = to
		}
	}
	delete(s.gone.since, id)
	delete(s.gone.kept, id)
	for _, t := range s.strips {
		if t.active == id {
			t.active = to
		}
	}
	if s.drag.id == id {
		s.drag.id = to
	}
}

// follow has the pane show its file at its new place: the same text with its
// cursor and its history, or the same view.
func (f *filePane) follow(id, path string) {
	f.c.ID = id
	_, f.c.Arg = kindOf(id)
	f.path = path
	if f.draft.kept || !f.draft.since.IsZero() {
		f.keepDraft() // under its new name
	}
	f.gone, f.trouble = false, ""
	viewer, sealed := viewerOf(f.viewers, path), f.s.sealed(path)
	if viewer == f.viewer && sealed == f.sealed {
		if p, ok := f.page.(FileMover); ok {
			p.FileMoved(path)
		}
		return
	}
	// Its new name says that it is another kind of file.
	if f.page != nil {
		if err := f.page.Close(); err != nil {
			f.s.Say(err.Error())
		}
		f.page = nil
	}
	f.pageE, f.pageOf = "", ^uint64(0)
	text := f.doc != nil && !sealed && (viewer == nil || !viewer.Own)
	if !text && f.doc != nil && f.doc.Dirty() {
		viewer, sealed, text = nil, false, true // what is not saved stays in sight
	}
	f.viewer, f.sealed = viewer, sealed
	switch {
	case text && f.mode == asBoth && viewer != nil && viewer.Beside:
	case text:
		f.mode = asText
	case viewer != nil:
		f.mode = asPage
	default:
		f.mode = asText
	}
	if !text && f.read {
		f.drop()
		f.text, f.data = nil, nil
		f.clearMarks()
		f.load()
	}
}

// FileMover is a DocumentView that uses its file's path after it was made. It
// is told when the file gets another one; the name's ending stays of its kind.
type FileMover interface{ FileMoved(path string) }

// origin is where a file that was moved is in the last commit.
type origin struct{ path, head string }

// rememberOrigin has a file's marks still go by its text in the last commit,
// where it has its old place.
func (s *Workbench) rememberOrigin(from, to string) {
	x, ok := s.came[pathKey(from)]
	if b, m, known := s.baseOf(from); !ok && known && m != markNew {
		x, ok = origin{path: filepath.Join(b.dir, filepath.FromSlash(b.path)), head: b.head}, true
	}
	delete(s.came, pathKey(from))
	delete(s.came, pathKey(to))
	if ok && x.path != to {
		if s.came == nil {
			s.came = map[string]origin{}
		}
		s.came[pathKey(to)] = x
	}
}

// moved has the tree show it at its new place, as open as it was.
func (f *files) moved(from, to string) {
	n, in := f.find(from)
	if n == nil {
		f.refresh()
		return
	}
	in.kids = slices.DeleteFunc(slices.Clone(in.kids), func(k *fileNode) bool { return k == n })
	n.name = filepath.Base(to)
	var place func(n *fileNode, path string)
	place = func(n *fileNode, path string) {
		n.path, n.marksOf = path, -1
		for _, k := range n.kids {
			place(k, filepath.Join(path, k.name))
		}
	}
	place(n, to)
	f.Rows.Selected = to
	p := f.node(filepath.Dir(to))
	if p == nil || !p.dir {
		return
	}
	if p.read {
		p.kids = append(slices.DeleteFunc(slices.Clone(p.kids), func(k *fileNode) bool { return pathKey(k.name) == pathKey(n.name) }), n)
		slices.SortFunc(p.kids, byName)
	}
	for up := p; up != nil && up != f.root; up = f.node(filepath.Dir(up.path)) {
		up.open = true
	}
	f.expand(p)
	f.Rows.rows = f.list()
	if i := f.Rows.index(); i >= 0 {
		f.Rows.pick(i)
	}
}

// ---- names ------------------------------------------------------------------------------

// rename asks for another name for a file or folder of the tree.
func (f *files) rename(n *fileNode) {
	s := f.Shell
	if n == f.root {
		if c := s.commands["project.rename"]; c != nil {
			s.RunCommand(c.ID)
		} else {
			s.Say("The project's folder can't be renamed here.")
		}
		return
	}
	s.Prompt("Rename "+n.name, "It stays in "+s.shortPath(filepath.Dir(n.path))+".", n.name, "Rename", nil)
	d, path := s.dialog, n.path
	if ext := filepath.Ext(n.name); !n.dir && ext != n.name { // most often the ending stays
		d.line.Select(0, len([]rune(strings.TrimSuffix(n.name, ext))))
	}
	d.check = func() string {
		name := strings.TrimSpace(d.line.Text.Get())
		to := filepath.Join(filepath.Dir(path), name)
		switch {
		case name == filepath.Base(path):
			d.run = func() {}
			return ""
		case badName(name) != "":
			return badName(name)
		case strings.EqualFold(name, ".git"):
			return "Git keeps that name for itself."
		}
		a, errA := os.Lstat(path)
		b, errB := os.Lstat(to)
		if errA != nil || errB != nil || !isItself(path, to, a, b) {
			if why := free(to); why != "" {
				return why
			}
		}
		d.run = func() { s.move(path, to, moveName) }
		return ""
	}
}

func (f *files) renameItem(n *fileNode) MenuItem {
	return MenuItem{Label: "Rename...", Keys: "F2", Run: func() { f.rename(n) }}
}

// ---- cutting ------------------------------------------------------------------------------

// cutFile is what was cut in this tree and waits to be pasted.
type cutFile struct {
	paths []string
	count uint32 // of the clipboard, by which another copy is noticed
}

func (s *Workbench) clipCount() uint32 {
	if s.ownClip() {
		return s.clip.count
	}
	return app.ClipboardCount()
}

// cutPaths are what was cut and can still be pasted.
func (s *Workbench) cutPaths() []string {
	if s.cut != nil && s.cut.count != s.clipCount() {
		s.cut = nil // something else was copied, here or elsewhere
	}
	if s.cut == nil {
		return nil
	}
	return s.cut.paths
}

// endCut forgets what was cut. Nothing is pasted then, not a copy either,
// unless something else was copied since.
func (s *Workbench) endCut() {
	switch {
	case s.cutPaths() == nil:
	case s.ownClip():
		s.clip.paths, s.clip.cut = nil, false
	default:
		app.ClearClipboard()
	}
	s.cut = nil
	s.Redraw()
}

// cutOut cuts files and folders. For other programs it is a copy: nobody but
// this window takes them away.
func (f *files) cutOut(l []*fileNode) {
	if slices.Contains(l, f.root) {
		f.Shell.Say("The project's folder can't be moved.")
		return
	}
	if f.toClipboard(l) {
		f.Shell.cut = &cutFile{paths: pathsOf(l), count: f.Shell.clipCount()}
		them := "it"
		if len(l) > 1 {
			them = "them"
		}
		f.Shell.Say("Cut " + things(l) + ". Paste " + them + " into a folder of the project to move " + them + ".")
	}
}
