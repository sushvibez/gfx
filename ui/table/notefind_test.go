//go:build linux || windows

package table

import (
	"fmt"
	"slices"
	"testing"

	"github.com/sushvibez/gfx/app"
)

func TestNotesWith(t *testing.T) {
	d := sheetOfBook(t, notedBook(t))
	first := d.Head() + 1
	for _, x := range []struct{ find, rows, alone string }{
		{"salt water", "[5]", "[5]"},    // in a reply
		{"steel", "[5]", "[]"},          // in the cell
		{"one. the long", "[4]", "[4]"}, // over the end of a line
		{"ONE", "[4 5]", "[4 5]"},       // capitals
		{"c", "[4 5 6 7 8]", "[6]"},     // in cells and in notes
		{"freight", "[10]", "[10]"},     // in an empty row
		{"pieces", "[]", "[]"},          // at a title
		{"anna berg", "[]", "[]"},       // who has written it
		{"nowhere", "[]", "[]"},
		{"", "[4 5 6 7 8 10]", "[]"},
	} {
		a := listed{data: d, from: first, find: x.find}
		rows := func(l []int32) string {
			out := []int{}
			for _, r := range l {
				out = append(out, d.Line(int(r)))
			}
			slices.Sort(out)
			return fmt.Sprint(out)
		}
		order := d.Order(first, -1, false, x.find)
		if got, alone := rows(order), rows(a.inNotes(order).alone); got != x.rows || alone != x.alone {
			t.Errorf("%q: rows %s, of them in a note only %s", x.find, got, alone)
		}
	}
	if n := sheetOf(t, rows("a|b")).notesWith("a"); n.cells != nil {
		t.Error("found in a note where there is none")
	}
}

// TestFindInNotes: a row that shows for its note says so, and its cell is
// marked.
func TestFindInNotes(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		w, _ := openBook(t, theme, "order.xlsx", notedBook(t), true, nil)
		w.key(app.KeyEvent{Ctrl: true, Rune: 'f'})
		w.write("one")
		w.is("rows", w.column(1), "Screw M6 x 20 Cover")
		w.shows("2 found in notes")
		if w.v.inNote(int(w.v.order[0]), 1) != 1 || w.v.inNote(int(w.v.order[1]), 2) != 2 || w.v.inNote(int(w.v.order[1]), 3) != -1 {
			t.Errorf("found in %v", w.v.noted.cells)
		}
		w.save("note-found-" + theme)
		for _, want := range []cell{{0, 1}, {1, 2}, {0, 1}} {
			w.press("2 found in notes")
			if !w.v.on || w.v.to != want {
				t.Errorf("went to %v, want %v", w.v.to, want)
			}
		}
		// In merged cells, and with a column that is out of view.
		w.v.q.SetText("")
		w.v.find = "both rows"
		w.v.hidden = map[int]bool{2: true}
		w.v.sort()
		w.draw()
		w.press("1 found in notes")
		if w.v.to != (cell{0, 2}) || w.v.hidden[2] || w.v.inNote(int(w.v.order[0]), 3) != 2 {
			t.Errorf("merged cells: %v, hidden %v", w.v.to, w.v.hidden)
		}
		w.v.find = ""
		w.v.sort()
		w.draw()
		if w.v.notedSays() != "" || len(w.v.order) != 6 {
			t.Errorf("it stays: %q, %d rows", w.v.notedSays(), len(w.v.order))
		}
	}
}
