// Package results is a list of what core/search has found: grouped by file,
// with the matches marked, and with what would be put in their place.
//
//	v := results.New(results.Options{Style: style, Redraw: redraw, Open: open})
//	search.Run(ctx, request, func(f search.File) { post(func() { v.Add(f) }) })
//	... each frame: v.View()
//	... each key: v.HandleKey(ev)
//
// With Replacing on, each match and each file can be chosen or left out, and
// Files is what to give to search.Apply.
package results

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/search"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
)

// Style is how it looks.
type Style struct {
	Family string  // a registered font for the lines; the interface's own without it
	Size   float64 // 13 if zero

	Text, Muted         ui.RGBA
	Row, RowFocus       ui.RGBA // the selected row, without and with the keyboard
	Hover               ui.RGBA
	Found, Removed, New ui.RGBA // behind a match, one that goes, and what comes
	Bar                 ui.RGBA
}

// Options configures a View.
type Options struct {
	Style  Style
	Redraw func() // asks for a frame
	// Open is for a match that was chosen, by a click or Enter. path is the
	// file's, as search has it.
	Open func(path string, m search.Match)
	Copy func(string) // the clipboard of the text fields without it
	Menu func(x, y float32)
}

// View is the list. It belongs to the UI goroutine.
type View struct {
	// Replacing shows what each match would become, and boxes to choose.
	Replacing bool

	o      Options
	files  []search.File
	closed []bool
	rows   []row
	at     row // the selected one
	away   bool
	count  int
	list   ui.ListState
}

// row is a file, or with match >= 0 one of its matches.
type row struct{ file, match int }

// New makes an empty list.
func New(o Options) *View {
	if o.Redraw == nil {
		o.Redraw = func() {}
	}
	if o.Open == nil {
		o.Open = func(string, search.Match) {}
	}
	if o.Copy == nil {
		o.Copy = ui.CopyText
	}
	v := &View{o: o}
	v.SetStyle(o.Style)
	v.Clear()
	return v
}

// SetStyle changes how it looks.
func (v *View) SetStyle(s Style) {
	if s.Size == 0 {
		s.Size = 13
	}
	v.o.Style = s
}

// SetFocused says whether it has the keyboard, which it takes for granted.
func (v *View) SetFocused(on bool) { v.away = !on }

// Clear empties it, for another search.
func (v *View) Clear() {
	v.files, v.closed, v.rows, v.at, v.count = nil, nil, nil, row{-1, -1}, 0
	v.list.SetOffset(0)
	v.o.Redraw()
}

// Add puts a file at the end.
func (v *View) Add(f search.File) {
	f.Matches = slices.Clone(f.Matches) // Skip is changed here
	i := len(v.files)
	v.files, v.closed = append(v.files, f), append(v.closed, false)
	v.count += len(f.Matches)
	v.rows = append(v.rows, row{i, -1})
	for k := range f.Matches {
		v.rows = append(v.rows, row{i, k})
	}
	v.o.Redraw()
}

// Count is how many matches are listed, in how many files.
func (v *View) Count() (matches, files int) { return v.count, len(v.files) }

// Files is all of them as they are chosen now.
func (v *View) Files() []search.File { return v.files }

// Chosen is how many matches would be replaced.
func (v *View) Chosen() (n int) {
	for i := range v.files {
		n += v.chosen(i)
	}
	return n
}

func (v *View) chosen(file int) (n int) {
	for _, m := range v.files[file].Matches {
		if !m.Skip {
			n++
		}
	}
	return n
}

// Selected is the selected match, or the first of a selected file.
func (v *View) Selected() (path string, m search.Match, ok bool) {
	if v.at.file < 0 {
		return "", m, false
	}
	f := v.files[v.at.file]
	return f.Path, f.Matches[max(v.at.match, 0)], true
}

