package ui

import (
	"fmt"
	"strconv"
)

// Accessibility change notifications (roadmap UI-20): what a platform
// bridge (UI Automation, a browser's accessibility tree, AT-SPI) needs to
// keep its own tree in step without rebuilding it every frame.
//
// The rules:
//
//   - Every AccessNode has an ID that is stable across rebuilds: the
//     element's Key (DivEl.Key) or FocusID when it has one — so a row keeps
//     its ID when the rows are reordered — else its objectName, else its
//     path: its parent's ID, its role and its index among siblings of that
//     role without IDs of their own. An ID that would repeat in a tree is
//     suffixed (~2, ~3 …) in tree order.
//   - With a bridge installed (OnAccessEvent), each Layout compares the new
//     tree with the last one and reports each semantic change once, in
//     this order: removals (in the old tree's order), additions (in the
//     new tree's order), then per node in tree order its name, value and
//     state changes, then reordered children (by parent), and last a focus
//     move. A rebuild that changes nothing semantic reports nothing.
//   - Bounds are not semantic: layout movement alone reports nothing.

// AccessEventKind is what changed.
type AccessEventKind int

const (
	AccessAdded     AccessEventKind = iota // a node appeared (New: its role and name)
	AccessRemoved                          // a node went
	AccessName                             // its name or description changed
	AccessValue                            // its value changed
	AccessState                            // checked, expanded, selected, disabled or level changed
	AccessReordered                        // its children's order changed (ID: the parent)
	AccessFocus                            // focus moved to the node ("" for nothing)
)

func (k AccessEventKind) String() string {
	return [...]string{"added", "removed", "name", "value", "state", "reordered", "focus"}[k]
}

// AccessEvent is one notification.
type AccessEvent struct {
	Kind     AccessEventKind
	ID       string
	Role     Role
	Old, New string
}

func (e AccessEvent) String() string {
	switch e.Kind {
	case AccessAdded, AccessRemoved, AccessReordered:
		return fmt.Sprintf("%s %s (%s)", e.Kind, e.ID, e.Role)
	}
	return fmt.Sprintf("%s %s: %q → %q", e.Kind, e.ID, e.Old, e.New)
}

// OnAccessEvent installs the bridge that hears accessibility changes
// (nil removes it). The next Layout reports the whole tree as additions.
func (u *UI) OnAccessEvent(fn func(AccessEvent)) {
	u.accessBridge = fn
	u.accessLast = nil
}

// accessSnap is one node as the bridge last saw it.
type accessSnap struct {
	role                       Role
	name, value, state, parent string
	children                   string // child IDs, in order
	order                      int
}

func stateOf(a Access) string {
	return fmt.Sprintf("checked=%d expanded=%d selected=%v disabled=%v level=%d", a.Checked, a.Expanded, a.Selected, a.Disabled, a.Level)
}

// snapshot flattens a tree (IDs assigned) into the bridge's view of it.
func snapshot(root *AccessNode) (map[string]accessSnap, []string, string) {
	out := map[string]accessSnap{}
	var order []string
	focus := ""
	var walk func(n *AccessNode, parent string)
	walk = func(n *AccessNode, parent string) {
		var kids string
		for _, c := range n.Children {
			kids += c.ID + "\x00"
		}
		out[n.ID] = accessSnap{role: n.Role, name: n.Name + "\x00" + n.Description, value: n.Value,
			state: stateOf(n.Access), parent: parent, children: kids, order: len(order)}
		order = append(order, n.ID)
		if n.Focused {
			focus = n.ID
		}
		for _, c := range n.Children {
			walk(c, n.ID)
		}
	}
	walk(root, "")
	return out, order, focus
}

