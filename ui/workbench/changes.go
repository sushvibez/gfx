package workbench

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sushvibez/gfx/core/linediff"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/codeview"
	"github.com/sushvibez/gfx/ui/git"
)

// An open text file has marks beside its lines for what has changed since the
// last commit, or since the one that OpenSince names. The old text is read
// from Git beside the window, once for each commit, and only for a file that
// Git or the editor says has changed. From then on the two are compared here,
// after each edit.

const (
	maxMarked      = 4 << 20 // a larger text has no marks,
	maxMarkedLines = 200_000 // nor one with more lines
	// maxAtOnce is how large a text may be to be compared within a frame.
	maxAtOnce = 128 << 10
)

// OpenSince opens a file at the first line that has changed since a commit,
// named as Git's commands take it, and marks what has. The marks of the file
// go by that commit until its tab is closed or the user takes the last one
// ("" from the start). What does not show as text is only opened.
func (s *Workbench) OpenSince(path, commit string) {
	delete(s.since, pathKey(path))
	if commit != "" {
		if s.since == nil {
			s.since = map[string]string{}
		}
		s.since[pathKey(path)] = commit
	}
	if s.textless(path) || s.openers[strings.ToLower(filepath.Ext(path))] != nil || s.openers[""] != nil {
		s.OpenFile(path)
		return
	}
	s.opened(path)
	if f := s.openDocument(path); f != nil && (f.viewer == nil || f.viewer.Name != imageViewer().Name) {
		f.toFirst = true
		f.setMode(asText)
	}
}

// Since is the commit that OpenSince was given for a file, "" for the last
// one.
func (s *Workbench) Since(path string) string { return s.since[pathKey(path)] }

// marksBase says what a file's text is compared with.
type marksBase struct {
	dir, path string // the repository or a folder in it, and the file from there
	commit    string
	head      string // the commit that is checked out: it can move under a name
}

// baseOf finds it, and what Git says of the file. It is false where Git has
// nothing to say, or not yet.
func (s *Workbench) baseOf(file string) (b marksBase, m mark, ok bool) {
	if web {
		return b, m, false
	}
	var files []gitFile
	prefix := ""
	if x, rel := s.innerOf(file); x != nil && rel != "" {
		if x.git.marks == nil {
			return b, m, false
		}
		b.dir, b.head, files = x.root, x.git.head, x.git.files
	} else {
		if !s.git.read || s.git.marks == nil {
			return b, m, false
		}
		b.dir, b.head, files, prefix = s.project, s.git.head, s.git.files, s.git.prefix
	}
	rel, err := filepath.Rel(b.dir, file)
	if err != nil || !filepath.IsLocal(rel) || rel == "." || b.head == "" || b.head == "(initial)" {
		return b, m, false
	}
	b.path = filepath.ToSlash(rel)
	m, _ = s.markOf(file, false)
	since := s.Since(file)
	b.commit = cmp.Or(since, b.head)
	if x, ok := s.came[pathKey(file)]; ok && x.head == b.head && m != markIgnored { // moved here, which Git finds out later
		if rel, err := filepath.Rel(b.dir, x.path); err == nil && filepath.IsLocal(rel) {
			b.path = filepath.ToSlash(rel)
			return b, markChanged, true
		}
	}
	if since == "" && m == markChanged {
		at := pathKey(strings.TrimPrefix(prefix+"/"+b.path, "/"))
		for _, f := range files {
			if f.from == "" || pathKey(f.path) != at {
				continue
			}
			if from, err := filepath.Rel(filepath.FromSlash("./"+prefix), filepath.FromSlash("./"+f.from)); err == nil {
				b.path = filepath.ToSlash(from)
			}
		}
	}
	return b, m, true
}

// lineMarks are the marks of a filePane.
type lineMarks struct {
	base  marksBase
	asked int  // counts the readings of the old text
	have  bool // it was read, and is
	old   git.Old
	text  *codeview.Text
	lines []string
	fresh bool   // Git does not know the file, or that commit doesn't
	why   string // why there are none, for the user

	// What was compared, and what came out.
	doc    *codeview.Doc
	state  uint64
	of     int  // asked
	busy   bool // it is being compared
	blocks []linediff.Block

	open int // the block whose old text shows, counted from 1
	view *codeview.View
}

