package ui

import (
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
)

// TestKeepView: a property the view does not read costs it no build, and
// everything a view can depend on builds it again.
func TestKeepView(t *testing.T) {
	var shown, other core.Property[int]
	builds := 0
	u := New(nil, nil, func() Element {
		builds++
		return Div().Size(50+float32(shown.Get()), 20).OnClick(func() {})
	})
	u.KeepView(true)
	frame := func(w float32) int {
		was := builds
		u.Layout(w, 100)
		return builds - was
	}
	frame(200)
	for i := 1; i <= 60; i++ {
		other.Set(i)
		if frame(200) != 0 {
			t.Fatal("a property it does not read built the view")
		}
	}
	if n := u.Work().Builds; n != 1 {
		t.Errorf("Work counts %d builds, want 1", n)
	}
	for _, c := range []struct {
		name string
		do   func()
	}{
		{"a property it read", func() { shown.Set(7) }},
		{"BumpRevision", core.BumpRevision},
		{"a press", func() { u.Mouse([]app.MouseEvent{{Kind: app.MouseDown, X: 5, Y: 5}}) }},
		{"a release", func() { u.Mouse([]app.MouseEvent{{Kind: app.MouseUp, X: 5, Y: 5}}) }},
		{"Touched", u.Touched},
	} {
		c.do()
		if frame(200) == 0 {
			t.Errorf("%s did not build the view", c.name)
		}
		frame(200)
		if frame(200) != 0 {
			t.Errorf("after %s the view is built every frame", c.name)
		}
	}
	if frame(300) != 1 {
		t.Error("another window size did not build the view")
	}
	u.KeepView(false)
	if frame(300) != 1 || frame(300) != 1 {
		t.Error("turned off, the view is not built every frame")
	}
}

// TestMemo: a part is built again only when what it read changed, also when
// it is inside another, and is forgotten when the view no longer uses it.
func TestMemo(t *testing.T) {
	var a, b, hide core.Property[int]
	var outer, inner, views int
	u := New(nil, nil, func() Element {
		views++
		if hide.Get() == 1 {
			return Div()
		}
		return Div().Children(Memo("outer", func() Element {
			outer++
			a.Get()
			return Div().Children(Memo("inner", func() Element {
				inner++
				return Div().Size(float32(b.Get()), 5)
			}))
		}))
	})
	step := func(name string, do func(), wantOuter, wantInner int) {
		t.Helper()
		o, i := outer, inner
		do()
		u.Layout(100, 100)
		if outer-o != wantOuter || inner-i != wantInner {
			t.Errorf("%s: outer built %d times, inner %d; want %d, %d", name, outer-o, inner-i, wantOuter, wantInner)
		}
	}
	step("first", func() {}, 1, 1)
	step("nothing", func() {}, 0, 0)
	step("again", func() {}, 0, 0) // the inner one is kept though not called
	step("outer's property", func() { a.Set(1) }, 1, 0)
	step("inner's property", func() { b.Set(9) }, 1, 1)
	step("bump", core.BumpRevision, 1, 1)
	step("hidden", func() { hide.Set(1) }, 0, 0)
	if len(u.memos) != 0 {
		t.Errorf("%d parts kept that the view does not use", len(u.memos))
	}
	step("shown", func() { hide.Set(0) }, 1, 1)

	// With the whole view kept, a part's property still reaches it.
	u.KeepView(true)
	step("kept", func() {}, 0, 0)
	was := views
	step("kept, nothing", func() {}, 0, 0)
	if views != was || len(u.memos) != 2 {
		t.Errorf("kept view: built %d times, %d parts", views-was, len(u.memos))
	}
	step("kept, inner's property", func() { b.Set(3) }, 1, 1)

	// Outside a UI, and for a key used twice, it only calls fn.
	n := 0
	fn := func() Element { n++; return Div() }
	if Memo("k", fn); n != 1 {
		t.Error("Memo outside a view did not build")
	}
	twice := New(nil, nil, func() Element {
		x, y := Memo("k", fn), Memo("k", fn)
		if x == y {
			t.Error("one element in two places")
		}
		return Div().Children(x, y)
	})
	twice.Layout(10, 10)
}
