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

func lacks(title string) func([]string) string {
	return func(titles []string) string {
		if slices.Contains(titles, title) {
			return ""
		}
		return "Shown as a table: there is no column " + title
	}
}

// What a file is: the user's choice, then its name, then its columns.
func TestKinds(t *testing.T) {
	list := []Kind{{ID: "prices", Name: "Prices", Ends: []string{".prices.csv", ".prices.tsv"}, Lacks: lacks("Price")},
		{ID: "plan", Name: "Plan", Ends: []string{".plan.csv"}, Lacks: lacks("Start"), Sure: func(titles []string) bool { return !slices.Contains(titles, "Stop") }}}
	for _, c := range []struct{ name, choice, titles, kind, lacks string }{
		{"a.csv", "", "Name", "", ""},
		{"a.csv", "", "Price", "prices", ""},
		{"a.csv", "", "Start,Price", "prices", ""},
		{"A.Plan.CSV", "", "Start,Price", "plan", ""},
		{"a.plan.csv", "prices", "Start,Price", "prices", ""},
		{"a.plan.csv", Plain, "Start,Price", "", ""},
		{"a.plan.csv", Plain, "Name", "", ""},
		{"a.plan.csv", "", "Price", "", "Start"},
		{"a.prices.tsv", "", "", "", "Price"},
		{"plan.csv", "", "Name", "", ""},
		{"a.csv", "plan", "Price", "", "Start"},
		{"a.csv", "gone", "Price", "prices", ""},
		{"a.csv", "", "Start", "plan", ""},
		{"a.csv", "", "Start,Stop", "", ""},
		{"a.csv", "plan", "Start,Stop", "plan", ""},
		{"a.plan.csv", "", "Start,Stop", "plan", ""},
	} {
		var titles []string
		if c.titles != "" {
			titles = strings.Split(c.titles, ",")
		}
		v := &view{path: c.name, choice: c.choice, kinds: Kinds{List: list}}
		k, _, why := v.kindOf(titles)
		id := ""
		if k != nil {
			id = k.ID
		}
		if id != c.kind || (why == "") != (c.lacks == "") || !strings.HasSuffix(why, c.lacks) {
			t.Errorf("%+v is %q, %q", c, id, why)
		}
	}
}

// Of kinds that share a name, one that is sure goes before one that only fits.
func TestSharedNameSure(t *testing.T) {
	is := func(want string) func([]string) bool {
		return func(titles []string) bool { return slices.Contains(titles, want) }
	}
	list := []Kind{{ID: "stock", Ends: []string{".list.csv"}, Lacks: lacks("Name"), Sure: is("Shelf")}, {ID: "team", Ends: []string{".list.csv"}, Lacks: lacks("Name"), Sure: is("Role")}}
	for titles, want := range map[string]string{"Name": "stock", "Name,Role": "team", "Name,Shelf,Role": "stock"} {
		v := &view{path: "a.list.csv", kinds: Kinds{List: list}}
		if k, _, _ := v.kindOf(strings.Split(titles, ",")); k == nil || k.ID != want {
			t.Errorf("%s: %v, want %s", titles, k, want)
		}
	}
}

// Kinds that share a name: the first that fits counts, else the first says what
// is missing.
func TestSharedName(t *testing.T) {
	list := []Kind{{ID: "prices", Ends: []string{".list.csv"}, Lacks: lacks("Price")}, {ID: "plan", Ends: []string{".list.csv"}, Lacks: lacks("Start"), Sure: func([]string) bool { return false }}}
	for title, want := range map[string]string{"Price": "prices", "Start": "plan", "Name": "Price"} {
		v := &view{path: "a.list.csv", kinds: Kinds{List: list}}
		k, _, why := v.kindOf([]string{title})
		if k != nil && k.ID != want || k == nil && !strings.HasSuffix(why, want) {
			t.Errorf("%s: %v, %q", title, k, why)
		}
	}
}

func TestOnly(t *testing.T) {
	var x *Table
	kinds := func() Kinds {
		return Kinds{List: []Kind{{ID: "prices", Name: "Prices", Lacks: lacks("Price"), New: func(t *Table) List { x = t; return &prices{t: t} }}}}
	}
	w := openWith(t, "light", "parts.csv", parts, true, kinds)
	some := func() {
		x.Only("Those with a D", func(row int) bool { return strings.Contains(x.Data().Cell(row, 2), "D") })
		w.draw()
	}
	some()
	w.is("the rows", w.column(0), "D1")
	w.shows("Show all rows")
	w.press("Show all rows")
	w.is("all", w.column(0), "R1,R2,R10 C1,C2 U1 J1 D1")
	w.is("its label", x.Shown(), "")
	some()
	x.Goto(1)
	w.draw()
	w.is("the row that was hidden", w.v.current(), "0.01")
	some()
	w.press("Prices")
	w.is("without the list", w.column(0), "R1,R2,R10 C1,C2 U1 J1 D1")
}

// A file whose columns don't keep what its name says is a table that says so;
// one that is two things has a menu.
func TestKindButton(t *testing.T) {
	kinds := func() Kinds {
		return Kinds{List: []Kind{
			{ID: "prices", Name: "Prices", Ends: []string{".prices.csv"}, Lacks: lacks("Price"), New: func(x *Table) List { return &prices{t: x} }},
			{ID: "plan", Name: "Plan", Lacks: lacks("Start"), New: func(x *Table) List { return &prices{t: x} }}}}
	}
	w := openWith(t, "light", "a.prices.csv", "Name,Start\nA,1\n", true, kinds)
	w.shows("Shown as a table: there is no column Price")
	w.save("table-kind-lacks")
	w.press("Plan")
	if w.v.list == nil {
		t.Error("the user's choice does not count more than the name")
	}

	w = openWith(t, "light", "b.csv", "Start,Price\n1,2\n", true, kinds)
	if w.v.kind == nil || w.v.kind.ID != "prices" {
		t.Fatal("it is no list of prices")
	}
	w.press("Prices")
	w.press("Plan")
	if w.v.kind == nil || w.v.kind.ID != "plan" {
		t.Error("the menu does not change it")
	}
}

func TestList(t *testing.T) {
	var p *prices
	choice := map[string]string{}
	kinds := func() Kinds {
		return Kinds{List: []Kind{{ID: "prices", Name: "Prices", Lacks: lacks("Price"), New: func(x *Table) List { p = &prices{t: x}; return p }}},
			Choice: func(path, _ string) string { return choice[path] }, SetChoice: func(path, _, id string) { choice[path] = id }}
	}
	w := openWith(t, "light", "parts.csv", parts, true, kinds)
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
	if n == nil || choice[w.file] != Plain {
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
	if choice[w.file] != "prices" {
		t.Error("the list is not kept")
	}
	w.s.ClosePane(w.s.Focused())
	w.draw()
	if !p.closed {
		t.Error("the list outlives its file")
	}
}
