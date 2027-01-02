package workbench

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sushvibez/gfx/app"
	corefiles "github.com/sushvibez/gfx/core/files"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/codeview"
	"github.com/sushvibez/gfx/ui/git"
	"github.com/sushvibez/gfx/ui/syntax"
)

// FileID is the tool that shows files, each in a tab: "file:docs/a.md".
const FileID = "file"

// maxText is how much of a file is read.
const maxText = 64 << 20

// Viewer shows a kind of file as something else than its text. FileTool
// takes them; pictures have one already.
type Viewer struct {
	Name string   // what it shows, for "Show the page": "page"
	Exts []string // ".md"
	// New makes the view of a document. An error is shown in its place,
	// and the text can still be had.
	New func(Document) (DocumentView, error)
	// Own is for files that only a viewer can make sense of, though they may
	// be written as text (drawings, models): their text is never offered.
	Own bool
	// Limit is how large such a file of its Own may be; 0 is 64 MB. A larger
	// one is not read, and the pane says so.
	Limit int64
	// Raw is for a viewer that reads the file's bytes itself. It gets them as
	// they are on disk, or would be after saving. Others get UTF-8, whatever
	// a file of text is written in.
	Raw bool
	// Beside is for a viewer whose page can stand beside the text that it is
	// made of: see Follower.
	Beside bool
	// Scene3D says that its views are Renderer3Ds.
	Scene3D bool
}

// Document is an open file.
type Document struct {
	Context
	Path string // the whole path
	Data []byte
}

// DocumentView is a Viewer's view of a file. It can be a FrameHandler, a
// Renderer3D, an Animator and a Repacker as well, as a Pane can, and a
// FileMover.
type DocumentView interface {
	View() ui.Element
	HandleKey(app.KeyEvent) bool
	// Update gives it the file's new contents.
	Update(data []byte) error
	Close() error
}

// Statuser is a Pane with something to say in the status bar while it has
// the keyboard ("UTF-8, 210 lines").
type Statuser interface{ Status() string }

// FileTool shows files: text with colours, which can be edited, pictures, and
// what the viewers show. It opens every file that no opener is set for.
func FileTool(viewers ...Viewer) Tool {
	viewers = append(viewers, imageViewer())
	var exts, own []string
	scene := false
	for _, v := range viewers {
		exts = append(exts, v.Exts...)
		if v.Own {
			own = append(own, v.Exts...)
		}
		scene = scene || v.Scene3D
	}
	return Tool{ID: FileID, Title: "File", Icon: "file", Hidden: true, Scene3D: scene, exts: exts, own: own, New: func(c Context) (Pane, error) { return newFile(c, viewers) }}
}

// sealed reports whether a file is for another program, whatever is in it:
// see Options.NoViewer.
func (s *Workbench) sealed(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return slices.Contains(s.opts.NoViewer, ext) && (s.tools[FileID] == nil || !slices.Contains(s.tools[FileID].exts, ext))
}

// textless reports whether a file's text is of no use to the user, whatever is
// in it: it is for another program, or for a viewer of its Own.
func (s *Workbench) textless(path string) bool {
	return s.sealed(path) || s.tools[FileID] != nil && slices.Contains(s.tools[FileID].own, strings.ToLower(filepath.Ext(path)))
}

// fileID is the id of the pane for a file: by its place in the project, so
// that it is found again when the project was moved.
func (s *Workbench) fileID(path string) string { return s.FileTab(path) }

// FileTab is the ID of the tab that shows a file, whether it is open or not.
func (s *Workbench) FileTab(path string) string {
	if s.project != "" {
		if rel, err := filepath.Rel(s.project, path); err == nil && filepath.IsLocal(rel) {
			return FileID + ":" + filepath.ToSlash(rel)
		}
	}
	return FileID + ":" + path
}

// OpenFile shows a file: with what SetOpener was given for its kind, else in
// a tab of FileTool.
func (s *Workbench) OpenFile(path string) {
	s.opened(path)
	open := s.openers[strings.ToLower(filepath.Ext(path))]
	if open == nil {
		open = s.openers[""]
	}
	switch {
	case open != nil:
		open(path)
	case s.tools[FileID] != nil:
		s.openDocument(path)
	default:
		s.Say("Nothing here opens " + filepath.Base(path) + " yet")
	}
}

// OpenAsText shows a file's text where it would show as something else. A
// file that is not text shows as it does otherwise.
func (s *Workbench) OpenAsText(path string) {
	if f := s.openDocument(path); f != nil {
		f.setMode(asText)
	}
}

