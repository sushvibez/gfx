package workbench

import (
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"

	"github.com/sushvibez/gfx/ui/dock"
)

// Metrics of the frame, logical pixels, matching a current desktop IDE.
const (
	titleH   = 42
	statusH  = 30
	railW    = 40
	railBtn  = 30
	railStep = 40
	radius   = 10
	fontPx   = 13
	headerH  = dock.TabStrip
	tabH     = 27
	tabMin   = 74
	tabMax   = 240
)

// Font families registered by setFonts.
const (
	familySemibold = "workbench-semibold"
	// FamilyCode is JetBrains Mono when the program has it (see
	// WindowOptions), for code and terminals.
	FamilyCode = "workbench-code"
)

// at places an element at a window position in an anchor container.
func at(el ui.Element, x, y float32) ui.Element {
	return ui.Anchored(el, "", ui.Anchors{X: x, Y: y, HasX: true, HasY: true})
}

func (s *Workbench) text(t string, c ui.RGBA) *ui.TextEl { return ui.Text(t, c).SizePx(fontPx) }
func (s *Workbench) heading(t string) *ui.TextEl {
	return ui.Text(t, s.colors.Text).SizePx(fontPx).FontFamily(familySemibold)
}

// textWidth measures a label in the interface font.
func (s *Workbench) textWidth(t string) float32 {
	if s.app == nil || s.app.Font == nil {
		return float32(len([]rune(t))) * 7 // no renderer: about right
	}
	return s.app.Font.TextWidth(t) * fontPx / float32(s.app.Font.Size())
}

// elide shortens a label to a width.
func (s *Workbench) elide(t string, w float32) string {
	if s.textWidth(t) <= w {
		return t
	}
	r := []rune(t)
	for len(r) > 0 && s.textWidth(string(r)+"…") > w {
		r = r[:len(r)-1]
	}
	return strings.TrimRight(string(r), " ") + "…"
}

// button is a square icon button.
func (s *Workbench) button(name, tip string, size float32, c ui.RGBA, run func()) *ui.DivEl {
	b := ui.Div().Size(size, size).Rounded(6).JustifyCenter().ItemsCenter().
		HoverBg(s.colors.Hover).PressBg(s.colors.Press).OnClick(run).Role(ui.RoleButton, tip).
		Children(Icon(name, 18, c))
	return s.tip(b, tip)
}

// tipOpts: a tip shows after a rest, as in other desktop programs, and stays
// until the pointer leaves: a timeout would draw every frame until it ends.
var tipOpts = ui.ToolTipOpts{Delay: 700 * time.Millisecond}

// tipKey names a tip: its text, and the part of the window it is in, since
// every panel has an Options button.
type tipKey struct{ part, text string }

// tipState is a tip's state and the build that last had its element.
type tipState struct {
	ui.ToolTipState
	build uint64
}

func (s *Workbench) tip(b *ui.DivEl, text string) *ui.DivEl {
	if text == "" || s.drag.on || s.popup() {
		return b
	}
	k := tipKey{s.part, text}
	st := s.tips[k]
	if st == nil {
		st = &tipState{}
		s.tips[k] = st
	}
	st.build = s.build
	return st.Attach(b, text, tipOpts)
}

// dropTips forgets the tips whose elements this build does not have. One
// that is still waiting to show would ask for frames for ever.
func (s *Workbench) dropTips() {
	for k, st := range s.tips {
		if st.build != s.build {
			st.Due(false, tipOpts)
			delete(s.tips, k)
		}
	}
}

// arrange fits the layout into the window as it is now.
func (s *Workbench) arrange() dock.Arrangement {
	area := dock.Rect{X: railW, Y: titleH, W: max(s.w-2*railW, 1), H: max(s.h-titleH-statusH, 1)}
	return s.layout.Arrange(area, s.known, s.focus)
}

