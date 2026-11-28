package ui

import (
	"fmt"
	"slices"
	"testing"
)

// keyedList: a model of string keys, a selection held by key, row
// heights by key; built counts the rows built in the last layout.
type keyedList struct {
	st       ListState
	keys     []string
	heights  map[string]float32
	selected string
	built    int
	rows     map[string]*DivEl
}

func newKeyed(n int) *keyedList {
	k := &keyedList{heights: map[string]float32{}, rows: map[string]*DivEl{}}
	for i := 0; i < n; i++ {
		k.keys = append(k.keys, fmt.Sprintf("k%04d", i))
	}
	return k
}

func (k *keyedList) view() Element {
	k.built = 0
	clear(k.rows)
	hs := make([]float32, len(k.keys))
	for i, key := range k.keys {
		hs[i] = 24
		if h, ok := k.heights[key]; ok {
			hs[i] = h
		}
	}
	return List(&k.st, 24, len(k.keys), func(i int) Element {
		k.built++
		key := k.keys[i]
		d := Div().Size(200, hs[i]).Access(Access{Role: RoleListItem, Name: key, Selected: key == k.selected, Checked: -1, Expanded: -1})
		k.rows[key] = d
		return d
	}).Heights(hs)
}

func (k *keyedList) insert(at int, keys ...string) {
	k.keys = slices.Insert(k.keys, at, keys...)
	k.st.InsertRows(at, len(keys))
}

func (k *keyedList) remove(at, n int) {
	k.keys = slices.Delete(k.keys, at, at+n)
	k.st.RemoveRows(at, n)
}

// firstVisible is the key of the first row whose box reaches into the
// view, and its y on screen.
func (k *keyedList) firstVisible() (string, float32) {
	best, bestY := "", float32(1e9)
	for key, d := range k.rows {
		r := d.Rect()
		if r.Y+r.H > 0 && r.Y < bestY {
			best, bestY = key, r.Y
		}
	}
	return best, bestY
}

// Roadmap UI-13: the selection follows its key through inserts and
// deletes, and only the viewport plus overscan is built.
func TestListSelectionFollowsKey(t *testing.T) {
	k := newKeyed(10000)
	u := New(nil, nil, k.view)
	lay := func() { u.Layout(200, 300) }
	k.selected = "k0005"
	lay()
	if k.built > 300/24+3 {
		t.Fatalf("built %d rows for a 300 px view of 24 px rows", k.built)
	}
	selectedRow := func() string {
		for key, d := range k.rows {
			if d.acc.Selected {
				return key
			}
		}
		return ""
	}
	if selectedRow() != "k0005" {
		t.Fatalf("selected row %q", selectedRow())
	}
	k.insert(2, "new-a", "new-b")
	lay()
	if selectedRow() != "k0005" || k.rows["k0005"].Rect().Y != 7*24 {
		t.Fatalf("after inserting above: selected %q at y %v, want k0005 at row 7", selectedRow(), k.rows["k0005"].Rect().Y)
	}
	k.remove(0, 4) // new rows and k0000, k0001
	lay()
	if selectedRow() != "k0005" || k.rows["k0005"].Rect().Y != 3*24 {
		t.Fatalf("after deleting above: selected %q at y %v, want row 3", selectedRow(), k.rows["k0005"].Rect().Y)
	}
	if k.built > 300/24+3 {
		t.Fatalf("built %d rows after the edits", k.built)
	}
}

// With AnchorScroll, rows inserted, removed or resized above the view do
// not move what is on screen; at the very top new rows show; a user
// scroll is not overridden.
func TestListScrollAnchor(t *testing.T) {
	k := newKeyed(2000)
	k.st.AnchorScroll = true
	u := New(nil, nil, k.view)
	lay := func() { u.Layout(200, 300) }
	lay()
	k.st.SetOffset(100*24 + 10) // k0100, 10 px into it
	lay()
	key, y := k.firstVisible()
	if key != "k0100" || y != -10 {
		t.Fatalf("before: first visible %s at %v", key, y)
	}
	check := func(what string) {
		t.Helper()
		lay()
		if gk, gy := k.firstVisible(); gk != key || gy != y {
			t.Fatalf("%s: first visible %s at %v, want %s at %v", what, gk, gy, key, y)
		}
	}
	k.insert(10, "a", "b", "c")
	check("insert above")
	k.remove(20, 5)
	check("remove above")
	k.heights["k0050"] = 90 // a row above the view grows
	check("height change above")
	k.heights["k0101"] = 70 // a row in view grows: what is on screen keeps its top
	check("height change in view")
	k.remove(k.st.anchorRow, 1) // the anchor row itself goes: the next row takes its place
	lay()
	if gk, gy := k.firstVisible(); gk != "k0101" || gy != 0 {
		t.Fatalf("anchor row removed: first visible %s at %v, want k0101 at 0", gk, gy)
	}
	// A user scroll wins over the anchor.
	k.st.SetOffset(k.st.Offset() + 500)
	want := k.st.Offset()
	k.insert(0, "z")
	lay()
	if k.st.Offset() != want {
		t.Fatalf("a user scroll was overridden: offset %v, want %v", k.st.Offset(), want)
	}
	// At the very top, rows inserted at the top show.
	k.st.SetOffset(0)
	lay()
	k.insert(0, "top")
	lay()
	if gk, gy := k.firstVisible(); gk != "top" || gy != 0 {
		t.Fatalf("at the top: first visible %s at %v, want the new row", gk, gy)
	}
	// Without AnchorScroll the offset stays put (the default).
	k2 := newKeyed(2000)
	u2 := New(nil, nil, k2.view)
	u2.Layout(200, 300)
	k2.st.SetOffset(2400)
	u2.Layout(200, 300)
	k2.insert(10, "x", "y")
	u2.Layout(200, 300)
	if k2.st.Offset() != 2400 {
		t.Fatalf("an unanchored list moved its offset to %v", k2.st.Offset())
	}
}
