package workbench

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// The open projects are tabs in the title bar, in the order that the user
// gives them. With little room names are shortened, then only the avatars
// stay, and at last a menu has the rest.

const (
	ptabH      = 32
	ptabGap    = 2
	ptabAround = 8 + 18 + 6 + 6 + ptabEnd + 6 // what a tab with a name has beside that
	ptabEnd    = 16                           // of the sign, or the x
	ptabSmall  = 36                           // a tab with the avatar only
	ptabName   = 200                          // the longest name, and the shortest
	ptabLeast  = 44
	ptabButton = 28 // "+", and the arrow
	titleFree  = 70 // at least this much of the title bar moves the window
)

// projectDrag is a project's tab being carried to another place.
type projectDrag struct {
	p   *openProject // nil for none
	x0  float32
	on  bool           // it has travelled: a drag, not a click
	was []*openProject // the order before
}

// projectBox is where a project's tab was drawn.
type projectBox struct {
	p    *openProject
	x, w float32
}

// fitProjects shares the room out among tabs with names of these widths, of
// which front is the one that shows. It gives how wide each name may be, 0
// for the avatar only and -1 for a tab that has no place.
func fitProjects(names []float32, front int, room float32) []float32 {
	out := make([]float32, len(names))
	room -= ptabButton
	used := func(longest float32) (sum float32) {
		for i, n := range names {
			out[i] = min(n, longest)
			sum += out[i] + ptabAround + ptabGap
		}
		return sum
	}
	for w := float32(ptabName); w >= ptabLeast; w-- {
		if used(w) <= room {
			return out
		}
	}
	const small = ptabSmall + ptabGap
	clear(out)
	n := len(names)
	if left := room - float32(n)*small; left >= 0 {
		// The one that shows keeps its name for as long as it can.
		if w := min(names[front], left+ptabSmall-ptabAround); w >= min(ptabLeast, names[front]) {
			out[front] = w
		}
		return out
	}
	fit := max(int((room-ptabButton)/small), 1)
	for i := range out {
		if i >= fit || i == fit-1 && front >= fit {
			out[i] = -1
		}
	}
	out[front] = 0
	return out
}

// projectSign is a project's mark: what it waits with, its news, or that it is
// at work.
func (w *Window) projectSign(p *openProject) (string, Sign) {
	if text, x := w.sign(p.path); x != NoSign {
		return text, x
	}
	if p.path != "" && w.activity(p).Works {
		return "At work", Works
	}
	return "", NoSign
}

// projectTabs are the open projects, and the button that opens another.
func (s *Workbench) projectTabs(room float32) ui.Element {
	w := s.win
	list := []*openProject{{path: s.project, wb: s}} // a workbench by itself has one
	front := 0
	if w != nil {
		list = w.list
		front = max(slices.Index(list, w.cur), 0)
		w.boxes = w.boxes[:0]
	}
	names := make([]float32, len(list))
	for i, p := range list {
		names[i] = s.nameWidth(tabName(p))
	}
	row := ui.Div().Row().H(titleH).Gap(ptabGap).ItemsCenter()
	x := s.projectsX()
	var rest []*openProject
	for i, width := range fitProjects(names, front, room) {
		if width < 0 {
			rest = append(rest, list[i])
			continue
		}
		full := float32(ptabSmall)
		if width > 0 {
			full = width + ptabAround
		}
		row.Children(s.projectTab(list[i], width, full, i == front))
		if w != nil {
			w.boxes = append(w.boxes, projectBox{list[i], x, full})
		}
		x += full + ptabGap
	}
	if len(rest) > 0 {
		row.Children(s.moreProjects(rest))
	}
	var plus *ui.DivEl
	plus = s.button("plus", "Open another project", ptabButton-ptabGap, s.colors.Icon, func() {
		r := plus.Rect()
		s.projectMenu(r.X, r.Y+r.H+4)
	})
	return row.Children(plus)
}