// clear takes the marks away.
func (f *filePane) clearMarks() {
	m := &f.marks
	if len(m.blocks) > 0 && f.text != nil {
		f.text.SetChanges(nil)
	}
	*m = lineMarks{asked: m.asked + 1, view: m.view}
}

// mark brings the marks up to date, before each View.
func (f *filePane) mark() {
	s, m := f.s, &f.marks
	b, git, ok := s.baseOf(f.path)
	since := s.Since(f.path)
	switch {
	case f.doc == nil || !ok || since == "" && git == markIgnored:
		f.clearMarks()
		if f.doc != nil && s.git.read {
			f.toFirst = false
		}
		return
	case since == "" && git == markNew:
		f.clearMarks()
		m.fresh, f.toFirst = true, false
		return
	}
	if b != m.base {
		if since == "" && git == markNone && !f.doc.Dirty() { // as it was committed
			f.clearMarks()
			f.toFirst = false
			return
		}
		m.base = b
		f.readOld()
	}
	if m.have {
		f.compareOld()
	}
	if f.toFirst && f.compared() {
		f.toFirst = false
		f.text.GoToChange(0)
	}
}

// readOld reads the text to compare with. The marks stay until it is there.
func (f *filePane) readOld() {
	m, b, s := &f.marks, f.marks.base, f.s
	m.asked++
	asked := m.asked
	s.background(func() func() {
		s.allowGit(b.dir)
		old, err := git.Repo{Dir: b.dir}.Old(b.commit, b.path, maxMarked)
		var text *codeview.Text
		var lines []string
		if err == nil && old.Filter == "" && !old.Large && !old.None {
			text = codeview.NewText(f.path, old.Data)
			lines = linesOfText(text.String())
			old.Data = nil
		}
		return func() {
			if m.asked != asked {
				return
			}
			f.clearMarks()
			m.base, m.old, m.text, m.lines = b, old, text, lines
			own := new(git.ProgramsError)
			switch {
			case errors.As(err, &own): // the user is asked elsewhere
			case err != nil:
				m.why = "Without marks for what has changed: " + err.Error() + "."
			case old.None:
				m.fresh = true
			case old.Large, len(lines) > maxMarkedLines:
				m.why = tooLong
			case old.Filter != "":
				m.why = "Without marks for what has changed: Git keeps this file in another form (" + old.Filter + ")."
			default:
				m.have = true
				return // the next View compares
			}
			f.toFirst = false
		}
	})
}

const tooLong = "Too long for marks beside the lines. The changes can still be compared."

func linesOfText(s string) []string {
	out := strings.Split(s, "\n")
	for i := range out {
		out[i] = strings.TrimSuffix(out[i], "\r")
	}
	return out
}

// compareOld compares the texts, if they are not the ones that it did last.
func (f *filePane) compareOld() {
	m := &f.marks
	doc := f.doc
	text, state, of := doc.Buffer().Text(), doc.Buffer().State(), m.asked
	if m.busy || f.compared() {
		return
	}
	if text.Len() > maxMarked || text.Lines() > maxMarkedLines {
		m.doc, m.state, m.of, m.why = doc, state, of, tooLong
		f.toFirst = false
		f.setBlocks(nil)
		return
	}
	old := m.lines
	done := func(blocks []linediff.Block) {
		m.doc, m.state, m.of, m.why = doc, state, of, ""
		f.setBlocks(blocks)
	}
	if text.Len() <= maxAtOnce && len(old) <= maxAtOnce/32 {
		done(linediff.Lines(old, linesOfText(text.String())))
		return
	}
	m.busy = true
	f.s.background(func() func() {
		blocks := linediff.Lines(old, linesOfText(text.String()))
		return func() {
			if f.doc != doc || m.asked != of {
				m.busy = false
				return
			}
			m.busy = false
			done(blocks) // of a moment ago, perhaps: the next View goes on
		}
	})
}

// compared reports whether the marks are of the text as it is now.
func (f *filePane) compared() bool {
	m := &f.marks
	return m.have && m.doc == f.doc && m.of == m.asked && f.doc != nil && m.state == f.doc.Buffer().State()
}

