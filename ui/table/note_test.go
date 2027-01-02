//go:build linux || windows

package table

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/core/xlsx"
	"github.com/sushvibez/gfx/ui"
)

// notedBook has a list of parts with old notes and threads.
func notedBook(t testing.TB) string {
	old := ""
	for _, n := range [][2]string{{"A1", "The list of the second order"}, {"D3", "Pieces, not packs"}, {"B4", "Anna Berg:\nThe short one.\n\nThe long one does not go under the cover."},
		{"D5", strings.Repeat("All of this has to be read before anything is ordered. ", 80)}, {"C7", "For both rows"}, {"H10", "Anna Berg:\nFreight is not in the sum"}} {
		old += `<comment ref="` + n[0] + `" authorId="0"><text><t>` + n[1] + `</t></text></comment>`
	}
	return makeBookWith(t, map[string]string{
		"xl/_rels/s0.xml.rels": `<Relationships><Relationship Id="a" Type="/comments" Target="c.xml"/><Relationship Id="b" Type="/threadedComment" Target="t.xml"/></Relationships>`,
		"xl/who.xml":           `<personList><person displayName="Anna Berg" id="1"/><person displayName="Ben Otieno" id="2"/></personList>`,
		"xl/c.xml":             `<comments><authors><author>Anna Berg</author></authors><commentList>` + old + `</commentList></comments>`,
		"xl/t.xml": `<ThreadedComments><threadedComment ref="C5" dT="2027-01-04T09:12:00" personId="2" id="a"><text>Is this the grade that we had last time?</text></threadedComment>` +
			`<threadedComment ref="C5" dT="2027-01-05T07:40:00" personId="1" id="b" parentId="a"><text>No, that was 304. This one holds up in salt water.</text></threadedComment>` +
			`<threadedComment ref="C5" dT="2027-01-05T08:02:00" personId="2" id="c" parentId="a"><text>Good, then it stays.</text></threadedComment>` +
			`<threadedComment ref="E6" dT="2027-01-06T10:00:00" personId="2" id="d" done="1"><text>Asked for a better price</text></threadedComment></ThreadedComments>`,
	}, [2]string{"Parts", `<sheetViews><sheetView><pane ySplit="3" state="frozen"/></sheetView></sheetViews>` + rows(`Order for the pump

No.|Part|Material|Qty|Price|Due
0:1|Screw M6 x 20|A2|1:24|0:0.12|2:46400
0:2|Cover|Steel 1.4404|1:1|0:48.5|2:46410
0:3|Seal|EPDM|1:2|0:3.2|2:46410
0:4|Shaft|42CrMo4, hardened|1:1|0:77|2:46420
0:5|Key|C45||0:0.9`) + `<mergeCells><mergeCell ref="C7:D7"/></mergeCells>`},
		[2]string{"Other", rows("a|b\nc|d")})
}

func TestNotesOfSheet(t *testing.T) {
	d := sheetOfBook(t, notedBook(t))
	got := ""
	for r := range d.Rows() {
		for c := range d.Cols {
			if n := d.Note(r, c); n != nil {
				got += fmt.Sprintf("%s %d %q\n", d.address(r, c), len(n.Remarks), n.Remarks[0].Text[:8])
			}
		}
	}
	want := `A1 1 "The list"
D3 1 "Pieces, "
B4 1 "The shor"
C5 3 "Is this "
D5 1 "All of t"
E6 1 "Asked fo"
C7 1 "For both"
D7 1 "For both"
H10 1 "Freight "
`
	if got != want {
		t.Errorf("got\n%s", got)
	}
	// The one in an empty row has a row, and the titles are found as before.
	if d.Rows() != 8 || d.Cols != 8 || d.Head() != 1 || d.Line(7) != 10 || len(d.notes()) != 0 {
		t.Errorf("%d rows, %d columns, titles in %d, %v", d.Rows(), d.Cols, d.Head(), d.notes())
	}
	if d := sheetOf(t, rows("a|b")); d.Note(0, 0) != nil {
		t.Error("a note where there is none")
	}
}