// emitAccess diffs the tree against the last one the bridge saw.
func (u *UI) emitAccess() {
	cur, order, focus := snapshot(u.AccessTree())
	prev, prevOrder, prevFocus := u.accessLast, u.accessOrder, u.accessFocus
	u.accessLast, u.accessOrder, u.accessFocus = cur, order, focus
	emit := u.accessBridge
	if prev == nil {
		prev = map[string]accessSnap{}
	}
	for _, id := range prevOrder {
		if _, ok := cur[id]; !ok {
			emit(AccessEvent{Kind: AccessRemoved, ID: id, Role: prev[id].role})
		}
	}
	for _, id := range order {
		if _, ok := prev[id]; !ok {
			emit(AccessEvent{Kind: AccessAdded, ID: id, Role: cur[id].role, New: cur[id].name})
		}
	}
	for _, id := range order {
		p, ok := prev[id]
		if !ok {
			continue
		}
		c := cur[id]
		if p.name != c.name {
			emit(AccessEvent{Kind: AccessName, ID: id, Role: c.role, Old: p.name, New: c.name})
		}
		if p.value != c.value {
			emit(AccessEvent{Kind: AccessValue, ID: id, Role: c.role, Old: p.value, New: c.value})
		}
		if p.state != c.state {
			emit(AccessEvent{Kind: AccessState, ID: id, Role: c.role, Old: p.state, New: c.state})
		}
	}
	for _, id := range order {
		p, ok := prev[id]
		if !ok || p.children == cur[id].children {
			continue
		}
		// Reordered only if the children it kept changed order (additions
		// and removals were reported already).
		if kept(p.children, cur) != kept(cur[id].children, prev) {
			emit(AccessEvent{Kind: AccessReordered, ID: id, Role: cur[id].role})
		}
	}
	if focus != prevFocus {
		emit(AccessEvent{Kind: AccessFocus, ID: focus, Old: prevFocus, New: focus})
	}
}

// kept is a child list without the IDs other lacks.
func kept(children string, other map[string]accessSnap) string {
	var out string
	start := 0
	for i := 0; i < len(children); i++ {
		if children[i] == 0 {
			id := children[start:i]
			if _, ok := other[id]; ok {
				out += id + "\x00"
			}
			start = i + 1
		}
	}
	return out
}

// assignIDs gives every node of a fresh tree its stable ID.
func assignIDs(root *AccessNode) {
	root.ID = "window"
	seen := map[string]int{"window": 1}
	unique := func(id string) string {
		seen[id]++
		if n := seen[id]; n > 1 {
			return id + "~" + strconv.Itoa(n)
		}
		return id
	}
	var walk func(n *AccessNode)
	walk = func(n *AccessNode) {
		byRole := map[Role]int{}
		for _, c := range n.Children {
			if id := ownID(c.el); id != "" {
				c.ID = unique(id)
			} else {
				byRole[c.Role]++
				c.ID = unique(n.ID + "/" + c.Role.String() + "#" + strconv.Itoa(byRole[c.Role]))
			}
			walk(c)
		}
	}
	walk(root)
}

// ownID is an element's own identity, if it carries one.
func ownID(el Element) string {
	if d, ok := el.(*DivEl); ok && d.key != nil {
		return "key:" + fmt.Sprint(d.key)
	}
	if m := metaOf(el); m != nil && m.id != "" {
		return "focus:" + m.id
	}
	if name := objectNameOf(el); name != "" {
		return "object:" + name
	}
	if in, ok := el.(*InputEl); ok && in.state != nil {
		return fmt.Sprintf("input:%p", in.state)
	}
	return ""
}

// AccessByID is the node with the ID in the current tree (nil if none):
// how a bridge acts on what it was told about — AccessActivate(AccessByID(id)).
func (u *UI) AccessByID(id string) *AccessNode {
	var find func(n *AccessNode) *AccessNode
	find = func(n *AccessNode) *AccessNode {
		if n.ID == id {
			return n
		}
		for _, c := range n.Children {
			if f := find(c); f != nil {
				return f
			}
		}
		return nil
	}
	return find(u.AccessTree())
}
