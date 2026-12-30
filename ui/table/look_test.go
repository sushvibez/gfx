//go:build linux || windows

package table

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/xlsx"
)

// boardSheet is a list with colours: a heading over all of it in dark blue, a
// group in pale blue, states in yellow, green and red, and one cell that is
// merged with the two below it.
func boardSheet(pane string) string {
	cell := func(row, col, style int, text string) string {
		at := xlsx.Place{Row: row - 1, Col: col}.Name()
		if text == "" {
			return fmt.Sprintf(`<c r="%s" s="%d"/>`, at, style)
		}
		return fmt.Sprintf(`<c r="%s" s="%d" t="inlineStr"><is><t>%s</t></is></c>`, at, style, text)
	}
	var out strings.Builder
	out.WriteString(pane + `<cols><col min="12" max="12" style="8"/></cols><sheetData><row r="1">`)
	for c, s := range []string{"No.", "Item", "State", "Remark"} {
		out.WriteString(cell(1, c, 7, s))
	}
	for c := 4; c < 12; c++ {
		out.WriteString(cell(1, c, 7, fmt.Sprintf("Shop with offer %d", c-3)))
	}
	out.WriteString(`</row><row r="2" s="8" customFormat="1">` + cell(2, 0, 8, "The drive, with all that belongs to it") + `</row>`)
	for r := 3; r <= 30; r++ {
		fmt.Fprintf(&out, `<row r="%d">`, r)
		out.WriteString(cell(r, 0, 0, fmt.Sprint(r-2)) + cell(r, 1, 0, fmt.Sprintf("Part number %d", r-2)))
		out.WriteString(cell(r, 2, 4+r%3, []string{"asked", "here", "missing"}[r%3]))
		if r == 3 {
			out.WriteString(cell(r, 3, 4, "for all three"))
		}
		for c := 4; c < 11; c++ {
			out.WriteString(cell(r, c, []int{0, 0, 0, 5, 4}[(r+c)%5], []string{"on request", "", "in two weeks"}[(r+c)%3]))
		}
		out.WriteString("</row>")
	}
	return out.String() + `</sheetData><conditionalFormatting sqref="A1:B2"/><mergeCells><mergeCell ref="D3:D5"/></mergeCells>`
}

const twoColumns = `<sheetViews><sheetView><pane xSplit="2" ySplit="1" state="frozen"/></sheetView></sheetViews>`

func TestLook(t *testing.T) {
	d := sheetOf(t, boardSheet(twoColumns))
	const yellow, green, blue = 0xFFFFF2CC, 0xFFE2EFDA, 0xFFDDEBF7
	for _, c := range []struct {
		r, c int
		fill xlsx.Color
	}{{2, 0, 0}, {1, 0, blue}, {1, 9, blue}, {3, 2, green}, {2, 3, yellow}, {3, 3, yellow}, {4, 3, yellow}, {5, 3, 0}, {7, 11, blue}} {
		if got := d.look(c.r, c.c).Fill; got != c.fill {
			t.Errorf("%d, %d: %08X, want %08X", c.r, c.c, uint32(got), uint32(c.fill))
		}
	}
	if d.sheet.hold != 2 || !strings.Contains(d.sheet.quiet, "by rules") {
		t.Errorf("%d columns, %q", d.sheet.hold, d.sheet.quiet)
	}
	if plain := sheetOf(t, rows("a|b\nc|d")); plain.sheet.colored != -1 || plain.sheet.quiet != "" {
		t.Errorf("%+v", plain.sheet)
	}
}

func TestColors(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		w, _ := openBook(t, theme, "states.xlsx", makeBook(t, [2]string{"States", boardSheet(twoColumns)}, [2]string{"Plain", rows("a|b\nc|d")}), true, nil)
		w.save("colours-" + theme)
		c := w.s.Colors()
		yellow := w.v.shade(w.v.data.look(2, 3), false)
		if yellow.back == c.Panel {
			t.Error("a colour does not show")
		}
		w.click(w.at(3, 3))
		w.save("colours-chosen-" + theme)
		w.press("Colours")
		if !w.v.white || w.v.shade(w.v.data.look(2, 3), false).back != c.Panel {
			t.Error("the colours show still")
		}
		w.save("colours-off-" + theme)
		w.press("Colours")
		if w.v.shade(w.v.data.look(2, 3), false) != yellow {
			t.Error("the colours don't come back")
		}
		w.press("Plain")
		if w.node("Colours") != nil {
			t.Error("a sheet without colours has a switch for them")
		}
	}
}

