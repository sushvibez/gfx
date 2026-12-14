package ui

import (
	"fmt"

	"github.com/sushvibez/gfx/app"
)

// Outliner (roadmap UI-12): an editor's scene outliner — a tree of items
// with stable IDs that the user reorders by dragging a row onto another
// or from the keyboard, the way a game editor's hierarchy panel works.
//
// The rules:
//
//   - Items are identified by ID, never by position: selection and
//     expansion are kept by ID, so moving an item (or anything around it)
//     leaves both as they were.
//   - Dropping row A on row B moves A to just before B, under B's parent.
//     Dropping an item on itself or on one of its own descendants is
//     refused (the zone does not accept it), as is any move that would
//     make an item its own ancestor.
//   - A drag that is cancelled (the window loses the pointer) or released
//     away from every row changes nothing.
//   - The keyboard equivalent: Alt+Up/Alt+Down move the selected item
//     before its previous sibling / after its next one, which produces the
//     same model order a drag does. Up/Down select the previous/next
//     visible row, Right expands, Left collapses.

// OutlineItem is one item of an outline.
type OutlineItem struct {
	ID       string
	Label    string
	Children []*OutlineItem
}

// Outline is an outliner's model and view state.
type Outline struct {
	Roots    []*OutlineItem
	Selected string          // the selected item's ID ("" none)
	Expanded map[string]bool // by ID
	// OnMove, when set, runs after every move with the item and its new
	// parent ("" the top level) and index.
	OnMove func(id, parent string, index int)
}

// find returns the item, its parent ("" top level), the sibling slice it
// is in and its index there.
func (o *Outline) find(id string) (it *OutlineItem, parent *OutlineItem, idx int) {
	var walk func(list []*OutlineItem, p *OutlineItem) bool
	walk = func(list []*OutlineItem, p *OutlineItem) bool {
		for i, c := range list {
			if c.ID == id {
				it, parent, idx = c, p, i
				return true
			}
			if walk(c.Children, c) {
				return true
			}
		}
		return false
	}
	walk(o.Roots, nil)
	return
}

func (o *Outline) siblings(parent *OutlineItem) *[]*OutlineItem {
	if parent == nil {
		return &o.Roots
	}
	return &parent.Children
}

// within reports whether id is anc or under it.
func within(anc *OutlineItem, id string) bool {
	if anc.ID == id {
		return true
	}
	for _, c := range anc.Children {
		if within(c, id) {
			return true
		}
	}
	return false
}

// Move puts item id under parent ("" the top level) at index (clamped).
func (o *Outline) Move(id, parent string, index int) error {
	it, from, i := o.find(id)
	if it == nil {
		return fmt.Errorf("outline: no item %q", id)
	}
	var to *OutlineItem
	if parent != "" {
		if to, _, _ = o.find(parent); to == nil {
			return fmt.Errorf("outline: no item %q", parent)
		}
		if within(it, parent) {
			return fmt.Errorf("outline: %q cannot go under itself (%q)", id, parent)
		}
	}
	src := o.siblings(from)
	*src = append((*src)[:i:i], (*src)[i+1:]...)
	dst := o.siblings(to)
	if from == to && index > i {
		index-- // the slice shrank in front of the target
	}
	index = max(0, min(index, len(*dst)))
	*dst = append((*dst)[:index], append([]*OutlineItem{it}, (*dst)[index:]...)...)
	if o.OnMove != nil {
		o.OnMove(id, parent, index)
	}
	return nil
}

// MoveBefore moves item id to just before target, under target's parent.
func (o *Outline) MoveBefore(id, target string) error {
	t, tp, ti := o.find(target)
	it, _, _ := o.find(id)
	if t == nil || it == nil {
		return fmt.Errorf("outline: no item %q or %q", id, target)
	}
	if within(it, target) {
		return fmt.Errorf("outline: %q cannot go before its own descendant %q", id, target)
	}
	pid := ""
	if tp != nil {
		pid = tp.ID
	}
	return o.Move(id, pid, ti)
}

// Shift moves item id among its siblings by -1 (up) or +1 (down); at an
// end it stays.
func (o *Outline) Shift(id string, dir int) bool {
	it, p, i := o.find(id)
	if it == nil {
		return false
	}
	sib := *o.siblings(p)
	j := i + dir
	if j < 0 || j >= len(sib) {
		return false
	}
	pid := ""
	if p != nil {
		pid = p.ID
	}
	if dir > 0 {
		j++ // after the next sibling: before the one after it
	}
	return o.Move(id, pid, j) == nil
}

