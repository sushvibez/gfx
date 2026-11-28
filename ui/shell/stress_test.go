//go:build linux || windows

package shell

import (
	"fmt"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"
)

// The UI stress fixture (roadmap UI-04): an outliner pane whose width can
// change (the resize), a 10,000-row indexed list, and a text field, on
// fixed data. built counts the rows the list's builder made, so a test can
// check only the visible window is built.
type stress struct {
	list    ui.ListState
	field   *ui.InputState
	outline core.Property[float32]
	built   int
}

const stressRows = 10_000

func newStress() *stress {
	s := &stress{field: ui.NewInput("")}
	s.outline.Set(200)
	return s
}

func (s *stress) view() ui.Element {
	rows := ui.List(&s.list, 24, stressRows, func(i int) ui.Element {
		s.built++
		return ui.Div().H(24).Row().Children(ui.Text(fmt.Sprintf("row %05d", i), ui.RGB(0xffffff))).ObjectName("row")
	}).Grow()
	outliner := ui.Div().Col().W(s.outline.Get()).Children(
		ui.Text("Outliner", ui.RGB(0xffffff)),
		ui.Div().Col().Children(ui.Text("node a", ui.RGB(0xcccccc)), ui.Text("node b", ui.RGB(0xcccccc))),
	)
	return ui.Div().Row().Children(outliner, ui.Div().Col().Grow().Children(ui.Input(s.field, 300), rows))
}

func wheel(y float32) []app.MouseEvent {
	return []app.MouseEvent{{Kind: app.MouseScroll, X: 400, Y: 300, ScrollY: y}}
}

// IdleFrame skips only when nothing can have changed: each input alone
// forces a frame.
func TestIdleFrameDecision(t *testing.T) {
	rev := core.Revision()
	base := FrameInputs{Rendered: 1, LastRevision: rev}
	if !IdleFrame(base) {
		t.Fatal("a settled frame with nothing new is not idle")
	}
	for name, f := range map[string]FrameInputs{
		"first frame":  {LastRevision: rev},
		"bounded run":  {Rendered: 1, LastRevision: rev, MaxFrames: true},
		"splash":       {Rendered: 1, LastRevision: rev, Splash: true},
		"hooked":       {Rendered: 1, LastRevision: rev, Hooked: true},
		"an event":     {Rendered: 1, LastRevision: rev, Events: 1},
		"dragging":     {Rendered: 1, LastRevision: rev, Dragging: true},
		"resized":      {Rendered: 1, LastRevision: rev, Resized: true},
		"exposed":      {Rendered: 1, LastRevision: rev, Exposed: true},
		"time-driven":  {Rendered: 1, LastRevision: rev, TimeDriven: true},
		"new revision": {Rendered: 1, LastRevision: rev - 1},
	} {
		if IdleFrame(f) {
			t.Errorf("%s: skipped", name)
		}
	}
}

// After settling, an idle event-driven run does no work at all: no build,
// no measure, no layout, no present.
func TestStressIdleDoesNoWork(t *testing.T) {
	s := newStress()
	d := NewDriver(s.view, 1000, 700)
	for i := 0; i < 5; i++ {
		d.Frame(nil, nil, false) // settle
	}
	w0, p0 := d.UI.Work(), d.Presented
	for i := 0; i < 200; i++ {
		if d.Frame(nil, nil, false) {
			t.Fatalf("idle frame %d rendered", i)
		}
	}
	if w := d.UI.Work(); w != w0 || d.Presented != p0 {
		t.Fatalf("idle run did work: %+v → %+v, presents %d → %d", w0, w, p0, d.Presented)
	}
	// One event wakes exactly one frame, then it is idle again.
	if !d.Frame([]app.KeyEvent{{Down: true, Key: app.KeyTab}}, nil, false) {
		t.Fatal("a key did not render")
	}
	if d.Frame(nil, nil, false) && d.Frame(nil, nil, false) {
		t.Fatal("did not settle again after one key")
	}
}

// Scrolling, editing and resizing each render, build only the list's
// visible window, and settle back to idle.
func TestStressWorkloads(t *testing.T) {
	s := newStress()
	d := NewDriver(s.view, 1000, 700)
	d.Frame(nil, nil, false)
	visible := func() int {
		n := 0
		for _, o := range d.UI.Objects() {
			if o.Name == "row" && o.Visible {
				n++
			}
		}
		return n
	}
	// 700 px of window with a 24 px input above: about 28 visible rows.
	if v := visible(); v < 25 || v > 30 {
		t.Fatalf("%d visible rows at rest", v)
	}

	// Scroll: every wheel frame renders and builds about a viewport of
	// rows, never the 10,000.
	for i := 0; i < 50; i++ {
		s.built = 0
		if !d.Frame(nil, wheel(72), false) {
			t.Fatalf("wheel frame %d did not render", i)
		}
		if s.built == 0 || s.built > 60 {
			t.Fatalf("wheel frame %d built %d rows", i, s.built)
		}
	}
	if s.list.Offset() <= 0 {
		t.Fatal("the list did not scroll")
	}

	// Edit text: click the field, type; every keystroke renders.
	d.Frame(nil, []app.MouseEvent{{Kind: app.MouseMove, X: 300, Y: 10}, {Kind: app.MouseDown, X: 300, Y: 10, Button: 1}, {Kind: app.MouseUp, X: 300, Y: 10, Button: 1}}, false)
	for _, r := range "stress" {
		if !d.Frame([]app.KeyEvent{{Down: true, Rune: r}, {Rune: r}}, nil, false) {
			t.Fatalf("typing %q did not render", r)
		}
	}
	if got := s.field.Text.Get(); got != "stress" {
		t.Fatalf("field = %q", got)
	}

	// Resize the outliner: the property changes, the frame renders, the
	// row count stays a viewport's.
	for _, w := range []float32{220, 260, 180} {
		s.outline.Set(w)
		if !d.Frame(nil, nil, false) {
			t.Fatalf("outliner width %v did not render", w)
		}
	}
	// And a window resize.
	d.Width = 1200
	if !d.Frame(nil, nil, true) {
		t.Fatal("a window resize did not render")
	}
	// Everything settles.
	d.Frame(nil, nil, false)
	w0 := d.UI.Work()
	for i := 0; i < 20; i++ {
		d.Frame(nil, nil, false)
	}
	if d.UI.Work() != w0 {
		t.Fatal("the workloads did not settle to idle")
	}
}

// BenchmarkParityListScroll scrolls the 10,000-row list one wheel notch a
// frame on fixed data, reporting allocations and the visible rows.
func BenchmarkParityListScroll(b *testing.B) {
	s := newStress()
	d := NewDriver(s.view, 1000, 700)
	d.Frame(nil, nil, false)
	down := wheel(72)
	up := wheel(-72)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ev := down
		if (i/100)%2 == 1 { // back and forth, so the run never hits the end
			ev = up
		}
		d.Frame(nil, ev, false)
	}
	b.StopTimer()
	n := 0
	for _, o := range d.UI.Objects() {
		if o.Name == "row" && o.Visible {
			n++
		}
	}
	b.ReportMetric(float64(n), "visible-rows")
	w := d.UI.Work()
	b.ReportMetric(float64(w.Builds)/float64(max(b.N, 1)), "builds/op")
}
