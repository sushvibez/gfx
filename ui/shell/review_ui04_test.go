//go:build linux || windows || js

package shell

import (
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"
)

func TestReviewUI04DriverProcessesHeldPointerWithoutEvents(t *testing.T) {
	core.SetVirtualClock(true)
	t.Cleanup(func() { core.SetVirtualClock(false) })
	holds := 0
	d := NewDriver(func() ui.Element {
		return ui.Div().Size(60, 40).OnPressAndHold(func() { holds++ })
	}, 120, 80)
	d.Frame(nil, nil, false)
	d.Frame(nil, []app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: 10, Y: 10}}, false)
	core.TickAnimations(time.Second)
	d.Frame(nil, nil, false)
	if holds != 1 {
		t.Fatalf("held pointer on an input-free frame fired %d callbacks, want 1", holds)
	}
	d.Frame(nil, nil, false)
	if holds != 1 {
		t.Errorf("another frame repeated the held callback: %d", holds)
	}
}
