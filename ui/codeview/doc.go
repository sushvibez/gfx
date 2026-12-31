package codeview

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/sushvibez/gfx/core/files"
	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/ui/syntax"
)

// Doc is a Source that can be edited: a text with its history, its colours
// and the file it is from. Several Views may show one. It belongs to the UI
// goroutine, apart from what says otherwise.
type Doc struct {
	rows
	buf  *textbuf.Buffer
	lang *syntax.Lang

	// What each row begins in; nil for no colours. An edit leaves the ones
	// after it as they were: from row stale on they are to be worked out
	// again, at least up to row sure, and from there until one comes out as
	// it was. stale is -1 when all are right.
	states      []syntax.State
	stale, sure int
	spans       []syntax.Span

	indent string // one step of it: a tab or some spaces
	views  []*View

	format, saved textbuf.Format
	file          *textbuf.File // nil without one; a new one with each change
	theirs        *theirs       // on disk, while it is not decided about

	asked int        // counts StartSave
	disk  sync.Mutex // held while the file is read or written
	gen   int        // counts the writes, under disk
	wrote int        // which of asked was written last, under disk
}

type theirs struct {
	file *textbuf.File
	text string
}

// NewDoc is a document of a text that is in no file yet, or whose file is
// the caller's business. The name decides the colours.
func NewDoc(name, text string) *Doc {
	d := &Doc{buf: textbuf.New(text), lang: syntax.For(name, []byte(text[:min(len(text), 200)])), stale: -1}
	d.rows = rowsOf(d.buf.Text())
	d.states = states(d.lang, d.rows)
	d.indent = indentOf(d.rows, filepath.Base(name))
	d.buf.Watch(d.edited)
	return d
}

// OpenDoc reads a file of at most limit bytes (0: any), which takes a while:
// do it on a goroutine. A larger one gives textbuf.ErrTooLarge.
func OpenDoc(path string, limit int64) (*Doc, error) {
	f, s, err := textbuf.Read(path, limit)
	if err != nil {
		return nil, err
	}
	d := NewDoc(path, s)
	d.file, d.format, d.saved = f, f.Format, f.Format
	return d, nil
}

// SetPath makes a document of a file that Save is still to make.
func (d *Doc) SetPath(path string) { d.setFile(textbuf.NewFile(path)) }

// HoldFile keeps the document from its file, so that the caller can move that:
// Save and Check, on whatever goroutine, wait until release is called. It
// gets the file's path by then; the same one if it stayed. The text with its
// history and what is unsaved in it stay as they are, only the colours follow
// the new name. ok is false while the file is being read or written.
//
// Both are for the UI goroutine, with nothing slow between them.
func (d *Doc) HoldFile() (release func(path string), ok bool) {
	if !d.disk.TryLock() {
		return nil, false
	}
	return func(path string) {
		if d.file != nil && d.file.Path != path {
			f := *d.file
			f.Path = path
			d.file = &f
			d.gen++ // what a Check has found was at the old place
			if d.theirs != nil {
				f := *d.theirs.file
				f.Path = path
				d.theirs = &theirs{&f, d.theirs.text}
			}
		}
		d.disk.Unlock()
		text := d.buf.Text()
		if lang := syntax.For(path, []byte(text.Slice(0, min(text.Len(), 200)))); lang != d.lang {
			d.lang, d.stale = lang, -1
			d.states = states(lang, d.rows)
		}
	}, true
}

// Buffer is the text with its history, for edits by the program. Views
// follow them.
func (d *Doc) Buffer() *textbuf.Buffer { return d.buf }

// Lang is its language, nil for none.
func (d *Doc) Lang() *syntax.Lang { return d.lang }

// Indent is one step of indentation, as found in the text.
func (d *Doc) Indent() string { return d.indent }

// SetIndent is a tab or a number of spaces.
func (d *Doc) SetIndent(s string) {
	if s != "" {
		d.indent = s
	}
}

// Format says how the file is written.
func (d *Doc) Format() textbuf.Format { return d.format }

// SetFormat is how to write it from the next Save on: UTF-8 where a letter
// is missing in its encoding (*textbuf.LetterError).
func (d *Doc) SetFormat(f textbuf.Format) { d.format = f }

// Dirty reports whether there is something to save.
func (d *Doc) Dirty() bool { return d.format != d.saved || d.buf.Dirty() }

