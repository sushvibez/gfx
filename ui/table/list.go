package table

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// Kinds are what a program sees in tables beside their cells, such as lists of
// parts. What a file is follows from, in this order: what the user has chosen
// for it, its name, and its columns.
type Kinds struct {
	List []Kind // of several that fit by their columns, the first counts
	// Choice is what the user has chosen for a file, or for a sheet of a
	// workbook, whose name is "" for other files: a Kind's ID, Plain, or ""
	// for nothing. SetChoice keeps it. Without them it is kept while the file
	// is open.
	Choice    func(path, sheet string) string
	SetChoice func(path, sheet, id string)
}

// Plain is the choice of a table that is nothing more.
const Plain = "table"

// Kind is one of them. The user can go back to the plain table with a button
// in the toolbar.
type Kind struct {
	ID   string // for Kinds.Choice; it must stay the same
	Name string // on the button: "Parts list"
	Tip  string // the button's
	// Ends are the ends of the names of files that are of this kind:
	// ".parts.csv". With other columns than it needs such a file is a plain
	// table, and says why; of a workbook only the first sheet does. Kinds may
	// share an end: the first that fits counts.
	Ends []string
	// Lacks says in a sentence what is missing in a table with these titles,
	// which are nil if it has none, and "" if nothing is.
	Lacks func(titles []string) string
	// Sure says whether the titles alone make a table one, for files that
	// neither the user nor their name says anything of. If not, the button
	// only offers it. nil: whenever nothing is missing.
	Sure func(titles []string) bool
	// New makes what reads a file, for as long as the user wants it.
	New func(t *Table) List
}

// List is a table as a Kind sees it. Everything in it is called on the UI's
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

// Body is a List that shows itself in the place of the rows, such as a chart.
// The toolbar with the filter and the Kind's button stay.
type Body interface {
	List
	Body() ui.Element
	// Frame gets the window's pointer, HandleKey the keys that nothing else
	// took.
	Frame(dt float32, mouse []app.MouseEvent)
	HandleKey(ev app.KeyEvent) bool
	// Selection is what is chosen, for a note.
	Selection() string
}

// body is the list, if it shows itself.
func (v *view) body() Body {
	b, _ := v.list.(Body)
	return b
}

// Table is a file on show, for a List. Its rows are those of Data.
type Table struct{ v *view }

func (t *Table) Shell() *workbench.Workbench { return t.v.s }

// PaneID is the pane it shows in, for Workbench.ShowBeside.
func (t *Table) PaneID() string { return t.v.ctx.ID }

func (t *Table) Path() string { return t.v.path }

// Sheet is the name of the workbook's sheet, "" for other files.
func (t *Table) Sheet() string { return t.v.sheet }

// Follow opens where a cell leads, if it does, in the browser or in the
// workbook. It is for a click of the user only.
func (t *Table) Follow(row, col int) {
	if t.v.data != nil {
		if l, ok := t.v.data.Link(row, col); ok {
			t.v.follow(l)
		}
	}
}

// Data is the file as it is now, nil once it is closed. It never changes: a
// file that did has another one. So any goroutine may read it.
func (t *Table) Data() *Data { return t.v.data }

// First is the first row below the titles.
func (t *Table) First() int { return t.v.first() }

func (t *Table) Titles() []string { return t.v.titles() }

// Goto chooses a row and brings it into view. If the filter hides it, that
// ends.
func (t *Table) Goto(row int) { t.v.goTo(row, -1) }

// ShowTable goes back to the plain table, as the Kind's button does, with a
// row chosen.
func (t *Table) ShowTable(row int) {
	t.v.show(Plain)
	t.v.goTo(row, -1)
}

// Row is the row that is chosen in the table, -1 for none.
func (t *Table) Row() int {
	if v := t.v; v.on && v.to.row < len(v.order) {
		return int(v.order[v.to.row])
	}
	return -1
}

// Filtered are the rows that the user's filter leaves; on is false while there
// is no filter. The slice is another one when they change.
func (t *Table) Filtered() (rows []int32, on bool) {
	v := t.v
	if v.find == "" && v.only == nil && v.filters == nil || v.done.data != v.data {
		return nil, false
	}
	return v.order, true
}

// only is a filter that a list has set.
type only struct {
	label string
	keep  func(row int) bool
}

// Only has the table show some rows. The label says which, on a button that
// ends it; "" shows all again. keep runs on another goroutine. When the file
// changes, all rows show again.
func (t *Table) Only(label string, keep func(row int) bool) {
	v := t.v
	v.only = nil
	if label != "" {
		v.only = &only{label, keep}
	}
	v.sort()
}

