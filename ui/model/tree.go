package model

import (
	"slices"
	"strconv"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// The side panel lists the parts under their groups, and the steps.

// node is a row of the tree: a part, or a group.
type node struct {
	group bool
	i     int // of the model's
	depth int
	to    int // the row after all that is in the group
	parts int // how many it has in it
}

// manyRows is from how many on the inner groups begin closed.
const manyRows = 200

// tree puts the parts under their groups, each where its first part is.
// Groups without any are left out.
func (m *Model) tree() (out []node) {
	kids := make([][]node, len(m.Groups)+1)
	seen := make([]bool, len(m.Groups)+1)
	for i := range m.Parts {
		in := m.Parts[i].Within
		kids[in] = append(kids[in], node{i: i})
		for ; in > 0 && !seen[in]; in = m.Groups[in-1].Within {
			seen[in] = true
			up := m.Groups[in-1].Within
			kids[up] = append(kids[up], node{group: true, i: in - 1})
		}
	}
	type level struct {
		l   []node
		row int // of its group, -1 for none
	}
	stack := []level{{kids[0], -1}}
	for len(stack) > 0 {
		x := &stack[len(stack)-1]
		if len(x.l) == 0 {
			if x.row >= 0 {
				g := &out[x.row]
				g.to = len(out)
				for _, n := range out[x.row+1:] {
					if !n.group {
						g.parts++
					}
				}
			}
			stack = stack[:len(stack)-1]
			continue
		}
		n := x.l[0]
		x.l = x.l[1:]
		n.depth, n.to = len(stack)-1, len(out)+1
		out = append(out, n)
		if n.group {
			stack = append(stack, level{kids[n.i+1], len(out) - 1})
		}
	}
	return out
}

func (v *view) groupKey(i int) string { return strconv.Itoa(i) + " " + v.scene.m.Groups[i].Name }

func (v *view) isClosed(n node) bool {
	if c, set := v.closed[v.groupKey(n.i)]; set {
		return c
	}
	return n.depth > 0 && len(v.tree) > manyRows
}

// open are the rows that are not in a closed group.
func (v *view) openRows() (out []int) {
	for i := 0; i < len(v.tree); {
		out = append(out, i)
		if n := v.tree[i]; n.group && v.isClosed(n) {
			i = n.to
		} else {
			i++
		}
	}
	return out
}

// partsIn are the parts of a row: itself, or all in the group.
func (v *view) partsIn(row int) (out []int) {
	for _, n := range v.tree[row:v.tree[row].to] {
		if !n.group {
			out = append(out, n.i)
		}
	}
	return out
}

func (v *view) groupName(i int) string {
	if n := v.scene.m.Groups[i].Name; n != "" {
		return n
	}
	return "Group " + strconv.Itoa(i+1)
}

// chooseAll selects all that shows of a group.
func (v *view) chooseAll(row int) {
	v.sel, v.step = nil, -1
	for _, i := range v.partsIn(row) {
		if v.shows[i] {
			v.sel = append(v.sel, ref{int32(i), -1, -1})
		}
	}
	v.places = nil
	v.picked()
	v.touch()
}

func (v *view) showRow(row int, on bool) {
	for _, i := range v.partsIn(row) {
		v.set(i, on)
	}
	v.changed()
}

func (v *view) onlyRow(row int) {
	in := v.partsIn(row)
	on := make([]bool, len(v.shows))
	for _, i := range in {
		on[i] = true
	}
	for i := range v.shows {
		v.set(i, on[i])
	}
	v.changed()
}

const indent = 14

func (v *view) groupRow(c workbench.Colors, row int) ui.Element {
	n := v.tree[row]
	name := v.groupName(n.i)
	in := v.partsIn(row)
	some := slices.ContainsFunc(in, func(i int) bool { return v.shows[i] })
	icon, color, eye, verb := "model-eye", c.Text, c.Icon, "Hide "
	if !some {
		icon, color, eye, verb = "model-hidden", c.Faint, c.Faint, "Show "
	}
	arrow, does := "down", "Close "
	closed := v.isClosed(n)
	if closed {
		arrow, does = "right", "Open "
	}
	turn := func() { v.closed[v.groupKey(n.i)] = !closed; v.s.Redraw() }
	r := ui.Div().Row().H(rowH).Padding(0, 8, 0, 8+indent*float32(min(n.depth, 8))).Gap(4).Rounded(5).ItemsCenter().Clip().HoverBg(c.Hover).
		OnClick(func() { v.chooseAll(row) }).
		OnDoubleClick(turn).
		OnSecondaryClick(func() {
			v.s.OpenMenu(v.x, v.y, []workbench.MenuItem{{Label: verb + "all in it", Run: func() { v.showRow(row, !some) }},
				{Label: "Show only these parts", Run: func() { v.onlyRow(row) }}, {Label: "Show all parts", Run: v.all}})
		}).
		Role(ui.RoleButton, name)
	if k := len(v.sel); k > 0 && k == len(in) && !slices.ContainsFunc(in, func(i int) bool { return !slices.Contains(v.sel, ref{int32(i), -1, -1}) }) {
		r.Bg(c.RowFocus)
	}
	return r.Children(
		v.s.IconHover(ui.Div().Size(16, 20).Rounded(4).JustifyCenter().ItemsCenter(), false).OnClick(turn).Role(ui.RoleButton, does+name).Children(workbench.Icon(arrow, 14, c.Icon)),
		v.s.IconHover(ui.Div().Size(20, 20).Rounded(4).JustifyCenter().ItemsCenter(), false).OnClick(func() { v.showRow(row, !some) }).Role(ui.RoleButton, verb+name).Children(workbench.Icon(icon, 16, eye)),
		v.text(name, color).Grow().Truncate(), v.small(thousands(n.parts), c.Faint))
}

func (v *view) chooseStep(i int) {
	if v.step == i {
		i = -1
	}
	v.sel, v.places, v.step = nil, nil, i
	v.picked()
	v.touch()
}

func (v *view) stepRow(c workbench.Colors, i int) ui.Element {
	s := v.scene.m.Steps[i]
	color, says := c.Text, s.What
	if s.Off {
		color, says = c.Faint, "off"
	}
	name := s.Name
	if name == "" {
		name = s.What
	}
	r := ui.Div().Row().H(rowH).PadXY(8, 0).Gap(6).Rounded(5).ItemsCenter().Clip().HoverBg(c.Hover).
		OnClick(func() { v.chooseStep(i) }).Role(ui.RoleButton, "Step "+strconv.Itoa(i+1)+", "+name)
	if i == v.step {
		r.Bg(c.RowFocus)
	}
	r.Children(ui.Div().W(24).Children(v.small(strconv.Itoa(i+1), c.Faint)), v.text(name, color).Grow().Truncate())
	if says != "" && says != name {
		r.Children(v.small(says, c.Muted))
	}
	return r
}