// visible lists the visible rows' items with their depths.
func (o *Outline) visible() (items []*OutlineItem, depth []int) {
	var walk func(list []*OutlineItem, d int)
	walk = func(list []*OutlineItem, d int) {
		for _, c := range list {
			items, depth = append(items, c), append(depth, d)
			if o.Expanded[c.ID] {
				walk(c.Children, d+1)
			}
		}
	}
	walk(o.Roots, 0)
	return
}

// Order is the model in depth-first order ("a", "a/b" …), for tests and
// diffs: each item's ID behind its ancestors'.
func (o *Outline) Order() []string {
	var out []string
	var walk func(list []*OutlineItem, prefix string)
	walk = func(list []*OutlineItem, prefix string) {
		for _, c := range list {
			out = append(out, prefix+c.ID)
			walk(c.Children, prefix+c.ID+"/")
		}
	}
	walk(o.Roots, "")
	return out
}

// outlinerKey is the outliner's keyboard.
func (o *Outline) key(ev app.KeyEvent) bool {
	if !ev.Down {
		return false
	}
	items, _ := o.visible()
	cur := -1
	for i, it := range items {
		if it.ID == o.Selected {
			cur = i
		}
	}
	switch {
	case ev.Alt && ev.Key == app.KeyUp:
		return o.Selected != "" && o.Shift(o.Selected, -1)
	case ev.Alt && ev.Key == app.KeyDown:
		return o.Selected != "" && o.Shift(o.Selected, +1)
	case ev.Key == app.KeyUp && cur > 0:
		o.Selected = items[cur-1].ID
	case ev.Key == app.KeyDown && cur+1 < len(items):
		o.Selected = items[cur+1].ID
	case ev.Key == app.KeyDown && cur < 0 && len(items) > 0:
		o.Selected = items[0].ID
	case ev.Key == app.KeyRight && cur >= 0 && len(items[cur].Children) > 0:
		o.setExpanded(items[cur].ID, true)
	case ev.Key == app.KeyLeft && cur >= 0:
		o.setExpanded(items[cur].ID, false)
	default:
		return false
	}
	return true
}

func (o *Outline) setExpanded(id string, open bool) {
	if o.Expanded == nil {
		o.Expanded = map[string]bool{}
	}
	o.Expanded[id] = open
}

// Outliner draws the outline's visible rows: each a drag source carrying
// its ID and a drop zone that takes another row before it.
func Outliner(o *Outline) Element {
	tm := CurrentTheme()
	items, depth := o.visible()
	col := Div().Col()
	for i, it := range items {
		it, id := it, it.ID
		arrow := Div().Size(16, 24).JustifyCenter().ItemsCenter()
		if len(it.Children) > 0 {
			glyph := "▸"
			if o.Expanded[id] {
				glyph = "▾"
			}
			arrow.Children(Text(glyph, tm.Dim)).OnClick(func() { o.setExpanded(id, !o.Expanded[id]) })
		}
		exp := int8(-1)
		if len(it.Children) > 0 {
			exp = checkState(o.Expanded[id])
		}
		row := Div().Row().H(24).ItemsCenter().Gap(4).Padding(0, 8, 0, 4+16*float32(depth[i])).Key("outline:"+id).
			ObjectName("outline-row").
			Access(Access{Role: RoleTreeItem, Name: it.Label, Selected: id == o.Selected, Checked: -1, Expanded: exp, Level: depth[i] + 1}).
			OnClick(func() { o.Selected = id }).
			Children(arrow, Text(it.Label, tm.Text).Truncate())
		if id == o.Selected {
			row.Bg(tm.RowSelected)
		} else {
			row.HoverBg(tm.RowHover)
		}
		zone := DropZone(Draggable(row, id), func(p any) {
			if src, ok := p.(string); ok {
				o.MoveBefore(src, id)
			}
		}).Accept(func(p any) bool {
			src, ok := p.(string)
			if !ok {
				return false
			}
			s, _, _ := o.find(src)
			return s != nil && !within(s, id)
		})
		col.Children(zone)
	}
	return Div().Col().Role(RoleTree, "").Focusable().focusOnPress().OnKeyAccept(o.key).Children(col)
}