// View builds the window. The runner calls it every frame it draws.
func (s *Workbench) View() ui.Element {
	s.rev.Get()
	if s.app != nil && s.app.W > 0 {
		s.w, s.h = float32(s.app.W), float32(s.app.H)
	}
	c := s.colors
	s.arr = s.arrange()
	clear(s.tabRects)
	s.build++
	s.part, s.partW = "", 0
	defer s.dropTips()
	root := ui.Div().Key(s).AnchorMode().Size(s.w, s.h).Bg(c.Back).Clip()
	s.projectGlow(root)
	root.Children(at(s.titleBar(), 0, 0))
	s.rails = s.rails[:0]
	s.leftRail(root)
	s.rightRail(root)
	for _, p := range s.arr.Panels {
		s.part, s.partW = "panel "+string(p.Slot), p.Rect.W
		root.Children(at(s.panel(p), p.Rect.X, p.Rect.Y))
	}
	for _, g := range s.arr.Groups {
		s.part, s.partW = "group "+strconv.Itoa(g.Node.ID), g.Rect.W
		root.Children(at(s.group(g), g.Rect.X, g.Rect.Y))
	}
	s.part, s.partW = "", 0
	for _, sp := range s.arr.Splitters {
		root.Children(at(s.splitter(sp), sp.Rect.X, sp.Rect.Y))
	}
	root.Children(at(s.statusBar(), 0, s.h-statusH))
	s.dragView(root)
	switch {
	case s.dialog != nil:
		root.Children(s.dialogView())
	case s.menu != nil:
		root.Children(s.menuView())
	case s.palette != nil:
		root.Children(s.paletteView())
	}
	return root
}

// projectGlow tints the title bar's left end in the project's colour.
func (s *Workbench) projectGlow(root *ui.DivEl) {
	if s.project == "" || s.glow == nil {
		return
	}
	a := float32(0.36)
	if !s.colors.Dark {
		a = 0.30
	}
	root.Children(at(ui.Img(s.glow, 900, 460).Tint(alpha(avatarColor(filepath.Base(s.project)), a)), -310, -210))
}

// glowImage is a round falloff, white with the alpha fading out to the
// edges, for projectGlow to tint. (The toolkit's radial gradient fades to a
// box's corners, which leaves its edges showing.)
func glowImage(r *render.Renderer2D) *render.Image {
	const n = 96
	pix := make([]byte, n*n*4)
	for y := range n {
		for x := range n {
			dx, dy := (float64(x)+0.5)/(n/2)-1, (float64(y)+0.5)/(n/2)-1
			f := max(1-math.Hypot(dx, dy), 0)
			i := (y*n + x) * 4
			pix[i], pix[i+1], pix[i+2] = 255, 255, 255
			pix[i+3] = byte(255*f*f*(3-2*f) + 0.5)
		}
	}
	return r.NewImage(n, n, pix)
}

// ---- title bar ----------------------------------------------------------

