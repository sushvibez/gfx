//go:build linux || windows

package table

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
)

const drawers = "Part,Maker,Value,Qty,Due\n" +
	"R1,Alpha,10k,3,2027-04-03\n" +
	"R2,Beta,22k,12,2027-04-20\n" +
	"C1,Alpha,100nF,2,2027-05-01\n" +
	"C2,,100nF,7,\n" +
	"U1,Gamma,MCU,1,2027-06-15\n" +
	"U2,Beta,ADC,1.5,2027-04-03\n" +
	"J1, ,USB,4,2027-04-30\n"

// openSign opens the list of a column with the sign in its title.
func (w *window) openSign(col int) {
	w.t.Helper()
	v := w.v
	w.click(v.colAt(col)+v.widths[col]-12, v.rect.Y+headH/2)
	if v.pick == nil || v.pick.col != col {
		w.t.Fatalf("the list of column %d does not open", col)
	}
}

// listed is what the open list has: each value with its number of rows, and a
// minus before those that are not ticked.
func (w *window) listed() string {
	var out []string
	p := w.v.pick
	for _, i := range p.found {
		x := p.all[i]
		mark := ""
		if !w.v.filters.of(p.col).shows(x.key) {
			mark = "-"
		}
		out = append(out, fmt.Sprintf("%s%s:%d", mark, x.key, x.n))
	}
	return strings.Join(out, " ")
}

func TestFilterByValues(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		w := open(t, theme, "drawers.csv", drawers, true)
		v := w.v
		w.openSign(1)
		w.is("the values, the empty cells last", w.listed(), "Alpha:2 Beta:2 Gamma:1 :2")
		w.save("filter-open-" + theme)
		w.press("Alpha")
		w.is("without Alpha", w.column(0), "R2 C2 U1 U2 J1")
		w.press("(empty)")
		w.is("nor the empty ones", w.column(0), "R2 U1 U2")
		w.is("the list keeps what is not ticked", w.listed(), "-Alpha:2 Beta:2 Gamma:1 -:2")
		w.press("None")
		w.is("none", w.column(0), "")
		w.save("filter-none-" + theme)
		w.press("Beta")
		w.is("Beta alone", w.column(0), "R2 U2")

		// The list of another column has what is left, and both work together.
		w.click(v.rect.X+v.rect.W-20, v.rect.Y+v.rect.H-20)
		if v.pick != nil || v.on {
			t.Fatal("a click beside the list does more or less than close it")
		}
		w.openSign(2)
		w.is("what is left", w.listed(), "22k:1 ADC:1")
		w.press("ADC")
		w.is("both", w.column(0), "R2")
		w.save("filter-two-" + theme)
		w.key(app.KeyEvent{Key: app.KeyEscape})
		w.press("Clear the filters of the columns")
		w.is("all again", w.column(0), "R1 R2 C1 C2 U1 U2 J1")
		if v.filters != nil {
			t.Error("there is still a filter")
		}
	}
}

func TestFilterKeys(t *testing.T) {
	w := open(t, "dark", "drawers.csv", drawers, true)
	v := w.v
	w.click(w.at(0, 1))
	open := func() {
		t.Helper()
		w.key(app.KeyEvent{Key: app.KeyDown, Alt: true})
		if v.pick == nil || !v.pick.q.HasFocus() {
			t.Fatal("Alt+Down does not open the list with the keyboard in its search")
		}
	}
	open()
	w.write("a")
	w.is("sought", w.listed(), "Alpha:2 Beta:2 Gamma:1")
	w.write("l")
	w.is("sought more closely", w.listed(), "Alpha:2")
	w.save("filter-search")
	w.key(app.KeyEvent{Key: app.KeyEnter})
	w.is("only what was found", w.column(0), "R1 C1")
	if v.pick != nil {
		t.Fatal("Enter leaves the list open")
	}
	open()
	w.key(app.KeyEvent{Key: app.KeyDown})
	if !v.pick.keys {
		t.Fatal("Down does not go to the values")
	}
	w.key(app.KeyEvent{Key: app.KeyDown})
	w.send(nil, app.KeyEvent{Down: true, Rune: ' '})
	w.draw()
	w.is("Beta too", w.column(0), "R1 R2 C1 U2")
	w.save("filter-keys")
	w.key(app.KeyEvent{Key: app.KeyEnd})
	w.send(nil, app.KeyEvent{Down: true, Rune: ' '})
	w.draw()
	w.is("and the empty ones", w.column(0), "R1 R2 C1 C2 U2 J1")
	w.key(app.KeyEvent{Key: app.KeyHome})
	w.key(app.KeyEvent{Key: app.KeyUp})
	if !v.pick.q.HasFocus() {
		t.Error("Up from the first does not go back to the search")
	}
	// Tab goes around in the list and does not leave it.
	seen := map[string]bool{}
	for range 6 {
		w.key(app.KeyEvent{Key: app.KeyTab})
		seen[w.c.UI().FocusedID()] = true
	}
	for _, id := range []string{"pick.all", "pick.none", "pick.clear", "pick.values", "pick.search"} {
		if !seen[id] {
			t.Errorf("Tab does not come to %s: %v", id, seen)
		}
	}
	w.key(app.KeyEvent{Key: app.KeyEscape})
	if v.pick != nil || len(v.filters.cols) != 1 {
		t.Error("Escape closes the list and leaves the filter")
	}
	w.key(app.KeyEvent{Key: app.KeyRight})
	w.is("the arrows are the table's again", fmt.Sprint(v.to.col), "2")
}

