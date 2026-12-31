package workbench

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/drafts"
	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/codeview"
	"github.com/sushvibez/gfx/ui/git"
)

// Text in FileTool's tabs that is not saved has a copy in Options.Drafts,
// soon after the user stops typing. It goes when the text is saved or
// discarded. Copies that are left over when a project opens are from a
// program that crashed: DraftsID shows them, and only the user decides. The
// files themselves are never written here.

// DraftsID is the tab with the texts that were not saved when the program
// ended. The workbench has it by itself where Options.Drafts is set.
const DraftsID = draftsKind + ":found"

const draftsKind = "drafts" // its tool, which no menu has

const draftLate = 5 * time.Second // typing has not stopped, but this is long enough

// Tests change them.
var (
	draftRest  = time.Second // typing has stopped
	draftLimit = 8 << 20     // how long a text may be to get a copy
)

// draftKeep is what a workbench knows of the copies.
type draftKeep struct {
	own    *drafts.Session // nil: none are kept
	keys   int
	turn   uint64
	atWork sync.WaitGroup // copies being written
	ending bool           // the panes close because the project does, not one by one
	found  []*foundText
}

// foundText is a copy that was left over.
type foundText struct {
	*drafts.Found
	disk string // how the file is now, "" for as it was
}

// textDraft is the copy of one pane's text.
type textDraft struct {
	key     string
	since   time.Time // the first change that is not in it; zero for none
	timer   *time.Timer
	writing bool
	again   bool
	kept    bool   // there may be one on disk
	none    string // why there is none, to be shown
}

func (s *Workbench) draftOwner() string { return pathKey(s.project) }

// openDrafts begins with a project's copies.
func (s *Workbench) openDrafts() {
	if s.opts.Drafts == "" || web {
		return
	}
	s.drafts.own = drafts.Open(s.opts.Drafts, s.draftOwner())
	s.findDrafts()
}

// closeDrafts ends with them, after the panes have closed. What is still not
// saved then stays for the next time.
func (s *Workbench) closeDrafts() {
	for _, f := range s.drafts.found {
		f.Release()
	}
	s.drafts.found = nil
	if s.drafts.own != nil {
		s.drafts.atWork.Wait()
		s.drafts.own.Close()
		s.drafts.own = nil
	}
}

// ---- writing ------------------------------------------------------------------

// typed follows each change of the text.
func (f *filePane) typed() {
	if f.s.drafts.own == nil {
		return
	}
	d := &f.draft
	switch {
	case d.since.IsZero():
		d.since = time.Now()
	case time.Since(d.since) > draftLate:
		f.keepDraft()
		return
	}
	if d.timer == nil {
		d.timer = time.AfterFunc(draftRest, func() { f.s.Post(f.keepDraft) })
	} else {
		d.timer.Reset(draftRest)
	}
}

// keepDraft makes the copy what the text is now: another one, or none if
// there is nothing unsaved.
func (f *filePane) keepDraft() { f.keepDraftThen(nil) }

// keepDraftThen calls then once the text is in the copy.
func (f *filePane) keepDraftThen(then func()) {
	s, d := f.s, &f.draft
	if s.drafts.own == nil {
		return
	}
	if f.doc == nil || !f.doc.Dirty() {
		f.dropDraft()
		return
	}
	if d.writing && then == nil {
		d.again = true
		return
	}
	d.rest()
	doc, own := f.doc, s.drafts.own
	text, format := doc.Buffer().Text(), doc.Format()
	if text.Len() > draftLimit {
		f.dropDraft()
		d.none = "This text is too large for a recovery copy (over " + sizeText(int64(draftLimit)) + "). If the program crashes, what is not saved is lost."
		s.Redraw()
		return
	}
	if d.key == "" {
		s.drafts.keys++
		d.key = strconv.Itoa(s.drafts.keys)
	}
	s.drafts.turn++
	key, turn := d.key, s.drafts.turn
	c := drafts.Copy{Path: f.path, Time: time.Now(), Encoding: uint8(format.Encoding), BOM: format.BOM}
	if !doc.Changed() {
		c.Size, c.Mod = f.info.size, f.info.mod
	}
	d.writing, d.kept = true, true
	s.drafts.atWork.Add(1)
	s.background(func() func() {
		defer s.drafts.atWork.Done()
		c.Sum, c.Was = doc.Base()
		c.Text = text.String()
		err := own.Put(key, turn, c)
		return func() {
			d.writing = false
			if err != nil {
				d.none = "There is no recovery copy of this text: " + reason(err)
			} else {
				d.none = ""
				if then != nil {
					then()
				}
			}
			if d.again {
				d.again = false
				f.keepDraft()
			}
		}
	})
}

