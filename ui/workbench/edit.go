package workbench

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	corefiles "github.com/sushvibez/gfx/core/files"
	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/codeview"
)

// A text file in a tab of FileTool can be edited: its pane holds a
// codeview.Doc and is a Keeper of its own. What is too large, may not be
// written or is no text stays as it is, and the pane says why.

// lockedFor says why a file can't be edited, "" if it can.
func lockedFor(path string, st fs.FileInfo) string {
	if st.Mode()&0o200 == 0 {
		return "Read only: the file is marked as that."
	}
	if err := corefiles.Rewritable(st); err != nil {
		return "Read only: " + err.Error() + "."
	}
	// Opening it changes nothing. Another program that has it open just now
	// is no reason: saving will tell.
	h, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err == nil {
		h.Close()
	} else if errors.Is(err, fs.ErrPermission) {
		return "Read only: you have no right to change it."
	}
	return ""
}

func endsOf(d *codeview.Doc) string {
	switch lf, crlf := d.Buffer().Text().Breaks(); {
	case crlf == 0:
		return "LF"
	case lf == 0:
		return "CRLF"
	}
	return "LF and CRLF"
}

func (f *filePane) editable() bool { return f.doc != nil && f.locked == "" }

// use shows a document in place of what the pane had.
func (f *filePane) use(l loaded) {
	f.doc, f.data = l.doc, nil
	f.locked, f.ends, f.trouble = l.locked, l.ends, ""
	f.pageE, f.pageOf = "", ^uint64(0) // the page is of another document
	if f.text == nil {
		f.text = f.s.NewCodeView()
	}
	f.text.SetSource(l.doc)
	l.doc.Buffer().Watch(func([]textbuf.Edit) {
		if f.doc == l.doc {
			f.typed()
		}
	})
}

// check looks at a file whose document is open.
func (f *filePane) check() {
	if f.reading {
		f.again = true
		return
	}
	f.reading = true
	path, old, look := f.path, f.info, f.doc.StartCheck()
	f.s.background(func() func() {
		began := time.Now()
		var l loaded
		var found func() (codeview.Disk, error)
		other := false // it is nothing that a document can take
		st, err := os.Stat(path)
		if err != nil {
			l.err = err
		} else if l.info = infoOf(st); l.info == old {
			l.same = true
		} else {
			l.locked = lockedFor(path, st)
			head, err := headOf(path)
			l.err, other = err, st.Size() > maxText || notText(head)
			if err == nil {
				found = look()
			}
		}
		took := time.Since(began)
		return func() {
			f.pace.rest(4 * took)
			if f.elsewhere(path) {
				return
			}
			f.checked(l, other, found)
		}
	})
}

func (f *filePane) checked(l loaded, other bool, found func() (codeview.Disk, error)) {
	f.reading = false
	switch {
	case f.settling(l):
	case errors.Is(l.err, fs.ErrNotExist):
		f.isGone()
	case l.err != nil:
		f.trouble = reason(l.err)
	case l.same:
		f.gone, f.trouble = false, ""
	case other && !f.doc.Dirty():
		f.drop()
		f.load()
	default:
		disk, err := found()
		if err != nil {
			f.trouble = reason(err)
			break
		}
		f.trouble = ""
		if disk == codeview.DiskGone {
			f.isGone()
			break
		}
		f.gone, f.info, f.locked = false, l.info, l.locked
		if disk == codeview.DiskReloaded {
			f.ends = endsOf(f.doc)
		}
	}
	if f.again {
		f.again = false
		f.load()
	}
	f.wasRead()
	f.s.Redraw()
}

func (f *filePane) isGone() {
	f.gone = true // the text stays for as long as the tab does
	f.s.checkGone()
}

// drop forgets the document; load reads the file anew.
func (f *filePane) drop() {
	f.doc, f.read, f.gone, f.pageE = nil, false, false, ""
}

func headOf(path string) ([]byte, error) {
	h, err := corefiles.Open(path)
	if err != nil {
		return nil, err
	}
	defer h.Close()
	head := make([]byte, 8192)
	n, err := io.ReadFull(h, head)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		err = nil
	}
	return head[:n], err
}

