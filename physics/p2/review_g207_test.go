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

func TestReviewG207DistantDiagonalRayDoesNotHitOutsideCircle(t *testing.T) {
	w := NewWorld()
	w.Add(Circle(1), core.V2(10_000, 10_000), LayerAll)
	dir := core.V2(1, 1).Normalize()
	// The ray follows y = x + 1.4145. Its distance from the center is
	// 1.4145/sqrt(2), which is strictly bigger than the radius.
	if got, ok := w.RayCast(core.V2(0, 1.4145), dir, 20_000, LayerAll); ok {
		t.Errorf("diagonal ray outside the circle reported %+v", got)
	}
}

func TestReviewG207NormalizedDiagonalRayHitsJustInsideCircle(t *testing.T) {
	w := NewWorld()
	id := w.Add(Circle(1), core.V2(200_000, 200_000), LayerAll)
	dir := core.V2(1, 1).Normalize()
	// The line y = x + 1.4142 passes within one unit of the center.
	// The float32 unit direction has equal components, so rounding them
	// changes neither that line's slope nor the existence of the hit.
	hit, ok := w.RayCast(core.V2(0, 1.4142), dir, 300_000, LayerAll)
	if !ok || hit.Body != id || hit.Inside {
		t.Errorf("diagonal ray just inside the circle = %+v, hit %v, want an entry on %v", hit, ok, id)
	}
}

func TestReviewG207LongRayPreservesRepresentableContactPointAndNormal(t *testing.T) {
	w := NewWorld()
	id := w.Add(Circle(1), core.V2(0, 0), LayerAll)
	// The contact point and normal are both exactly representable, even
	// though rounding the distance to float32 loses the last unit.
	hit, ok := w.RayCast(core.V2(-20_000_000, 0), core.V2(1, 0), 20_000_000, LayerAll)
	if !ok || hit.Body != id || hit.Inside {
		t.Fatalf("long ray = %+v, hit %v, want an entry on %v", hit, ok, id)
	}
	want := core.V2(-1, 0)
	if hit.Point != want || hit.Normal != want {
		t.Errorf("contact point and normal = %v and %v, want both %v", hit.Point, hit.Normal, want)
	}
}