// notText: a file that begins like this is not made of text.
func notText(head []byte) bool {
	return codeview.Binary(head) || bytes.HasPrefix(head, []byte("%PDF-"))
}

// hasText says whether a file is text, from its beginning. One that is
// synced to a cloud drive is not read, since that could download it: its
// name decides.
func hasText(path string) bool {
	if cloudSynced(path, cloudRoots()) {
		return !namedBinary(path)
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	head, err := headOf(path)
	return err == nil && !notText(head)
}

// OpenLine shows a line of a file; lines count from 1.
func (s *Workbench) OpenLine(path string, line int) { s.OpenAt(path, line, 0) }

func (s *Workbench) openDocument(path string) *filePane {
	id := s.fileID(path)
	if !s.known(id) {
		s.Say("Nothing here opens " + filepath.Base(path) + " yet")
		return nil
	}
	if s.asked == nil {
		s.asked = map[string]bool{}
	}
	s.asked[id] = true
	was := s.panes[id] != nil
	s.Open(id)
	f, _ := s.pane(id).pane.(*filePane)
	// A tab that is there already looks again: its file may have been away, or
	// be another one by now, and not every drive gives notice of that.
	if f != nil && !f.reading && (was || !f.read) {
		f.load()
	}
	return f
}

// PaneWidth is the width of the pane whose View is being called, 0 outside.
func (s *Workbench) PaneWidth() float32 { return s.partW }

// PaneHeight is the height of the pane that is being drawn, below its
// header.
func (s *Workbench) PaneHeight() float32 { return s.partH }

// CodeStyle is the look of a codeview in the workbench's colours.
func (s *Workbench) CodeStyle() codeview.Style {
	c := s.colors
	st := codeview.Style{Family: FamilyCode, Size: 13, Back: c.Panel, Text: s.theme.Kinds[syntax.Plain], Number: c.Faint, Muted: c.Muted,
		Field: c.Back, FieldLine: c.Line, Bar: barColor, HunkText: c.Muted, Kinds: s.theme.Kinds,
		Select: c.Select, Found: c.Found, FoundNow: c.FoundNow, Caret: c.Text, Line: c.Hover, Match: c.Found}
	st.New, st.Made, st.Gone = c.New, c.Changed, c.Conflict
	d := s.theme.Diff
	st.AddBack, st.DelBack, st.AddEmph, st.DelEmph, st.HunkBack = d.Added, d.Removed, d.AddedPart, d.RemovedPart, d.Hunk
	return st
}

// NewCodeView makes a codeview that looks and works as the workbench's own
// panes do. Give it s.CodeStyle() again before each View, for the theme.
func (s *Workbench) NewCodeView() *codeview.View {
	var v *codeview.View
	o := codeview.Options{Style: s.CodeStyle(), Redraw: s.Redraw, Post: s.Post, Menu: func(x, y float32) {
		none := v.Selected() == ""
		doc, _ := v.Source().(*codeview.Doc)
		edits := doc != nil && !v.ReadOnly
		var items []MenuItem
		if edits {
			items = []MenuItem{{Label: "Undo", Keys: "Ctrl+Z", Disabled: !doc.Buffer().CanUndo(), Run: func() { v.Undo() }},
				{Label: "Redo", Keys: "Ctrl+Y", Disabled: !doc.Buffer().CanRedo(), Run: func() { v.Redo() }}, {},
				{Label: "Cut", Keys: "Ctrl+X", Disabled: none, Run: v.Cut}}
		}
		items = append(items, MenuItem{Label: "Copy", Keys: "Ctrl+C", Disabled: none, Run: func() { v.CopySelection() }})
		if edits {
			items = append(items, MenuItem{Label: "Paste", Keys: "Ctrl+V", Run: v.Paste})
		}
		items = append(items, MenuItem{Label: "Select all", Keys: "Ctrl+A", Run: v.SelectAll}, MenuItem{},
			MenuItem{Label: "Find...", Icon: "search", Keys: "Ctrl+F", Run: v.OpenFind})
		if edits {
			items = append(items, MenuItem{Label: "Replace...", Keys: "Ctrl+H", Run: v.OpenReplace})
		}
		if _, ok := v.Source().(*codeview.Text); ok || doc != nil {
			items = append(items, MenuItem{Label: "Go to line...", Keys: "Ctrl+G", Run: v.OpenGoTo})
		}
		if s.tools[ToolNotes] != nil {
			items = append(items, MenuItem{}, MenuItem{Label: "Add to notes", Icon: "notes", Keys: s.keymap.Text("notes.add"),
				Disabled: none, Run: func() { s.RunCommand("notes.add") }})
		}
		s.OpenMenu(x, y, items)
	}}
	if s.opts.Sync {
		o.Post = nil
	}
	v = codeview.New(o)
	return v
}

// ---- the pane -----------------------------------------------------------

type fileMode uint8

const (
	asPage fileMode = iota // with its viewer
	asText
	asBoth // beside each other: see Viewer.Beside
)

type filePane struct {
	c    Context
	s    *Workbench
	path string

	viewers []Viewer
	viewer  *Viewer // nil: only text
	mode    fileMode
	sealed  bool // only another program shows it

	read, reading, again bool // again: asked for while reading
	err                  string
	info                 fileInfo
	data                 []byte
	binary               bool // it is not text
	gone                 bool // it was there before

	doc     *codeview.Doc // what can be edited; nil without one
	locked  string        // why it can't, in words
	ends    string        // its line ends
	trouble string        // why the file can't be looked at just now

	text   *codeview.View
	page   DocumentView
	pageE  string
	pageOf uint64 // the document's state that the page shows
	line   int    // to go to once there is text, and
	column int    // the letter in it
	build  uint64
	pace   pace

	// While both show. See halves.go.
	onPage    bool      // the page has the keys
	pageBox   *ui.DivEl // the page's half, as last drawn
	textAt    float64   // how far the text was scrolled when they were last together
	pageLeads bool      // the text is to come to the page's place
	fresh     bool      // the page is new: it is to come to the text's place
	before    fileMode  // what showed before
	dragFrom  float32   // the text's half when the divider was pressed
	typedOf   uint64    // the document's state that the page waits for,
	due       time.Time // until then
	waits     bool      // somebody looks then

	twice bool   // see settling
	after func() // once the file is read, see whenRead

	draft workDraft // the copy of what is not saved

	marks   lineMarks
	toFirst bool // to go to the first change once they are known
}

type fileInfo struct {
	size int64
	mod  time.Time
	mode os.FileMode
}

func infoOf(st os.FileInfo) fileInfo { return fileInfo{st.Size(), st.ModTime(), st.Mode()} }

func newFile(c Context, viewers []Viewer) (Pane, error) {
	f := &filePane{c: c, s: c.Shell, path: filePath(c.Project, c.Arg), viewers: viewers, build: c.Shell.build}
	if f.viewer = viewerOf(viewers, f.path); f.viewer == nil {
		f.mode = asText
	} else if f.viewer.Beside {
		f.mode = f.s.beside.mode()
	}
	f.sealed = f.s.sealed(f.path)
	if f.sealed || f.s.asked[c.ID] || !cloudSynced(f.path, cloudRoots()) {
		f.load()
	}
	return f, nil
}

// viewerOf is the one for a file, by its name's ending, nil for none.
func viewerOf(viewers []Viewer, path string) *Viewer {
	ext := strings.ToLower(filepath.Ext(path))
	if i := slices.IndexFunc(viewers, func(v Viewer) bool { return slices.Contains(v.Exts, ext) }); i >= 0 {
		return &viewers[i]
	}
	return nil
}

func (f *filePane) ID() string      { return f.c.ID }
func (f *filePane) Title() string   { return filepath.Base(f.path) }
func (f *filePane) SetFocused(bool) {}
func (f *filePane) File() string    { return f.path }
func (f *filePane) FileGone()       {}

// Place is the file's path, from the project's folder if it is in there.
func (f *filePane) Place() string {
	if rel, err := filepath.Rel(f.c.Project, f.path); err == nil && f.c.Project != "" && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel)
	}
	return f.path
}