func (d *textDraft) rest() {
	if d.timer != nil {
		d.timer.Stop()
	}
	d.since = time.Time{}
}

// dropDraft deletes the copy, on another goroutine.
func (f *filePane) dropDraft() {
	s, d := f.s, &f.draft
	d.rest()
	d.again, d.none = false, ""
	if s.drafts.own == nil || !d.kept {
		return
	}
	d.kept = false
	s.drafts.turn++
	own, key, turn := s.drafts.own, d.key, s.drafts.turn
	s.drafts.atWork.Add(1)
	s.background(func() func() {
		defer s.drafts.atWork.Done()
		err := own.Drop(key, turn)
		return func() {
			if err != nil {
				d.kept = true // tried again with the next change
				s.Say("The recovery copy of " + f.Title() + " could not be deleted: " + reason(err))
			}
		}
	})
}

// endDraft is for when the pane closes. A tab's text was saved or given up by
// then. With the project it may be that nobody was asked: the text stays.
func (f *filePane) endDraft() {
	if !f.s.drafts.ending {
		f.dropDraft()
		return
	}
	if d := &f.draft; f.doc != nil && f.doc.Dirty() && !d.since.IsZero() {
		d.writing = false // the turns keep them in order
		f.keepDraft()
	}
	f.draft.rest()
}

// ---- after a crash ------------------------------------------------------------

// findDrafts looks for copies that were left over, and shows them.
func (s *Workbench) findDrafts() {
	dir, project, own := s.opts.Drafts, s.project, s.drafts.own
	s.background(func() func() {
		all, err := drafts.Left(dir, pathKey(project))
		var found []*foundText
		for _, x := range all {
			f := &foundText{Found: x}
			if x.Err == nil {
				var same bool
				if f.disk, same = onDiskNow(x.Copy); same && x.Drop() == nil {
					continue // it was saved just before the end
				}
			}
			found = append(found, f)
		}
		return func() {
			if s.drafts.own != own { // the project has been closed
				for _, f := range found {
					f.Release()
				}
				return
			}
			if err != nil {
				s.Say("Could not look for recovery copies: " + reason(err))
			}
			s.drafts.found = found
			if len(found) > 0 {
				s.Open(DraftsID)
			} else {
				s.closeFound()
			}
		}
	})
}

// closeFound closes the tab when nothing is left to decide.
func (s *Workbench) closeFound() {
	if s.layout.GroupOf(DraftsID) != nil {
		s.ClosePane(DraftsID)
	}
}

// onDiskNow says how a copy's file differs from the one that the text began
// with, "" if it does not; same: it has the copy's text already. A file that
// is synced to a cloud drive is not read, since that could download it.
func onDiskNow(c drafts.Copy) (how string, same bool) {
	st, err := os.Stat(c.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "The file is not there any more.", false
	case err != nil:
		return "The file can't be read just now.", false
	}
	const changed = "The file has changed since."
	touched := !c.Was || st.Size() != c.Size || !st.ModTime().Equal(c.Mod)
	if cloudSynced(c.Path, cloudRoots()) {
		if touched {
			return changed, false
		}
		return "", false
	}
	if !touched {
		return "", false
	}
	f, text, err := textbuf.Read(c.Path, maxText)
	if err != nil {
		return changed, false
	}
	if text == c.Text && f.Format.Encoding == textbuf.Encoding(c.Encoding) && f.Format.BOM == c.BOM {
		return "", true
	}
	if sum, _ := f.Seen(); c.Was && sum == c.Sum {
		return "", false
	}
	return changed, false
}