func sheetOfBook(t testing.TB, data string) *Data {
	t.Helper()
	b, err := xlsx.Open(t.Context(), []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	s, err := b.Read(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	return fromSheet(s)
}

func TestNotes(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		w, b := openBook(t, theme, "order.xlsx", notedBook(t), true, nil)
		box := func(what, want string) {
			t.Helper()
			got := ""
			var visit func(n *ui.AccessNode)
			visit = func(n *ui.AccessNode) {
				if n == nil {
					return
				}
				if strings.HasPrefix(n.Name, "Note: ") {
					got = n.Name
				}
				for _, c := range n.Children {
					visit(c)
				}
			}
			visit(w.c.UI().AccessTree())
			if want == "" && got != "" || want != "" && !strings.HasPrefix(got, "Note: "+want) {
				t.Errorf("%s: %q, want %q", what, got, want)
			}
		}
		over := func(row, col int) {
			x, y := w.at(row, col)
			w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}})
			w.draw()
		}
		key := func(k app.Key) { w.key(app.KeyEvent{Key: k}) }
		ask := func() { w.key(app.KeyEvent{Key: app.KeyF2, Shift: true}) }
		const thread = "Ben Otieno: Is this the grade that we had last time? / Anna Berg: No, that was 304. This one holds up in salt water. / Ben Otieno: Good, then it stays."

		box("at first", "")
		over(1, 2)
		box("on a thread", thread)
		w.save("note-thread-" + theme)
		if core.ExternalAnimating() {
			t.Error("frames are drawn while a note shows")
		}
		over(1, 1)
		box("on a cell without one", "")
		over(0, 1)
		box("an old one", "Anna Berg: The short one. ↵")
		w.save("note-old-" + theme)
		over(-1, 3)
		box("on a title", "Anna Berg: Pieces, not packs")
		over(1, 3)
		w.save("note-long-" + theme)
		over(3, 3)
		box("on merged cells", "Anna Berg: For both rows")
		over(2, 4)
		box("a resolved one", "Ben Otieno: Asked for a better price")
		w.save("note-done-" + theme)

		// A click takes the box away, and it stays away on this cell.
		x, y := w.at(2, 4)
		w.click(x, y)
		w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x + 2, Y: y}})
		w.draw()
		box("after a click", "")

		// The keyboard.
		x, y = w.at(0, 2)
		w.click(x, y)
		ask()
		box("a cell without one", "")
		key(app.KeyDown)
		box("only chosen", "")
		w.shows("Note")
		if n := w.node("Table, 6 rows, 8 columns"); n == nil || !strings.HasSuffix(n.Description, "Steel 1.4404. Note: "+thread) {
			t.Errorf("described as %+v", n)
		}
		ask()
		box("with Shift+F2", thread)
		w.save("note-key-" + theme)
		ask()
		box("once more", "")
		ask()
		key(app.KeyEscape)
		box("Escape", "")
		if !w.v.on {
			t.Error("Escape takes the choice away as well")
		}
		ask()
		key(app.KeyRight) // goes on to a cell with a long one
		box("the next cell", "")
		if w.v.to != (cell{1, 3}) {
			t.Errorf("chosen is %v", w.v.to)
		}
		ask()
		box("a long one and that of the title", "Anna Berg: All of this")
		w.save("note-both-" + theme)
		for range 40 {
			key(app.KeyDown)
		}
		if w.v.to.row != 1 || w.v.pin == nil || w.v.pin.scroll.Y == 0 || w.v.pin.scroll.Y != w.v.pin.scroll.MaxY() {
			t.Errorf("the keys do not move the text: %v %+v", w.v.to, w.v.pin)
		}
		w.click(600, 500)
		box("a click beside it", "")

		// With the mouse alone.
		w.press("Note")
		box("the button", "Anna Berg: All of this")
		key(app.KeyEscape)
		x, y = w.at(1, 2)
		w.drag(x, y, x, y, 3)
		w.press("Show the note")
		box("the menu", thread)
		b.show(1)
		w.draw()
		box("another sheet", "")
		b.show(0)
		w.draw()

		// The note goes with its cell, and the file's new contents end it.
		w.v.sortBy(1, true)
		w.draw()
		over(1, 2)
		box("sorted", "")
		w.is("the fifth", w.v.data.Cell(int(w.v.order[4]), 1), "Cover")
		over(4, 2)
		box("sorted", thread)
		if err := os.Remove(w.file); err != nil {
			t.Fatal(err)
		}
		w.put(makeBook(t, [2]string{"Parts", rows("No.|Part|Material|Qty|Price|Due|x|y\n1|2|3|4|5|6|7|8")}))
		w.s.Refresh()
		w.draw()
		box("changed", "")
	}
}

// What cannot be read is said, and the cells show.
func TestLostNotes(t *testing.T) {
	w, _ := openBook(t, "dark", "a.xlsx", makeBookWith(t, map[string]string{
		"xl/_rels/s0.xml.rels": `<Relationships><Relationship Id="a" Type="/comments" Target="c.xml"/></Relationships>`, "xl/c.xml": `<comments><comm`},
		[2]string{"One", rows("a|b\n1|2")}), true, nil)
	w.shows("Some of the notes at cells could not be read.")
	w.shows("Table, 1 row, 2 columns")
}