// Snapshot is the text as it is now, without colours, for any goroutine.
func (d *Doc) Snapshot() Source { return snapshot{d.rows} }

// ---- the file -------------------------------------------------------------

// Save writes the file. textbuf.ErrChanged says that another program has
// changed it: nothing is written then, and Check tells more.
func (d *Doc) Save() error { return d.StartSave()()() }

// StartSave is Save in three parts, so that the disk is waited for on another
// goroutine: it takes the text as it is now, what it returns writes it, on
// any goroutine, and what that returns is called on the UI goroutine again.
// Typing may go on meanwhile.
func (d *Doc) StartSave() (write func() (done func() error)) {
	d.buf.Seal() // so that Undo stops at what was saved
	text, format := d.buf.Text(), d.format
	d.asked++
	turn := d.asked
	return func() func() error {
		d.disk.Lock()
		defer d.disk.Unlock()
		if d.file == nil {
			return func() error { return errors.New("it has no file yet") }
		}
		if turn < d.wrote { // a newer text is there already
			return func() error { return nil }
		}
		f := *d.file
		f.Format = format
		err := f.Write(text)
		if err == nil {
			d.gen++
			d.wrote = turn
			d.file = &f
		} else if errors.Is(err, textbuf.ErrChanged) { // Check has to look at the contents
			f.Format = d.file.Format
			d.file = &f
		}
		return func() error {
			if err == nil {
				d.buf.SetSaved(text)
				d.saved, d.theirs = format, nil
			}
			return err
		}
	}
}

// Disk is what Check found.
type Disk uint8

const (
	DiskSame     Disk = iota
	DiskReloaded      // it was changed, and the text is now what is there
	DiskChanged       // it was changed and so was the text: Keep or Reload
	DiskGone          // there is no file any more; Save makes it again
)

// Check looks whether another program has changed the file. If nothing here
// is unsaved the new text is taken over, and cursors and scrolling stay where
// they are in it; Undo goes back to the old one. Otherwise nothing happens
// and DiskChanged asks for a decision, until which Save refuses.
func (d *Doc) Check() (Disk, error) { return d.StartCheck()()() }

// StartCheck is Check in parts, as StartSave.
func (d *Doc) StartCheck() (look func() (done func() (Disk, error))) {
	return func() func() (Disk, error) {
		d.disk.Lock()
		defer d.disk.Unlock()
		if d.file == nil {
			return func() (Disk, error) { return DiskSame, nil }
		}
		f, gen := *d.file, d.gen
		s, changed, err := f.Again(0)
		return func() (Disk, error) {
			d.disk.Lock()
			old := gen != d.gen
			d.disk.Unlock()
			switch {
			case errors.Is(err, fs.ErrNotExist):
				return DiskGone, nil
			case err != nil:
				return DiskSame, err
			case old: // it was written here since
				return DiskSame, nil
			case !changed:
				d.theirs = nil // back to what it was, perhaps
				return DiskSame, nil
			}
			d.theirs = &theirs{&f, s}
			if d.Dirty() && d.buf.Text().String() != s {
				return DiskChanged, nil
			}
			d.Reload()
			return DiskReloaded, nil
		}
	}
}

// Changed reports whether DiskChanged is still to be decided about.
func (d *Doc) Changed() bool { return d.theirs != nil }

// Reload takes the text over that Check found on disk. Undo brings back what
// was here. A selection stays only where its text is still the same: typing
// would replace something that nobody has selected.
func (d *Doc) Reload() {
	if t := d.theirs; t != nil {
		selected := make([]string, len(d.views))
		for i, v := range d.views {
			selected[i] = v.Selected()
		}
		d.setFile(t.file)
		d.format, d.saved, d.theirs = t.file.Format, t.file.Format, nil
		d.buf.Reset(t.text, nil)
		for i, v := range d.views {
			if v.Selected() != selected[i] {
				v.anchor = v.caret
			}
		}
	}
}

// Keep lets the next Save write over what Check found on disk, though not
// over what comes after that.
func (d *Doc) Keep() {
	if t := d.theirs; t != nil {
		d.setFile(t.file)
		d.buf.SetSaved(textbuf.Of(t.text))
		d.saved, d.theirs = t.file.Format, nil
	}
}

