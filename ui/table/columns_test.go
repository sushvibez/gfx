//go:build linux || windows

package table

import (
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// title clicks on a column's title, with Shift if asked.
func (w *window) title(col int, shift bool) {
	w.t.Helper()
	x, y := w.at(-1, col)
	x = w.v.colAt(col) + cellPad + 4
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y, Shift: shift}})
	w.send([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: x, Y: y, Shift: shift}})
	w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: x, Y: y, Shift: shift}})
	w.draw()
}

// open the menu of a title and choose from it.
func (w *window) fromTitle(col int, item string) {
	w.t.Helper()
	x, y := w.at(-1, col)
	w.drag(x, y, x, y, 3)
	w.press(item)
	w.draw()
}

func TestSortByTwoColumns(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		w := open(t, theme, "drawers.csv", drawers, true)
		w.title(1, true) // with none before it, it is the first
		w.is("by the maker", w.column(0), "R1 C1 R2 U2 U1 C2 J1")
		w.title(3, true)
		w.is("then by the quantity", w.column(0), "C1 R1 U2 R2 U1 J1 C2")
		w.title(3, true)
		w.is("the other way", w.column(0), "R1 C1 R2 U2 U1 C2 J1")
		w.save("sort-two-" + theme)
		w.title(1, true) // turns the first, the second stays
		w.is("the first the other way", w.column(0), "U1 R2 U2 R1 C1 C2 J1")
		w.title(3, true)
		if w.v.then != 0 || w.v.by != 1 {
			t.Errorf("sorted by %d, then %d", w.v.by, w.v.then)
		}
		w.fromTitle(2, "Then by this, smallest first")
		w.is("from the menu", w.column(0), "U1 R2 U2 R1 C1 C2 J1")
		w.title(0, false) // without Shift one column counts again
		if w.v.then != 0 || w.v.by != 0 {
			t.Errorf("sorted by %d, then %d", w.v.by, w.v.then)
		}
		w.title(1, true)
		w.press("The file's order")
		w.is("the file's order", w.column(0), "R1 R2 C1 C2 U1 U2 J1")
		if w.v.then != 0 {
			t.Error("the second column is still there")
		}
	}
}

func TestHideColumns(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		w := open(t, theme, "drawers.csv", drawers, true)
		v := w.v
		x1, wide := v.colAt(1), v.widths[1]
		w.fromTitle(1, "Hide the column")
		if !v.hidden[1] || v.colAt(2) != x1 || v.widths[1] != 0 {
			t.Fatalf("hidden %v, the next is at %v and not %v", v.hidden, v.colAt(2), x1)
		}
		w.shows("Hidden columns")
		w.save("hidden-" + theme)

		// The keys and the clipboard go past it.
		w.click(w.at(0, 0))
		w.key(app.KeyEvent{Key: app.KeyRight})
		if v.to.col != 2 {
			t.Errorf("the key goes to column %d", v.to.col)
		}
		w.key(app.KeyEvent{Key: app.KeyLeft, Shift: true})
		text, _, _ := v.chosen(maxCopy)
		w.is("what is copied", text, "R1\t10k")
		w.key(app.KeyEvent{Key: app.KeyEnd})
		w.key(app.KeyEvent{Key: app.KeyRight})
		if v.to.col != 4 {
			t.Errorf("the last column is %d", v.to.col)
		}

		// The edge between the two belongs to the one that shows.
		x := v.colAt(2)
		if c := v.edgeAt(x, v.rect.Y+headH/2); c != 0 {
			t.Errorf("the edge is that of column %d", c)
		}
		w.fromTitle(0, "Hide the column")
		if c := v.edgeAt(v.colAt(2), v.rect.Y+headH/2); c != -1 {
			t.Errorf("at the left there is the edge of column %d", c)
		}
		w.fromTitle(4, "Hide the column")
		w.key(app.KeyEvent{Key: app.KeyHome})
		w.key(app.KeyEvent{Key: app.KeyHome})
		if v.to.col != 2 {
			t.Errorf("the first column is %d", v.to.col)
		}
		w.key(app.KeyEvent{Key: app.KeyEnd})
		if v.to.col != 3 {
			t.Errorf("the last column is %d", v.to.col)
		}

		// A new state of the file: a column stays hidden by its title.
		if err := v.Update([]byte("Maker,Part,New,Value,Qty,Due\nAlpha,R1,x,10k,3,2027-04-03\nBeta,R2,x,22k,4,2027-04-04\n")); err != nil {
			t.Fatal(err)
		}
		w.draw()
		if !v.hidden[0] || !v.hidden[1] || !v.hidden[5] || len(v.hidden) != 3 {
			t.Errorf("hidden after the change: %v", v.hidden)
		}

		w.press("Hidden columns")
		w.press("Show Maker")
		if v.hidden[0] || len(v.hidden) != 2 || v.widths[0] <= 0 {
			t.Errorf("hidden %v", v.hidden)
		}
		w.fromTitle(0, "Show the hidden columns")
		if len(v.hidden) != 0 || wide <= 0 {
			t.Errorf("hidden %v", v.hidden)
		}

		// One always shows.
		for range 9 {
			v.hide(v.step(0, 1, 0))
		}
		w.draw()
		if v.shownCols() != 1 {
			t.Errorf("%d columns show", v.shownCols())
		}
		// Where something is asked for in a hidden column, that shows.
		v.goTo(v.first(), 1)
		w.draw()
		if v.hidden[1] || v.to.col != 1 {
			t.Errorf("hidden %v, chosen %d", v.hidden, v.to.col)
		}
	}
}

// What is hidden is not added up, and columns that stay in view and merged cells
// draw without it.
func TestHiddenIsLeftOut(t *testing.T) {
	w := open(t, "light", "n.csv", "a,b,c,d\n1,10,100,1000\n2,20,200,2000\n", true)
	v := w.v
	v.on, v.from, v.to = true, cell{0, 0}, cell{1, 2}
	w.is("all", v.sum(), "6 numbers, sum 333")
	v.hide(1)
	w.draw()
	w.is("without b", v.sum(), "4 numbers, sum 303")
	v.keepTo(2)
	w.draw()
	if got := v.columnAt(v.colAt(2) + 3); got != 2 {
		t.Errorf("column %d", got)
	}
	v.hide(3)
	w.draw()
	if got := v.columnAt(v.rect.X + v.rect.W - 20); got != 2 {
		t.Errorf("beyond the last column there is %d", got)
	}
	if text, _, _ := v.chosen(maxCopy); strings.Contains(text, "10\t") {
		t.Errorf("copied: %q", text)
	}
}