func (s *Workbench) titleBar() ui.Element {
	c := s.colors
	chev := func() ui.Element { return Icon("down", 16, c.Muted) }
	pill := func(tip string, open func(x, y float32), els ...ui.Element) *ui.DivEl {
		b := ui.Div().Row().H(railBtn).Padding(0, 6, 0, 8).Gap(6).Rounded(6).ItemsCenter().
			HoverBg(c.Hover).PressBg(c.Press).Role(ui.RoleButton, tip).Children(els...)
		return b.OnClick(func() { r := b.Rect(); open(r.X, r.Y+r.H+4) })
	}

	left := ui.Div().Row().H(titleH).Padding(0, 0, 0, 10).Gap(10).ItemsCenter()
	if logo := s.logo(); logo != nil {
		left.Children(logo)
	}
	var mainBtn *ui.DivEl
	mainBtn = s.button("menu", "Main menu", railBtn, c.Icon, func() {
		r := mainBtn.Rect()
		s.OpenMenu(r.X, r.Y+r.H+4, s.mainMenu())
	})
	left.Children(mainBtn)
	name, nameW := "No folder open", float32(220)
	if s.w < 700 {
		nameW = 90
	}
	var els []ui.Element
	tip := "Open a project"
	if s.project != "" {
		tip, name = "Switch project", filepath.Base(s.project)
		els = append(els, s.avatar(name, 20))
	}
	els = append(els, s.text(s.elide(name, nameW), c.Text))
	if s.win != nil && s.win.othersWait() {
		tip = "Switch project: another one waits for you"
		els = append(els, s.waitDot())
	}
	left.Children(pill(tip, s.projectMenu, append(els, chev())...))
	if s.git.branch != "" && s.w >= 860 {
		left.Children(pill("Git", func(x, y float32) { s.Open(GitID) },
			Icon("git", 16, c.Muted), s.text(s.elide(s.git.branch, 200), c.Text)))
	}

	right := ui.Div().Row().H(titleH).ItemsCenter()
	if r := s.commands[s.runner]; r != nil && s.w >= 600 {
		run := ui.Div().Row().Gap(4).ItemsCenter()
		if s.w >= 760 {
			run.Children(pill("Choose what to run", s.runMenu, Icon(r.Icon, 16, c.Icon), s.text(r.Title, c.Text), chev()))
		}
		play := s.button("play", r.Title, railBtn, c.Green, func() { s.RunCommand(r.ID) })
		run.Children(play)
		right.Children(run, ui.Div().Size(1, 20).Bg(c.RailLine), ui.Div().Size(9, 1))
		run.Padding(0, 9, 0, 0)
	}
	var gear *ui.DivEl
	gear = s.button("settings", "Settings", railBtn, c.Icon, func() {
		r := gear.Rect()
		s.OpenMenuRight(r.X+r.W, r.Y+r.H+4, s.settingsMenu())
	})
	right.Children(ui.Div().Row().Gap(10).ItemsCenter().Children(
		s.button("search", s.tipKeys("Search commands", "palette"), railBtn, c.Icon, s.openPalette), gear), ui.Div().Size(10, 1))
	win := func(name, tip string, hover ui.RGBA, run func()) ui.Element {
		return ui.Div().Size(46, titleH).JustifyCenter().ItemsCenter().HoverBg(hover).OnClick(run).
			Role(ui.RoleButton, tip).Children(Icon(name, 18, c.Text))
	}
	max := "max"
	if s.app != nil && s.app.Win != nil && s.app.Win.Maximized() {
		max = "restore"
	}
	onWin := func(f func(w *app.Window)) func() {
		return func() {
			if s.app != nil && s.app.Win != nil {
				f(s.app.Win)
			}
		}
	}
	right.Children(
		win("hide", "Minimize", c.Hover, onWin((*app.Window).Minimize)),
		win(max, "Maximize", c.Hover, onWin((*app.Window).ToggleMaximize)),
		win("close", "Close", alpha(0xe04050, 0.9), s.quit))
	s.titleL, s.titleR = left, right
	return ui.Div().Row().Size(s.w, titleH).Children(left, ui.Div().Grow(), right)
}

// dragRegion is the empty part of the title bar, which moves the window.
func (s *Workbench) dragRegion(x, y float32) bool {
	if y >= titleH || s.popup() || s.titleL == nil {
		return false
	}
	l, r := s.titleL.Rect(), s.titleR.Rect()
	return x >= l.X+l.W && x < r.X
}

func (s *Workbench) avatar(name string, size float32) ui.Element {
	letter := "?"
	if r := []rune(name); len(r) > 0 {
		letter = strings.ToUpper(string(r[0]))
	}
	return ui.Div().Size(size, size).Rounded(4).Bg(ui.RGB(avatarColor(name))).JustifyCenter().ItemsCenter().
		Children(ui.Text(letter, ui.RGB(0xffffff)).SizePx(float64(size) * 0.6).FontFamily(familySemibold))
}

// tipKeys is a tip with the command's shortcut after it.
func (s *Workbench) tipKeys(text, command string) string {
	if k := s.keymap.Text(command); k != "" {
		return text + "  " + k
	}
	return text
}

// ---- rails --------------------------------------------------------------

func (s *Workbench) leftRail(root *ui.DivEl) { s.rail(root, 0, dock.Left, dock.Bottom, true) }
func (s *Workbench) rightRail(root *ui.DivEl) {
	s.rail(root, s.w-railW, dock.Right, dock.BottomRight, false)
}

