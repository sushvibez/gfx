// Package dock is the layout of a window of panes as plain data: which tool windows sit
// at which side, which are open, how the main area is split into tab
// groups, and how big everything is. It draws nothing. Arrange turns a
// layout and a window size into rectangles, and Arrangement.DropAt turns a
// pointer position into the place a dragged pane would land. Store keeps a
// layout per project folder. ui/workbench draws all this; a program with a
// look of its own can use the package alone.
package dock

import (
	"math"
	"slices"
)

// Slot is a place a tool window docks at. The bottom panel has two halves,
// opened from the lower icons of the left and the right rail.
type Slot string

const (
	Left        Slot = "left"
	Right       Slot = "right"
	Bottom      Slot = "bottom"
	BottomRight Slot = "bottomRight"
	// Main is the tab area. A pane there keeps its rail slot, to return to.
	Main Slot = "main"
)

// Slots are the sides of the window, in rail order.
var Slots = []Slot{Left, Right, Bottom, BottomRight}

// Valid reports whether s is a side a tool window can dock at.
func (s Slot) Valid() bool { return slices.Contains(Slots, s) }

// Tool is a pane with an icon on a rail, and the side it belongs to.
type Tool struct {
	ID   string `json:"id"`
	Slot Slot   `json:"slot"`
	// Tab: it opens as a tab, until the user moves it to a side.
	Tab bool `json:"tab,omitempty"`
}

// Node is a tab group, or (with A and B) a split of the main area.
type Node struct {
	ID     int      `json:"id"`
	Tabs   []string `json:"tabs,omitempty"`
	Active string   `json:"active,omitempty"`

	Row   bool    `json:"row,omitempty"` // A and B side by side, else stacked
	Ratio float32 `json:"ratio,omitempty"`
	A     *Node   `json:"a,omitempty"`
	B     *Node   `json:"b,omitempty"`
}

// Leaf reports whether n is a tab group.
func (n *Node) Leaf() bool { return n.A == nil }

// Default sizes, logical pixels.
const (
	defaultSide   = 320
	defaultBottom = 260
)

// Version is the layout format written by this build.
const Version = 1

// Layout is the whole arrangement of one project's window. The zero value
// is not usable: call New.
type Layout struct {
	Version     int             `json:"version"`
	Tools       []Tool          `json:"tools"`
	Open        map[Slot]string `json:"open"`
	LeftW       float32         `json:"leftWidth"`
	RightW      float32         `json:"rightWidth"`
	BottomH     float32         `json:"bottomHeight"`
	BottomSplit float32         `json:"bottomSplit"` // the left half's share
	Main        *Node           `json:"main"`
	Group       int             `json:"group"` // the tab group new tabs go to
	// Stashed is what HideTools hid, for the next call to bring back.
	Stashed map[Slot]string `json:"stashed,omitempty"`
	// Revision is the program's: which of its first layouts this one began
	// as. The package only keeps it.
	Revision int `json:"revision,omitempty"`

	alone int // the tab group that has the whole area for now, 0 none
}

// New is an empty layout: no tools, one empty tab group.
func New() *Layout {
	return &Layout{Version: Version, Open: map[Slot]string{}, LeftW: defaultSide, RightW: defaultSide + 120,
		BottomH: defaultBottom, BottomSplit: 0.5, Main: &Node{ID: 1}, Group: 1}
}

// ---- tools --------------------------------------------------------------

func (l *Layout) tool(id string) int {
	return slices.IndexFunc(l.Tools, func(t Tool) bool { return t.ID == id })
}

// AddTool puts a tool window on a rail the first time it is known; a tool
// the layout already places is left where the user put it. It reports
// whether the tool was new.
func (l *Layout) AddTool(id string, slot Slot, open bool) bool {
	if id == "" || !slot.Valid() || l.tool(id) >= 0 {
		return false
	}
	l.Tools = append(l.Tools, Tool{ID: id, Slot: slot})
	if open && l.Open[slot] == "" && l.GroupOf(id) == nil {
		l.Open[slot] = id
	}
	return true
}

// AddTabTool is AddTool for a tool that has its icon on a rail and opens as
// a tab.
func (l *Layout) AddTabTool(id string, slot Slot) bool {
	if !l.AddTool(id, slot, false) {
		return false
	}
	l.Tools[len(l.Tools)-1].Tab = true
	return true
}

// RemoveTool takes a tool window off its rail, and hides it there. As a tab
// it stays, and is one without a side to return to.
func (l *Layout) RemoveTool(id string) {
	l.Hide(id)
	for s, x := range l.Stashed {
		if x == id {
			delete(l.Stashed, s)
		}
	}
	l.Tools = slices.DeleteFunc(l.Tools, func(t Tool) bool { return t.ID == id })
}