// Selection: the file, in the project, and the lines.
func (f *filePane) Selection() (where, text string) {
	where = f.path
	if in, err := filepath.Rel(f.c.Project, f.path); f.c.Project != "" && err == nil && filepath.IsLocal(in) {
		where = filepath.ToSlash(in)
	}
	if f.atPage() {
		if p, ok := f.page.(interface{ Selection() string }); ok {
			return where, p.Selection()
		}
		return where, ""
	}
	if f.text == nil {
		return where, ""
	}
	return where + linesOf(f.text), f.text.Selected()
}

// linesOf is the selected lines: ":12-14", or "" for lines without numbers.
func linesOf(v *codeview.View) string {
	switch from, to := v.SelectedLines(); {
	case from == 0:
		return ""
	case from == to:
		return fmt.Sprintf(":%d", from)
	default:
		return fmt.Sprintf(":%d-%d", from, to)
	}
}

func (f *filePane) Close() error {
	delete(f.s.since, pathKey(f.path))
	f.endDraft()
	if f.page == nil {
		return nil
	}
	return f.page.Close()
}

func sizeText(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d bytes", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	case n < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
}

// loaded is a file as it was read.
type loaded struct {
	info   fileInfo
	same   bool           // as before: not read again
	data   []byte         // of what is not in doc, where a viewer may want it
	doc    *codeview.Doc  // unless it is binary or too large;
	text   *codeview.Text // then the beginning
	locked string
	ends   string
	binary bool
	err    error
}