// restoreDraft opens the file with the copy's text in it, not saved.
func (s *Workbench) restoreDraft(x *foundText) {
	name := filepath.Base(x.Path)
	f := s.openDocument(x.Path)
	if f == nil {
		return
	}
	f.whenRead(func() {
		gone := f.doc == nil && f.err == reason(fs.ErrNotExist)
		no := func(why string) {
			s.Open(DraftsID)
			s.tell("Not restored", why+" The copy is kept. Compare shows its text, to copy from there.")
		}
		switch {
		case gone:
			doc := codeview.NewDoc(x.Path, "")
			doc.SetPath(x.Path)
			f.read, f.err, f.gone, f.binary, f.info = true, "", true, false, fileInfo{}
			f.use(loaded{doc: doc, ends: "LF"})
		case f.doc == nil:
			no(name + " is no text now, or can't be read.")
			return
		case f.locked != "":
			no(f.locked)
			return
		case f.doc.Dirty():
			no(name + " has changes here that are not saved. Save or discard them first.")
			return
		}
		f.doc.Recover(x.Text, x.Sum, x.Was)
		if e := textbuf.Encoding(x.Encoding); e != f.doc.Format().Encoding || x.BOM != f.doc.Format().BOM {
			f.doc.SetFormat(textbuf.Format{Encoding: e, BOM: x.BOM})
		}
		f.ends = endsOf(f.doc)
		f.setMode(asText)
		if !f.doc.Dirty() { // the file has it by now
			s.forget(x)
			return
		}
		f.keepDraftThen(func() { s.forget(x) }) // not before the text has its new copy
		s.Redraw()
	})
}

// forget deletes a copy that was found.
func (s *Workbench) forget(x *foundText) {
	s.background(func() func() {
		err := x.Drop()
		return func() {
			if err != nil {
				s.Say("The recovery copy could not be deleted: " + reason(err))
				return
			}
			for i, f := range s.drafts.found {
				if f == x {
					s.drafts.found = append(s.drafts.found[:i:i], s.drafts.found[i+1:]...)
					break
				}
			}
			if len(s.drafts.found) == 0 {
				s.closeFound()
			}
		}
	})
}

// ---- the tab ------------------------------------------------------------------

func draftsTool() Tool {
	return Tool{ID: draftsKind, Title: "Unsaved text", Icon: "restore", Hidden: true,
		New: func(c Context) (Pane, error) { return &draftsPane{s: c.Shell}, nil },
		commands: func(s *Workbench) []Command {
			return []Command{{ID: "drafts.show", Title: "Show text that was not saved before a crash", Icon: "restore",
				Enabled: func() bool { return len(s.drafts.found) > 0 }, Why: func() string { return "There is none" },
				Run: func() { s.Open(DraftsID) }}}
		}}
}

type draftsPane struct {
	s      *Workbench
	scroll ui.ScrollState

	of   *foundText // what is compared
	view *codeview.View
	text *git.Text
	err  string
}

func (p *draftsPane) ID() string      { return DraftsID }
func (p *draftsPane) Title() string   { return "Unsaved text" }
func (p *draftsPane) SetFocused(bool) {}
func (p *draftsPane) Close() error    { return nil }

func (p *draftsPane) HandleKey(ev app.KeyEvent) bool {
	return p.shown() && p.view.HandleKey(ev)
}

func (p *draftsPane) EditAction(a ui.EditAction) func() {
	if !p.shown() {
		return nil
	}
	return p.view.EditAction(a)
}

// shown reports whether a comparison is in sight.
func (p *draftsPane) shown() bool { return p.of != nil && p.text != nil && p.view != nil }

// compare shows what restoring a text would change in its file.
func (p *draftsPane) compare(x *foundText) {
	p.of, p.text, p.err = x, nil, ""
	p.s.background(func() func() {
		_, now, err := textbuf.Read(x.Path, maxText)
		if errors.Is(err, fs.ErrNotExist) {
			now, err = "", nil
		}
		var text *git.Text
		if err == nil {
			text = git.DiffTexts(x.Path, now, x.Text)
		}
		return func() {
			if p.of != x {
				return
			}
			if err != nil {
				p.err = reason(err)
				return
			}
			if p.text = text; p.view == nil {
				p.view = p.s.NewCodeView()
			}
			p.view.SetSource(text)
		}
	})
}

