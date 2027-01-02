package table

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// pick is the list of a column's values that opens below its title. What is
// ticked in it shows at once.
type pick struct {
	col  int
	name string // the title that it was opened for

	q, from, to *ui.InputState
	bad         [2]bool // from, to: it can't be read

	busy   bool
	enter  bool   // Enter was pressed, and waits for the list
	done   listed // what all is for
	all    []value
	scale  scale
	sought string  // what found is for
	found  []int32 // those of all that have the text that is sought

	list ui.ListState
	at   int  // the line that the keys are on
	keys bool // the list has the keyboard
	take bool // it wants it
}

// listed is all that a list depends on.
type listed struct {
	data    *Data
	from    int
	find    string
	only    *only
	filters *filters
}

const (
	pickW    = 300
	pickRow  = 24
	pickRows = 10
	signW    = 18 // the sign in a title
)

// openPick opens the list of a column.
func (v *view) openPick(col int) {
	if v.data == nil || col < 0 || col >= v.data.Cols {
		return
	}
	p := &pick{col: col, name: v.name(col), q: ui.NewInput(""), from: ui.NewInput(""), to: ui.NewInput("")}
	f := v.filters.of(col)
	if f != nil {
		p.scale = f.scale
		p.from.SetText(f.from.text)
		p.to.SetText(f.to.text)
	}
	p.q.OnEdit(func(string) { v.listValues() })
	p.q.OnSubmit(func(string) {
		if p.enter = true; !p.busy {
			v.entered()
		}
	})
	for i, in := range []*ui.InputState{p.from, p.to} {
		in.OnEdit(func(s string) { v.setBound(i, s) })
		in.OnSubmit(func(string) { v.closePick() })
	}
	p.q.RequestFocus()
	v.pick = p
	v.listValues()
	v.s.Redraw()
}

func (v *view) closePick() {
	if v.pick != nil {
		v.pick = nil
		v.leave()
	}
}

// entered is the Enter key in the search field, once the list is what is asked
// for: only what was found shows.
func (v *view) entered() {
	p := v.pick
	if p.sought != "" && len(p.found) > 0 {
		v.tickOnly(p.keysFound())
	}
	if p.sought == "" || len(p.found) > 0 {
		v.closePick()
	}
	p.enter = false
}

func (p *pick) seeks() string { return strings.ToLower(strings.TrimSpace(p.q.Text.Get())) }

// listValues has the values looked for if something else is asked than before.
func (v *view) listValues() {
	p := v.pick
	if p == nil || p.busy || v.data == nil {
		return
	}
	if p.col >= v.data.Cols || v.name(p.col) != p.name {
		v.closePick()
		return
	}
	a, seek := listed{v.data, v.first(), v.find, v.only, v.filters}, p.seeks()
	was := p.done
	fresh := was.data != a.data || was.from != a.from || was.find != a.find || was.only != a.only || !was.filters.sameFor(a.filters, p.col)
	if !fresh && seek == p.sought {
		return
	}
	p.busy = true
	all, s, col := p.all, p.scale, p.col
	v.s.Background(func() func() {
		if fresh {
			keep := a.keep(col)
			all, s = a.data.values(a.from, col, keep)
		}
		found := make([]int32, 0, len(all))
		for i := range all {
			if seek == "" || strings.Contains(strings.ToLower(all[i].key), seek) {
				found = append(found, int32(i))
			}
		}
		return func() {
			p.busy = false
			if v.pick != p {
				return
			}
			if p.sought != seek {
				p.at = 0
				p.list.SetOffset(0)
			}
			p.done, p.all, p.scale, p.sought, p.found = a, all, s, seek, found
			p.at = max(min(p.at, len(found)-1), 0)
			v.s.Redraw()
			if v.listValues(); p.enter && v.pick == p && !p.busy {
				v.entered()
			}
		}
	})
}

func (a listed) seeks() string { return strings.ToLower(strings.TrimSpace(a.find)) }

// keep says of each row whether it shows. Of the column with the list only the
// stretch from and to counts, -1 for none.
func (a listed) keep(list int) func(r int) bool {
	find := a.seeks()
	in := a.data.notesWith(find).rows
	return func(r int) bool {
		return (find == "" || a.data.has(r, find) || in[int32(r)]) && a.filters.keep(a.data, r, list) && (a.only == nil || a.only.keep(r))
	}
}

// ---- what the user does in it ----------------------------------------------------

func (v *view) setFilter(col int, f *filter) {
	v.filters = v.filters.with(v.data, col, f)
	v.sort()
	v.listValues()
}