// readFile reads a file for a pane. old is what the pane has.
//
// Without a viewer (plain) the rest of a file whose start is not text stays
// unread: a film is not taken into memory to say that it can't be shown. Of a
// sealed one nothing is read. What a viewer shows as its Own is read whole,
// if it is no larger than own, and is never a document of text; own is 0 for
// other files.
func readFile(path string, old *fileInfo, plain, sealed bool, own int64) (l loaded) {
	st, err := os.Stat(path)
	switch {
	case err != nil:
		return loaded{err: err}
	case st.IsDir():
		return loaded{err: errors.New("This is a folder.")}
	case !st.Mode().IsRegular():
		return loaded{err: errors.New("This is not a file that can be read: it is a device or a connection.")}
	}
	l.info = infoOf(st)
	if old != nil && *old == l.info {
		l.same = true
		return l
	}
	if sealed {
		l.binary = true
		return l
	}
	if own > 0 {
		if l.binary = true; st.Size() > own {
			return loaded{err: fmt.Errorf("It is too large to be shown here: %s, and the limit is %s.", sizeText(st.Size()), sizeText(own))}
		}
		h, err := corefiles.Open(path)
		if err != nil {
			return loaded{err: err}
		}
		defer h.Close()
		if l.data, err = io.ReadAll(io.LimitReader(h, own+1)); err == nil && int64(len(l.data)) > own {
			err = errors.New("It grew too large while it was read.")
		}
		if err != nil {
			return loaded{err: err}
		}
		return l
	}
	head, err := headOf(path)
	if err != nil {
		return loaded{err: err}
	}
	l.binary = notText(head)
	if !l.binary && st.Size() <= maxText {
		if l.doc, err = codeview.OpenDoc(path, maxText); err != nil {
			return loaded{err: err}
		}
		l.locked, l.ends = lockedFor(path, st), endsOf(l.doc)
		return l
	}
	if l.binary && plain {
		return l
	}
	h, err := corefiles.Open(path) // others may be replacing it
	if err != nil {
		return loaded{err: err}
	}
	defer h.Close()
	data, err := io.ReadAll(io.LimitReader(h, maxText))
	if err != nil {
		return loaded{err: err}
	}
	if !l.binary {
		l.text = codeview.NewText(path, data)
		l.locked = fmt.Sprintf("Read only: it has %s, and only the first %s are shown.", sizeText(st.Size()), sizeText(maxText))
	}
	if !plain {
		l.data = data
	}
	return l
}

// load reads the file if it is not as it was.
func (f *filePane) load() {
	if f.doc != nil {
		f.check()
		return
	}
	if f.reading {
		f.again = true
		return
	}
	f.reading = true
	var old *fileInfo
	if f.read && f.err == "" {
		old = &f.info
	}
	path, plain, sealed, own := f.path, f.viewer == nil, f.sealed, int64(0)
	if f.viewer != nil && f.viewer.Own {
		own = cmp.Or(f.viewer.Limit, maxText)
	}
	f.s.background(func() func() {
		began := time.Now()
		l := readFile(path, old, plain, sealed, own)
		took := time.Since(began)
		return func() {
			f.pace.rest(4 * took)
			if !f.elsewhere(path) {
				f.got(l)
			}
		}
	})
}

// elsewhere drops what was found at a path that the file has left meanwhile,
// and looks at its new one.
func (f *filePane) elsewhere(path string) bool {
	if f.path == path {
		return false
	}
	f.reading, f.again = false, false
	f.load()
	return true
}