func (f *filePane) setBlocks(blocks []linediff.Block) {
	m := &f.marks
	if m.open > 0 { // the old lines say which one it was
		was := m.blocks[m.open-1]
		m.open = 0
		for i, b := range blocks {
			if b.OldFrom == was.OldFrom && b.OldTo == was.OldTo {
				m.open = i + 1
			}
		}
	}
	m.blocks = blocks
	list := make([]codeview.Change, len(blocks))
	for i, b := range blocks {
		list[i] = codeview.Change{From: b.From, To: b.To, Kind: codeview.ChangeMade}
		switch {
		case b.From == b.To:
			list[i].Kind = codeview.ChangeGone
		case b.OldFrom == b.OldTo:
			list[i].Kind = codeview.ChangeNew
		}
	}
	f.text.SetChanges(list)
	f.text.OnChange = func(i int) {
		if m.open == i+1 {
			i = -1
		}
		f.openOld(i)
	}
}

// ---- going through them ------------------------------------------------------------

// changed is the file whose changes the commands go through: the one with the
// keyboard, or that of the tab in front.
func (s *Workbench) changed() *filePane {
	for _, id := range []string{s.focus, s.frontTab()} {
		if h := s.panes[id]; id != "" && h != nil {
			if f, ok := h.pane.(*filePane); ok && f.mode == asText && f.text != nil {
				return f
			}
		}
	}
	return nil
}

func (s *Workbench) changeCommands() []Command {
	some := func() bool { f := s.changed(); return f != nil && len(f.marks.blocks) > 0 }
	step := func(by int) func() {
		return func() {
			if f := s.changed(); f != nil {
				f.stepChange(by)
				s.setFocus(f.c.ID)
			}
		}
	}
	why := func() string {
		switch f := s.changed(); {
		case f == nil:
			return "No text file is in front"
		case f.marks.fresh:
			return "The whole file is new"
		case f.marks.why != "":
			return "This file has no marks"
		}
		return "Nothing has changed"
	}
	return []Command{
		{ID: "change.next", Title: "Next change", Icon: "down", Keys: "F7", Enabled: some, Why: why, Run: step(1)},
		{ID: "change.previous", Title: "Previous change", Icon: "prev", Keys: "Shift+F7", Enabled: some, Why: why, Run: step(-1)},
		{ID: "change.old", Title: "Show what was there before", Icon: "diff", Keys: "Ctrl+F7", Why: func() string {
			if some() {
				return "The cursor is not in a change"
			}
			return why()
		}, Enabled: func() bool { return some() && s.changed().text.ChangeAt() >= 0 }, Run: func() {
			if f := s.changed(); f != nil {
				i := f.text.ChangeAt()
				if f.marks.open == i+1 {
					i = -1
				}
				f.openOld(i)
				s.setFocus(f.c.ID)
			}
		}},
	}
}

func (f *filePane) stepChange(by int) {
	m := &f.marks
	i := f.text.NextChange(by)
	if m.open > 0 { // the one that shows is where the user is
		i = (m.open - 1 + by + len(m.blocks)) % len(m.blocks)
	}
	f.text.GoToChange(i)
	if m.open > 0 {
		f.openOld(i)
	}
	f.s.Redraw()
}

// openOld shows the old text of a change; -1 closes it.
func (f *filePane) openOld(i int) {
	m := &f.marks
	m.open = 0
	if i >= 0 && i < len(m.blocks) {
		m.open = i + 1
		if m.view == nil {
			m.view = f.s.NewCodeView()
		}
		m.view.SetSource(m.text.Part(m.blocks[i].OldFrom, m.blocks[i].OldTo))
	}
	f.s.Redraw()
}

// putBack undoes a change in the text here, not in the file.
func (f *filePane) putBack(i int) {
	m := &f.marks
	if !f.compared() || i < 0 || i >= len(m.blocks) || f.locked != "" {
		return
	}
	b := m.blocks[i]
	f.openOld(-1)
	f.text.ReplaceLines(b.From, b.To, m.lines[b.OldFrom:b.OldTo])
}

// changeStatus is what the status line says of them.
func (f *filePane) changeStatus() string {
	m := &f.marks
	n := len(m.blocks)
	switch {
	case m.fresh:
		return "New file"
	case n == 0:
		return ""
	}
	i := f.text.ChangeAt()
	if m.open > 0 {
		i = m.open - 1
	}
	if i >= 0 {
		return fmt.Sprintf("Change %d of %d", i+1, n)
	}
	return count(n, "change")
}

