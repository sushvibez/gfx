package p2

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

func TestReviewG213ShallowTopContactLandsWithoutFallingThrough(t *testing.T) {
	w, top, _ := onewayWorld()
	c := newChar(w, 0, 3+0.5-Skin/2)
	c.MoveAndSlide(core.V2(0, -10), 1.0/60)
	if !c.OnGround || c.Ground != top || feet(c) < 3-Skin {
		t.Fatalf("downward motion within top contact tolerance fell through: ground=%v id=%v feet=%v", c.OnGround, c.Ground, feet(c))
	}
}