func TestFilterFromTo(t *testing.T) {
	w := open(t, "dark", "drawers.csv", drawers, true)
	v := w.v
	w.openSign(3)
	w.is("by their worth", w.listed(), "1:1 1.5:1 2:1 3:1 4:1 7:1 12:1")
	v.pick.from.RequestFocus()
	w.draw()
	w.write("2")
	w.key(app.KeyEvent{Key: app.KeyTab})
	w.write("7")
	w.is("2 to 7", w.column(3), "3 2 7 4")
	w.is("the list too", w.listed(), "2:1 3:1 4:1 7:1")
	w.press("3")
	w.is("without 3", w.column(3), "2 7 4")
	w.save("filter-numbers")
	if w.send(nil); !v.pick.keys {
		t.Error("a click on a value does not give the list the keyboard")
	}
	v.pick.to.RequestFocus()
	w.draw()
	w.write("x")
	w.shows("That is no number, so it does not count.")
	w.is("no end", w.column(3), "12 2 7 4")
	w.press("Clear")
	w.is("cleared", w.column(3), "3 12 2 7 1 1.5 4")
	if v.pick == nil || v.pick.from.Text.Get() != "" {
		t.Error("Clear leaves the text")
	}
	w.key(app.KeyEvent{Key: app.KeyEscape})

	w.openSign(4)
	v.pick.to.RequestFocus()
	w.draw()
	w.write("30 Apr 2027")
	w.is("until a day", w.column(0), "R1 R2 U2 J1")
	w.save("filter-dates")
}

