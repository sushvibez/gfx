package table

import (
	"slices"
	"strings"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// Reader sees more in some tables than cells: that they are lists of a kind
// that the program knows. The user can go back to the plain table with a
// button in the toolbar.
type Reader struct {
	Name string // of the kind, on the button: "Parts list"
	Tip  string // the button's
	// Fits says by the columns' titles whether a table is such a list.
	Fits func(titles []string) bool
	// New makes what reads a file, for as long as the user wants it.
	New func(t *Table) List
	// Off says that the user wants the plain table of a file, and SetOff
	// keeps it. Without them it is kept while the file is open.
	Off    func(path string) bool
	SetOff func(path string, off bool)
}

// List is a table as a Reader sees it. Everything in it is called on the UI's
// goroutine; what takes longer belongs in Workbench.Background.
type List interface {
	// Read is called when the cells or the titles are other ones, first
	// before anything else.
	Read()
	// Head is shown above the rows; it may be nil.
	Head() ui.Element
	// Note says what is wrong with a row, "" for nothing. Such a row is
	// marked, and the text shows when it is chosen. It is called for each row
	// that is drawn.
	Note(row int) string
	// Chosen hears which row the user has chosen, by a click or with the keys.
	Chosen(row int, clicked bool)
	Close()
}

// Table is a file on show, for a List. Its rows are those of Data.
type Table struct{ v *view }

func (t *Table) Shell() *workbench.Workbench { return t.v.s }

// PaneID is the pane it shows in, for Workbench.ShowBeside.
func (t *Table) PaneID() string { return t.v.ctx.ID }

func (t *Table) Path() string { return t.v.path }

// Data is the file as it is now, nil once it is closed. It never changes: a
// file that did has another one. So any goroutine may read it.
func (t *Table) Data() *Data { return t.v.data }

// First is the first row below the titles.
func (t *Table) First() int { return t.v.first() }

func (t *Table) Titles() []string { return t.v.titles() }

// Goto chooses a row and brings it into view. If the filter hides it, that
// ends.
func (t *Table) Goto(row int) {
	v := t.v
	if v.data == nil || row < v.first() || row >= v.data.Rows() {
		return
	}
	i := slices.Index(v.order, int32(row))
	if i < 0 {
		v.want = row + 1
		v.q.SetText("")
		v.find = ""
		v.sort()
		return
	}
	v.want = 0
	v.on, v.from, v.to = true, cell{i, 0}, cell{i, v.data.Cols - 1}
	v.revealRow()
	v.s.Redraw()
}

// titles are the columns' names, nil in a table without.
func (v *view) titles() []string {
	if v.data == nil || !v.titled {
		return nil
	}
	out := make([]string, v.data.Width(0))
	for c := range out {
		out[c] = strings.TrimSpace(v.data.Cell(0, c))
	}
	return out
}

// reread has the lists look at the table after a change of it.
func (v *view) reread() {
	was := v.reader
	v.reader = nil
	if t := v.titles(); t != nil {
		for i := range v.readers {
			if r := &v.readers[i]; r.Fits(t) {
				v.reader = r
				break
			}
		}
	}
	if v.reader != was {
		v.closeList()
		v.plain = v.reader != nil && v.reader.Off != nil && v.reader.Off(v.path)
	}
	switch {
	case v.reader == nil || v.plain:
		v.closeList()
		return
	case v.list == nil:
		v.list = v.reader.New(&Table{v})
	}
	v.list.Read()
}

func (v *view) closeList() {
	if v.list != nil {
		v.list.Close()
		v.list = nil
	}
}

func (v *view) switchList() {
	v.plain = !v.plain
	if v.reader.SetOff != nil {
		v.reader.SetOff(v.path, v.plain)
	}
	v.reread()
	v.s.Redraw()
}

// note is what the list says of a row.
func (v *view) note(row int) string {
	if v.list == nil {
		return ""
	}
	return v.list.Note(row)
}

// tell has the list hear of the row that the user has chosen.
func (v *view) tell(clicked bool) {
	if v.list != nil && v.on && v.to.row < len(v.order) {
		v.list.Chosen(int(v.order[v.to.row]), clicked)
	}
}