// rail draws a rail: the side's tools from the top, the bottom panel's from
// the bottom. What does not fit is in the "more" menu.
func (s *Workbench) rail(root *ui.DivEl, x float32, top, bottom dock.Slot, more bool) {
	y0, h := float32(titleH), s.h-titleH-statusH
	room := max(int(h/railStep), 0)
	if more {
		room--
	}
	up, down := s.railTools(top), s.railTools(bottom)
	for len(up)+len(down) > max(room, 0) {
		if len(down) > len(up) {
			down = down[:len(down)-1]
		} else {
			up = up[:len(up)-1]
		}
	}
	split := y0 + h*0.55
	ru := dock.Rail{Slot: top, Area: dock.Rect{X: x, Y: y0, W: railW, H: split - y0}}
	rd := dock.Rail{Slot: bottom, Area: dock.Rect{X: x, Y: split, W: railW, H: y0 + h - split}}
	y := y0 + 4
	place := func(r *dock.Rail, id string, y float32) {
		bx := x + (railW-railBtn)/2
		root.Children(at(s.railButton(id), bx, y))
		r.Icons = append(r.Icons, dock.Rect{X: bx, Y: y, W: railBtn, H: railBtn})
	}
	for _, id := range up {
		place(&ru, id, y)
		y += railStep
	}
	if more && room >= 0 {
		var b *ui.DivEl
		b = s.button("moreH", "All tool windows", railBtn, s.colors.Icon, func() {
			r := b.Rect()
			s.OpenMenu(r.X+r.W+6, r.Y, s.toolsMenu())
		})
		root.Children(at(b, x+(railW-railBtn)/2, y))
	}
	y = y0 + h - 4 - railBtn - float32(len(down)-1)*railStep
	for _, id := range down {
		place(&rd, id, y)
		y += railStep
	}
	s.rails = append(s.rails, ru, rd)
}

// railTools are a side's tools that can be shown.
func (s *Workbench) railTools(slot dock.Slot) []string {
	var out []string
	for _, id := range s.layout.ToolsAt(slot) {
		if s.known(id) {
			out = append(out, id)
		}
	}
	return out
}

func (s *Workbench) railButton(id string) ui.Element {
	c := s.colors
	fg := c.Icon
	b := ui.Div().Key("rail "+id).AnchorMode().Size(railBtn, railBtn).Rounded(6).Role(ui.RoleButton, s.title(id))
	place := s.layout.PlaceOf(id)
	on := place != "" && (place != dock.Main || s.focus == id)
	switch {
	case on && s.focus == id && place != dock.Main:
		b.Bg(c.Accent)
		fg = c.OnAccent
	case on:
		b.Bg(c.RailOpen)
	default:
		b.HoverBg(c.Hover)
	}
	b.PressBg(c.Press).OnClick(func() { s.ToggleTool(id) }).
		OnSecondaryClick(func() { r := b.Rect(); s.OpenMenu(r.X+r.W+4, r.Y, s.paneMenu(id)) })
	s.dragSource(b, id)
	b.Children(at(Icon(s.iconOf(id), 20, fg), 5, 5))
	if dot, ok := s.badge(id); ok {
		b.Children(at(ui.Div().Size(8, 8).Rounded(4).Bg(dot).Border(1, c.Back), 19, 3))
	}
	return s.tip(b, s.tipKeys(s.title(id), "tool."+id))
}

// badge is the dot on a tool's icon: something in it wants attention.
func (s *Workbench) badge(id string) (ui.RGBA, bool) {
	kind, _ := kindOf(id)
	if t := s.tools[kind]; t != nil && t.Badge != nil {
		if sev, ok := t.Badge(s); ok {
			_, col := s.severityLook(sev)
			return col, true
		}
	}
	return ui.RGBA{}, false
}

// ---- panels and tabs ----------------------------------------------------

func (s *Workbench) surface(r dock.Rect) *ui.DivEl {
	return ui.Div().Col().Size(r.W, r.H).Rounded(radius).Bg(s.colors.Panel).Clip()
}

