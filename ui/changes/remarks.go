package changes

import (
	"math"
	"slices"

	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// Letters are what remarks are called: A to Z, then AA, AB and so on, for 0, 1, 2...
func Letters(n int) string {
	s := ""
	for n++; n > 0; n = (n - 1) / 26 {
		s = string(rune('A'+(n-1)%26)) + s
	}
	return s
}

// LetterSize is the height of a remark's sign.
const LetterSize = 20

// LetterWidth is how wide it is.
func LetterWidth(r *render.Renderer2D, f *render.Font, s string) float32 {
	w, _ := r.MeasureTextSize(f, s, 12)
	return max(LetterSize, float32(math.Ceil(float64(w+9))))
}

// LetterColor is that of a remark's sign: violet, which no kind of change has.
func LetterColor(c workbench.Colors, quiet bool) ui.RGBA {
	switch {
	case quiet:
		return c.Muted
	case c.Dark:
		return ui.RGB(0x8b5cf0)
	}
	return ui.RGB(0x7440d0)
}

// DrawLetter draws the sign of a remark about its middle: round, and with a
// point towards (tipX, tipY), each -1, 0 or 1. quiet is for one that is over.
// It looks like none of the signs of changes.
func DrawLetter(r *render.Renderer2D, f *render.Font, c workbench.Colors, s string, x, y, tipX, tipY float32, quiet, chosen bool) {
	col, ink := LetterColor(c, quiet), ui.RGB(0xffffff)
	if quiet {
		ink = c.Panel
	}
	w, h := LetterWidth(r, f, s)/2, float32(LetterSize)/2
	drop := func(m float32, col ui.RGBA) {
		r.FillRoundRect(x-w-m, y-h-m, 2*(w+m), 2*(h+m), h+m, col)
		if tipX != 0 && tipY != 0 {
			r.FillRoundRect(x+min(tipX*(w+m), 0), y+min(tipY*(h+m), 0), w+m, h+m, 2, col)
		}
	}
	if chosen {
		drop(3, c.Text)
	}
	drop(1.3, c.Panel)
	drop(0, col)
	tw, th := r.MeasureTextSize(f, s, 12)
	r.DrawTextSize(f, x-tw/2, y-th/2, s, ink, 12)
}

// Remark is what somebody has written at a place.
type Remark struct {
	ID    string
	Name  string // Letters
	Title string // the place
	Text  string
	More  []Said // what was said about it since
	State string
	Quiet bool // it is over
	Waits bool // for the user
}

// Said is something that somebody has said about a remark.
type Said struct{ Who, Text string }

func (r Remark) same(o Remark) bool {
	return r.ID == o.ID && r.Name == o.Name && r.Title == o.Title && r.Text == o.Text && r.State == o.State && r.Quiet == o.Quiet && r.Waits == o.Waits &&
		slices.Equal(r.More, o.More)
}

// Remarks is the part of the panel below the changes.
type Remarks struct {
	Head   string
	Hint   string // is said while there are none
	Chosen string // an ID
	Choose func(id string)
	// Send is the button's text, "" for no button, and Note stands above it.
	Send, Note string
	// Main says that the button is what is most likely wanted.
	Main   bool
	OnSend func()

	rows   []Remark
	list   ui.ListState
	reveal bool
	button *ui.DivEl
}

// SetRows sets what is listed.
func (l *Remarks) SetRows(rows []Remark) {
	if !slices.EqualFunc(rows, l.rows, Remark.same) {
		l.rows = rows
		l.list.ResetRows()
	}
}

// Reveal brings the chosen one into view.
func (l *Remarks) Reveal() { l.reveal = true }

// Button is where the button was, for a menu below it.
func (l *Remarks) Button() (r ui.Rect) {
	if l.button != nil {
		r = l.button.Rect()
	}
	return r
}

// View is for List.Below. room is the height of the whole panel.
func (l *Remarks) View(s *workbench.Workbench, room float32) ui.Element {
	c := s.Colors()
	box := ui.Div().Col().CrossFill().BorderTop(2, c.Line)
	box.Children(ui.Div().Row().CrossFill().H(30).PadXY(12, 0).ItemsCenter().Children(ui.Text(l.Head, c.Faint).SizePx(12).Truncate()))
	if len(l.rows) == 0 {
		box.Children(ui.Div().CrossFill().Padding(0, 12, 10, 12).Children(ui.Wrapped(l.Hint, c.Muted, Width-26).SizePx(12)))
	} else {
		if l.reveal {
			l.reveal = false
			if i := slices.IndexFunc(l.rows, func(r Remark) bool { return r.ID == l.Chosen }); i >= 0 {
				l.list.ScrollToRow(i)
			}
		}
		high := float32(0)
		for i := range l.rows {
			high += l.rows[i].high()
		}
		high = min(high, max(room*0.42, 130))
		box.Children(ui.List(&l.list, 62, len(l.rows), func(i int) ui.Element { return l.row(c, &l.rows[i]) }).Measured().H(high).AutoHideBar())
	}
	if l.Note != "" {
		box.Children(ui.Div().CrossFill().Padding(6, 12, 2, 12).Role(ui.RoleStaticText, l.Note).Children(ui.Wrapped(l.Note, c.Muted, Width-26).SizePx(12)))
	}
	l.button = nil
	if l.Send != "" {
		l.button = ui.Div().Row().H(26).PadXY(12, 0).Rounded(5).ItemsCenter().OnClick(l.OnSend).Role(ui.RoleButton, l.Send)
		fg := c.OnAccent
		if l.Main {
			l.button.Bg(c.Accent)
		} else {
			l.button.Border(1, c.Outline).HoverBg(c.Hover).PressBg(c.Press)
			fg = c.Text
		}
		box.Children(ui.Div().Row().CrossFill().Padding(8, 12, 10, 12).Children(l.button.Children(ui.Text(l.Send, fg).SizePx(13))))
	}
	return box
}

// high is about how high a row is; the list measures it.
func (r *Remark) high() float32 {
	lines := func(s string, most int) float32 { return float32(min((len([]rune(s))+39)/40, most)) * 18 }
	h := 8 + 18 + lines(r.Text, maxLines) + 17
	for _, m := range r.last() {
		h += 18 + lines(m.Text, maxMore)
	}
	return h
}

// last is what the list shows of More; the rest is behind a click.
func (r *Remark) last() []Said { return r.More[max(0, len(r.More)-3):] }

// maxLines is how much of a remark the list shows, maxMore of what was said since.
const maxLines, maxMore = 4, 3

func (l *Remarks) row(c workbench.Colors, r *Remark) ui.Element {
	id := r.ID
	title, text, state := c.Text, c.Text, c.Muted
	if r.Quiet {
		title, text = c.Muted, c.Muted
	}
	if r.Waits {
		state = c.Yellow
	}
	lines := ui.Div().Col().Grow().Shrink().Gap(1).Children(ui.Text(r.Title, title).SizePx(13).Bold().Truncate())
	if r.Text != "" {
		lines.Children(ui.Wrapped(r.Text, text, Width-64).SizePx(13).Lines(maxLines))
	}
	said := r.Text
	for _, m := range r.last() {
		lines.Children(ui.Text(m.Who, c.Faint).SizePx(12).Truncate(), ui.Wrapped(m.Text, text, Width-64).SizePx(13).Lines(maxMore))
		said += "\n" + m.Who + ": " + m.Text
	}
	lines.Children(ui.Text(r.State, state).SizePx(12).Truncate())
	row := ui.Div().Row().CrossFill().PadXY(10, 4).Gap(10).HoverBg(c.Hover).
		OnClick(func() {
			if l.Choose != nil {
				l.Choose(id)
			}
		}).
		Access(ui.Access{Role: ui.RoleListItem, Name: r.Name + ": " + r.Title, Description: said, Value: r.State, Selected: id == l.Chosen, Checked: -1, Expanded: -1})
	if id == l.Chosen {
		row.Bg(c.RowFocus)
	}
	return row.Children(ui.NewCanvasFont(24, 24, func(d *render.Renderer2D, f *render.Font, b ui.Rect) {
		DrawLetter(d, f, c, r.Name, b.X+b.W/2, b.Y+b.H/2, -1, 1, r.Quiet, false)
	}), lines)
}