// GrowBottom makes the bottom panel h high, unless it has been given
// another height than its first.
func (l *Layout) GrowBottom(h float32) {
	if l.BottomH == defaultBottom {
		l.BottomH = max(h, defaultBottom)
	}
}

// ToolsAt lists the tools of a side in rail order.
func (l *Layout) ToolsAt(slot Slot) []string {
	var out []string
	for _, t := range l.Tools {
		if t.Slot == slot {
			out = append(out, t.ID)
		}
	}
	return out
}

// HomeOf is the side a tool belongs to ("" when it is not a tool).
func (l *Layout) HomeOf(id string) Slot {
	if i := l.tool(id); i >= 0 {
		return l.Tools[i].Slot
	}
	return ""
}

// PlaceOf is where a pane shows now: a side it is open at, Main when it is
// a tab, or "" when it is hidden.
func (l *Layout) PlaceOf(id string) Slot {
	if l.GroupOf(id) != nil {
		return Main
	}
	for _, s := range Slots {
		if l.Open[s] == id && id != "" {
			return s
		}
	}
	return ""
}

// Show opens a pane where it belongs: its tab if it is one, its side if it
// is a tool, else a new tab in the current group.
func (l *Layout) Show(id string) {
	if id == "" {
		return
	}
	if g := l.GroupOf(id); g != nil {
		g.Active, l.Group = id, g.ID
		l.together(g.ID)
		return
	}
	if home := l.HomeOf(id); home != "" && !l.Tools[l.tool(id)].Tab {
		l.alone = 0
		l.Open[home] = id
		l.Stashed = nil
		return
	}
	l.MoveToMain(id, l.Group, -1)
}

// Expand gives the tab group of a pane the whole area, and shows the pane.
// Nothing else of the layout changes: Restore brings back what was there.
// Showing something outside the group does so too. It is not saved.
func (l *Layout) Expand(id string) {
	if g := l.GroupOf(id); g != nil {
		g.Active, l.Group, l.alone = id, g.ID, g.ID
	}
}

// Expanded reports whether a tab group has the whole area.
func (l *Layout) Expanded() bool { return l.alone != 0 }

// Restore ends Expand.
func (l *Layout) Restore() { l.alone = 0 }

// together ends Expand unless the group is the expanded one.
func (l *Layout) together(group int) {
	if group != l.alone {
		l.alone = 0
	}
}

// Hide closes a side's panel if it shows id. A tab is not hidden: CloseTab.
func (l *Layout) Hide(id string) {
	for _, s := range Slots {
		if l.Open[s] == id {
			delete(l.Open, s)
		}
	}
}

// HideTools hides every side panel, or brings back what it hid last.
func (l *Layout) HideTools() {
	l.alone = 0
	if len(l.Open) > 0 {
		l.Stashed, l.Open = l.Open, map[Slot]string{}
		return
	}
	for s, id := range l.Stashed {
		if l.HomeOf(id) == s && l.GroupOf(id) == nil {
			l.Open[s] = id
		}
	}
	l.Stashed = nil
}

// MoveTool docks a pane at a side and opens it there, at position index of
// that side's icons (-1: last). A tab leaves the main area.
func (l *Layout) MoveTool(id string, slot Slot, index int) {
	if id == "" || !slot.Valid() {
		return
	}
	l.alone = 0
	l.Hide(id)
	l.removeTab(id)
	if i := l.tool(id); i >= 0 {
		// The index counts the icons as they are drawn, this one included.
		if l.Tools[i].Slot == slot && index > slices.Index(l.ToolsAt(slot), id) {
			index--
		}
		l.Tools = slices.Delete(l.Tools, i, i+1)
	}
	at, n := len(l.Tools), 0
	if index >= 0 {
		for i, t := range l.Tools {
			if t.Slot != slot {
				continue
			}
			if n == index {
				at = i
				break
			}
			n++
		}
	}
	l.Tools = slices.Insert(l.Tools, at, Tool{ID: id, Slot: slot})
	l.Open[slot] = id
}

// ---- tabs ---------------------------------------------------------------

// Groups lists the tab groups, left to right and top to bottom.
func (l *Layout) Groups() []*Node {
	var out []*Node
	var walk func(n *Node)
	walk = func(n *Node) {
		if n.Leaf() {
			out = append(out, n)
			return
		}
		walk(n.A)
		walk(n.B)
	}
	walk(l.Main)
	return out
}

// GroupByID is the tab group with that id, or nil.
func (l *Layout) GroupByID(id int) *Node {
	for _, g := range l.Groups() {
		if g.ID == id {
			return g
		}
	}
	return nil
}

