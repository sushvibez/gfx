//go:build linux || windows

package workbench

import (
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

// pointed is a pane that counts what it gets of the pointer.
type pointed struct {
	demoPane
	got    []app.MouseEvent
	clicks int
	escape int
}

func (p *pointed) Frame(_ float32, mouse []app.MouseEvent) { p.got = append(p.got, mouse...) }

func (p *pointed) View() ui.Element {
	return ui.Div().Grow().CrossFill().OnClick(func() { p.clicks++ })
}

func (p *pointed) HandleKey(ev app.KeyEvent) bool {
	if ev.Down && ev.Key == app.KeyEscape {
		p.escape++
	}
	return ev.Key == app.KeyEscape
}

// TestCallout: the box moves with its thing, what is done in it does not reach the
// pane, and Escape closes the box before the pane gets the key.
func TestCallout(t *testing.T) {
	w := open(t, Options{})
	p := &pointed{}
	w.register(FileTool(), Tool{ID: deskID, Title: "Desk", Icon: "info", Open: true, New: func(c Context) (Pane, error) {
		p.demoPane = demoPane{id: c.ID, title: "Desk", s: c.Shell}
		return p, nil
	}})
	w.s.Open(deskID)
	w.frame()
	g := w.s.arr.Groups[0].Rect
	room := dock.Rect{X: g.X, Y: g.Y + dock.TabStrip, W: g.W, H: g.H - dock.TabStrip}
	thing := dock.Rect{X: room.X + 60, Y: room.Y + 200, W: 40, H: 40}
	field, pressed, closed := ui.NewInput(""), 0, 0
	c := &Callout{Pane: deskID, Width: 300, Name: "Question", Field: field,
		At: func() (dock.Rect, dock.Rect, bool) { return thing, room, true },
		View: func(width float32) ui.Element {
			return ui.Div().Col().Gap(8).Children(ui.Input(field, width), ui.Div().W(width).H(40), ui.Div().Size(60, 28).OnClick(func() { pressed++ }).Role(ui.RoleButton, "Go"))
		}, Closed: func() { closed++ }}
	w.s.OpenCallout(c)
	w.frame()
	w.frame()
	was := c.rect
	if was.X < thing.X+thing.W || was.W != 300 || !field.HasFocus() {
		t.Fatalf("the box is at %v beside %v, the keyboard in it: %v", was, thing, field.HasFocus())
	}
	thing.X += 50
	thing.Y += 30
	w.frame()
	if c.rect.X != was.X+50 || c.rect.Y != was.Y+30 {
		t.Errorf("it went from %v to %v", was, c.rect)
	}
	w.typed("abc")
	if got := field.Text.Get(); got != "abc" {
		t.Errorf("typed: %q", got)
	}

	p.got = nil
	w.press("Go")
	w.click(c.rect.X+20, c.rect.Y+60) // where it is empty
	w.send([]app.MouseEvent{{Kind: app.MouseScroll, X: c.rect.X + 20, Y: c.rect.Y + 60, ScrollY: 50}})
	if pressed != 1 || p.clicks != 0 || len(p.got) != 0 {
		t.Errorf("%d presses of the button, the pane got %d clicks and %v", pressed, p.clicks, p.got)
	}
	// A drag of the pane's goes on over the box; one of the box's stays there.
	w.drag(room.X+20, room.Y+20, c.rect.X+20, c.rect.Y+60, true)
	if n := len(p.got); n != 4 {
		t.Errorf("the pane saw %d of 4 events of its drag", n)
	}
	p.got = nil
	w.drag(c.rect.X+20, c.rect.Y+60, room.X+20, room.Y+20, true)
	if len(p.got) != 0 {
		t.Errorf("the pane saw %v of the box's", p.got)
	}

	w.key(0, app.KeyEscape, "")
	if w.s.Callout() != nil || closed != 1 || p.escape != 0 || field.HasFocus() || w.s.Focused() != deskID {
		t.Errorf("after Escape: open %v, closed %d, the pane got %d, the keyboard is in the field %v, in %s", w.s.Callout() != nil, closed, p.escape, field.HasFocus(), w.s.Focused())
	}
	w.key(0, app.KeyEscape, "")
	if p.escape != 1 {
		t.Error("the pane does not get the next Escape")
	}

	// Another tab in front closes it.
	w.s.OpenCallout(c)
	w.frame()
	other := manyTabs(t, w.s, w.s.Project(), 1)
	w.s.Open(other[0])
	w.send(nil)
	if w.s.Callout() != nil || closed != 2 {
		t.Error("it is open though its pane is hidden")
	}
}

func TestPlaceBeside(t *testing.T) {
	room := dock.Rect{X: 100, Y: 50, W: 1000, H: 600}
	in := func(r dock.Rect) bool {
		return r.X >= room.X && r.Y >= room.Y && r.X+r.W <= room.X+room.W && r.Y+r.H <= room.Y+room.H
	}
	over := func(a, b dock.Rect) bool {
		return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
	}
	for _, x := range []struct {
		thing dock.Rect
		side  int
	}{
		{dock.Rect{X: 300, Y: 300, W: 40, H: 40}, 0},
		{dock.Rect{X: 1000, Y: 300, W: 40, H: 40}, 1}, // at the right edge
		{dock.Rect{X: 110, Y: 60, W: 980, H: 200}, 2}, // as wide as the room
		{dock.Rect{X: 110, Y: 440, W: 980, H: 200}, 3},
		{dock.Rect{X: 1080, Y: 630, W: 200, H: 200}, 1}, // half out of it
	} {
		r, side := placeBeside(x.thing, room, 380, 120, -1, true)
		if side != x.side || !in(r) || over(r, x.thing) {
			t.Errorf("%v: %v at side %d", x.thing, r, side)
		}
	}
	// No room beside it: in a corner, and it does not jump about.
	big := dock.Rect{X: 120, Y: 60, W: 960, H: 560}
	r, side := placeBeside(big, room, 380, 120, -1, true)
	if !in(r) || side < 4 {
		t.Errorf("%v at %d", r, side)
	}
	// It stays on its side while it fits there.
	if _, side := placeBeside(dock.Rect{X: 600, Y: 300, W: 40, H: 40}, room, 380, 120, 1, true); side != 1 {
		t.Errorf("it went to side %d", side)
	}
	// A room that is too small.
	if r, _ := placeBeside(big, dock.Rect{X: 100, Y: 50, W: 200, H: 80}, 380, 120, -1, true); r.X < 100 || r.Y < 50 {
		t.Errorf("%v", r)
	}
	if r, _ := placeBeside(big, room, 380, 120, -1, false); !in(r) {
		t.Errorf("without a place: %v", r)
	}
}