func TestScale(t *testing.T) {
	for _, c := range []struct {
		cells string
		want  scale
		date  string
		is    bool
	}{
		{"1\n2\nx", numbers, "", false},
		{"1\nx\ny", noScale, "", false},
		{"50%\n7%", numbers, "50 %", true},
		{"1.5\n7", numbers, "1.5", true},
		{"2027-04-03\n2027-04-04\nopen", days, "3/4/2027", false},
		{"3/4/2027\n25/4/2027", dayFirst, "3/4/2027", true},
		{"3/4/2027\n4/25/2027", monthFirst, "3/4/2027", true},
		{"3/4/2027\n5/4/2027", noScale, "", false},
		{"25/4/2027\n4/25/2027\n3/4/2027", noScale, "", false},
		{"\n\n", noScale, "", false},
	} {
		d, err := Read([]byte("a,b\n"+strings.ReplaceAll(c.cells, "\n", ",z\n")+",z\n"), Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got := d.scale(1, 0); got != c.want {
			t.Errorf("%q: %d, want %d", c.cells, got, c.want)
		}
		if c.date == "" {
			continue
		}
		b, ok := d.bound(c.date, c.want)
		if ok != c.is {
			t.Errorf("%q in %q: %v", c.date, c.cells, ok)
		}
		if v, _ := d.worth(1, 0, c.want); ok && v != b.v {
			t.Errorf("%q in %q is %g, the cell is %g", c.date, c.cells, b.v, v)
		}
	}
}

// TestFilterWithTheRest: sorting, the search over all columns, copying, going
// to a row and the menus.
func TestFilterWithTheRest(t *testing.T) {
	w := open(t, "light", "drawers.csv", drawers, true)
	v := w.v
	mx, my := w.at(1, 1) // Beta
	w.drag(mx, my, mx, my, 3)
	w.press("Only rows with this value here")
	w.is("by the menu of a cell", w.column(0), "R2 U2")
	w.click(w.at(-1, 3))
	w.is("sorted", w.column(3), "1.5 12")
	w.shows("2 of 7 rows")
	w.key(app.KeyEvent{Ctrl: true, Rune: 'a'})
	w.key(app.KeyEvent{Ctrl: true, Rune: 'c'})
	w.is("copied", copied(), "U2\tBeta\tADC\t1.5\t2027-04-03\nR2\tBeta\t22k\t12\t2027-04-20")
	w.shows("Copied 2 rows: only those that show.")
	w.key(app.KeyEvent{Ctrl: true, Rune: 'f'})
	w.write("adc")
	w.is("with the search over all columns", w.column(0), "U2")
	w.key(app.KeyEvent{Key: app.KeyEscape})
	w.is("without it", w.column(0), "U2 R2")
	mx, my = w.at(-1, 1)
	w.drag(mx, my, mx, my, 3)
	w.save("filter-menu")
	w.press("Clear the filter of the column")
	w.is("cleared by the menu", w.column(3), "1 1.5 2 3 4 7 12")

	v.setFilter(1, &filter{name: "Maker", keys: map[string]bool{"Beta": true}})
	w.draw()
	if rows, on := (&Table{v}).Filtered(); !on || len(rows) != 2 {
		t.Errorf("a list sees %d rows, %v", len(rows), on)
	}
	v.goTo(1, 0) // R1, which does not show
	w.draw()
	w.is("the row that was asked for", v.current(), "R1")
	if v.filters != nil {
		t.Error("the filter that hides it is still there")
	}
}

// TestFilterAndTheFile: a filter stays when the file changes, with its column,
// and ends when its values are gone.
func TestFilterAndTheFile(t *testing.T) {
	w := open(t, "dark", "drawers.csv", drawers, true)
	v := w.v
	again := func(s string) {
		t.Helper()
		if err := v.Update([]byte(s)); err != nil {
			t.Fatal(err)
		}
		w.draw()
	}
	v.setFilter(1, &filter{name: "Maker", keys: map[string]bool{"Beta": true, "Gamma": true}})
	again(drawers + "X1,Beta,1,1,\n")
	w.is("one row more", w.column(0), "R2 U1 U2 X1")
	again("Id,Maker,Part\n1,Beta,R2\n2,Alpha,R1\n")
	w.is("fewer columns", w.column(0), "1")
	again("Id,Part,Maker\n1,R2,Beta\n2,R1,Alpha\n")
	w.is("the column has moved", w.column(1), "R2")
	if v.filters.of(2) == nil {
		t.Fatal("the filter has not followed its column")
	}
	again("Id,Part,Maker\n1,R2,Delta\n2,R1,Alpha\n")
	w.is("its values are gone", w.column(1), "R2 R1")
	w.shows("No longer filtered by Maker: the file has changed, and what was chosen is not there any more.")

	v.setFilter(2, &filter{name: "Maker", out: true, keys: map[string]bool{"Alpha": true}})
	again("Id,Part,Maker\n1,R2,Delta\n2,R1,Alpha\n3,R3,New\n")
	w.is("what is left out stays out, new values show", w.column(1), "R2 R3")
	w.press("Titles")
	w.is("with the first row", w.column(1), "Part R2 R3")
	if f := v.filters.of(2); f == nil || f.name != "C" {
		t.Errorf("%+v", f)
	}
}

// TestFilterLarge: many rows, all different, beside the drawing.
func TestFilterLarge(t *testing.T) {
	const n = 100_000
	var b strings.Builder
	b.WriteString("Part,Group,Number\n")
	for i := range n {
		fmt.Fprintf(&b, "Part %d,G%d,%d\n", i, i%7, i*7919%n)
	}
	w := open(t, "dark", "large.csv", b.String(), false)
	rest := func(what string) {
		t.Helper()
		start, longest := time.Now(), time.Duration(0)
		for i := 0; i < 3 || w.v == nil || w.v.loading || w.v.busy || w.v.widths == nil || w.v.pick != nil && w.v.pick.busy; i++ {
			if time.Since(start) > time.Minute {
				t.Fatal("not in time: " + what)
			}
			at := time.Now()
			w.send(nil)
			longest = max(longest, time.Since(at))
			time.Sleep(time.Millisecond)
		}
		if os.Getenv("TABLE_LARGE") != "" {
			t.Logf("%-24s %4d ms, longest frame %d ms", what, time.Since(start).Milliseconds(), longest.Milliseconds())
		}
	}
	rest("open")
	v := w.v
	v.openPick(0)
	rest("all different")
	if p := v.pick; len(p.found) != n || p.all[10].key != "Part 10" {
		t.Fatalf("%d values, %q", len(p.found), p.all[10].key)
	}
	v.toggle(3)
	rest("one tick")
	if len(v.order) != n-1 {
		t.Errorf("%d rows", len(v.order))
	}
	v.pick.q.SetText("9999")
	v.listValues()
	v.pick.q.Key(app.KeyEvent{Down: true, Key: app.KeyEnter}) // before the list is there
	rest("search and Enter")
	if v.pick != nil || len(v.order) != 19 {
		t.Errorf("%d rows, the list is open: %v", len(v.order), v.pick != nil)
	}
	v.clearFilters()
	v.openPick(2)
	rest("numbers")
	v.setBound(0, "500")
	rest("from 500")
	if len(v.order) != n-500 {
		t.Errorf("%d rows from 500 on", len(v.order))
	}
	v.tickNone()
	rest("none")
	v.tickAll()
	rest("all")
}