// panel is a docked tool window: a header and the pane.
func (s *Workbench) panel(p dock.PanelBox) ui.Element {
	c := s.colors
	id := p.ID
	head := ui.Div().Row().H(headerH).Padding(0, 9, 0, 12).Gap(4).ItemsCenter()
	acts := s.actions(id)
	room := p.Rect.W - 12 - 9 - float32(len(acts)+2)*30
	head.Children(s.heading(s.elide(s.title(id), max(room, 40))), ui.Div().Grow())
	for _, a := range acts {
		head.Children(s.button(a.Icon, a.Tip, 26, c.Icon, a.Run))
	}
	var more *ui.DivEl
	more = s.button("more", "Options", 26, c.Icon, func() {
		r := more.Rect()
		s.OpenMenuRight(r.X+r.W, r.Y+r.H+4, s.paneMenu(id))
	})
	head.Children(more, s.button("hide", s.tipKeys("Hide", "tool."+id), 26, c.Icon, func() { s.hide(id) }))
	head.OnSecondaryClick(func() { s.OpenMenuRight(p.Rect.X+p.Rect.W-9, p.Rect.Y+headerH-4, s.paneMenu(id)) })
	s.dragSource(head, id)
	return s.surface(p.Rect).Children(head, s.body(id, p.Rect.H-headerH))
}

func (s *Workbench) actions(id string) []Action {
	if h := s.pane(id); h.pane != nil {
		if a, ok := h.pane.(Actioner); ok {
			return a.Actions()
		}
	}
	return nil
}

// body is a pane's content, or what to say in its place.
func (s *Workbench) body(id string, h float32) ui.Element {
	s.partH = max(h, 0)
	box := ui.Div().Col().H(s.partH).Clip()
	p := s.pane(id)
	kind, _ := kindOf(id)
	switch {
	case p.err != nil:
		retry := func() { delete(s.panes, id); s.Redraw() }
		return box.Children(s.Empty(s.title(id)+" could not start", p.err.Error(), "Try again", retry))
	case p.pane == nil:
		return box.Children(s.Empty(s.tools[kind].Notice, "", "", nil))
	}
	return box.Children(ui.Div().Col().Grow().Children(p.pane.View()))
}

// Empty is the centred text of a pane with nothing in it: what it is, what
// to do, and a button that does it. hint and label may be "".
func (s *Workbench) Empty(title, hint, label string, run func()) ui.Element {
	c := s.colors
	w := float32(260)
	if s.partW > 0 {
		w = max(min(w, s.partW-24), 40)
	}
	col := ui.Div().Col().Grow().Padding(24, 12, 24, 12).Gap(8).JustifyCenter().ItemsCenter()
	col.Children(ui.Wrapped(title, c.Muted, w).SizePx(fontPx).Center())
	if hint != "" {
		col.Children(ui.Wrapped(hint, c.Faint, w).SizePx(fontPx).Center())
	}
	if label != "" {
		col.Children(ui.Div().Padding(4, 0, 0, 0).Children(s.outlineButton("", label, run)))
	}
	return col
}

// outlineButton is a bordered button with a label.
func (s *Workbench) outlineButton(ic, label string, run func()) *ui.DivEl {
	c := s.colors
	b := ui.Div().Row().H(28).PadXY(12, 0).Gap(6).Rounded(5).Border(1, c.Outline).ItemsCenter().
		HoverBg(c.Hover).PressBg(c.Press).OnClick(run).Role(ui.RoleButton, label)
	if ic != "" {
		b.Children(Icon(ic, 16, c.Icon))
	}
	return b.Children(s.text(label, c.Text))
}