// TestHold: the first columns stay where they are while the others scroll, and
// clicks and keys go to what shows.
func TestHold(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		w, _ := openBook(t, theme, "states.xlsx", makeBook(t, [2]string{"States", boardSheet(twoColumns)}), true, nil)
		v := w.v
		if n, _ := v.holds(); n != 2 {
			t.Fatalf("%d columns stay", n)
		}
		before := v.colAt(1)
		v.scroll(300, 0)
		w.draw()
		w.save("hold-" + theme)
		if v.x != 300 || v.colAt(1) != before {
			t.Error("the second column does not stay")
		}
		_, wide := v.holds()
		border := v.rect.X + v.left + wide
		w.click(border-20, v.rect.Y+headH+2.5*rowH)
		w.is("in what stays", v.current(), "Part number 2")
		w.click(border+3, v.rect.Y+headH+2.5*rowH)
		if x := v.colAt(v.to.col); v.to.col < 2 || x+v.widths[v.to.col] < border || v.x > 300 {
			t.Errorf("column %d is chosen beside the border", v.to.col)
		}
		// The keys bring a column out from behind those that stay.
		v.x = 500
		w.draw()
		v.to, v.from = cell{2, 4}, cell{2, 4}
		w.key(app.KeyEvent{Key: app.KeyLeft})
		if v.to.col != 3 || v.colAt(3) < border-1 {
			t.Errorf("column %d begins at %v, the border is at %v", v.to.col, v.colAt(3), border)
		}
		x := v.x
		w.key(app.KeyEvent{Key: app.KeyHome})
		if v.to.col != 0 || v.x != x {
			t.Error("going to a column that stays scrolls")
		}

		// A sorted column and the edge of one, both among those that stay.
		v.x = 300
		w.click(v.colAt(1)+30, v.rect.Y+headH/2)
		if v.by != 1 {
			t.Errorf("sorted by %d", v.by)
		}
		w.drag(border-1, v.rect.Y+headH/2, border+39, v.rect.Y+headH/2, 1)
		if _, now := v.holds(); now != wide+40 {
			t.Errorf("%v wide, want %v", now, wide+40)
		}

		// The list of a column that stays, and of one that has scrolled.
		by := v.by
		v.scroll(300, 0)
		w.draw()
		w.openSign(1)
		w.save("hold-filter-" + theme)
		w.press("None")
		w.press("Clear")
		w.key(app.KeyEvent{Key: app.KeyEscape})
		col := v.columnAt(v.colAt(1) + v.widths[1] + 150)
		if col < 2 || v.x == 0 {
			t.Fatalf("column %d, scrolled by %v", col, v.x)
		}
		w.openSign(col)
		w.key(app.KeyEvent{Key: app.KeyEscape})
		if v.by != by || v.filters != nil {
			t.Errorf("sorted by %d, filters %v", v.by, v.filters)
		}

		// The user's word counts more than the file's.
		menu := func(col int, label string) {
			t.Helper()
			x, y := w.at(1, col)
			w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}})
			w.send([]app.MouseEvent{{Kind: app.MouseDown, Button: 3, X: x, Y: y}, {Kind: app.MouseUp, Button: 3, X: x, Y: y}})
			w.draw()
			w.save("hold-menu-" + theme)
			w.press(label)
		}
		v.scroll(-1e6, 0)
		w.draw()
		menu(0, "Keep in view up to this column")
		if n, _ := v.holds(); n != 1 {
			t.Errorf("%d columns stay", n)
		}
		menu(0, "Let all columns scroll")
		if n, _ := v.holds(); n != 0 {
			t.Errorf("%d columns stay", n)
		}
		v.keepTo(9)
		if n, wide := v.holds(); n == 0 || n >= 9 || wide > v.w*0.75 {
			t.Errorf("%d columns, %v of %v", n, wide, v.w)
		}
	}
}

// A file without a word about it can be held too.
func TestHoldFile(t *testing.T) {
	head, row := "Name", "a"
	for i := range 30 {
		head += fmt.Sprintf(",Column %d", i)
		row += ",some text"
	}
	w := open(t, "light", "wide.csv", head+"\n"+row+"\n", true)
	if n, _ := w.v.holds(); n != 0 {
		t.Errorf("%d columns stay", n)
	}
	w.v.keepTo(1)
	w.v.scroll(1e6, 0)
	w.draw()
	if p := w.v.parts(); len(p) != 2 || w.v.colAt(30)+w.v.widths[30] > w.v.rect.X+w.v.rect.W {
		t.Errorf("%+v", p)
	}
	w.shows("Table, 1 row, 31 columns")
}