// settling reports whether the file is probably being written just now: it
// is empty where there was text, or the other program keeps it to itself. It
// is looked at once more then, before the view loses its place.
func (f *filePane) settling(l loaded) bool {
	odd := f.read && f.err == "" && f.info.size > 0 &&
		(l.err != nil && !errors.Is(l.err, os.ErrNotExist) || l.err == nil && !l.same && l.info.size == 0)
	if !odd || f.twice || f.s.opts.Sync && !watchSync {
		f.twice = false
		return false
	}
	f.twice = true
	time.AfterFunc(300*time.Millisecond, func() { f.s.Post(f.load) })
	return true
}

func (f *filePane) got(l loaded) {
	f.reading = false
	switch {
	case f.settling(l):
	case l.err != nil && f.read && f.err == "" && errors.Is(l.err, os.ErrNotExist):
		f.gone = true // what was read stays for as long as the tab does
		f.s.checkGone()
	case l.err != nil:
		f.read, f.err = true, reason(l.err)
		if errors.Is(l.err, os.ErrNotExist) { // the tree still had it; so does the tab for a moment
			f.s.checkGone()
			if h := f.s.panes[FilesID]; h != nil {
				if t, ok := h.pane.(*files); ok {
					t.changed([]string{filepath.Dir(f.path)})
				}
			}
		}
	case l.same:
		f.gone = false
	default:
		first := !f.read || f.err != "" || f.text == nil
		f.read, f.err, f.gone, f.info, f.data, f.binary, f.locked = true, "", false, l.info, l.data, l.binary, l.locked
		switch {
		case l.doc != nil:
			f.use(l)
		case l.text != nil:
			if f.text == nil {
				f.text = f.s.NewCodeView()
			}
			if first {
				f.text.SetSource(l.text)
			} else {
				f.text.Replace(l.text)
			}
		}
		if f.doc == nil {
			f.pageE = "" // a file that could not be shown may be whole now
			if f.page != nil {
				if err := f.page.Update(f.data); err != nil {
					f.pageE = reason(err)
				}
				f.letGo()
			}
		}
		f.setMode(f.mode)
	}
	if f.again {
		f.again = false
		f.load()
	}
	f.wasRead()
	f.s.Redraw()
}

// reason is an error in words for a user.
func reason(err error) string {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "It is not there any more."
	case errors.Is(err, os.ErrPermission):
		return "You have no right to read it, or another program keeps it to itself."
	}
	var p *os.PathError
	if errors.As(err, &p) {
		err = p.Err
	}
	return err.Error()
}

// setMode shows the file as its page or its text; what is not text shows as
// its page.
func (f *filePane) setMode(m fileMode) {
	if f.binary && f.viewer != nil {
		m = asPage
	} else if m == asBoth && (f.viewer == nil || !f.viewer.Beside) {
		m = asText
	}
	f.mode = m
	f.goLine()
	f.s.Redraw()
}

func (f *filePane) Actions() []Action {
	if f.viewer == nil || !f.read || f.err != "" || f.binary {
		return nil
	}
	if f.viewer.Beside {
		return f.pageActions()
	}
	if f.mode == asText {
		return []Action{{Icon: "image", Tip: "Show the " + f.viewer.Name, Run: func() { f.setMode(asPage) }}}
	}
	return []Action{{Icon: "code", Tip: "Show the text", Run: func() { f.setMode(asText) }}}
}

// EditAction: of the text, or of the page if the viewer's is an Editor.
func (f *filePane) EditAction(a ui.EditAction) func() {
	switch {
	case !f.read || f.err != "":
	case f.atPage():
		if p, ok := f.page.(Editor); ok {
			return p.EditAction(a)
		}
	case f.text != nil && !f.binary:
		return f.text.EditAction(a)
	}
	return nil
}

func (f *filePane) HandleKey(ev app.KeyEvent) bool {
	switch {
	case !f.read || f.err != "":
	case f.mode == asBoth && f.onPage && f.text != nil:
		return f.keyBeside(ev)
	case f.mode == asPage && f.page != nil:
		return f.page.HandleKey(ev)
	case f.textShows() && f.text != nil && !f.binary:
		if f.marks.open > 0 && ev.Down && ev.Key == app.KeyEscape {
			f.openOld(-1)
			return true
		}
		return f.text.HandleKey(ev)
	}
	return false
}

// letGo forgets what a viewer of its Own was given: it may be large, and the
// viewer has made of it what it needs.
func (f *filePane) letGo() {
	if f.viewer != nil && f.viewer.Own {
		f.data = nil
	}
}

