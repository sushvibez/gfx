package table

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/core/xlsx"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// "Only rows with..." looks into the notes as well. A row that shows for its
// note alone would seem wrong, so that note's cell has a frame.

// noted is where the notes have the text that is looked for.
type noted struct {
	cells map[place]bool // as the file has them, not as merged cells show them
	rows  map[int32]bool
	alone []int32 // the rows that show for a note only, in the order they have
}

// notesWith are the notes with a text, which is in small letters already.
func (d *Data) notesWith(find string) (n noted) {
	if find == "" || d.sheet == nil {
		return n
	}
	for at, note := range d.sheet.remarks {
		if !remarked(note, find) {
			continue
		}
		if n.cells == nil {
			n.cells, n.rows = map[place]bool{}, map[int32]bool{}
		}
		n.cells[at], n.rows[at.row] = true, true
	}
	return n
}

func remarked(n *xlsx.Note, find string) bool {
	return slices.ContainsFunc(n.Remarks, func(r xlsx.Remark) bool {
		s := strings.ToLower(r.Text)
		// What is typed is one line.
		return strings.Contains(s, find) || strings.Contains(s, "\n") && strings.Contains(strings.Join(strings.Fields(s), " "), find)
	})
}

// inNotes is where the notes have the text that the rows of order were chosen
// for.
func (a listed) inNotes(order []int32) noted {
	find := a.seeks()
	n := a.data.notesWith(find)
	if len(n.rows) > 0 {
		for _, r := range order {
			if n.rows[r] && !a.data.has(int(r), find) {
				n.alone = append(n.alone, r)
			}
		}
	}
	return n
}

// inNote is the column of the cell's note with the text, -1 for none.
func (v *view) inNote(row, col int) int {
	if len(v.noted.cells) == 0 {
		return -1
	}
	m := merge{int32(col), int32(col)}
	if one, ok := v.data.span(row, col); ok {
		m = one
	}
	for c := m.from; c <= m.to; c++ {
		if v.noted.cells[place{int32(row), c}] {
			return int(c)
		}
	}
	return -1
}

// drawNote draws the sign of a cell's note, if it has one.
func (v *view) drawNote(r *render.Renderer2D, row, col int, x, y, w float32, back ui.RGBA) {
	n := v.data.Note(row, col)
	if n == nil {
		return
	}
	if v.inNote(row, col) >= 0 {
		r.Quad(x, y, w-1, rowH-1, ui.RGBA{}, 0, 2, v.s.Colors().Yellow)
	}
	v.drawMark(r, x+w-1, y, n, back)
}

// nextNoted goes to the next row that shows for its note, and begins again
// after the last.
func (v *view) nextNoted() {
	l := v.noted.alone
	if v.data == nil || len(l) == 0 {
		return
	}
	row := l[0]
	if v.on && v.to.row < len(v.order) {
		if i := slices.Index(l, v.order[v.to.row]); i >= 0 {
			row = l[(i+1)%len(l)]
		} else {
			is := make(map[int32]bool, len(l))
			for _, r := range l {
				is[r] = true
			}
			for _, r := range v.order[v.to.row+1:] {
				if is[r] {
					row = r
					break
				}
			}
		}
	}
	for c := range v.data.Cols {
		if v.noted.cells[place{row, int32(c)}] {
			v.goTo(int(row), c)
			return
		}
	}
}

// notedSays is for the foot and for a table that shows as something else.
func (v *view) notedSays() string {
	n := len(v.noted.alone)
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d found in notes", n)
}

func (v *view) notedButton(c workbench.Colors) ui.Element {
	s := v.notedSays()
	if s == "" {
		return nil
	}
	b := ui.Div().Row().Gap(4).ItemsCenter().PadXY(4, 2).Rounded(4).HoverBg(c.Hover).OnClick(v.nextNoted).Role(ui.RoleButton, s).
		Children(workbench.Icon("notes", 13, c.Yellow), v.small(s, c.Accent))
	return v.s.Tip(b, "In these rows only a note has the text; its cell has a frame. Click for the next one", "")
}