// change makes another filter of the one that the open list is for.
func (v *view) change(to func(f *filter)) {
	p := v.pick
	f := filter{name: p.name, out: true, scale: p.scale}
	if was := v.filters.of(p.col); was != nil {
		f = *was
	}
	to(&f)
	v.setFilter(p.col, &f)
}

// tick has values show, or not.
func (v *view) tick(keys []string, on bool) {
	v.change(func(f *filter) {
		n := make(map[string]bool, len(f.keys)+len(keys))
		for k := range f.keys {
			n[k] = true
		}
		for _, k := range keys {
			if on == f.out {
				delete(n, k)
			} else {
				n[k] = true
			}
		}
		f.keys = n
	})
}

func (v *view) tickOnly(keys []string) {
	v.change(func(f *filter) {
		f.out, f.keys = false, make(map[string]bool, len(keys))
		for _, k := range keys {
			f.keys[k] = true
		}
	})
}

func (v *view) tickAll()  { v.change(func(f *filter) { f.out, f.keys = true, nil }) }
func (v *view) tickNone() { v.change(func(f *filter) { f.out, f.keys = false, nil }) }

func (p *pick) keysFound() []string {
	out := make([]string, len(p.found))
	for i, k := range p.found {
		out[i] = p.all[k].key
	}
	return out
}

func (v *view) toggle(i int) {
	if p := v.pick; i >= 0 && i < len(p.found) {
		p.at, p.take = i, true
		k := p.all[p.found[i]].key
		v.tick([]string{k}, !v.filters.of(p.col).shows(k))
	}
}

// setBound takes from (0) or to (1). What can't be read counts for nothing.
func (v *view) setBound(i int, text string) {
	p := v.pick
	if p == nil || v.data == nil {
		return
	}
	b, ok := v.data.bound(text, p.scale)
	p.bad[i] = !ok
	v.change(func(f *filter) {
		f.scale = p.scale
		if i == 0 {
			f.from = b
		} else {
			f.to = b
		}
	})
}

// clearColumn ends one column's filter.
func (v *view) clearColumn(col int) {
	if p := v.pick; p != nil && p.col == col {
		p.from.SetText("")
		p.to.SetText("")
		p.bad = [2]bool{}
	}
	v.setFilter(col, nil)
}

func (v *view) clearFilters() {
	v.filters = nil
	v.sort()
	v.s.Redraw()
}

// key is for the list of the values.
func (p *pick) key(v *view, ev app.KeyEvent) bool {
	if !ev.Down || ev.Ctrl || ev.Alt {
		return false
	}
	to := p.at
	switch {
	case ev.Key == app.KeyUp && p.at == 0:
		p.q.RequestFocus()
		v.s.Redraw()
		return true
	case ev.Key == app.KeyUp:
		to--
	case ev.Key == app.KeyDown:
		to++
	case ev.Key == app.KeyPageUp:
		to -= pickRows - 1
	case ev.Key == app.KeyPageDown:
		to += pickRows - 1
	case ev.Key == app.KeyHome:
		to = 0
	case ev.Key == app.KeyEnd:
		to = len(p.found) - 1
	case ev.Key == app.KeyEnter:
		v.closePick()
		return true
	case ev.Rune == ' ':
		v.toggle(p.at)
		return true
	default:
		return false
	}
	p.at = max(min(to, len(p.found)-1), 0)
	p.list.ScrollToRow(p.at)
	v.s.Redraw()
	return true
}

// ---- how it looks -------------------------------------------------------------------