// Next opens the next match, or with -1 the one before, also of a file that
// is folded. After the last comes the first.
func (v *View) Next(step int) {
	if v.count == 0 {
		return
	}
	to := v.at
	if to.file < 0 {
		if to = (row{0, -1}); step < 0 {
			to = row{0, 0}
		}
	}
	n := len(v.files)
	if to.match += step; to.match < 0 {
		to.file = (to.file + n - 1) % n
		to.match = len(v.files[to.file].Matches) - 1
	} else if to.match >= len(v.files[to.file].Matches) {
		to = row{(to.file + 1) % n, 0}
	}
	v.fold(to.file, false)
	v.pick(to)
	v.open()
}

func (v *View) open() {
	if v.at.file >= 0 && v.at.match >= 0 {
		f := v.files[v.at.file]
		v.o.Open(f.Path, f.Matches[v.at.match])
	}
}

// ---- moving -------------------------------------------------------------------

func (v *View) index(r row) int {
	i, ok := slices.BinarySearchFunc(v.rows, r, func(a, b row) int {
		if a.file != b.file {
			return a.file - b.file
		}
		return a.match - b.match
	})
	if !ok {
		return -1
	}
	return i
}

func (v *View) pick(r row) {
	v.at = r
	if i := v.index(r); i >= 0 {
		v.list.ScrollToRow(i)
	}
	v.o.Redraw()
}

// fold closes or opens a file's part of the list.
func (v *View) fold(file int, closed bool) {
	if v.closed[file] == closed {
		return
	}
	v.closed[file] = closed
	i := v.index(row{file, -1}) + 1
	n := len(v.files[file].Matches)
	if closed {
		v.rows = slices.Delete(v.rows, i, i+n)
		if v.at.file == file {
			v.at.match = -1
		}
	} else {
		add := make([]row, n)
		for k := range add {
			add[k] = row{file, k}
		}
		v.rows = slices.Insert(v.rows, i, add...)
	}
	v.o.Redraw()
}

// choose takes a match, or a file with all of them, in or out.
func (v *View) choose(r row) {
	list := v.files[r.file].Matches
	if r.match >= 0 {
		list[r.match].Skip = !list[r.match].Skip
	} else {
		skip := v.chosen(r.file) == len(list)
		for k := range list {
			list[k].Skip = skip
		}
	}
	v.o.Redraw()
}

// HandleKey takes a key, reporting whether it used it: up and down, left and
// right to fold, Enter to open, Space to choose, Ctrl+C to copy.
func (v *View) HandleKey(ev app.KeyEvent) bool {
	if !ev.Down || ev.Alt || len(v.rows) == 0 {
		return false
	}
	if ev.Ctrl {
		if unicode.ToLower(ev.Rune) != 'c' {
			return false
		}
		if ev.Shift {
			v.o.Copy(v.text(0, len(v.files)))
		} else {
			v.copy()
		}
		return true
	}
	i := v.index(v.at)
	page := max(int(v.list.ViewH()/v.rowH())-1, 1)
	to := -1
	switch ev.Key {
	case app.KeyDown:
		to = i + 1
	case app.KeyUp:
		if to = i - 1; i < 0 {
			to = len(v.rows) - 1
		}
	case app.KeyPageDown:
		to = max(i, 0) + page
	case app.KeyPageUp:
		to = i - page
	case app.KeyHome:
		to = 0
	case app.KeyEnd:
		to = len(v.rows) - 1
	case app.KeyLeft:
		if i >= 0 && v.at.match < 0 {
			v.fold(v.at.file, true)
		} else if i >= 0 {
			v.pick(row{v.at.file, -1})
		}
		return true
	case app.KeyRight:
		switch {
		case i < 0 || v.at.match >= 0:
			return true
		case v.closed[v.at.file]:
			v.fold(v.at.file, false)
			return true
		}
		to = i + 1
	case app.KeyEnter:
		if i >= 0 && v.at.match < 0 {
			v.fold(v.at.file, !v.closed[v.at.file])
		}
		v.open()
		return true
	default:
		if ev.Rune == ' ' && v.Replacing && i >= 0 {
			v.choose(v.at)
			return true
		}
		return false
	}
	v.pick(v.rows[min(max(to, 0), len(v.rows)-1)])
	return true
}

// ---- copying --------------------------------------------------------------------