// contents is what the pane's viewer shows: the text as it is here, saved
// or not.
func (f *filePane) contents() []byte {
	if f.doc == nil {
		return f.data
	}
	if f.viewer != nil && f.viewer.Raw {
		// A letter that the encoding does not have is asked about when saving.
		if b, err := f.doc.Format().Encode(f.doc.Buffer().Text()); err == nil {
			return b
		}
	}
	return []byte(f.doc.String())
}

// cut says how much of a file its viewer has got if that is not all, "" if
// it is.
func (f *filePane) cut() string {
	if f.doc != nil || f.viewer == nil || f.viewer.Own || f.info.size <= maxText {
		return ""
	}
	return fmt.Sprintf("This file has %s, and only the first %s are read: its end is missing here.", sizeText(f.info.size), sizeText(maxText))
}

// ---- saving -----------------------------------------------------------------

// toSave reports whether Ctrl+S has something to do.
func (f *filePane) toSave() bool { return f.editable() && (f.doc.Dirty() || f.gone) }

// save writes the file on another goroutine.
func (f *filePane) save() {
	if f.doc.Changed() {
		f.s.Say("First choose which text of " + f.Title() + " to keep.")
		return
	}
	write := f.doc.StartSave()
	f.s.background(func() func() {
		done := write()
		return func() {
			err := done()
			f.wrote(err)
			var letter *textbuf.LetterError
			switch {
			case errors.As(err, &letter):
				f.s.Ask("Save "+f.Title()+" as UTF-8?", fmt.Sprintf("Its encoding, %v, does not have the letter %q in line %d.",
					letter.Encoding, letter.Letter, f.doc.Buffer().Text().LineOf(letter.At)+1), "Save as UTF-8", func() {
					f.doc.SetFormat(textbuf.Format{})
					f.save()
				})
			case err != nil:
				f.s.Say("Not saved: " + f.failed(err).Error())
			}
			f.s.Redraw()
		}
	})
}

// wrote follows a try to save.
func (f *filePane) wrote(err error) {
	if err == nil {
		f.gone, f.trouble, f.ends = false, "", endsOf(f.doc)
		f.keepDraft() // it goes, or what was typed meanwhile is in it

		if f.s.watch.w == nil && !f.s.hidden { // no notice will come
			n := news{paths: map[string]bool{pathKey(f.path): true}}
			f.s.gitSoon(n, false)
			f.s.innerSoon(n)
		}
	}
	if errors.Is(err, textbuf.ErrChanged) {
		f.info = fileInfo{} // size and time may be as they were
	}
	if err == nil || errors.Is(err, textbuf.ErrChanged) {
		f.load() // what is there now; if it isn't ours, it asks
	}
}

// failed is an error of saving with the file's name.
func (f *filePane) failed(err error) error {
	if errors.Is(err, textbuf.ErrChanged) {
		return fmt.Errorf("%s was changed by another program.", f.Title())
	}
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%s may not be written, or another program keeps it to itself.", f.Title())
	}
	return fmt.Errorf("%s: %s", f.Title(), reason(err))
}

// Unsaved, Save and Discard make the pane a Keeper.
func (f *filePane) Unsaved() string {
	if f.doc == nil || !f.doc.Dirty() {
		return ""
	}
	return f.Title() + " has changes that are not saved."
}

func (f *filePane) Save() error {
	if f.doc == nil {
		return nil
	}
	err := f.doc.Save()
	f.wrote(err)
	if err != nil {
		return f.failed(err)
	}
	return nil
}

func (f *filePane) Discard() {
	f.dropDraft()
	f.drop()
	f.load()
}

// ownKeepers are the panes that keep unsaved work themselves (id "": all).
func (s *Workbench) ownKeepers(id string) (out []Keeper) {
	for _, pid := range slices.Sorted(maps.Keys(s.panes)) {
		if id != "" && id != pid || s.panes[pid].pane == nil {
			continue
		}
		if k, ok := s.panes[pid].pane.(Keeper); ok {
			out = append(out, k)
		}
	}
	return out
}