// shownPage is the viewer's view while it shows.
func (f *filePane) shownPage() DocumentView {
	if !f.read || f.err != "" || !f.pageShows() || f.pageE != "" {
		return nil
	}
	return f.page
}

// Frame, Encode3D and Animating are the viewer's, if it has them.
func (f *filePane) Frame(dt float32, mouse []app.MouseEvent) {
	f.pressed(mouse)
	if f.mode == asBoth && f.text != nil && f.scrolled() {
		f.s.Redraw() // it was moved while it was drawn
	}
	if p, ok := f.shownPage().(FrameHandler); ok {
		p.Frame(dt, mouse)
	}
}

func (f *filePane) Encode3D(enc *gpu.CommandEncoder) error {
	if p, ok := f.shownPage().(Renderer3D); ok {
		return p.Encode3D(enc)
	}
	return nil
}

// LetGo and MakeAgain are the viewer's too, also while its text shows.
func (f *filePane) LetGo() {
	if p, ok := f.page.(Repacker); ok {
		p.LetGo()
	}
}

func (f *filePane) MakeAgain() error {
	if p, ok := f.page.(Repacker); ok {
		return p.MakeAgain()
	}
	return nil
}

func (f *filePane) Animating() bool {
	p, ok := f.shownPage().(Animator)
	return ok && p.Animating()
}

func (f *filePane) View() ui.Element {
	s := f.s
	if f.build != 0 && f.build+1 < s.build && f.read {
		f.load() // it was out of sight
	}
	f.build = s.build
	name := f.Title()
	switch {
	case !f.read && !f.reading:
		return s.Empty("This file is synced to a cloud drive.", "Reading it can download it.", "Read the file", f.load)
	case !f.read:
		return s.Empty("Reading "+name+"...", "", "", nil)
	case f.err != "":
		return s.Empty("Could not read "+name+".", f.err, "Try again", f.load)
	}
	if f.textShows() {
		f.mark()
	}
	col := ui.Div().Col().Grow().CrossFill().Shrink()
	f.notes(col)
	if f.pageShows() {
		f.updatePage()
		if f.page == nil && f.pageE == "" {
			var err error
			if f.page, err = f.viewer.New(Document{Context: f.c, Path: f.path, Data: f.contents()}); err != nil {
				f.page, f.pageE = nil, reason(err)
			} else {
				f.fresh = true
			}
			f.letGo()
		}
		if f.pageE != "" && f.mode == asPage {
			why, items := f.pageE, s.outsideItems(f.path)
			if x := f.cut(); x != "" { // which is why, most likely
				why = x
			}
			if !f.binary {
				why += " Its content is text."
				items = append([]MenuItem{{Label: "Show the text", Run: func() { f.setMode(asText) }}}, items...)
			}
			return s.Choices("The "+f.viewer.Name+" cannot be shown.", why, items...)
		}
		if f.mode == asPage {
			return col.Children(f.page.View())
		}
	}
	if f.binary {
		hint := kindName(f.path) + ", " + sizeText(f.info.size)
		if app.RunsCode(f.path) {
			return s.Choices(name+" is not started from here.", hint+". "+cmp.Or(s.opts.Name, "This window")+" does not start programs from the tree.", s.outsideItems(f.path)...)
		}
		return s.Choices(name+" can't be shown here.", hint, s.outsideItems(f.path)...)
	}
	if f.text == nil {
		return s.Empty("Reading "+name+"...", "", "", nil)
	}
	f.text.ReadOnly = f.locked != ""
	f.text.SetFocused(s.focus == f.c.ID && !f.atPage())
	f.text.SetStyle(s.CodeStyle())
	if f.mode == asBoth {
		f.together()
		col.Children(f.halves(s.partH))
	} else {
		col.Children(f.text.View())
	}
	if old := f.oldPanel(); old != nil {
		col.Children(old)
	}
	return col
}

// refreshDocuments reads the files that show again, if they have changed.
func (s *Workbench) refreshDocuments() {
	s.diffsChanged()
	s.tellFollowers(func(string) bool { return true })
	for _, id := range s.shownNow() {
		if h := s.panes[id]; h != nil {
			switch f := h.pane.(type) {
			case *filePane:
				if f.read {
					f.load()
				}
			case *notesPane:
				f.n.refresh()
			case *diffPane:
				if f.spec.Which != git.OfCommit && f.text != nil {
					f.load()
				}
			}
		}
	}
}