// GroupOf is the tab group that holds a pane, or nil.
func (l *Layout) GroupOf(id string) *Node {
	for _, g := range l.Groups() {
		if slices.Contains(g.Tabs, id) {
			return g
		}
	}
	return nil
}

// Current is the group new tabs go to.
func (l *Layout) Current() *Node {
	if g := l.GroupByID(l.Group); g != nil {
		return g
	}
	g := l.Groups()[0]
	l.Group = g.ID
	return g
}

// MoveToMain makes a pane a tab of a group, at index (-1: last), and shows
// it. An unknown group is the current one.
func (l *Layout) MoveToMain(id string, group, index int) {
	if id == "" {
		return
	}
	l.Hide(id)
	g := l.GroupByID(group)
	if g == nil {
		g = l.Current()
	}
	if at := slices.Index(g.Tabs, id); at >= 0 {
		// The index counts the tabs as they are drawn, this one included.
		if index > at {
			index--
		}
		g.Tabs = slices.Delete(g.Tabs, at, at+1)
	} else {
		l.removeTab(id)
		g = l.GroupByID(g.ID) // the tree may have closed up around it
	}
	if index < 0 || index > len(g.Tabs) {
		index = len(g.Tabs)
	}
	g.Tabs = slices.Insert(g.Tabs, index, id)
	g.Active, l.Group = id, g.ID
	l.together(g.ID)
}

// AddTab adds a tab to the current group behind the one that shows; with no
// other there it shows. A pane that has a place already stays there. It
// reports whether it added one.
func (l *Layout) AddTab(id string) bool {
	if i := l.tool(id); id == "" || l.GroupOf(id) != nil || i >= 0 && !l.Tools[i].Tab {
		return false
	}
	g := l.Current()
	if g.Tabs = append(g.Tabs, id); len(g.Tabs) == 1 {
		g.Active = id
	}
	return true
}

// CloseTab removes a tab. A tool window among the tabs goes back to its
// rail, hidden.
func (l *Layout) CloseTab(id string) { l.removeTab(id) }

// Rename gives a pane another id in the place it has: for a document whose
// file has another name. One that has the new id already leaves first.
func (l *Layout) Rename(id, to string) {
	if id == to {
		return
	}
	l.removeTab(to)
	l.RemoveTool(to)
	for i := range l.Tools {
		if l.Tools[i].ID == id {
			l.Tools[i].ID = to
		}
	}
	for _, m := range []map[Slot]string{l.Open, l.Stashed} {
		for slot, x := range m {
			if x == id {
				m[slot] = to
			}
		}
	}
	for _, g := range l.Groups() {
		for i := range g.Tabs {
			if g.Tabs[i] == id {
				g.Tabs[i] = to
			}
		}
		if g.Active == id {
			g.Active = to
		}
	}
}

// NextTab moves the current group's active tab by step, wrapping, among
// the tabs known accepts. It returns the pane now active.
func (l *Layout) NextTab(step int, known func(string) bool) string {
	g := l.Current()
	tabs := shown(g.Tabs, known)
	if len(tabs) == 0 {
		return ""
	}
	i := max(slices.Index(tabs, g.Active), 0)
	n := len(tabs)
	g.Active = tabs[((i+step)%n+n)%n]
	return g.Active
}

// removeTab takes a tab out of its group and closes up an empty group.
func (l *Layout) removeTab(id string) {
	g := l.GroupOf(id)
	if g == nil {
		return
	}
	i := slices.Index(g.Tabs, id)
	g.Tabs = slices.Delete(g.Tabs, i, i+1)
	if g.Active == id {
		g.Active = ""
		if len(g.Tabs) > 0 {
			g.Active = g.Tabs[min(i, len(g.Tabs)-1)]
		}
	}
	if len(g.Tabs) == 0 {
		if l.alone == g.ID {
			l.alone = 0
		}
		l.dropGroup(g.ID)
	}
}

// dropGroup removes an empty group: the other side of its split takes the
// room. The last group stays.
func (l *Layout) dropGroup(id int) {
	var walk func(n *Node) *Node
	walk = func(n *Node) *Node {
		if n.Leaf() {
			return n
		}
		switch {
		case n.A.Leaf() && n.A.ID == id:
			return n.B
		case n.B.Leaf() && n.B.ID == id:
			return n.A
		}
		n.A, n.B = walk(n.A), walk(n.B)
		return n
	}
	l.Main = walk(l.Main)
	l.Current()
}

// Edge is a side of a tab group that a new group can be split off at.
type Edge string

const (
	EdgeLeft   Edge = "left"
	EdgeRight  Edge = "right"
	EdgeTop    Edge = "top"
	EdgeBottom Edge = "bottom"
)