// unsaved reports whether a tab gets the mark for unsaved work.
func (s *Workbench) unsaved(id string) bool {
	if h := s.panes[id]; h != nil && h.pane != nil {
		if k, ok := h.pane.(Keeper); ok && k.Unsaved() != "" {
			return true
		}
	}
	tool, arg := kindOf(id)
	if arg != "" {
		return false // which of the tool's documents it is, only their panes know
	}
	switch k := s.tools[tool].Keeper.(type) {
	case nil:
		return false
	case Marker:
		return k.HasUnsaved()
	default:
		return k.Unsaved() != ""
	}
}

// ---- what the pane says -------------------------------------------------------

// notes puts what there is to know or to decide above the text or the page.
func (f *filePane) notes(col *ui.DivEl) {
	s, c := f.s, f.s.colors
	line := func(icon string, color ui.RGBA, text string) *ui.DivEl {
		row := ui.Div().Row().CrossFill().H(28).PadXY(10, 0).Gap(6).ItemsCenter().BorderBottom(1, c.Line).
			Children(Icon(icon, 16, color), s.text(text, c.Muted).Grow().Truncate())
		col.Children(row)
		return row
	}
	if f.doc != nil && f.doc.Changed() {
		decide := func(run func()) func() {
			return func() { run(); f.ends = endsOf(f.doc); f.keepDraft(); s.Redraw() }
		}
		line("warning", c.Yellow, "Another program has changed this file, and so have you.").H(40).Gap(8).Children(
			s.outlineButton("", "Take theirs", decide(f.doc.Reload)), s.outlineButton("", "Keep mine", decide(f.doc.Keep)))
	}
	switch {
	case f.gone && f.editable():
		line("info", c.Muted, "This file is not there any more. Saving makes it again.")
	case f.gone:
		line("info", c.Muted, "This file is not there any more. This is what was in it.")
	case f.trouble != "":
		line("warning", c.Yellow, "It can't be read just now. "+f.trouble)
	}
	if f.locked != "" && f.textShows() {
		line("info", c.Muted, f.locked)
	}
	if f.tooLong() && f.doc.Dirty() {
		line("info", c.Muted, "This text is long. The "+f.viewer.Name+" follows when you save.")
	}
	if f.draft.none != "" {
		line("warning", c.Yellow, f.draft.none)
	}
	if x := f.cut(); x != "" && f.pageShows() {
		line("warning", c.Yellow, x)
	}
	if f.textShows() && f.doc != nil {
		f.changeNotes(line)
	}
}

// Status is the file, and where the cursor is in it.
func (f *filePane) Status() string {
	out := []string{f.Place()}
	switch {
	case !f.read || f.err != "":
	case !f.textShows() || f.text == nil:
		out = append(out, sizeText(f.info.size))
	case f.doc != nil:
		line, column := f.text.Caret()
		out = append(out, fmt.Sprintf("Line %d, column %d", line, column), f.doc.Format().Encoding.String(), f.ends)
		if x := f.changeStatus(); x != "" {
			out = append(out, x)
		}
	default:
		if t, ok := f.text.Source().(*codeview.Text); ok {
			out = append(out, sizeText(f.info.size), t.Encoding, count(t.Lines(), "line"))
		}
	}
	return strings.Join(out, "   ")
}

// ---- a place in a file ----------------------------------------------------------

// OpenAt shows a place in a file: a line, and a letter in it (0: only the
// line), both from 1.
func (s *Workbench) OpenAt(path string, line, column int) {
	s.opened(path)
	if f := s.openDocument(path); f != nil {
		f.line, f.column = line, column
		f.showText()
	}
}

func (f *filePane) goLine() {
	if f.line <= 0 || f.text == nil || !f.read || f.binary {
		return
	}
	if f.doc != nil && f.column > 0 {
		t := f.doc.Buffer().Text()
		i := min(f.line, t.Lines()) - 1
		at := t.LineStart(i)
		k := 1
		for off := range t.Line(i) + "\n" { // the last one is the line's end
			if k == f.column {
				at += off
				break
			}
			k++
		}
		if k < f.column {
			at = t.LineEnd(i)
		}
		f.text.Select(at, at)
	} else {
		f.text.GoTo(f.line)
	}
	f.line, f.column = 0, 0
}

// relative is a path from the project's folder with "/", "" for one outside.
func (s *Workbench) relative(path string) string {
	if rel, err := filepath.Rel(s.project, path); s.project != "" && err == nil && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel)
	}
	return ""
}
