package ui

import (
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
)

// rowsPage: a column of keyed rows, each clickable and cancellable.
type rowsPage struct {
	order           []string
	clicks, cancels map[string]int
	unkeyed         bool
}

func (p *rowsPage) view() Element {
	var rows []Element
	for _, k := range p.order {
		k := k
		d := Div().Size(100, 20).OnClick(func() { p.clicks[k]++ }).OnPointerCancel(func() { p.cancels[k]++ })
		if !p.unkeyed {
			d.Key(k)
		}
		rows = append(rows, d)
	}
	return Div().Col().Children(rows...)
}

func newRows(order ...string) *rowsPage {
	return &rowsPage{order: order, clicks: map[string]int{}, cancels: map[string]int{}}
}

func mouse(u *UI, kind app.MouseKind, x, y float32) {
	u.Mouse([]app.MouseEvent{{Kind: kind, X: x, Y: y, Button: 1}})
	u.Layout(400, 300)
}

// The pressed row moves between press and release: the release on it,
// at its new place, clicks it; the row that took its old place is not
// clicked.
func TestPressFollowsReorderedItem(t *testing.T) {
	p := newRows("a", "b", "c")
	u := New(nil, nil, p.view)
	u.Layout(400, 300)
	mouse(u, app.MouseDown, 10, 5) // on a (row 0)
	p.order = []string{"b", "c", "a"}
	u.Layout(400, 300)
	mouse(u, app.MouseUp, 10, 5) // row 0 is b now
	if p.clicks["b"] != 0 || p.clicks["a"] != 0 {
		t.Fatalf("release over b after a moved: clicks %v, want none", p.clicks)
	}
	mouse(u, app.MouseDown, 10, 5) // on b
	p.order = []string{"c", "a", "b"}
	u.Layout(400, 300)
	mouse(u, app.MouseMove, 10, 45)
	mouse(u, app.MouseUp, 10, 45) // b's new place (row 2)
	if p.clicks["b"] != 1 || len(p.clicks) != 1 {
		t.Fatalf("release on the moved b: clicks %v, want b once", p.clicks)
	}
	// Unkeyed rows keep the position rule: what is under the press is
	// what a release there clicks.
	q := newRows("a", "b")
	q.unkeyed = true
	v := New(nil, nil, q.view)
	v.Layout(400, 300)
	mouse(v, app.MouseDown, 10, 5)
	mouse(v, app.MouseUp, 10, 5)
	if q.clicks["a"] != 1 {
		t.Fatalf("unkeyed click: %v", q.clicks)
	}
}

// The pressed row is removed: it gets one cancellation and the release
// clicks nothing, not the row now under the pointer.
func TestRemovedCapturedItemCancels(t *testing.T) {
	p := newRows("a", "b", "c")
	u := New(nil, nil, p.view)
	u.Layout(400, 300)
	mouse(u, app.MouseDown, 10, 25) // on b
	p.order = []string{"a", "c"}
	u.Layout(400, 300)
	u.Layout(400, 300) // a second rebuild cancels nothing more
	if p.cancels["b"] != 1 {
		t.Fatalf("removed b: cancels %v, want b once", p.cancels)
	}
	mouse(u, app.MouseUp, 10, 25) // c is under the pointer now
	if len(p.clicks) != 0 {
		t.Fatalf("release after the removal clicked %v", p.clicks)
	}
	// A window cancel (focus lost mid-press) cancels too, once, and the
	// next release clicks nothing.
	mouse(u, app.MouseDown, 10, 5)
	u.Mouse([]app.MouseEvent{{Kind: app.MouseCancel, Button: 1}})
	u.Layout(400, 300)
	mouse(u, app.MouseUp, 10, 5)
	if p.cancels["a"] != 1 || p.clicks["a"] != 0 {
		t.Fatalf("window cancel: cancels %v clicks %v", p.cancels, p.clicks)
	}
	// A completed click cancels nothing.
	mouse(u, app.MouseDown, 10, 25)
	mouse(u, app.MouseUp, 10, 25)
	if p.clicks["c"] != 1 || p.cancels["c"] != 0 {
		t.Fatalf("plain click on c: clicks %v cancels %v", p.clicks, p.cancels)
	}
}

// A press inside a clipped viewport that wanders outside it: releasing
// outside clicks nothing; coming back and releasing on the item clicks
// it. A slider dragged out of the viewport keeps following, clamped.
func TestDragOutsideViewport(t *testing.T) {
	clicks := 0
	val := &core.Property[float32]{}
	val.Set(0.5)
	view := func() Element {
		return Div().Col().Children(
			Div().Size(200, 60).Clip().Children(
				Div().Size(100, 30).Key("btn").OnClick(func() { clicks++ }),
				Slider(val, 200),
			),
			Div().Size(200, 100),
		)
	}
	u := New(nil, nil, view)
	u.Layout(400, 300)
	mouse(u, app.MouseDown, 10, 10)
	mouse(u, app.MouseMove, 10, 150) // out of the viewport
	mouse(u, app.MouseUp, 10, 150)
	if clicks != 0 {
		t.Fatal("a release outside the viewport clicked")
	}
	mouse(u, app.MouseDown, 10, 10)
	mouse(u, app.MouseMove, 10, 150)
	mouse(u, app.MouseMove, 12, 12) // back
	mouse(u, app.MouseUp, 12, 12)
	if clicks != 1 {
		t.Fatalf("a release back on the item: %d clicks, want 1", clicks)
	}
	var sr Rect
	for _, c := range Children(Children(u.root)[0]) {
		if s, ok := c.(*SliderEl); ok {
			sr = s.rect
		}
	}
	mouse(u, app.MouseDown, sr.X+sr.W/2, sr.Y+sr.H/2)
	mouse(u, app.MouseMove, sr.X+sr.W+300, 200) // far right, below the viewport
	if v := val.Get(); v != 1 {
		t.Fatalf("slider dragged out past its end: %v, want 1", v)
	}
	mouse(u, app.MouseMove, sr.X-300, 200)
	mouse(u, app.MouseUp, sr.X-300, 200)
	if v := val.Get(); v != 0 {
		t.Fatalf("slider dragged out past its start: %v, want 0", v)
	}
	if clicks != 1 {
		t.Fatal("the slider drag clicked the button")
	}
}
