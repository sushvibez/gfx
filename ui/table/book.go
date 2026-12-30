package table

import (
	"context"
	"path/filepath"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/xlsx"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// Books shows workbooks (.xlsx, .xlsm), each sheet as a table with a tab
// below. kinds is asked for each sheet, as in Viewer.
func Books(kinds func() Kinds) workbench.Viewer {
	return workbench.Viewer{Name: "workbook", Exts: []string{".xlsx", ".xlsm"}, Own: true,
		New: func(d workbench.Document) (workbench.DocumentView, error) {
			b := &book{s: d.Shell, ctx: d.Context, path: d.Path, kinds: kinds, at: -1}
			return b, b.Update(d.Data)
		}}
}

// book is a workbook. The sheet that shows is one of its views; they keep
// their order, filter and place while others show.
type book struct {
	s     *workbench.Workbench
	ctx   workbench.Context
	path  string
	kinds func() Kinds

	turn    int
	stop    context.CancelFunc
	loading bool
	err     string
	data    []byte // while it is read, and after Cancel

	b     *xlsx.Book
	views []*view // of the sheets, nil for those that have not been looked at
	stale []bool  // they show what the file had before
	at    int
	left  int // the first tab that shows
}

// Update reads the file. What it had stays in view until then.
func (b *book) Update(data []byte) error {
	b.end()
	b.data = data
	turn := b.turn
	ctx, stop := context.WithCancel(context.Background())
	b.stop, b.loading = stop, true
	b.s.Background(func() func() {
		defer stop()
		x, err := xlsx.Open(ctx, data)
		return func() {
			if b.turn != turn {
				return
			}
			b.loading, b.err, b.data = false, "", nil
			b.s.Redraw()
			if err != nil {
				b.err = "It can't be read: " + err.Error() + "."
				return
			}
			b.take(x)
		}
	})
	return nil
}

func (b *book) end() {
	b.turn++
	b.loading = false
	if b.stop != nil {
		b.stop()
		b.stop = nil
	}
}

func (b *book) cancel() {
	b.end()
	b.err = "It was not read."
	b.s.Redraw()
}

// take has a new file in the place of the old. Sheets are the same ones if
// they have the same name.
func (b *book) take(x *xlsx.Book) {
	was, views := b.b, b.views
	at := -1
	b.b, b.views, b.stale = x, make([]*view, len(x.Sheets)), make([]bool, len(x.Sheets))
	for i, s := range x.Sheets {
		if at < 0 && !s.Hidden {
			at = i
		}
	}
	at = max(at, 0)
	for i, v := range views {
		same := -1
		for j, s := range x.Sheets {
			if s.Name == was.Sheets[i].Name && !s.Chart {
				same = j
			}
		}
		if i == b.at && same >= 0 {
			at = same
		}
		switch {
		case v == nil:
		case same < 0:
			v.Close()
		default:
			b.views[same], b.stale[same] = v, true
			v.other = same > 0
		}
	}
	b.show(at)
}

// show brings a sheet into view and reads it if need be.
func (b *book) show(i int) {
	if i < 0 || i >= len(b.b.Sheets) {
		return
	}
	b.at = i
	b.s.Redraw()
	if b.b.Sheets[i].Chart || b.views[i] != nil && !b.stale[i] {
		return
	}
	v := b.views[i]
	if v == nil {
		v = newView(b.ctx, b.path, b.b.Sheets[i].Name, b.kinds)
		v.other = i > 0
		v.within = b.follow
		b.views[i] = v
	}
	b.stale[i] = false
	x := b.b
	v.reload = func() {
		v.take(func(ctx context.Context) (*Data, error) {
			s, err := x.Read(ctx, i)
			if err != nil {
				return nil, err
			}
			return fromSheet(s), nil
		})
		b.s.Redraw()
	}
	v.reload()
}

func (b *book) follow(link string) {
	i, at, ok := b.b.Target(link)
	if !ok || b.b.Sheets[i].Chart {
		b.s.Say("The link leads to a place that is not in the workbook: " + line(link[:min(len(link), 200)]))
		return
	}
	b.show(i)
	b.views[i].goPlace(at)
}

// view is the sheet that shows, nil while there is none.
func (b *book) view() *view {
	if b.b == nil || b.at < 0 {
		return nil
	}
	return b.views[b.at]
}

// ---- the pane --------------------------------------------------------------------

func (b *book) View() ui.Element {
	if b.b == nil {
		switch {
		case b.loading:
			return b.s.Empty("Reading "+filepath.Base(b.path)+"...", "", "Cancel", b.cancel)
		case b.data != nil:
			return b.s.Empty("The workbook does not show.", b.err, "Read it", func() { b.Update(b.data) })
		}
		return b.s.Empty("The workbook can't be shown.", b.err, "Open in another program", func() { b.s.OpenOutside(b.path) })
	}
	col := ui.Div().Col().Grow().CrossFill().Shrink()
	if v := b.view(); v != nil {
		col.Children(v.View())
	} else {
		col.Children(b.s.Empty("This sheet is a chart.", "Charts are not shown here.", "Open in another program", func() { b.s.OpenOutside(b.path) }))
	}
	return col.Children(b.tabs())
}

const (
	tabPad  = 10
	mostTab = 200 // a tab is not made wider than this
)

func (b *book) label(i int) string {
	s := line(b.b.Sheets[i].Name)
	if b.b.Sheets[i].Hidden {
		s += " (hidden)"
	}
	return s
}

// tabs are the sheets, as many as there is room for with the one that shows
// among them, and a menu with all of them.
func (b *book) tabs() ui.Element {
	c := b.s.Colors()
	n := len(b.b.Sheets)
	width := func(i int) float32 { return min(b.s.TextWidth(b.label(i))+2*tabPad, mostTab) }
	room := b.s.PaneWidth() - 40
	if room > 0 {
		b.left = min(b.left, b.at)
		sum := float32(0)
		for i := b.at; i >= b.left; i-- {
			if sum += width(i); sum > room && i < b.at {
				b.left = i + 1
				break
			}
		}
		for b.left > 0 { // no empty place at the end
			sum = 0
			for i := b.left - 1; i < n; i++ {
				sum += width(i)
			}
			if sum > room {
				break
			}
			b.left--
		}
	}
	all := ui.Div().W(28).H(28).JustifyCenter().ItemsCenter().HoverBg(c.Hover).PressBg(c.Press).Role(ui.RoleButton, "All sheets")
	all.OnClick(func() { b.menu(all.Rect()) }).Children(workbench.Icon("menu", 14, c.Icon))
	row := ui.Div().Row().CrossFill().H(28).ItemsCenter().Clip().BorderTop(1, c.Line).Bg(c.Back).
		Children(b.s.Tip(all, "All sheets", "Ctrl+Page Up and Page Down go through them"))
	for i := b.left; i < n; i++ {
		ink := c.Muted
		t := ui.Div().Row().W(width(i)).H(28).PadXY(tabPad, 0).ItemsCenter().Role(ui.RoleTab, b.label(i)).OnClick(func() { b.show(i) })
		if i == b.at {
			ink = c.Text
			t.Bg(c.Panel).BorderBottom(2, c.Accent)
		} else {
			t.HoverBg(c.Hover)
		}
		row.Children(t.Children(ui.Text(b.label(i), ink).SizePx(12).Truncate()))
	}
	if b.loading || b.err != "" {
		row.Children(ui.Div().Grow())
		if b.loading {
			row.Children(ui.Div().PadXY(10, 0).Children(ui.Text("Reading it again...", c.Muted).SizePx(12)))
		} else {
			row.Children(ui.Div().PadXY(10, 0).Children(ui.Text("Not read again. "+b.err, c.Red).SizePx(12)))
		}
	}
	return row
}

func (b *book) menu(r ui.Rect) {
	var items []workbench.MenuItem
	for i := range b.b.Sheets {
		items = append(items, workbench.MenuItem{Label: b.label(i), Checked: i == b.at, Run: func() { b.show(i) }})
	}
	b.s.OpenMenu(r.X, r.Y, items)
}

func (b *book) HandleKey(ev app.KeyEvent) bool {
	if ev.Down && ev.Ctrl && !ev.Alt && !ev.Shift && b.b != nil && (ev.Key == app.KeyPageUp || ev.Key == app.KeyPageDown) {
		if ev.Key == app.KeyPageUp {
			b.show(b.at - 1)
		} else {
			b.show(b.at + 1)
		}
		return true
	}
	if v := b.view(); v != nil {
		return v.HandleKey(ev)
	}
	return false
}

func (b *book) Frame(dt float32, mouse []app.MouseEvent) {
	if v := b.view(); v != nil {
		v.Frame(dt, mouse)
	}
}

func (b *book) Animating() bool {
	v := b.view()
	return v != nil && v.Animating()
}

func (b *book) EditAction(a ui.EditAction) func() {
	if v := b.view(); v != nil {
		return v.EditAction(a)
	}
	return nil
}

// Selection is the chosen cells, for a note.
func (b *book) Selection() string {
	if v := b.view(); v != nil {
		return v.Selection()
	}
	return ""
}

// FileMoved keeps what is seen: see workbench.FileMover.
func (b *book) FileMoved(path string) {
	b.path = path
	for _, v := range b.views {
		if v != nil {
			v.FileMoved(path)
		}
	}
}

func (b *book) Close() error {
	b.end()
	for _, v := range b.views {
		if v != nil {
			v.Close()
		}
	}
	b.b, b.views, b.data = nil, nil, nil
	return nil
}