// panel is the open list, over the table; nil without one.
func (v *view) panel(c workbench.Colors) ui.Element {
	p := v.pick
	if p == nil || v.widths == nil || p.col >= len(v.widths) {
		return nil
	}
	f := v.filters.of(p.col)
	in := func(s *ui.InputState, id string, w float32, hint string, bad bool) *ui.InputEl {
		line := c.Outline
		if bad {
			line = c.Red
		}
		return ui.Input(s, w).SizePx(13).Border(1, line).Bg(c.Panel).TextColor(c.Text).Placeholder(hint, c.Faint).FocusID(id)
	}
	const inner = pickW - 16
	var chain []link
	add := func(id string, set func(dir ui.NavDir, id string)) { chain = append(chain, link{id, set}) }
	field := func(e *ui.InputEl, id string) *ui.InputEl {
		add(id, func(d ui.NavDir, to string) { e.KeyNav(d, to) })
		return e
	}
	button := func(label, id string, run func()) ui.Element {
		b := ui.Div().Row().H(24).PadXY(8, 0).Rounded(5).ItemsCenter().Border(1, c.Outline).HoverBg(c.Hover).PressBg(c.Press).
			FocusVisibleBorder(1, c.Accent).OnClick(run).Role(ui.RoleButton, label).FocusID(id).Children(v.small(label, c.Text))
		add(id, func(d ui.NavDir, to string) { b.KeyNav(d, to) })
		return b
	}

	// What lies below gets neither the presses nor the wheel.
	box := ui.Div().Col().W(pickW).Padding(8, 8, 8, 8).Gap(6).Rounded(6).Border(1, c.Outline).Bg(c.Back).Clip().
		OnPointer(func(float32, float32, ui.DragPhase) {}).OnWheel(func(float32, float32) bool { return true }).
		Role(ui.RoleGroup, "Filter of "+p.name)

	search := field(in(p.q, "pick.search", inner, "Search the values", false), "pick.search")
	search.KeyNav(ui.NavDown, "pick.values")
	box.Children(search)

	row := ui.Div().Row().CrossFill().H(24).Gap(6).ItemsCenter()
	if p.sought == "" {
		row.Children(button("All", "pick.all", v.tickAll), button("None", "pick.none", v.tickNone))
	} else {
		row.Children(button("Only these", "pick.only", func() { v.tickOnly(p.keysFound()) }),
			button("Add these", "pick.all", func() { v.tick(p.keysFound(), true) }),
			button("Not these", "pick.none", func() { v.tick(p.keysFound(), false) }))
	}
	row.Children(ui.Div().Grow())
	if f != nil {
		row.Children(button("Clear", "pick.clear", func() { v.clearColumn(p.col) }))
	}
	box.Children(row)

	list := ui.Div().Col().W(inner).H(float32(max(min(len(p.found), pickRows), 1)*pickRow+2)).Border(1, c.Line).FocusBorder(1, c.Accent).Rounded(4).Bg(c.Panel).Clip().
		FocusID("pick.values").OnFocusChange(func(on bool) {
		if on != p.keys {
			p.keys = on
			v.s.Redraw()
		}
	}).OnKeyAccept(func(ev app.KeyEvent) bool { return p.key(v, ev) }).Role(ui.RoleList, "Values of "+p.name)
	if p.take {
		p.take = false
		list.RequestFocus()
	}
	add("pick.values", func(d ui.NavDir, to string) { list.KeyNav(d, to) })
	switch {
	case p.done.data == nil:
		list.Children(ui.Div().Row().H(pickRow).PadXY(8, 0).ItemsCenter().Children(v.small("Looking for the values...", c.Muted)))
	case len(p.found) == 0:
		list.Children(ui.Div().Row().H(pickRow).PadXY(8, 0).ItemsCenter().Children(v.small("No value has this text.", c.Muted)))
	default:
		list.Children(ui.List(&p.list, pickRow, len(p.found), func(i int) ui.Element { return v.valueRow(c, f, i, inner-2) }).Grow())
	}
	box.Children(list)

	if p.scale != noScale {
		hint := "Number"
		if p.scale.dates() {
			hint = "Date"
		}
		const w = (inner - 60) / 2
		box.Children(ui.Div().Row().CrossFill().Gap(6).ItemsCenter().Children(
			v.small("from", c.Muted), field(in(p.from, "pick.from", w, hint, p.bad[0]), "pick.from"),
			v.small("to", c.Muted), field(in(p.to, "pick.to", w, hint, p.bad[1]), "pick.to")))
	}
	says := count(len(p.all), "value")
	switch {
	case p.bad[0] || p.bad[1]:
		says = "That is no number, so it does not count."
		if p.scale.dates() {
			says = "Write the date as 2027-04-30. This one does not count."
		}
	case p.sought != "":
		says = fmt.Sprintf("%d of %s. Enter shows only these", len(p.found), says)
	}
	box.Children(v.small(says, c.Muted).Truncate())

	for i, l := range chain {
		l.set(ui.NavTab, chain[(i+1)%len(chain)].id)
		l.set(ui.NavBacktab, chain[(i+len(chain)-1)%len(chain)].id)
	}
	return ui.Overlay(box, max(v.colAt(p.col), v.rect.X+v.left), v.rect.Y+headH).SnapToWindow(8).OnClickOutside(v.closePick)
}

// link is a place that Tab goes to.
type link struct {
	id  string
	set func(dir ui.NavDir, id string)
}

