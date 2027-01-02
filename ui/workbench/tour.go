package workbench

import (
	"math"
	"slices"
	"strconv"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

// Tour shows the user round the window: small cards, one after the other, each
// beside the thing that it is about. The window stays usable meanwhile, and the tour
// goes along when another project comes to the front.
type Tour struct {
	Name  string // what it is ("Tour"), for screen readers
	Steps []TourStep
	// Offer is a question before the first step; nil: it begins at once.
	Offer *TourOffer
	// Ended is called once: when the user has gone through (whole), or has ended it
	// before, also at the offer. It is not called when the window closes, or when
	// another tour takes its place. May be nil.
	Ended func(whole bool)
}

// TourOffer is the question whether to begin.
type TourOffer struct{ Title, Text, Yes, No string }

// TourStep is one card.
type TourStep struct {
	// Chapter is what it belongs to, in a tour that is long: those of one follow each
	// other. The card says it, and the user can skip the rest of it. "" for none.
	Chapter     string
	Title, Text string
	// Words are in place of Text, if they depend on how things are. Nil: Text.
	Words func(*Workbench) string
	// Picture is shown below the text, such as of what is not in sight now (see
	// ButtonPicture). Nil, and what gives nil: none.
	Picture func(*Workbench) *ui.DivEl
	Mark    string // a word before the title ("New"), "" for none
	// At are the places it is about (see Place). It points at the first one that is in
	// sight and leaves room for the card; a large one is best followed by a small one.
	// A tool whose icon has no room is the button with all of them.
	At []string
	// Show is a tool window or a tab that is shown for the step, "" for none. What was
	// there before comes back after it.
	Show string
	// Ready says whether the step makes sense now: else it is passed over. Nil: always.
	Ready func(*Workbench) bool
	// Do is a command that the card offers, Label its button ("" is its title). It
	// has no button while it can't be used.
	Do, Label string
}

// touring is a tour that goes on. It belongs to the whole window.
type touring struct {
	Tour
	at  int        // the step, -1 for the offer
	wb  *Workbench // that shows, for which the step was entered
	was string     // the tool window whose place Show took
	on  bool       // Show has shown it
	// front is the tab in whose place Show has brought another one, and focus what had
	// the keyboard then.
	front, focus string

	floating
	keys   bool // the card has the keyboard
	button int  // that Enter presses, of those drawn last
	runs   []func()
	box    *ui.DivEl
	h      float32 // as it was laid out last, 0 for a new one
	target dock.Rect
	placed bool // it points at target
	side   int
}

const (
	tourWidth = 340
	tourPad   = 14
	tourLine  = 3 // from the thing to the line around it
)

// StartTour begins a tour in place of one that goes on. It reports false when no
// step makes sense now.
func (s *Workbench) StartTour(t Tour) bool {
	s.leaveStep()
	s.tour = nil
	x := &touring{Tour: t, at: -1, wb: s, keys: true, button: -1}
	first := x.next(s, -1, 1)
	if first < 0 {
		return false
	}
	s.menu, s.bar, s.palette = nil, nil, nil
	s.tour = x
	if s.app != nil && s.app.UI != nil {
		s.app.UI.Focus(nil)
	}
	if t.Offer == nil {
		s.toStep(first)
	}
	s.Redraw()
	return true
}

// Touring is the title of the step that shows, or of the offer, and whether a tour
// goes on.
func (s *Workbench) Touring() (title string, on bool) {
	switch t := s.tour; {
	case t == nil:
		return "", false
	case t.at < 0:
		return t.Offer.Title, true
	default:
		return t.Steps[t.at].Title, true
	}
}

// TourAt is where the card is, as drawn last, and what it points at; ok is false when
// that is nothing. A program's tests can ask it about the program's own steps.
func (s *Workbench) TourAt() (card, thing dock.Rect, ok bool) {
	if s.tour == nil {
		return dock.Rect{}, dock.Rect{}, false
	}
	return s.tour.rect, s.tour.target, s.tour.placed
}

// CommandText is a command's title and its shortcut as the user has it ("" for
// none), for a text that names it.
func (s *Workbench) CommandText(id string) (title, keys string, ok bool) {
	c := s.commands[id]
	if c == nil {
		return "", "", false
	}
	return c.name(), s.keymap.Text(id), true
}

func (s *Workbench) endTour(whole bool) {
	t := s.tour
	if t == nil {
		return
	}
	s.leaveStep()
	s.tour = nil
	s.Redraw()
	if t.Ended != nil {
		t.Ended(whole)
	}
}

func (t *touring) ready(s *Workbench, i int) bool {
	return t.Steps[i].Ready == nil || t.Steps[i].Ready(s)
}

// next is the nearest step from i on that makes sense, -1 for none.
func (t *touring) next(s *Workbench, i, d int) int {
	for i += d; i >= 0 && i < len(t.Steps); i += d {
		if t.ready(s, i) {
			return i
		}
	}
	return -1
}

// nextChapter is the first step after the chapter of the one that shows, -1 for none.
func (t *touring) nextChapter(s *Workbench) int {
	here := t.Steps[t.at].Chapter
	for i := t.next(s, t.at, 1); i >= 0; i = t.next(s, i, 1) {
		if t.Steps[i].Chapter != here {
			return i
		}
	}
	return -1
}

// count says how far the tour is: in the chapter, if there are any, and which of them
// that is.
func (t *touring) count(s *Workbench) (k, n int, chapter string) {
	here, last := t.Steps[t.at].Chapter, ""
	c, chapters := 0, 0
	for i, x := range t.Steps {
		if i != t.at && !t.ready(s, i) {
			continue
		}
		if x.Chapter != last || chapters == 0 {
			chapters++
			last = x.Chapter
		}
		if x.Chapter == here {
			n++
			if i <= t.at {
				k++
			}
			c = chapters
		}
	}
	if here != "" && chapters > 1 {
		here += ", chapter " + strconv.Itoa(c) + " of " + strconv.Itoa(chapters)
	}
	return k, n, here
}

func (s *Workbench) toStep(i int) {
	t := s.tour
	s.leaveStep()
	t.at, t.wb, t.box, t.h, t.side, t.placed, t.button = i, s, nil, 0, -1, false, -1
	if id := t.Steps[i].Show; id != "" && s.known(id) && !s.Showing(id) {
		if g := s.layout.GroupOf(id); g != nil {
			t.front, t.focus = g.Active, s.focus
			s.Show(id)
		} else {
			side := s.layout.HomeOf(id)
			t.was = s.layout.Open[side]
			s.Show(id)
			t.on = side != "" && s.layout.Open[side] == id
		}
	}
	s.Redraw()
}

// leaveStep puts the tool window away that the step has shown, unless the user
// works in it, and brings back the tab that was in front.
func (s *Workbench) leaveStep() {
	t := s.tour
	if t == nil {
		return
	}
	if front := t.front; front != "" {
		t.front = ""
		id := t.Steps[t.at].Show
		if g := s.layout.GroupOf(id); t.wb == s && g != nil && g.Active == id && slices.Contains(g.Tabs, front) {
			g.Active = front
			s.layoutChanged()
			if s.focus == id && s.Showing(t.focus) {
				s.setFocus(t.focus)
			}
			s.focusShown()
		}
	}
	if !t.on {
		return
	}
	t.on = false
	id := t.Steps[t.at].Show
	side := s.layout.HomeOf(id)
	if t.wb != s || s.focus == id || side == "" || s.layout.Open[side] != id {
		return
	}
	if t.was != "" && s.known(t.was) && s.layout.HomeOf(t.was) == side {
		s.layout.Open[side] = t.was
		s.layoutChanged()
		s.focusShown()
		return
	}
	s.hide(id)
}

func (s *Workbench) tourNext() {
	if i := s.tour.next(s, s.tour.at, 1); i >= 0 {
		s.toStep(i)
	} else {
		s.endTour(true)
	}
}

func (s *Workbench) tourBack() {
	if i := s.tour.next(s, s.tour.at, -1); i >= 0 {
		s.toStep(i)
	}
}

// tourFrame follows what has changed in the window since the last frame.
func (s *Workbench) tourFrame() {
	t := s.tour
	if t == nil || s.hidden {
		return
	}
	if t.at >= 0 && !s.popup() {
		switch {
		case !t.ready(s, t.at):
			if i := t.next(s, t.at, 1); i >= 0 {
				s.toStep(i)
			} else if i := t.next(s, t.at, -1); i >= 0 {
				s.toStep(i)
			} else {
				s.endTour(false)
				return
			}
		case t.wb != s: // another project
			t.on, t.front = false, ""
			s.toStep(t.at)
		}
	}
	// What was laid out after the card was placed may be elsewhere.
	if at, placed := s.tourTarget(); placed != t.placed || placed && at != t.target || t.box != nil && t.box.Rect().H != t.h {
		s.Redraw()
	}
}

// ---- the keyboard and the pointer -----------------------------------------------------

func (s *Workbench) tourKey(ev app.KeyEvent) bool {
	t := s.tour
	if t == nil || !t.keys || s.popup() || ev.Ctrl || ev.Alt || ev.Key >= app.KeyF1 || ev.Key == app.KeyNone && ev.Rune == 0 {
		return false // a shortcut, or the key of one
	}
	if s.app != nil && s.app.UI != nil && s.app.UI.TextFocused() {
		t.keys = false
		s.Redraw()
		return false
	}
	n := len(t.runs)
	switch {
	case ev.Key == app.KeyEscape, ev.Key == app.KeyRight, ev.Key == app.KeyLeft, ev.Key == app.KeyTab, ev.Key == app.KeyEnter, ev.Rune == ' ':
		if !ev.Down {
			return true
		}
	default: // they write, or move in a pane
		if ev.Down {
			t.keys = false
			s.Redraw()
		}
		return false
	}
	switch {
	case ev.Key == app.KeyEscape:
		s.endTour(false)
	case ev.Key == app.KeyTab && n > 0:
		d := 1
		if ev.Shift {
			d = n - 1
		}
		t.button = (max(t.button, 0) + d) % n
		s.Redraw()
	case t.at >= 0 && ev.Key == app.KeyRight:
		if t.next(s, t.at, 1) >= 0 { // the last card ends with Enter
			s.tourNext()
		}
	case t.at >= 0 && ev.Key == app.KeyLeft:
		s.tourBack()
	case (ev.Key == app.KeyEnter || ev.Rune == ' ') && !ev.Repeat && t.button >= 0 && t.button < n:
		t.runs[t.button]()
	}
	return true
}

func (s *Workbench) overTour(x, y float32) bool {
	return s.tour != nil && s.tour.rect.Contains(x, y)
}

// tourMouse takes out what the panes must not see. A press decides who has the
// keyboard.
func (s *Workbench) tourMouse(mouse []app.MouseEvent) []app.MouseEvent {
	t := s.tour
	if t == nil || s.popup() {
		return mouse
	}
	for _, m := range mouse {
		if m.Kind == app.MouseDown {
			in := t.rect.Contains(m.X, m.Y)
			if in != t.keys {
				t.keys = in
				s.Redraw()
			}
			if !in {
				t.front = "" // they have begun to use what shows
			}
		}
	}
	return t.without(mouse)
}

// ---- the card -------------------------------------------------------------------------

// whole is the window as a room for cards.
func (s *Workbench) whole() dock.Rect { return dock.Rect{W: s.w, H: s.h} }

// inSight is the part of a place that is in the window.
func (s *Workbench) inSight(r dock.Rect) (dock.Rect, bool) {
	x0, y0, x1, y1 := max(r.X, 0), max(r.Y, 0), min(r.X+r.W, s.w), min(r.Y+r.H, s.h)
	return dock.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, x1-x0 >= 4 && y1-y0 >= 4
}

// tourTarget is what the step points at, if any of its places will do.
func (s *Workbench) tourTarget() (dock.Rect, bool) {
	t := s.tour
	if t.at < 0 {
		return dock.Rect{}, false
	}
	w, h := s.tourSize()
	for _, name := range t.Steps[t.at].At {
		r, ok := s.Place(name)
		if !ok && len(name) > 5 && name[:5] == "tool." && s.HasPlace(name) {
			r, ok = s.Place("tools")
		}
		if ok {
			r, ok = s.inSight(r)
		}
		if !ok {
			continue
		}
		if _, side := placeBeside(r, s.whole(), w, h, s.tourSide(r), true); side < 4 {
			return r, true
		}
	}
	return dock.Rect{}, false
}

// tourSide is the side where the card is, or is best: below or above what is in a
// line of the window, such as the title bar, so that it does not cover the rest of it.
// The icons at the sides are no line.
func (s *Workbench) tourSide(thing dock.Rect) int {
	line := thing.H <= max(titleH, headLine) && thing.X+thing.W > railW && thing.X < s.w-railW
	switch {
	case s.tour.side >= 0:
		return s.tour.side
	case thing.Y+thing.H <= titleH, line && thing.Y < s.h/2:
		return 2
	case thing.Y >= s.h-statusH, line:
		return 3
	}
	return -1
}

// tourSize is how large the card is. Before it was laid out its height is worked
// out from the text.
func (s *Workbench) tourSize() (w, h float32) {
	t := s.tour
	w = min(tourWidth, s.w-2*calloutGap)
	if t.h > 0 {
		return w, t.h
	}
	lines := math.Ceil(float64(s.textWidth(t.words(s)) * 1.1 / (w - 2*tourPad)))
	h = 2*tourPad + 24 + float32(lines)*18 + 3*10 + 28 + 28
	if t.at >= 0 && t.Steps[t.at].Chapter != "" {
		h += 18 + 10
	}
	if t.picture(s) != nil {
		h += 60 + 10
	}
	return w, h
}

func (t *touring) picture(s *Workbench) *ui.DivEl {
	if t.at < 0 || t.Steps[t.at].Picture == nil {
		return nil
	}
	return t.Steps[t.at].Picture(s)
}

func (t *touring) words(s *Workbench) string {
	if t.at < 0 {
		return t.Offer.Text
	}
	if x := t.Steps[t.at]; x.Words != nil {
		return x.Words(s)
	}
	return t.Steps[t.at].Text
}

func (s *Workbench) tourView(root *ui.DivEl) {
	t, c := s.tour, s.colors
	if t == nil {
		return
	}
	if t.box != nil && t.box.Rect().H > 0 && t.h != t.box.Rect().H {
		if t.h == 0 {
			s.Redraw() // once more, in its right size
		}
		t.h = t.box.Rect().H
	}
	w, h := s.tourSize()
	t.target, t.placed = s.tourTarget()
	if t.placed {
		t.rect, t.side = placeBeside(t.target, s.whole(), w, h, s.tourSide(t.target), true)
		r, _ := s.inSight(dock.Rect{X: t.target.X - tourLine, Y: t.target.Y - tourLine, W: t.target.W + 2*tourLine, H: t.target.H + 2*tourLine})
		root.Children(at(ui.Div().Size(r.W, r.H).Rounded(8).Border(2, c.Accent), r.X, r.Y))
		if x := joint(t.target, t.rect, t.side); x.W > 0 && x.H > 0 {
			root.Children(at(ui.Div().Size(x.W, x.H).Bg(c.Accent), x.X, x.Y))
		}
	} else { // it is about nothing in sight: low in the middle, off what stands there
		t.side = -1
		t.rect = dock.Rect{X: (s.w - w) / 2, Y: max(s.h-statusH-calloutGap-h, calloutGap), W: w, H: h}
	}
	t.rect.X, t.rect.Y = float32(math.Round(float64(t.rect.X))), float32(math.Round(float64(t.rect.Y)))
	t.box = s.tourCard(w)
	root.Children(at(t.box, t.rect.X, t.rect.Y))
}

// joint is the short line from a thing to the card at a side of it.
func joint(thing, card dock.Rect, side int) dock.Rect {
	mid := func(a0, a1, b0, b1 float32) float32 { // of what they have in common
		return (max(a0, b0)+min(a1, b1))/2 - 1
	}
	const long = calloutGap - tourLine
	switch side {
	case 0:
		return dock.Rect{X: card.X - long, Y: mid(thing.Y, thing.Y+thing.H, card.Y, card.Y+card.H), W: long, H: 2}
	case 1:
		return dock.Rect{X: card.X + card.W, Y: mid(thing.Y, thing.Y+thing.H, card.Y, card.Y+card.H), W: long, H: 2}
	case 2:
		return dock.Rect{X: mid(thing.X, thing.X+thing.W, card.X, card.X+card.W), Y: card.Y - long, W: 2, H: long}
	case 3:
		return dock.Rect{X: mid(thing.X, thing.X+thing.W, card.X, card.X+card.W), Y: card.Y + card.H, W: 2, H: long}
	}
	return dock.Rect{}
}

func (s *Workbench) tourCard(w float32) *ui.DivEl {
	t, c := s.tour, s.colors
	in := w - 2*tourPad
	title, _ := s.Touring()
	words := t.words(s)
	name, mark, of, chapter := t.Name+": "+title, "", "", ""
	if t.at >= 0 {
		mark = t.Steps[t.at].Mark
		k, n := 0, 0
		k, n, chapter = t.count(s)
		of = strconv.Itoa(k) + " of " + strconv.Itoa(n)
		name = t.Name + ", " + of + ": " + title
		if chapter != "" {
			name = t.Name + ", " + chapter + ", " + of + ": " + title
		}
	}
	box := ui.Div().Key("tour").Col().W(w).P(tourPad).Gap(10).Rounded(10).Bg(c.Popup).Border(1, c.PopupLine).Shadow(24, 0, 8, ui.RGBA{A: 0.4}).
		OnClick(func() {}). // else a click goes to what is under it
		Access(ui.Access{Role: ui.RoleGroup, Name: name, Description: words, Checked: -1, Expanded: -1})
	head := ui.Div().Row().W(in).Gap(8).ItemsCenter()
	if chapter != "" {
		box.Children(ui.Div().Row().W(in).Gap(8).ItemsCenter().Children(
			s.text(s.elide(chapter, in-s.textWidth(of)-8), c.Muted), ui.Div().Grow(), s.text(of, c.Muted)))
		of = ""
	}
	room := in - s.textWidth(of) - 8
	if mark != "" {
		head.Children(ui.Div().Row().H(18).PadXY(6, 0).Rounded(4).Border(1, c.Blue).ItemsCenter().Role(ui.RoleStaticText, mark).Children(ui.Text(mark, c.Blue).SizePx(11)))
		room -= s.textWidth(mark) + 20
	}
	head.Children(s.heading(s.elide(title, room/1.05)), ui.Div().Grow())
	if of != "" {
		head.Children(s.text(of, c.Muted))
	}
	box.Children(head, ui.Div().W(in).Role(ui.RoleStaticText, words).Children(ui.Wrapped(words, c.Text, in).SizePx(fontPx)))
	if p := t.picture(s); p != nil {
		box.Children(p.W(in))
	}

	t.runs = t.runs[:0]
	main := -1
	button := func(label string, kind int, run func()) ui.Element { // kind: 0 plain, 1 with a line, 2 filled
		i := len(t.runs)
		t.runs = append(t.runs, run)
		b := ui.Div().Row().H(28).PadXY(12, 0).Rounded(5).ItemsCenter().OnClick(run).Role(ui.RoleButton, label)
		fg := c.Text
		switch kind {
		case 0:
			b.PadXY(8, 0).HoverBg(c.Hover).PressBg(c.Press)
			fg = c.Muted
		case 1:
			b.Border(1, c.Outline).HoverBg(c.Hover).PressBg(c.Press)
		case 2:
			main = i
			b.Bg(c.Accent)
			fg = c.OnAccent
		}
		if t.keys && (t.button == i || t.button < 0 && kind == 2) {
			b.Border(2, c.Text) // Enter presses it
		}
		return b.Children(s.text(label, fg))
	}
	row := ui.Div().Row().W(in).Gap(8).ItemsCenter()
	if t.at < 0 {
		row.Children(button(t.Offer.No, 0, func() { s.endTour(false) }), ui.Div().Grow(), button(t.Offer.Yes, 2, func() {
			if i := t.next(s, -1, 1); i >= 0 {
				s.toStep(i)
			} else {
				s.endTour(true)
			}
		}))
	} else {
		x := t.Steps[t.at]
		if cmd := s.commands[x.Do]; cmd != nil && (cmd.Enabled == nil || cmd.Enabled()) {
			label := x.Label
			if label == "" {
				label = cmd.name()
			}
			box.Children(ui.Div().Row().W(in).Children(button(label, 1, func() { s.RunCommand(x.Do) })))
		}
		next := "Next"
		switch i := t.nextChapter(s); {
		case i >= 0:
			row.Children(button("Leave", 0, func() { s.endTour(false) }), button("Skip chapter", 0, func() { s.toStep(i) }))
		case t.next(s, t.at, 1) < 0:
			next = "Done"
		default:
			row.Children(button("Skip", 0, func() { s.endTour(false) }))
		}
		row.Children(ui.Div().Grow())
		if t.next(s, t.at, -1) >= 0 {
			row.Children(button("Back", 1, s.tourBack))
		}
		row.Children(button(next, 2, s.tourNext))
	}
	if t.button < 0 || t.button >= len(t.runs) {
		t.button = main
	}
	return box.Children(row)
}

// ---- the button that waits -------------------------------------------------------------

// TitleNote is a quiet button in the title bar that tells of something, such as
// what is new, and waits. A narrow window has room for its mark only.
type TitleNote struct {
	Label string
	Tip   string // "" for the label
	Run   func()
	Close func() // the x
}

// SetTitleNote shows it, whichever project shows, until it is called with nil.
func (w *Window) SetTitleNote(n *TitleNote) {
	w.note = n
	w.cur.wb.Redraw()
}

const noteWide = 900 // the least width of a window that has its label

func (s *Workbench) titleNoteWidth() float32 {
	switch {
	case s.win == nil || s.win.note == nil:
		return 0
	case s.w < noteWide:
		return 24 + 10
	}
	return 8 + signSize + 6 + s.textWidth(s.win.note.Label) + 4 + 18 + 3 + 10
}

func (s *Workbench) titleNote() ui.Element {
	if s.win == nil || s.win.note == nil || s.bar != nil {
		return nil // the menu's titles need the room
	}
	n, c := s.win.note, s.colors
	tip := n.Tip
	if tip == "" {
		tip = n.Label
	}
	b := ui.Div().Row().H(24).Rounded(6).ItemsCenter().HoverBg(c.Hover).PressBg(c.Press).OnClick(n.Run).Role(ui.RoleButton, n.Label)
	if s.w < noteWide {
		b.W(24).JustifyCenter().Children(s.Sign(News))
	} else {
		b.Padding(0, 3, 0, 8).Children(s.Sign(News), ui.Div().Size(6, 1), s.text(n.Label, c.Text), ui.Div().Size(4, 1),
			s.IconHover(ui.Div().Size(18, 18).Rounded(4).JustifyCenter().ItemsCenter(), false).OnClick(n.Close).
				Role(ui.RoleButton, "Close "+n.Label).Children(Icon("close", 14, c.Muted)))
	}
	return s.tip(s.spot("note", b), tip)
}