func (v *View) copy() {
	switch {
	case v.at.file < 0:
	case v.at.match < 0:
		v.o.Copy(v.text(v.at.file, v.at.file+1))
	default:
		v.o.Copy(line(v.files[v.at.file], v.at.match))
	}
}

func line(f search.File, k int) string {
	m := f.Matches[k]
	return fmt.Sprintf("%s:%d:%d: %s", f.Path, m.Line, m.Column, whole(m))
}

func whole(m search.Match) string {
	s := m.Text
	if m.CutBefore {
		s = "…" + s
	}
	if m.CutAfter {
		s += "…"
	}
	return s
}

func (v *View) text(from, to int) string {
	var b strings.Builder
	for _, f := range v.files[from:to] {
		for k := range f.Matches {
			b.WriteString(line(f, k))
			b.WriteByte('\n')
		}
		if f.More > 0 {
			fmt.Fprintf(&b, "%s: %d more\n", f.Path, f.More)
		}
	}
	return b.String()
}

// ---- drawing ----------------------------------------------------------------------

const (
	side   = 8
	arrowW = 16
	boxW   = 22
	barW   = 10
)

func (v *View) rowH() float32 { return math32.Round(float32(v.o.Style.Size) * 1.7) }

// View is the element, for this frame. It fills its box.
func (v *View) View() ui.Element {
	return ui.Div().Col().Grow().Shrink().CrossFill().Key(v).
		Access(ui.Access{Role: ui.RoleTree, Name: "Results", Checked: -1, Expanded: -1}).
		Children(ui.List(&v.list, v.rowH(), len(v.rows), v.row).Grow().Bars(barW, 4).BarColor(v.o.Style.Bar))
}

func (v *View) row(i int) ui.Element {
	r, st := v.rows[i], &v.o.Style
	f := &v.files[r.file]
	a := ui.Access{Role: ui.RoleTreeItem, Selected: r == v.at, Checked: -1, Expanded: -1}
	click := func() {}
	if r.match < 0 {
		a.Name = f.Path
		a.Description = matches(len(f.Matches) + f.More)
		a.Expanded = 1
		if v.closed[r.file] {
			a.Expanded = 0
		}
		click = func() { v.fold(r.file, !v.closed[r.file]) }
	} else {
		m := &f.Matches[r.match]
		a.Name = fmt.Sprintf("Line %d: %s", m.Line, whole(*m))
		if v.Replacing {
			a.Description = "Replaced with " + strconv.Quote(m.New)
		}
		click = v.open
	}
	if v.Replacing {
		a.Checked = 0
		if v.on(r) > 0 {
			a.Checked = 1
		}
	}
	box := ui.Div().Key(r).Row().H(v.rowH()).CrossFill().Clip().Access(a)
	switch {
	case r != v.at:
		box.HoverBg(st.Hover)
	case v.away:
		box.Bg(st.Row)
	default:
		box.Bg(st.RowFocus)
	}
	x := float32(side)
	if r.match >= 0 {
		x += arrowW
	}
	box.OnClick(func() { v.pick(r); click() })
	if v.o.Menu != nil {
		box.OnSecondaryClick(func() {
			v.pick(r)
			b := box.Rect()
			v.o.Menu(b.X+x, b.Y+b.H)
		})
	}
	if v.Replacing {
		left := x
		if r.match < 0 {
			left += arrowW
		}
		box.Children(ui.Div().W(left+boxW).CrossFill().Padding(0, 0, 0, left).OnClick(func() { v.pick(r); v.choose(r) }))
	}
	return box.Children(ui.NewCanvasFont(0, 0, func(r2 *render.Renderer2D, font *render.Font, _ ui.Rect) {
		b := box.Rect()
		v.draw(r2, font, b, r, x)
	}).Unclipped().Grow().CrossFill()) // it draws the whole row, which clips
}

func matches(n int) string {
	if n == 1 {
		return "1 match"
	}
	return fmt.Sprintf("%d matches", n)
}

// on is 0 for a row that is left out, 1 for some of a file and 2 for all.
func (v *View) on(r row) int {
	list := v.files[r.file].Matches
	if r.match >= 0 {
		if list[r.match].Skip {
			return 0
		}
		return 2
	}
	switch v.chosen(r.file) {
	case 0:
		return 0
	case len(list):
		return 2
	}
	return 1
}