func tabName(p *openProject) string {
	if p.path == "" {
		return "No folder open"
	}
	return filepath.Base(p.path)
}

// nameWidth is a name's width in a tab. The one that shows is a little
// heavier, and keeps that room when another does.
func (s *Workbench) nameWidth(name string) float32 { return s.textWidth(name)*1.05 + 2 }

func (s *Workbench) projectTab(p *openProject, width, full float32, front bool) ui.Element {
	c, w := s.colors, s.win
	name := tabName(p)
	b := ui.Div().Key("project "+p.path).AnchorMode().Size(full, ptabH).Rounded(6).Clip()
	fg := c.Muted
	switch {
	case w != nil && w.carried.on && w.carried.p == p:
		b.Bg(c.DropFill)
		fg = c.Text
	case front:
		b.Bg(c.Hover)
		fg = c.Text
	default:
		b.HoverBg(c.Hover)
	}
	b.PressBg(c.Press)
	text, sign := "", NoSign
	if w != nil {
		text, sign = w.projectSign(p)
	}
	b.Access(ui.Access{Role: ui.RoleTab, Name: "Project " + name, Description: text, Selected: front, Checked: -1, Expanded: -1})

	pic := ui.Element(Icon("files", 18, fg))
	if p.path != "" {
		pic = s.avatar(name, 18)
	}
	if width == 0 {
		b.Children(at(pic, (full-18)/2, (ptabH-18)/2))
		if sign != NoSign {
			b.Children(at(ui.Div().Size(signSize+4, signSize+4).Rounded((signSize+4)/2).Bg(c.Back).JustifyCenter().ItemsCenter().
				Children(s.Sign(sign)), full-signSize-5, 1))
		}
	} else {
		label := s.text(s.elide(name, width/1.05), fg)
		if front {
			label.FontFamily(familySemibold)
		}
		line := ui.Div().Row().Size(full, ptabH).Padding(0, 6, 0, 8).Gap(6).ItemsCenter().Children(pic, label, ui.Div().Grow())
		end := ui.Div().Size(ptabEnd, ptabEnd).Rounded(4).JustifyCenter().ItemsCenter()
		over := w != nil && w.overTab == p && !s.popup()
		if p.path != "" && (over || front && sign == NoSign) {
			s.IconHover(end, false).OnClick(func() { s.closeProject(p) }).Role(ui.RoleButton, "Close project "+name).
				Children(Icon("close", 14, c.Muted))
		} else {
			end.Children(s.Sign(sign))
		}
		b.Children(at(line.Children(end), 0, 0))
	}
	if front {
		b.Children(at(ui.Div().Size(full-16, 2).Rounded(1).Bg(c.Accent), 8, ptabH-2))
	}

	if w != nil {
		b.OnClick(func() {
			if err := w.show(p); err != nil {
				w.cur.wb.Say(err.Error())
			}
		}).OnHoverChanged(func(on bool) {
			switch {
			case on && w.overTab != p:
				w.overTab = p
			case !on && w.overTab == p:
				w.overTab = nil
			default:
				return
			}
			s.Redraw()
		}).OnPointer(func(x, _ float32, ph ui.DragPhase) { w.carry(p, x, ph) })
	}
	b.OnSecondaryClick(func() {
		if items := s.projectTabMenu(p); len(items) > 0 {
			r := b.Rect()
			s.OpenMenu(r.X, r.Y+r.H+4, items)
		}
	})
	if w != nil && w.carried.on {
		return b
	}
	more := []string{p.path}
	if text != "" {
		more = append(more, text)
	}
	if w != nil && len(w.list) > 1 {
		if next, last := s.keymap.Text("project.next"), s.keymap.Text("project.previous"); next != "" && last != "" {
			more = append(more, "Next project "+next+", previous "+last)
		}
	}
	return s.tipMore(b, name, strings.TrimSpace(strings.Join(more, "\n")))
}

