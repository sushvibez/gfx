package p2

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

func TestReviewG208CharacterDepenetratesCenteredCircle(t *testing.T) {
	w := NewWorld()
	w.Add(Circle(1), core.Vec2{}, LayerAll)
	c := Character{World: w, Half: core.V2(0.5, 0.5)}
	c.MoveAndSlide(core.Vec2{}, 1.0/60)
	hits := 0
	w.OverlapBox(c.Pos, c.Half, LayerAll, func(BodyID) { hits++ })
	if hits != 0 {
		t.Fatalf("centered character still overlaps the circle after depenetration at %+v", c.Pos)
	}
}