// group is a tab group: the strip and the active pane.
func (s *Workbench) group(g dock.GroupBox) ui.Element {
	box := s.surface(g.Rect)
	if len(g.Tabs) == 0 {
		return box.Children(s.welcome(g.Rect))
	}
	c := s.colors
	strip := ui.Div().Row().H(headerH-1).Padding(0, 8, 0, 6).Gap(4).ItemsCenter()
	shown, widths, over := s.fitTabs(g)
	x := g.Rect.X + 6
	boxes := make([]dock.Rect, 0, len(shown))
	for i, id := range shown {
		strip.Children(s.tab(g, id, widths[i]))
		boxes = append(boxes, dock.Rect{X: x, Y: g.Rect.Y + 7, W: widths[i], H: tabH})
		x += widths[i] + 4
	}
	s.tabRects[g.Node.ID] = boxes
	strip.Children(ui.Div().Grow())
	if over {
		var b *ui.DivEl
		b = s.button("down", "All tabs", 26, c.Icon, func() {
			r := b.Rect()
			s.OpenMenuRight(r.X+r.W, r.Y+r.H+4, s.tabsMenu(g))
		})
		strip.Children(b)
	}
	for _, a := range s.actions(g.Active) {
		strip.Children(s.button(a.Icon, a.Tip, 26, c.Icon, a.Run))
	}
	var more *ui.DivEl
	more = s.button("more", "Options", 26, c.Icon, func() {
		r := more.Rect()
		s.OpenMenuRight(r.X+r.W, r.Y+r.H+4, s.paneMenu(g.Active))
	})
	strip.Children(more)
	return box.Children(strip, ui.Div().H(1).Bg(c.Line), s.body(g.Active, g.Rect.H-headerH))
}

// fitTabs chooses the tabs a strip has room for and how wide each is. The
// active tab is always among them; over reports that some are not.
func (s *Workbench) fitTabs(g dock.GroupBox) (ids []string, widths []float32, over bool) {
	room := g.Rect.W - 14 - 30 - float32(len(s.actions(g.Active)))*30
	var sum float32
	for _, id := range g.Tabs {
		w := min(8+18+6+s.textWidth(s.title(id))+12+18+5+1, tabMax)
		widths = append(widths, w)
		sum += w + 4
	}
	if sum <= room {
		return g.Tabs, widths, false
	}
	n := len(g.Tabs)
	if each := room/float32(n) - 4; each >= tabMin { // narrower tabs fit
		for i := range widths {
			widths[i] = min(widths[i], each)
		}
		return g.Tabs, widths, false
	}
	n = max(int((room-30)/(tabMin+4)), 1)
	active := 0
	for i, id := range g.Tabs {
		if id == g.Active {
			active = i
		}
	}
	from := min(max(active-n+1, 0), len(g.Tabs)-n)
	each := max(min((room-30)/float32(n)-4, tabMax), 30)
	ids, widths = g.Tabs[from:from+n], widths[:0]
	for range ids {
		widths = append(widths, each)
	}
	return ids, widths, true
}

func (s *Workbench) tab(g dock.GroupBox, id string, w float32) ui.Element {
	c := s.colors
	fg := c.Muted
	b := ui.Div().Key("tab "+id).Row().Size(w, tabH).Rounded(6).Padding(0, 5, 0, 8).Gap(6).ItemsCenter().Clip()
	switch {
	case id == g.Active && s.focus == id:
		b.Bg(c.Tab).Border(1, c.TabLine)
		fg = c.Text
	case id == g.Active:
		b.Bg(c.TabIdle).Border(1, c.TabIdleLn)
		fg = c.Text
	default:
		b.HoverBg(c.Hover)
	}
	b.OnClick(func() { s.Open(id) }).
		OnSecondaryClick(func() { r := b.Rect(); s.OpenMenu(r.X, r.Y+r.H+4, s.paneMenu(id)) }).
		Access(ui.Access{Role: ui.RoleTab, Name: s.title(id), Selected: id == g.Active, Checked: -1, Expanded: -1})
	s.dragSource(b, id)
	b.Children(Icon(s.iconOf(id), 18, fg), s.text(s.elide(s.title(id), w-8-18-6-12-18-5), fg), ui.Div().Grow(),
		ui.Div().Size(18, 18).Rounded(4).JustifyCenter().ItemsCenter().HoverBg(c.Hover).OnClick(func() { s.ClosePane(id) }).
			Role(ui.RoleButton, "Close "+s.title(id)).Children(Icon("close", 14, c.Faint)))
	return b
}