// moreProjects is the arrow that has the projects without a place.
func (s *Workbench) moreProjects(rest []*openProject) ui.Element {
	w := s.win
	tip, sign := "More projects", NoSign
	for _, p := range rest {
		switch _, x := w.sign(p.path); {
		case x == Waits:
			sign, tip = x, "More projects: one waits for you"
		case x == News && sign == NoSign:
			sign, tip = x, "More projects: one has news"
		}
	}
	var b *ui.DivEl
	b = s.button("down", tip, ptabButton-ptabGap, s.colors.Icon, func() {
		r := b.Rect()
		s.restMenu(r.X, r.Y+r.H+4, rest)
	})
	if sign == NoSign {
		return b
	}
	return ui.Div().AnchorMode().Size(ptabButton-ptabGap, ptabH).Children(at(b, 0, (ptabH-ptabButton+ptabGap)/2), at(s.Sign(sign), ptabButton-ptabGap-signSize-1, 2))
}

// restMenu lists projects, each with an x. It stays while some are closed
// from it.
func (s *Workbench) restMenu(x, y float32, list []*openProject) {
	w := s.win
	var items []MenuItem
	for _, p := range list {
		it := MenuItem{Label: nameOf(p.path), Avatar: nameOf(p.path), Detail: filepath.Dir(p.path), Run: func() {
			if err := w.show(p); err != nil {
				w.cur.wb.Say(err.Error())
			}
		}, Close: func() {
			w.cur.wb.closeMenu()
			done := false
			w.close([]*openProject{p}, func() { done = true })
			if done { // without a question
				w.cur.wb.restMenu(x, y, slices.DeleteFunc(slices.Clone(list), func(q *openProject) bool { return q == p }))
			}
		}}
		it.Note, it.Sign = w.projectSign(p)
		items = append(items, it)
	}
	if len(items) > 0 {
		s.OpenMenu(x, y, items)
	}
}

// closeProject is the x, or the middle button.
func (s *Workbench) closeProject(p *openProject) {
	if s.win == nil {
		s.OpenProject("")
		return
	}
	s.win.CloseProject(p.path)
}

func (s *Workbench) projectTabMenu(p *openProject) []MenuItem {
	w := s.win
	if p.path == "" {
		return nil
	}
	items := []MenuItem{{Label: "Close", Icon: "close", Run: func() { s.closeProject(p) }}}
	if w != nil {
		others := slices.DeleteFunc(slices.Clone(w.list), func(q *openProject) bool { return q == p || q.path == "" })
		it := MenuItem{Label: "Close others", Run: func() { w.close(others, nil) }}
		if len(others) == 0 {
			it.Disabled, it.Why = true, "No other is open"
		}
		items = append(items, it)
		if _, idle := w.split(others); len(idle) > 0 && w.o.Activity != nil {
			items = append(items, MenuItem{Label: "Close others with nothing running", Run: func() { w.close(idle, nil) }})
		}
		items = append(items, MenuItem{})
		if w.o.Rename != nil {
			items = append(items, MenuItem{Label: "Rename project...", Run: func() { w.o.Rename(p.path) }})
		}
	} else {
		items = append(items, MenuItem{})
	}
	return append(items, MenuItem{Label: "Project properties...", Icon: "info", Run: func() {
		if w != nil {
			if err := w.show(p); err != nil {
				w.cur.wb.Say(err.Error())
				return
			}
		}
		p.wb.projectProperties()
	}}, MenuItem{Label: showLabel(), Icon: "files", Run: func() { s.ShowOutside(p.path) }})
}

// ---- moving one ---------------------------------------------------------------

func (w *Window) carry(p *openProject, x float32, ph ui.DragPhase) {
	d := &w.carried
	switch ph {
	case ui.DragStart:
		if !w.cur.wb.popup() {
			*d = projectDrag{p: p, x0: x, was: slices.Clone(w.list)}
		}
	case ui.DragMove:
		if d.p != p || !d.on && max(x-d.x0, d.x0-x) < dragSlop {
			return
		}
		d.on = true
		w.carryTo(p, x)
		w.cur.wb.Redraw()
	case ui.DragEnd:
		moved := d.on && !slices.Equal(d.was, w.list)
		*d = projectDrag{}
		if moved {
			w.changed()
		}
		w.cur.wb.Redraw()
	}
}