// changeNotes says above the text what the marks go by, where that is not the
// last commit, and why there are none.
func (f *filePane) changeNotes(line func(icon string, color ui.RGBA, text string) *ui.DivEl) {
	s, m := f.s, &f.marks
	if since := s.Since(f.path); since != "" {
		name := oneLine(since, 40)
		if m.old.Hash != "" {
			name = m.old.Hash[:min(8, len(m.old.Hash))]
			if m.old.Subject != "" {
				name += ", " + m.old.Subject
			}
		}
		text := "Changes since " + name
		if m.fresh {
			text = "All of it is new since " + name
		}
		line("diff", s.colors.Muted, text).H(36).Children(s.outlineButton("", "Since the last commit", func() {
			delete(s.since, pathKey(f.path))
			s.Redraw()
		}))
	}
	if m.why != "" {
		line("info", s.colors.Muted, m.why)
	}
}

// ---- the old text ---------------------------------------------------------------

// oldPanel is the old text of the change that is open, below its lines or
// above them; nil without one, or while it is out of sight.
func (f *filePane) oldPanel() ui.Element {
	s, c, m := f.s, f.s.colors, &f.marks
	i := m.open - 1
	box := f.text.Box()
	if i < 0 || i >= len(m.blocks) || box.H <= 0 {
		return nil
	}
	top, bottom := f.text.ChangeBox(i)
	if bottom < 0 || top > box.H {
		return nil
	}
	b := m.blocks[i]
	n := b.OldTo - b.OldFrom
	const head = 36
	row := f.text.RowHeight()
	h := float32(head)
	if n > 0 {
		h += min(float32(n)*row+row, 14*row, max(box.H*0.5-head, 3*row)) + 2
	}
	x := box.X + f.text.TextX() - 4
	w := box.X + box.W - 14 - x
	if w < 300 {
		x, w = box.X+4, box.W-18
	}
	y := bottom + 3
	if y+h > box.H {
		if y = top - 3 - h; y < 0 {
			y = max(box.H-h-3, 0)
		}
	}

	what := "Before"
	switch {
	case n == 0:
		what = "New: nothing was here"
	case b.From == b.To:
		what = count(n, "line") + " deleted"
	}
	bar := ui.Div().Row().CrossFill().H(head).PadXY(10, 0).Gap(4).ItemsCenter()
	bar.Children(s.text(what, c.Text).Grow().Truncate(), s.text(fmt.Sprintf("%d of %d", i+1, len(m.blocks)), c.Muted),
		s.button("prev", "Previous change (Shift+F7)", 24, c.Icon, func() { f.stepChange(-1) }),
		s.button("down", "Next change (F7)", 24, c.Icon, func() { f.stepChange(1) }))
	if n > 0 {
		bar.Children(s.outlineButton("", "Copy", func() { ui.CopyText(strings.Join(m.lines[b.OldFrom:b.OldTo], "\n") + "\n") }).H(26))
	}
	if f.locked == "" {
		tip := "In the text here: it is not saved by itself, and Undo takes it back"
		if n == 0 {
			tip = "Take these lines out. It is not saved by itself, and Undo brings them back"
		}
		bar.Children(s.tip(s.outlineButton("", "Put back", func() { f.putBack(i) }).H(26), tip))
	} else {
		off := ui.Div().Row().H(26).PadXY(12, 0).Rounded(5).Border(1, c.Line).ItemsCenter().
			Access(ui.Access{Role: ui.RoleButton, Name: "Put back", Disabled: true}).Children(s.text("Put back", c.Faint))
		bar.Children(s.tip(off, f.locked))
	}
	bar.Children(s.button("close", "Close (Esc)", 24, c.Icon, func() { f.openOld(-1) }))

	// What lies below gets neither the presses nor the wheel.
	panel := ui.Div().Col().Size(w, h).Rounded(6).Border(1, c.Outline).Bg(c.Back).Clip().
		OnPointer(func(float32, float32, ui.DragPhase) {}).OnWheel(func(float32, float32) bool { return true }).
		Role(ui.RoleGroup, "The text before").Children(bar)
	if n > 0 {
		st := s.CodeStyle()
		st.Back = c.Back
		m.view.SetStyle(st)
		m.view.SetFocused(false)
		panel.Children(ui.Div().Col().Grow().CrossFill().Shrink().BorderTop(1, c.Line).Children(m.view.View()))
	}
	return ui.Overlay(panel, x, box.Y+y)
}