// welcome is the main area with no tab: the ways to start.
func (s *Workbench) welcome(r dock.Rect) ui.Element {
	c := s.colors
	col := ui.Div().Col().Gap(12)
	row := func(label, cmd string) {
		k := s.keymap.Text(cmd)
		col.Children(ui.Div().Row().H(24).PadXY(8, 0).Rounded(5).Gap(12).ItemsCenter().HoverBg(c.Hover).
			OnClick(func() { s.RunCommand(cmd) }).Role(ui.RoleButton, label).
			Children(s.text(label, c.Muted), s.text(k, c.Blue)))
	}
	if s.project == "" && s.canPickFolder() {
		row("Open a folder", "project.open")
	}
	for _, id := range s.toolOrder { // the panes that live here
		if t := s.tools[id]; t.Slot == dock.Main && !t.Hidden {
			row("Open "+lowerFirst(t.Title), "tool."+id)
		}
	}
	row("Search commands", "palette")
	if s.project != "" && s.tools[FilesID] != nil {
		row("Show files", "tool."+FilesID)
	}
	for _, id := range s.opts.Welcome {
		if cmd := s.commands[id]; cmd != nil {
			row(cmd.Title, id)
		}
	}
	return ui.Div().Col().Size(r.W, r.H).JustifyCenter().ItemsCenter().Children(col)
}

// lowerFirst makes a title read right inside a sentence; a name in capitals
// (CSV) stays.
func lowerFirst(t string) string {
	r := []rune(t)
	if len(r) > 1 && strings.ToUpper(string(r[1])) == string(r[1]) {
		return t
	}
	return strings.ToLower(string(r[:1])) + string(r[1:])
}

func (s *Workbench) splitter(sp dock.Splitter) ui.Element {
	cur := app.CursorNS
	if sp.Vertical {
		cur = app.CursorEW
	}
	area := s.arr.Area
	return ui.Div().Size(sp.Rect.W, sp.Rect.H).Cursor(cur).OnDrag(func(dx, dy float32, ph ui.DragPhase) {
		switch {
		case ph == ui.DragStart:
			// The toolkit starts a drag under a popup too: not this one.
			s.resize, s.resizing = sp, !s.popup()
		case !s.resizing:
		case ph == ui.DragMove:
			s.layout.Resize(s.resize, area, dx, dy)
			s.Redraw()
		case ph == ui.DragEnd:
			s.resizing = false
			if dx != 0 || dy != 0 {
				s.layoutChanged()
			}
		}
	})
}

// ---- status bar ---------------------------------------------------------

// status is what the pane with the keyboard says, or its title.
func (s *Workbench) status() string {
	if h := s.panes[s.focus]; h != nil {
		if p, ok := h.pane.(Statuser); ok {
			return p.Status()
		}
	}
	return s.title(s.focus)
}

func (s *Workbench) statusBar() ui.Element {
	c := s.colors
	bar := ui.Div().Row().Size(s.w, statusH).PadXY(12, 0).Gap(14).ItemsCenter()
	switch {
	case s.message != "":
		bar.Children(s.text(s.elide(s.message, s.w-60), c.Text))
		return bar
	case s.focus != "":
		bar.Children(ui.Div().Row().Gap(6).ItemsCenter().Children(Icon(s.iconOf(s.focus), 16, c.Muted), s.text(s.elide(s.status(), s.w/2), c.Muted)))
	}
	bar.Children(ui.Div().Grow())
	item := func(ic, label string, col ui.RGBA, run func()) {
		bar.Children(ui.Div().Row().H(22).PadXY(6, 0).Gap(5).Rounded(5).ItemsCenter().HoverBg(c.Hover).OnClick(run).
			Role(ui.RoleButton, label).Children(Icon(ic, 16, col), s.text(label, c.Muted)))
	}
	if e, w := s.problems.Counts(); e+w > 0 && s.tools[ProblemsID] != nil {
		sev := Warning
		if e > 0 {
			sev = Error
		}
		ic, col := s.severityLook(sev)
		item(ic, count(e+w, "problem"), col, func() { s.Open(ProblemsID) })
	}
	if s.git.branch != "" && s.w >= 560 {
		item("git", s.elide(s.git.branch, 180), c.Muted, func() { s.Open(GitID) })
	}
	return bar
}