// shown is a text for one line: a tab and what has no sign are a space.
func shown(s string) string {
	return strings.Map(func(q rune) rune {
		if unicode.IsControl(q) {
			return ' '
		}
		return q
	}, s)
}

func stroke(r *render.Renderer2D, c ui.RGBA, x0, y0, x1, y1, x2, y2 float32) {
	var p render.Path
	p.MoveTo(x0, y0)
	p.LineTo(x1, y1)
	p.LineTo(x2, y2)
	r.StrokePathAA(&p, 1.5, c)
}

func (v *View) draw(r *render.Renderer2D, font *render.Font, b ui.Rect, at row, x float32) {
	st := &v.o.Style
	if font == nil {
		return
	}
	font = font.AtSize(st.Size)
	code := r.NamedFont(st.Family, st.Size)
	if code == nil {
		code = font
	}
	h := font.FaceHeight()
	x += b.X
	y := b.Y + math32.Round((b.H-h)/2)
	text := func(f *render.Font, s string, c ui.RGBA) {
		r.DrawText(f, x, b.Y+math32.Round((b.H-f.FaceHeight())/2), s, c)
		x += f.TextWidth(s)
	}
	part := func(s string, c, back ui.RGBA) {
		r.FillRect(x, y-1, max(code.TextWidth(s), 2), h+2, back)
		text(code, s, c)
	}
	f := &v.files[at.file]
	if at.match < 0 { // the arrow
		cx, cy := x+arrowW/2-3, b.Y+b.H/2
		if v.closed[at.file] {
			stroke(r, st.Muted, cx-1, cy-4, cx+3, cy, cx-1, cy+4)
		} else {
			stroke(r, st.Muted, cx-4, cy-2, cx, cy+2, cx+4, cy-2)
		}
		x += arrowW
	}
	if v.Replacing {
		q := ui.Rect{X: x, Y: b.Y + math32.Round((b.H-13)/2), W: 13, H: 13}
		r.FillRoundRect(q.X, q.Y, q.W, q.H, 3, st.Muted)
		if on := v.on(at); on < 2 {
			r.FillRoundRect(q.X+1, q.Y+1, q.W-2, q.H-2, 2, st.Row)
			if on == 1 {
				r.FillRect(q.X+3, q.Y+6, 7, 1.5, st.Text)
			}
		} else {
			stroke(r, st.Row, q.X+3, q.Y+6.5, q.X+5.5, q.Y+9.5, q.X+10, q.Y+3.5)
		}
		x += boxW
	}
	if at.match < 0 {
		i := strings.LastIndexByte(f.Path, '/') + 1
		text(font, shown(f.Path[i:]), st.Text)
		x += 8
		if i > 0 {
			text(font, shown(f.Path[:i-1]), st.Muted)
			x += 8
		}
		n := strconv.Itoa(len(f.Matches))
		if f.More > 0 {
			n = fmt.Sprintf("%d, and %d not listed", len(f.Matches), f.More)
		}
		if f.Open {
			n += ", unsaved"
		}
		text(font, n, st.Muted)
		return
	}
	m := &f.Matches[at.match]
	// The numbers end at one place, as far as most files need it.
	num, room := strconv.Itoa(m.Line), code.TextWidth("00000")
	x += max(room-code.TextWidth(num), 0)
	text(code, num, st.Muted)
	x += 10
	if m.CutBefore {
		text(code, "…", st.Muted)
	}
	text(code, shown(m.Text[:m.Mark[0]]), st.Text)
	old := shown(m.Text[m.Mark[0]:m.Mark[1]])
	if v.Replacing && !m.Skip {
		part(old, st.Text, st.Removed)
		if m.New != "" {
			part(shown(m.New), st.Text, st.New)
		}
	} else {
		part(old, st.Text, st.Found)
	}
	text(code, shown(m.Text[m.Mark[1]:]), st.Text)
	if m.CutAfter {
		text(code, "…", st.Muted)
	}
}
