package p2

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

func TestReviewG210AppendsWithoutReorderingPriorEvents(t *testing.T) {
	w := NewWorld()
	area := w.AddArea(Box(2, 2), core.Vec2{}, 1, 1)
	body := w.Add(Circle(1), core.Vec2{}, 1)
	events := w.Areas(nil)
	if len(events) != 1 || events[0] != (AreaEvent{Area: area, Body: body, Enter: true}) {
		t.Fatalf("enter events = %+v", events)
	}
	first := events[0]
	w.Remove(body)
	events = w.Areas(events)
	if len(events) != 2 || events[0] != first || events[1] != (AreaEvent{Area: area, Body: body, Gone: true}) {
		t.Fatalf("appended events = %+v, want existing enter followed by gone exit", events)
	}
}
