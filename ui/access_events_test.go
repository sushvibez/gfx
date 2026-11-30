package ui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
)

// fakeBridge collects notifications as strings.
type fakeBridge struct{ got []string }

func (b *fakeBridge) take() []string { g := b.got; b.got = nil; return g }

// accessPage is a settings strip and a list of rows (keyed by name).
type accessPage struct {
	vol   core.Property[float32]
	on    core.Property[bool]
	rows  []string
	extra bool
}

func (p *accessPage) view() Element {
	list := Div().Col().Key("list").Role(RoleList, "Rows")
	for _, r := range p.rows {
		list.Children(Div().H(20).Key("row:"+r).Focusable().Role(RoleListItem, r))
	}
	col := Div().Col().Children(
		Switch(&p.on, "Sound"),
		Slider(&p.vol, 100).Range(0, 100).Step(10, false),
		list,
	)
	if p.extra {
		col.Children(Text("Saved", RGB(0xffffff)))
	}
	return col
}

func newAccessUI(t *testing.T) (*UI, *accessPage, *fakeBridge) {
	p := &accessPage{rows: []string{"a", "b", "c"}}
	p.vol.Set(50)
	u := New(nil, nil, p.view)
	b := &fakeBridge{}
	u.OnAccessEvent(func(e AccessEvent) { b.got = append(b.got, e.String()) })
	u.Layout(300, 300)
	if len(b.take()) == 0 {
		t.Fatal("the first layout reported nothing")
	}
	return u, p, b
}

// TestAccessEventsNoneOnEquivalentRedraw: rebuilding the same tree — or
// moving it about, which changes only bounds — reports nothing.
func TestAccessEventsNoneOnEquivalentRedraw(t *testing.T) {
	u, _, b := newAccessUI(t)
	u.Layout(300, 300)
	u.ForceFullRedraw()
	u.Layout(300, 300)
	u.Layout(500, 400)
	if got := b.take(); len(got) != 0 {
		t.Errorf("equivalent redraws reported %q", got)
	}
}

// TestAccessEventsOnePerChange: each semantic change is one notification,
// in the documented order.
func TestAccessEventsOnePerChange(t *testing.T) {
	u, p, b := newAccessUI(t)

	p.vol.Set(70)
	u.Layout(300, 300)
	if got := b.take(); len(got) != 1 || !strings.HasPrefix(got[0], "value ") || !strings.Contains(got[0], `"50" → "70"`) {
		t.Errorf("slider value: %q", got)
	}

	p.on.Set(true)
	u.Layout(300, 300)
	if got := b.take(); len(got) != 1 || !strings.HasPrefix(got[0], "state ") {
		t.Errorf("switch: %q", got)
	}

	u.Key(app.KeyEvent{Down: true, Key: app.KeyTab})
	u.Layout(300, 300)
	if got := b.take(); len(got) != 1 || !strings.HasPrefix(got[0], "focus ") {
		t.Errorf("Tab: %q", got)
	}

	// Several at once: a row goes, a text appears, the value changes —
	// removal, addition, value, in that order.
	p.rows = []string{"a", "c"}
	p.extra = true
	p.vol.Set(80)
	u.Layout(300, 300)
	got := b.take()
	want := []string{"removed key:row:b (listitem)", "added window/text#", "value "}
	if len(got) != 3 {
		t.Fatalf("three changes: %q", got)
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("event %d %q, want %q…", i, got[i], want[i])
		}
	}
}

// TestAccessIDsFollowAMovedRow: reordering keyed rows keeps their IDs; the
// bridge hears one reorder of the list, no additions or removals.
func TestAccessIDsFollowAMovedRow(t *testing.T) {
	u, p, b := newAccessUI(t)
	ids := func() map[string]string {
		out := map[string]string{}
		for _, n := range u.AccessTree().Find(RoleList, "Rows").Children {
			out[n.Name] = n.ID
		}
		return out
	}
	before := ids()
	p.rows = []string{"c", "a", "b"}
	u.Layout(300, 300)
	if after := ids(); !reflect.DeepEqual(after, before) {
		t.Errorf("IDs changed with the order: %v → %v", before, after)
	}
	if got := b.take(); len(got) != 1 || got[0] != "reordered key:list (list)" {
		t.Errorf("reorder: %q", got)
	}
}

// TestAccessIDsStructural: nodes without an identity of their own get
// path IDs that stay put across rebuilds and do not repeat.
func TestAccessIDsStructural(t *testing.T) {
	u := New(nil, nil, func() Element {
		return Div().Col().Children(Text("one", RGB(0)), Text("two", RGB(0)), Div().Role(RoleButton, "Go"))
	})
	u.Layout(200, 200)
	a := u.AccessTree()
	u.Layout(200, 200)
	b := u.AccessTree()
	seen := map[string]bool{}
	var walk func(x, y *AccessNode)
	walk = func(x, y *AccessNode) {
		if x.ID != y.ID || x.ID == "" || seen[x.ID] {
			t.Errorf("ID %q / %q", x.ID, y.ID)
		}
		seen[x.ID] = true
		for i := range x.Children {
			walk(x.Children[i], y.Children[i])
		}
	}
	walk(a, b)
}

// TestAccessActivateByID: a bridge activates a node by the ID it was told,
// and hears the result.
func TestAccessActivateByID(t *testing.T) {
	u, p, b := newAccessUI(t)
	var sw string
	for _, n := range u.AccessTree().Children {
		if n.Role == RoleSwitch {
			sw = n.ID
		}
	}
	if !u.AccessActivate(u.AccessByID(sw)) || !p.on.Get() {
		t.Fatalf("activating %q did not toggle the switch", sw)
	}
	u.Layout(300, 300)
	if got := b.take(); len(got) != 1 || !strings.HasPrefix(got[0], "state "+sw) {
		t.Errorf("after activation: %q", got)
	}
}
