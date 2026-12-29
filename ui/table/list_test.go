//go:build linux || windows

package table

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// prices is a List that wants a price in each row.
type prices struct {
	t      *Table
	col    int
	log    []string
	closed bool
}

func (p *prices) Read() {
	p.col = slices.Index(p.t.Titles(), "Price")
	p.log = append(p.log, fmt.Sprintf("read %d rows from %d", p.t.Data().Rows(), p.t.First()))
}

func (p *prices) Head() ui.Element { return ui.Text("A list of prices", p.t.Shell().Colors().Text) }

func (p *prices) Note(row int) string {
	if strings.TrimSpace(p.t.Data().Cell(row, p.col)) == "" {
		return "It has no price"
	}
	return ""
}

func (p *prices) Chosen(row int, clicked bool) {
	p.log = append(p.log, fmt.Sprintf("%s %v", p.t.Data().Cell(row, 0), clicked))
}

func (p *prices) Close() { p.closed = true }

func TestList(t *testing.T) {
	var p *prices
	off := map[string]bool{}
	readers := func() []Reader {
		return []Reader{{Name: "Prices", Fits: func(titles []string) bool { return slices.Contains(titles, "Price") },
			New: func(x *Table) List { p = &prices{t: x}; return p },
			Off: func(path string) bool { return off[path] }, SetOff: func(path string, is bool) { off[path] = is }}}
	}
	w := openWith(t, "light", "parts.csv", parts, true, readers)
	v := w.v
	said := func(what, want string) {
		t.Helper()
		w.is(what, strings.Join(p.log, "; "), want)
		p.log = nil
	}
	said("at first", "read 6 rows from 1")
	w.shows("A list of prices")

	w.click(w.at(3, 1))
	w.shows("It has no price")
	w.save("table-list")
	said("a click", "J1 true")
	w.key(app.KeyEvent{Key: app.KeyDown})
	w.key(app.KeyEvent{Key: app.KeyLeft})
	said("the keys", "D1 false")
	x0, y0 := w.at(0, 0)
	x1, y1 := w.at(1, 0)
	w.drag(x0, y0, x1, y1, 1)
	w.drag(x0, y0, x0, y0, 3)
	w.key(app.KeyEvent{Key: app.KeyEscape})
	said("choosing several, and the menu", "")
	w.click(v.rect.X+5, y1)
	said("a row's number", "C1,C2 true")

	// To a row that the filter hides, and that has another place.
	w.click(w.at(-1, 0))
	w.key(app.KeyEvent{Ctrl: true, Rune: 'f'})
	w.write("10k")
	p.t.Goto(4)
	w.draw()
	w.is("the row", v.Selection(), "Line 6\nJ1\tUSB-C\tConnector\t1\t")
	w.is("all rows again", w.column(0), "C1,C2 D1 J1 R1,R2,R10 U1")
	p.log = nil

	// The file changes, its titles go and come.
	if err := v.Update([]byte("Refs,Price\nJ2,1\n")); err != nil {
		t.Fatal(err)
	}
	said("another file", "read 2 rows from 1")
	w.press("Titles")
	if !p.closed || v.list != nil || w.node("Prices") != nil {
		t.Error("there is a list without titles")
	}
	w.press("Titles")
	said("a new one", "read 2 rows from 1")

	// The plain table, kept for the file.
	w.press("Prices")
	if !p.closed || w.node("A list of prices") != nil {
		t.Error("the list still shows")
	}
	n := w.node("Prices")
	if n == nil || !off[w.file] {
		t.Fatal("there is no way back to the list, or it is not kept")
	}
	w.save("table-list-off")
	id := w.s.Focused()
	w.s.ClosePane(id)
	w.draw()
	p = nil
	w.s.OpenFile(w.file)
	w.draw()
	if p != nil || w.node("Prices") == nil {
		t.Error("the plain table is forgotten")
	}
	w.press("Prices")
	said("back again", "read 6 rows from 1")
	if off[w.file] {
		t.Error("the list is not kept")
	}
	w.s.ClosePane(w.s.Focused())
	w.draw()
	if !p.closed {
		t.Error("the list outlives its file")
	}
}