// Base is the checksum of the file that the text began with, or that it was
// last saved to; ok is false if there was none. It waits for the disk: for any
// goroutine but the UI's.
func (d *Doc) Base() (sum files.Sum, ok bool) {
	d.disk.Lock()
	defer d.disk.Unlock()
	if d.file == nil {
		return sum, false
	}
	return d.file.Seen()
}

// Recover puts a text in place of the one that was just read, as unsaved
// work; Undo goes back. sum and ok are what Base said of that text. If the
// file is another one by now, Changed asks what to do, as when it changes
// under the user's hands.
func (d *Doc) Recover(text string, sum files.Sum, ok bool) {
	if f := d.file; f != nil {
		if now, is := f.Seen(); is && (!ok || now != sum) {
			d.theirs = &theirs{f, d.buf.Text().String()}
			d.setFile(f.SeenAs(sum, ok))
		}
	}
	d.buf.Seal()
	d.buf.Replace(text, nil)
}

func (d *Doc) setFile(f *textbuf.File) {
	d.disk.Lock()
	d.file = f
	d.disk.Unlock()
}

// ---- edits ----------------------------------------------------------------

// edited brings rows, colours and views up to date after an edit.
func (d *Doc) edited(edits []textbuf.Edit) {
	old, t := d.rows, d.buf.Text()
	first, last := edits[0], edits[len(edits)-1]
	from := old.text.LineOf(first.From)
	was := old.text.LineOf(last.To) + 1
	now := was + t.Lines() - old.text.Lines()
	d.rows = old.with(t, from, was, now)

	if d.states != nil {
		a, b := old.rowOf(from), old.Rows() // the old rows a..b are now a..c
		if was < old.Lines() {
			b = old.rowOf(was)
		}
		c := b + d.Rows() - old.Rows()
		d.states = slices.Replace(d.states, a+1, b, make([]syntax.State, c-a-1)...)
		if d.stale < 0 {
			d.stale, d.sure = a, c
		} else {
			if d.sure >= b {
				d.sure += c - b
			}
			d.stale, d.sure = min(d.stale, a), max(d.sure, c)
		}
	}
	for _, v := range d.views {
		v.follow(old, edits)
	}
}

// colour works out what the rows before upto begin in, from the first change
// on, for as long as it takes to go through so many bytes. It reports whether
// it has come that far.
func (d *Doc) colour(upto, bytes int) bool {
	n := d.Rows()
	for d.stale >= 0 && d.stale < min(upto, n) {
		if bytes <= 0 {
			return false
		}
		s := d.row(d.stale)
		bytes -= len(s) + 32
		var st syntax.State
		d.spans, st = d.lang.Line(s, d.states[d.stale], d.spans[:0])
		if d.stale++; d.stale >= n {
			d.stale = -1
			break
		}
		if d.states[d.stale] == st && d.stale >= d.sure {
			d.stale = -1
			break
		}
		d.states[d.stale] = st
	}
	return true
}

// Row makes it a Source, with the methods of rows.
func (d *Doc) Row(i int) Row {
	r := d.plain(i)
	if d.states != nil {
		r.Spans, _ = d.lang.Line(r.Text, d.states[i], nil)
	}
	return r
}

// indentOf finds what a text is indented with. One that isn't at all has
// what is usual for its kind.
func indentOf(r rows, name string) string {
	tabs, spaces, before := 0, [9]int{}, 0
	for i := range min(r.Rows(), 2000) {
		s := r.row(i)
		in := len(s) - len(strings.TrimLeft(s, " "))
		switch {
		case s == "" || in == len(s):
			continue
		case s[in] == '\t':
			tabs++
			continue
		}
		if step := in - before; step > 1 && step < len(spaces) {
			spaces[step]++
		}
		before = in
	}
	best := 0
	for n, k := range spaces {
		if k > spaces[best] {
			best = n
		}
	}
	switch {
	case tabs > 0 && tabs >= spaces[best]:
		return "\t"
	case best > 0:
		return strings.Repeat(" ", best)
	}
	name = strings.ToLower(name)
	if ext := filepath.Ext(name); ext == ".go" || ext == ".mk" || strings.HasPrefix(name, "makefile") {
		return "\t"
	} else if slices.Contains([]string{".yaml", ".yml", ".json", ".js", ".ts", ".jsx", ".tsx", ".html", ".css", ".xml"}, ext) {
		return "  "
	}
	return "    "
}