// Shown is the label of what Only shows, "" when that is not set, also because
// the user has ended it.
func (t *Table) Shown() string {
	if t.v.only == nil {
		return ""
	}
	return t.v.only.label
}

// goTo chooses a cell, or with -1 the whole row.
func (v *view) goTo(row, col int) {
	if v.data == nil || row < v.first() || row >= v.data.Rows() {
		return
	}
	i := slices.Index(v.order, int32(row))
	if i < 0 {
		v.want, v.wantCol = row+1, col
		v.q.SetText("")
		v.find, v.only, v.filters = "", nil, nil
		v.sort()
		return
	}
	v.want = 0
	v.on = true
	if col < 0 {
		v.from, v.to = cell{i, 0}, cell{i, v.data.Cols - 1}
		v.revealRow()
	} else {
		v.to = cell{i, min(col, v.data.Cols-1)}
		v.from = v.to
		if v.hidden[v.to.col] { // it is asked for
			v.unhide(v.to.col)
		}
		v.reveal()
	}
	v.s.Redraw()
}

// titles are the columns' names, nil in a table without.
func (v *view) titles() []string {
	if v.data == nil || v.head < 0 {
		return nil
	}
	out := make([]string, v.data.Width(v.head))
	for c := range out {
		out[c] = strings.TrimSpace(v.data.Cell(v.head, c))
	}
	return out
}

// kindOf is what a file is, nil for a plain table, those that it could be, and
// what is missing if it is none though the user or its name says so.
func (v *view) kindOf(titles []string) (kind *Kind, fits []*Kind, lacks string) {
	name := strings.ToLower(filepath.Base(v.path))
	var said, named *Kind // named: of those with the file's name the first that is sure, else the first that fits, else the first
	best := 0
	for i := range v.kinds.List {
		k := &v.kinds.List[i]
		ok := k.Lacks(titles) == ""
		if ok {
			fits = append(fits, k)
		}
		if k.ID == v.choice {
			said = k
		}
		if slices.ContainsFunc(k.Ends, func(end string) bool { return strings.HasSuffix(name, end) }) {
			good := 1
			if ok {
				good = 2
			}
			if ok && (k.Sure == nil || k.Sure(titles)) {
				good = 3
			}
			if good > best {
				named, best = k, good
			}
		}
	}
	if said == nil {
		said = named
	}
	switch {
	case v.choice == Plain:
	case said != nil && slices.Contains(fits, said):
		kind = said
	case said != nil:
		return nil, fits, said.Lacks(titles)
	default:
		for _, k := range fits {
			if k.Sure == nil || k.Sure(titles) {
				return k, fits, ""
			}
		}
	}
	return kind, fits, ""
}

// reread has the lists look at the table after a change of it.
func (v *view) reread() {
	was := v.kind
	defer func() {
		if v.body() != nil {
			v.closePick()
		}
	}()
	v.kind, v.fits, v.lacks = v.kindOf(v.titles())
	if v.other && v.choice == "" { // the file's name is about its first sheet
		v.lacks = ""
	}
	if v.kind != was {
		v.closeList()
	}
	if v.kind == nil {
		return
	}
	if v.list == nil {
		v.list = v.kind.New(&Table{v})
	}
	v.list.Read()
}

func (v *view) closeList() {
	if v.list != nil {
		v.list.Close()
		v.list = nil
		if v.only != nil {
			v.only = nil
			v.sort()
		}
	}
}

// show has the user's choice of what the file is.
func (v *view) show(id string) {
	v.choice = id
	if v.kinds.SetChoice != nil {
		v.kinds.SetChoice(v.path, v.sheet, id)
	}
	v.reread()
	v.s.Redraw()
}

// kindButton is for going between the plain table and what else it can be;
// nil when it is nothing else.
func (v *view) kindButton() (b ui.Element, width float32) {
	if len(v.fits) == 0 {
		return nil, 0
	}
	k := v.fits[0]
	if v.kind != nil {
		k = v.kind
	}
	run := func() {
		if v.kind != nil {
			v.show(Plain)
		} else {
			v.show(k.ID)
		}
	}
	if len(v.fits) > 1 {
		run = func() {
			items := []workbench.MenuItem{{Label: "Table", Checked: v.kind == nil, Run: func() { v.show(Plain) }}}
			for _, k := range v.fits {
				items = append(items, workbench.MenuItem{Label: k.Name, Checked: v.kind == k, Run: func() { v.show(k.ID) }})
			}
			v.s.OpenMenu(v.mx, v.my, items)
		}
	}
	return v.button(k.Name, v.kind != nil, k.Tip, run), v.s.TextWidth(k.Name) + 26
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