// Split moves a pane into a new group at an edge of group. Splitting a
// group off its own only tab changes nothing; it reports whether it split.
func (l *Layout) Split(id string, group int, edge Edge) bool {
	g := l.GroupByID(group)
	if id == "" || g == nil || len(g.Tabs) == 0 || len(g.Tabs) == 1 && g.Tabs[0] == id {
		return false
	}
	l.alone = 0
	l.Hide(id)
	l.removeTab(id)
	g = l.GroupByID(group)
	old := *g
	fresh := &Node{ID: l.newID(), Tabs: []string{id}, Active: id}
	// g becomes the split in place, so whatever holds it still does.
	*g = Node{ID: fresh.ID + 1, Ratio: 0.5, Row: edge == EdgeLeft || edge == EdgeRight}
	if edge == EdgeLeft || edge == EdgeTop {
		g.A, g.B = fresh, &old
	} else {
		g.A, g.B = &old, fresh
	}
	l.Group = fresh.ID
	return true
}

func (l *Layout) newID() int {
	top := 0
	var walk func(n *Node)
	walk = func(n *Node) {
		top = max(top, n.ID)
		if !n.Leaf() {
			walk(n.A)
			walk(n.B)
		}
	}
	walk(l.Main)
	return top + 1
}

// split is the split node with that id, or nil.
func (l *Layout) split(id int) *Node {
	var found *Node
	var walk func(n *Node)
	walk = func(n *Node) {
		if n.Leaf() {
			return
		}
		if n.ID == id {
			found = n
		}
		walk(n.A)
		walk(n.B)
	}
	walk(l.Main)
	return found
}

// ---- repair -------------------------------------------------------------

// maxDepth bounds the split tree of a layout read from a file.
const maxDepth = 12

// Normalise repairs a layout from any source: missing parts get defaults,
// a pane keeps only its first place, empty groups close up. It never drops
// a pane it does not know: whether a pane can be shown is the caller's
// business, and one whose provider is missing today may be back tomorrow.
func (l *Layout) Normalise() {
	d := New()
	size := func(v *float32, def, lo, hi float32) {
		if !(*v >= lo && *v <= hi) { // also NaN
			*v = def
		}
	}
	l.Version = Version
	size(&l.LeftW, d.LeftW, minSide, 4000)
	size(&l.RightW, d.RightW, minSide, 4000)
	size(&l.BottomH, d.BottomH, minBottom, 4000)
	size(&l.BottomSplit, d.BottomSplit, 0.1, 0.9)

	seen := map[string]bool{}
	l.Tools = slices.DeleteFunc(l.Tools, func(t Tool) bool {
		bad := t.ID == "" || !t.Slot.Valid() || seen[t.ID]
		seen[t.ID] = true
		return bad
	})

	tabs, ids := map[string]bool{}, map[int]bool{}
	next := 1
	var fix func(n *Node, depth int) *Node
	fix = func(n *Node, depth int) *Node {
		if n == nil || depth > maxDepth {
			return nil
		}
		if n.ID <= 0 || ids[n.ID] || n.ID > math.MaxInt32 {
			for ids[next] {
				next++
			}
			n.ID = next
		}
		ids[n.ID] = true
		if n.A != nil || n.B != nil {
			a, b := fix(n.A, depth+1), fix(n.B, depth+1)
			switch {
			case a == nil:
				return b
			case b == nil:
				return a
			}
			n.A, n.B, n.Tabs, n.Active = a, b, nil, ""
			size(&n.Ratio, 0.5, 0.05, 0.95)
			return n
		}
		n.Tabs = slices.DeleteFunc(n.Tabs, func(id string) bool {
			bad := id == "" || tabs[id]
			tabs[id] = true
			return bad
		})
		if len(n.Tabs) == 0 {
			return nil
		}
		if !slices.Contains(n.Tabs, n.Active) {
			n.Active = n.Tabs[0]
		}
		n.Ratio, n.Row = 0, false
		return n
	}
	l.Main = fix(l.Main, 0)
	if l.Main == nil {
		l.Main = &Node{ID: 1}
	}
	l.Current()

	fixOpen := func(m map[Slot]string) {
		for s, id := range m {
			if !s.Valid() || l.HomeOf(id) != s || tabs[id] {
				delete(m, s)
			}
		}
	}
	if l.Open == nil {
		l.Open = map[Slot]string{}
	}
	fixOpen(l.Open)
	fixOpen(l.Stashed)
}

// shown keeps the ids known accepts (nil: all).
func shown(ids []string, known func(string) bool) []string {
	if known == nil {
		return ids
	}
	var out []string
	for _, id := range ids {
		if known(id) {
			out = append(out, id)
		}
	}
	return out
}
