package workbench

import (
	"math"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// A file with a viewer that can stand Beside its text shows as its page, as
// text, or as both with a divider between them. The text is the one that is
// edited in either case; the page follows it. Both scroll together, by the place
// in the document.

// Follower is a DocumentView that can show a text while it is typed, beside it.
// Places are lines of the text, from 1, with a fraction.
type Follower interface {
	// Follow is Update for a text that is a little different: the place stays,
	// and so do pictures.
	Follow(data []byte) error
	// Place is where the page is, and whether the user has moved it since it was
	// last asked or told.
	Place() (line float64, moved bool)
	// ShowPlace goes to a place. caret is a line to keep in sight, 0 for none.
	ShowPlace(line float64, caret int)
}

const besideFile = "pages.json"

// beside is how the user has left files that have a page and a text.
type beside struct {
	Show string  `json:"show,omitempty"` // "text" or "both", "" for the page
	Part float32 `json:"part,omitempty"` // of the text, of the width or the height
}

func (b beside) mode() fileMode {
	switch b.Show {
	case "text":
		return asText
	case "both":
		return asBoth
	}
	return asPage
}

func (b beside) part() float32 {
	if !(b.Part > 0 && b.Part < 1) {
		return 0.5
	}
	return b.Part
}

func (s *Workbench) setBeside(b beside) {
	s.eachTheme(func(wb *Workbench) { wb.beside = b })
	if err := s.cfg.write(besideFile, b); err != nil {
		s.Say("Could not save the settings: " + err.Error())
	}
}

const (
	dividerW  = 7
	besideMin = 560       // a narrower pane has the page below the text
	halfMin   = 120       // of a half, where there is room
	followMax = 256 << 10 // the page of a longer text follows when it is saved
	followIn  = time.Second / 4
)

func (f *filePane) canSplit() bool {
	return f.viewer != nil && f.viewer.Beside && !f.binary && f.read && f.err == ""
}

func (f *filePane) pageShows() bool { return f.mode != asText }
func (f *filePane) textShows() bool { return f.mode != asPage }

// atPage reports whether keys are for the page.
func (f *filePane) atPage() bool { return f.mode == asPage || f.mode == asBoth && f.onPage }

// showText has the text in sight, beside the page if that is how it shows.
func (f *filePane) showText() {
	if f.mode == asBoth {
		f.onPage = false
		f.setMode(asBoth)
		return
	}
	f.setMode(asText)
}

// choose is the user's: other files open like this from now on.
func (f *filePane) choose(m fileMode) {
	if f.canSplit() {
		b := f.s.beside
		b.Show = map[fileMode]string{asText: "text", asBoth: "both"}[m]
		f.s.setBeside(b)
	}
	f.pageLeads = f.mode == asPage
	f.onPage = false
	f.setMode(m)
}

// pageActions are the three ways to show the file.
func (f *filePane) pageActions() []Action {
	tip := func(text string) string { return f.s.tipKeys(text, "page.both") }
	return []Action{
		{Icon: "image", Tip: "Show the " + f.viewer.Name, On: f.mode == asPage, Run: func() { f.choose(asPage) }},
		{Icon: "splitR", Tip: tip("Show the " + f.viewer.Name + " beside the text"), On: f.mode == asBoth, Run: func() { f.choose(asBoth) }},
		{Icon: "code", Tip: "Show the text", On: f.mode == asText, Run: func() { f.choose(asText) }}}
}

func (s *Workbench) pageCommands() []Command {
	front := func() *filePane {
		if h := s.panes[s.frontTab()]; h != nil {
			if f, ok := h.pane.(*filePane); ok && f.canSplit() {
				return f
			}
		}
		return nil
	}
	can := func() bool { return front() != nil }
	why := func() string { return "Open a file first that has a page and a text, such as Markdown" }
	to := func(m fileMode) func() {
		return func() {
			if f := front(); f != nil {
				if m == asBoth && f.mode == asBoth { // and back
					if m = asText; f.before == asPage {
						m = asPage
					}
				} else if m == asBoth {
					f.before = f.mode
				}
				f.choose(m)
			}
		}
	}
	return []Command{
		{ID: "page.show", Title: "Show the page", Icon: "image", Enabled: can, Why: why, Run: to(asPage)},
		{ID: "page.both", Title: "Page beside the text, or only one", Icon: "splitR", Keys: "Ctrl+Shift+M", Enabled: can, Why: why, Run: to(asBoth)},
		{ID: "page.text", Title: "Show the text", Icon: "code", Enabled: can, Why: why, Run: to(asText)},
	}
}

// ---- the page follows the text --------------------------------------------------

// tooLong reports whether the page waits for the text to be saved.
func (f *filePane) tooLong() bool {
	return f.mode == asBoth && f.page != nil && f.doc != nil && f.doc.Buffer().Text().Len() > followMax
}

// updatePage gives the page what the text has become: at once where only the page
// shows, and beside the text soon after a pause in the typing.
func (f *filePane) updatePage() {
	if f.doc == nil {
		return
	}
	state := f.doc.Buffer().State()
	if f.pageOf == state {
		return
	}
	if f.mode == asBoth && f.page != nil && !f.s.opts.Sync {
		now := time.Now()
		if f.tooLong() && f.doc.Dirty() {
			return
		}
		if f.typedOf != state {
			// A longer text takes longer to lay out.
			f.typedOf, f.due = state, now.Add(followIn+time.Duration(f.doc.Buffer().Text().Len()>>10)*4*time.Millisecond)
		}
		if left := f.due.Sub(now); left > 0 {
			if !f.waits {
				f.waits = true
				time.AfterFunc(left, func() { f.s.Post(func() { f.waits = false; f.s.Redraw() }) })
			}
			return
		}
	}
	f.pageE = ""
	if f.page != nil {
		var err error
		if p, ok := f.page.(Follower); ok && f.mode == asBoth {
			if err = p.Follow(f.contents()); err == nil && f.text != nil {
				line, _ := f.text.Caret()
				p.ShowPlace(f.text.Place(), line)
			}
		} else {
			err = f.page.Update(f.contents())
		}
		if err != nil {
			f.pageE = reason(err)
		}
	}
	f.pageOf = state
}

// scrolled reports whether the text is somewhere else than it was left.
func (f *filePane) scrolled() bool { return math.Abs(f.text.Scrolled()-f.textAt) > 0.5 }

// together has the half that the user has not moved show the same place as the
// other.
func (f *filePane) together() {
	p, ok := f.page.(Follower)
	if !ok || f.text == nil || f.pageE != "" {
		return
	}
	line, moved := p.Place()
	switch {
	case f.pageLeads:
		f.text.ShowPlace(line)
	case f.scrolled():
		caret := 0
		if f.doc != nil && f.pageOf != f.doc.Buffer().State() {
			caret, _ = f.text.Caret() // it is being typed in
		}
		p.ShowPlace(f.text.Place(), caret)
	case moved:
		f.text.ShowPlace(line)
	case f.fresh:
		p.ShowPlace(f.text.Place(), 0)
	}
	f.textAt, f.pageLeads, f.fresh = f.text.Scrolled(), false, false
}

// halves are the text and the page with the divider between them. h is their
// height.
func (f *filePane) halves(h float32) ui.Element {
	s, c := f.s, f.s.colors
	w := s.partW
	if w <= 0 {
		w = 2 * besideMin
	}
	low := w < besideMin
	all := w
	if low {
		all = h
	}
	all = max(all-dividerW, 2)
	least := min(halfMin, all/2)
	size := min(max(float32(math.Round(float64(all*s.beside.part()))), least), all-least)

	text, page := ui.Div().Col().Clip(), ui.Div().Col().Grow().Shrink().Clip()
	line := ui.Div().Shrink()
	if low {
		text.H(size)
		line.H(dividerW).CrossFill().Cursor(app.CursorNS).BorderTop(1, c.Line)
	} else {
		text.W(size).CrossFill()
		page.CrossFill()
		line.W(dividerW).CrossFill().Cursor(app.CursorEW).BorderLeft(1, c.Line)
	}
	line.HoverBg(c.HotBack).Access(ui.Access{Role: ui.RoleSeparator, Name: "Between text and page", Checked: -1, Expanded: -1})
	from := size
	line.OnDrag(func(dx, dy float32, phase ui.DragPhase) {
		moved := dx
		if low {
			moved = dy
		}
		if phase == ui.DragStart {
			f.dragFrom = from
		}
		b := s.beside
		b.Part = min(max(f.dragFrom+moved, least), all-least) / all
		if phase == ui.DragEnd {
			s.setBeside(b)
		} else if phase == ui.DragMove {
			s.beside = b
		}
		s.Redraw()
	})

	text.Children(f.text.View())
	partW, partH := s.partW, s.partH
	if low {
		s.partH = all - size
	} else {
		s.partW = all - size
	}
	if f.pageE != "" {
		page.Children(s.Empty("The "+f.viewer.Name+" cannot be shown.", f.pageE, "", nil))
	} else {
		page.Children(f.page.View())
	}
	s.partW, s.partH = partW, partH
	f.pageBox = page
	box := ui.Div().Grow().CrossFill().Shrink()
	if !low {
		box.Row()
	} else {
		box.Col()
	}
	return box.Children(text, line, page)
}

// pressed sees which half the user has pressed on: it gets the keys.
func (f *filePane) pressed(mouse []app.MouseEvent) {
	if f.mode != asBoth || f.pageBox == nil || f.text == nil {
		return
	}
	for _, m := range mouse {
		if m.Kind != app.MouseDown {
			continue
		}
		in := func(r ui.Rect) bool { return m.X >= r.X && m.X < r.X+r.W && m.Y >= r.Y && m.Y < r.Y+r.H }
		if in(f.pageBox.Rect()) {
			f.onPage = true
		} else if in(f.text.Rect()) {
			f.onPage = false
		}
	}
}

// keyBeside is HandleKey while both show: what only the text has, such as Find
// and Undo, goes there.
func (f *filePane) keyBeside(ev app.KeyEvent) bool {
	if f.page != nil && f.page.HandleKey(ev) {
		return true
	}
	if r := ev.Rune | 0x20; ev.Down && ev.Ctrl && !ev.Alt && (r == 'f' || r == 'g' || r == 'h' || r == 'z' || r == 'y') {
		f.onPage = false
		return f.text.HandleKey(ev)
	}
	return false
}