// carryTo has a tab change places with its neighbours for as long as the
// pointer is past the middle of one.
func (w *Window) carryTo(p *openProject, x float32) {
	boxes := slices.Clone(w.boxes)
	i := slices.IndexFunc(boxes, func(b projectBox) bool { return b.p == p })
	if i < 0 {
		return
	}
	swap := func(j int, after bool) {
		q := boxes[j].p
		w.list = slices.DeleteFunc(slices.Clone(w.list), func(o *openProject) bool { return o == p })
		at := slices.Index(w.list, q)
		if after {
			at++
		}
		w.list = slices.Insert(w.list, at, p)
		left := min(boxes[i].x, boxes[j].x)
		boxes[i], boxes[j] = boxes[j], boxes[i]
		a, b := min(i, j), max(i, j)
		boxes[a].x = left
		boxes[b].x = left + boxes[a].w + ptabGap
		i = j
	}
	for i+1 < len(boxes) && x > boxes[i+1].x+boxes[i+1].w/2 {
		swap(i+1, true)
	}
	for i > 0 && x < boxes[i-1].x+boxes[i-1].w/2 {
		swap(i-1, false)
	}
	w.boxes = boxes
}

// cancelCarry puts a tab back that is being carried.
func (w *Window) cancelCarry() bool {
	d := w.carried
	w.carried = projectDrag{}
	if !d.on {
		return false
	}
	w.list = slices.DeleteFunc(slices.Clone(d.was), func(p *openProject) bool { return !slices.Contains(w.list, p) })
	w.cur.wb.Redraw()
	return true
}

// middle closes the project on whose tab the middle button is pressed and let
// go.
func (w *Window) middle(m app.MouseEvent) {
	var on *openProject
	if m.Y < titleH && w.cur.wb.bar == nil {
		for _, b := range w.boxes {
			if m.X >= b.x && m.X < b.x+b.w && b.p.path != "" {
				on = b.p
			}
		}
	}
	if m.Kind == app.MouseDown {
		w.pressed = on
		return
	}
	if p := w.pressed; p != nil && p == on {
		w.Post(func() { w.CloseProject(p.path) }) // not amid a frame's input
	}
	w.pressed = nil
}

// ---- the room for them ------------------------------------------------------------

// projectsX is where the first tab begins.
func (s *Workbench) projectsX() float32 {
	x := float32(10 + railBtn + 10)
	if s.logo() != nil {
		x += logoSize + 10
	}
	return x
}

// projectsRoom is how much of the title bar the tabs may take. What stands
// beside them stays: branch is the width of the branch there, or 0.
func (s *Workbench) projectsRoom(branch float32) float32 {
	room := s.w - s.projectsX() - titleFree
	if branch > 0 {
		room -= 10 + branch
	}
	room -= 2*railBtn + 10 + 10 + 3*46 // search, settings, the window's own
	if w := s.win; w != nil && w.button != nil {
		b := w.button
		room -= 16 + 10
		if b.Icon != "" {
			room -= 14 + 5
		}
		if s.w >= 760 || b.Icon == "" {
			room -= s.textWidth(b.Label)
		}
	}
	room -= s.titleNoteWidth()
	if title, _, _, ok := s.toStart(); ok && s.w >= 600 {
		room -= railBtn + 9 + 10
		if s.w >= 760 {
			room -= pillAround + min(s.textWidth(title), 200) + 4
		}
		if s.runs != nil && s.toStop() != "" {
			room -= railBtn + 4
		}
	}
	return room
}

// pillAround is what a pill of the title bar with an icon and an arrow has
// beside its text.
const pillAround = 8 + 16 + 6 + 6 + 16 + 6