func (p *draftsPane) View() ui.Element {
	s, c := p.s, p.s.colors
	list := s.drafts.found
	if len(list) == 0 {
		return s.Empty("There is no unsaved text from before.", "", "", nil)
	}
	w := s.PaneWidth()
	head := ui.Div().Col().Gap(4).PadXY(14, 12).BorderBottom(1, c.Line).Children(
		s.text("The program ended before this text was saved.", c.Text),
		ui.Wrapped("Your files are as they were. The copies are kept until you restore or discard them.", c.Muted, w-28).SizePx(fontPx))
	rows, still := ui.Div().Col(), false
	for _, x := range list {
		still = still || x == p.of
		rows.Children(p.row(x))
	}
	if !still {
		p.of = nil
	}
	col := ui.Div().Col().Grow().CrossFill().Shrink().Children(head)
	if p.of == nil {
		return col.Children(ui.Scroll(&p.scroll).Grow().BarColor(barColor).Children(rows))
	}
	col.Children(ui.Scroll(&p.scroll).H(min(float32(len(list))*draftRow, 3*draftRow, s.PaneHeight()/2)).BarColor(barColor).Children(rows))
	bar := ui.Div().Row().CrossFill().H(32).PadXY(14, 0).Gap(8).ItemsCenter().BorderBottom(1, c.Line)
	bar.Children(s.text("What restoring changes in "+filepath.Base(p.of.Path), c.Text))
	if p.text != nil {
		bar.Children(s.text(fmt.Sprintf("+%d", p.text.Added), c.Green), s.text(fmt.Sprintf("-%d", p.text.Removed), c.Red))
	}
	col.Children(bar.Children(ui.Div().Grow(), s.button("close", "Close the comparison", 24, c.Icon, func() { p.of = nil; s.Redraw() })))
	switch {
	case p.err != "":
		return col.Children(s.Empty("The file could not be read.", p.err, "", nil))
	case p.text == nil:
		return col.Children(s.Empty("Reading the file...", "", "", nil))
	case p.text.Rows() == 0:
		return col.Children(s.Empty("There are no changed lines.", p.text.Note, "", nil))
	}
	p.view.SetStyle(s.CodeStyle())
	return col.Children(p.view.View())
}

const draftRow = 52

func (p *draftsPane) row(x *foundText) ui.Element {
	s, c := p.s, p.s.colors
	name, where := "A text", ""
	if x.Path != "" {
		name, where = filepath.Base(x.Path), s.relative(filepath.Dir(x.Path))
		if where == "" && s.relative(x.Path) == "" {
			where = filepath.Dir(x.Path)
		} else if where == "." {
			where = ""
		}
	}
	about := s.text("", c.Muted)
	switch {
	case x.Err != nil:
		about = s.text("The copy is damaged and can't be used.", c.Red)
		if !errors.Is(x.Err, drafts.ErrDamaged) {
			about = s.text("The copy can't be read. "+reason(x.Err), c.Red)
		}
	default:
		about = s.text("Written "+ago(x.Time, time.Now())+", "+sizeText(int64(len(x.Text))), c.Muted)
	}
	first := ui.Div().Row().Gap(8).ItemsCenter().Children(s.text(name, c.Text), s.text(where, c.Faint).Grow().Truncate())
	second := ui.Div().Row().Gap(8).ItemsCenter().Children(about)
	if x.disk != "" {
		second.Children(s.text(x.disk, c.Yellow))
	}
	row := ui.Div().Row().CrossFill().H(draftRow).PadXY(14, 0).Gap(8).ItemsCenter().BorderBottom(1, c.Line).Children(
		Icon("file", 16, c.Icon), ui.Div().Col().Gap(4).Grow().Shrink().Children(first, second))
	if x == p.of {
		row.Bg(c.Row)
	}
	if x.Err == nil {
		row.Children(s.outlineButton("", "Restore", func() { s.restoreDraft(x) }), s.outlineButton("", "Compare", func() { p.compare(x) }))
	}
	return row.Children(s.outlineButton("", "Discard", func() {
		s.AskCareful("Discard "+name+"?", "The unsaved text is deleted. The file stays as it is.", "Discard", func() { s.forget(x) })
	}))
}
