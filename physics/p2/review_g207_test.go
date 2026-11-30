package p2

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

func TestReviewG207DistantCircleDistinguishesMissTangentAndHit(t *testing.T) {
	w := NewWorld()
	id := w.Add(Circle(1), core.V2(10000, 0), LayerAll)
	for _, tc := range []struct {
		name string
		y, t float32
		hit  bool
	}{
		{"clear miss above the circle", 2, 0, false},
		{"exact tangent", 1, 10000, true},
		{"through the centre", 0, 9999, true},
	} {
		hit, ok := w.RayCast(core.V2(0, tc.y), core.V2(1, 0), 20000, LayerAll)
		if ok != tc.hit || ok && (hit.Body != id || hit.T != tc.t || hit.Inside) {
			t.Errorf("%s: got %+v, %v, want hit=%v at %v", tc.name, hit, ok, tc.hit, tc.t)
		}
	}
}
