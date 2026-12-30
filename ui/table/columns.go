package table

import (
	"fmt"
	"maps"
	"slices"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// ---- sorting -----------------------------------------------------------------

// sorted is a column that rows are sorted by.
type sorted struct {
	by   int
	down bool
}

// sortings are the columns that count for the order, the first one first.
func (a asked) sortings() (out []sorted) {
	if a.by >= 0 {
		out = append(out, sorted{a.by, a.down})
		if a.then > 0 && a.then-1 != a.by {
			out = append(out, sorted{a.then - 1, a.thenDown})
		}
	}
	return out
}

func (v *view) sortBy(col int, down bool) {
	v.by, v.down = col, down
	v.then, v.thenDown = 0, false
	v.sort()
}

// sortThen sorts the rows that are equal in the first column by another one, -1
// for the file's order.
func (v *view) sortThen(col int, down bool) {
	v.then, v.thenDown = col+1, down
	v.sort()
}

// titlePressed is a click on a title: up, down, and the file's order again. With
// Shift it is for the rows that the column sorted by leaves equal.
func (v *view) titlePressed(c int, shift bool) {
	switch {
	case shift && v.by == c: // only the other way, the second column stays
		v.down = !v.down
		v.sort()
	case shift && v.by >= 0 && v.then != c+1:
		v.sortThen(c, false)
	case shift && v.by >= 0 && !v.thenDown:
		v.sortThen(c, true)
	case shift && v.by >= 0:
		v.sortThen(-1, false)
	case v.by != c:
		v.sortBy(c, false)
	case !v.down:
		v.sortBy(c, true)
	default:
		v.sortBy(-1, false)
	}
}

func (v *view) sortMenu(c int) []workbench.MenuItem {
	items := []workbench.MenuItem{{},
		{Label: "Smallest first", Checked: v.by == c && !v.down, Run: func() { v.sortBy(c, false) }},
		{Label: "Largest first", Checked: v.by == c && v.down, Run: func() { v.sortBy(c, true) }}}
	if v.by >= 0 && v.by != c {
		items = append(items,
			workbench.MenuItem{Label: "Then by this, smallest first", Keys: "Shift+Click", Checked: v.then == c+1 && !v.thenDown, Run: func() { v.sortThen(c, false) }},
			workbench.MenuItem{Label: "Then by this, largest first", Checked: v.then == c+1 && v.thenDown, Run: func() { v.sortThen(c, true) }})
	}
	return append(items, workbench.MenuItem{Label: "The file's order", Checked: v.by < 0, Run: func() { v.sortBy(-1, false) }})
}

// placed is what a title says of a column that the rows are sorted by: which way,
// and which of the two it is, 0 with one only.
func (v *view) placed(c int) (nth int, down, ok bool) {
	two := v.by >= 0 && v.then > 0
	switch {
	case v.by == c && two:
		return 1, v.down, true
	case v.by == c:
		return 0, v.down, true
	case two && v.then == c+1:
		return 2, v.thenDown, true
	}
	return 0, false, false
}

// ---- hidden columns ----------------------------------------------------------

// Hidden columns have no width. They still count: for the filter of the rows, and
// for a list or chart made from the file.

func (v *view) hide(c int) {
	if v.shownCols() < 2 || v.hidden[c] {
		return
	}
	if v.hidden == nil {
		v.hidden = map[int]bool{}
	}
	v.hidden[c] = true
	if v.on && v.hidden[v.to.col] {
		v.on = false
	}
	v.columnsChanged()
}

// unhide brings a hidden column back, or with -1 all.
func (v *view) unhide(c int) {
	if delete(v.hidden, c); c < 0 {
		v.hidden = nil
	}
	v.columnsChanged()
}

func (v *view) columnsChanged() {
	v.widths = nil
	v.orders++ // what is added up is another thing now
	v.s.Redraw()
}

func (v *view) shownCols() int { return v.data.Cols - len(v.hidden) }

// across is whether hidden columns lie among the chosen cells.
func (v *view) across() bool {
	a, b := v.block()
	for c := range v.hidden {
		if v.on && c > a.col && c < b.col {
			return true
		}
	}
	return false
}

// step is the next column that shows, from c on in a direction, or c itself when
// it does; else was.
func (v *view) step(c, dir, was int) int {
	for ; c >= 0 && c < v.data.Cols; c += dir {
		if !v.hidden[c] {
			return c
		}
	}
	return was
}

// hiddenIn is the hidden columns in d, a new state of the file. A column stays
// hidden by its title, wherever it is now.
func (v *view) hiddenIn(d *Data, head int) map[int]bool {
	out := map[int]bool{}
	for c := range v.hidden {
		name := v.name(c)
		if c < d.Cols && d.title(head, c) == name {
			out[c] = true
			continue
		}
		at, n := 0, 0
		for i := range d.Cols {
			if d.title(head, i) == name {
				at = i
				n++
			}
		}
		if n == 1 {
			out[at] = true
		}
	}
	if len(out) >= d.Cols {
		return nil
	}
	return out
}

func (v *view) hideMenu(c int) []workbench.MenuItem {
	items := []workbench.MenuItem{{}, {Label: "Hide the column", Disabled: v.shownCols() < 2, Run: func() { v.hide(c) }}}
	if len(v.hidden) > 0 {
		items = append(items, workbench.MenuItem{Label: "Show the hidden columns", Run: func() { v.unhide(-1) }})
	}
	return items
}

// maxListed is how many hidden columns a menu names.
const maxListed = 20

func (v *view) hiddenMenu() {
	items := []workbench.MenuItem{{Label: "Show all of them", Run: func() { v.unhide(-1) }}, {}}
	for i, c := range slices.Sorted(maps.Keys(v.hidden)) {
		if i == maxListed {
			items = append(items, workbench.MenuItem{Label: fmt.Sprintf("and %d more", len(v.hidden)-i), Disabled: true})
			break
		}
		name := line(v.name(c))
		if r := []rune(name); len(r) > 40 {
			name = string(r[:39]) + "…"
		}
		items = append(items, workbench.MenuItem{Label: "Show " + name, Run: func() { v.unhide(c) }})
	}
	v.s.OpenMenu(v.mx, v.my, items)
}

// colsSaid is the foot's word on the columns.
func (v *view) colsSaid(c workbench.Colors) ui.Element {
	if len(v.hidden) == 0 {
		return v.small(count(v.data.Cols, "column"), c.Muted)
	}
	says := fmt.Sprintf("%s, %d hidden", count(v.data.Cols, "column"), len(v.hidden))
	return v.s.Tip(ui.Div().Role(ui.RoleButton, "Hidden columns").HoverBg(c.Hover).Rounded(4).PadXY(4, 2).OnClick(v.hiddenMenu).
		Children(v.small(says, c.Accent)), "Show hidden columns", "")
}