func (v *view) valueRow(c workbench.Colors, f *filter, i int, w float32) ui.Element {
	p := v.pick
	if p == nil || i >= len(p.found) {
		return ui.Div()
	}
	x := p.all[p.found[i]]
	on := f.shows(x.key)
	text, ink := line(x.key), c.Text
	if x.key == "" {
		text, ink = "(empty)", c.Muted
	}
	access := ui.Access{Role: ui.RoleCheckBox, Name: text, Description: count(x.n, "row"), Checked: int8(b2i(on)), Expanded: -1}
	box := ui.Div().Size(15, 15).Rounded(3).JustifyCenter().ItemsCenter()
	if on {
		box.Bg(c.Accent).Children(workbench.Icon("check", 13, c.OnAccent))
	} else {
		box.Border(1, c.Muted)
	}
	n := fmt.Sprint(x.n)
	row := ui.Div().Row().W(w).H(pickRow).Padding(0, 14, 0, 8).Gap(8).ItemsCenter().HoverBg(c.Hover).Access(access).OnClick(func() { v.toggle(i) })
	if p.keys && i == p.at {
		row.Bg(c.RowFocus)
	}
	return row.Children(box, ui.Text(text, ink).SizePx(13).Grow().Truncate(), v.small(n, c.Muted))
}

// drawSign draws the sign in a title that opens the list: a funnel, full
// where the column is filtered.
func (v *view) drawSign(r *render.Renderer2D, c workbench.Colors, col int, right, y float32) {
	x := right - 13
	var p render.Path
	p.MoveTo(x-5, y-4)
	p.LineTo(x+5, y-4)
	p.LineTo(x+1.2, y+0.6)
	p.LineTo(x+1.2, y+5)
	p.LineTo(x-1.2, y+3.6)
	p.LineTo(x-1.2, y+0.6)
	p.Close()
	switch {
	case v.filters.of(col) != nil:
		r.FillPath(&p, c.Accent)
	case v.signAt(v.mx, v.my) == col:
		r.StrokePathAA(&p, 1.1, c.Text)
	default:
		r.StrokePathAA(&p, 1.1, c.Faint)
	}
}

// signAt is the column whose sign is at a place in the titles, or -1.
func (v *view) signAt(x, y float32) int {
	if v.data == nil || v.widths == nil || y < v.rect.Y || y >= v.rect.Y+headH || x < v.rect.X+v.left || x >= v.rect.X+v.rect.W {
		return -1
	}
	c := v.columnAt(x)
	if right := v.colAt(c) + v.widths[c]; x >= right || x < right-signW-4 || !v.signed(c) {
		return -1
	}
	return c
}

// signed is whether a title has room for the sign.
func (v *view) signed(c int) bool { return v.widths[c] >= 52 || v.filters.of(c) != nil }

// filterChip is in the toolbar while columns are filtered, and ends that.
func (v *view) filterChip(c workbench.Colors) (chip ui.Element, width float32) {
	if v.filters == nil {
		return nil, 0
	}
	label := fmt.Sprintf("%d columns filtered", len(v.filters.cols))
	if len(v.filters.cols) == 1 {
		for _, f := range v.filters.cols {
			label = "Filtered: " + line(f.name)
		}
	}
	if s := []rune(label); len(s) > 32 {
		label = string(s[:31]) + "…"
	}
	x := ui.Div().Row().H(24).PadXY(8, 0).Gap(6).Rounded(5).ItemsCenter().Bg(c.RowFocus).Border(1, c.Outline).HoverBg(c.Hover).
		OnClick(v.clearFilters).Role(ui.RoleButton, "Clear the filters of the columns").
		Children(v.small(label, c.Text), workbench.Icon("close", 12, c.Icon))
	return v.s.Tip(x, "Clear the filters of the columns", ""), v.s.TextWidth(label) + 42
}

// filterMenu is what the menu of a column says of its filter; text is the cell
// that it was opened on, if any.
func (v *view) filterMenu(col int, cell bool) []workbench.MenuItem {
	items := []workbench.MenuItem{{}, {Label: "Filter the column...", Icon: "filter", Keys: "Alt+Down", Run: func() { v.openPick(col) }}}
	if cell && v.on && v.to.row < len(v.order) {
		k := key(v.data, int(v.order[v.to.row]), v.to.col)
		at := v.to.col
		items = append(items, workbench.MenuItem{Label: "Only rows with this value here", Run: func() {
			f := &filter{name: v.name(at), keys: map[string]bool{k: true}}
			if was := v.filters.of(at); was != nil {
				f.scale, f.from, f.to = was.scale, was.from, was.to
			}
			v.setFilter(at, f)
		}})
	}
	if v.filters.of(col) != nil {
		items = append(items, workbench.MenuItem{Label: "Clear the filter of the column", Run: func() { v.clearColumn(col) }})
	}
	if v.filters != nil {
		items = append(items, workbench.MenuItem{Label: "Clear the filters of all columns", Run: v.clearFilters})
	}
	return items
}

// ended tells the user which filters a new content of the file has ended.
func (v *view) ended(names []string) {
	if len(names) > 0 {
		slices.Sort(names)
		v.s.Say("No longer filtered by " + strings.Join(names, ", ") + ": the file has changed, and what was chosen is not there any more.")
	}
}
