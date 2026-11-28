package scene2d

import (
	"math/rand"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

func near(a, b core.Vec2, tol float32) bool {
	return math32.Abs(a.X-b.X) <= tol && math32.Abs(a.Y-b.Y) <= tol
}

// Parent rotation and scale propagate to children and grandchildren.
func TestParentTransformPropagates(t *testing.T) {
	tr := NewTree()
	parent := tr.Spawn(Node{})
	child := tr.Spawn(parent)
	grand := tr.Spawn(child)
	tr.SetLocal(parent, core.V2(5, 0), math32.Pi/2, core.V2(2, 2)) // at (5,0), turned 90° ccw, doubled
	tr.SetLocal(child, core.V2(1, 0), 0, core.V2(1, 3))            // one unit along the parent's x
	tr.SetLocal(grand, core.V2(0, 1), math32.Pi, core.V2(1, 1))    // one unit along the child's y
	tr.Update()

	// The child's origin: the parent's x axis points up and is 2 long.
	if got := tr.WorldPos(child); !near(got, core.V2(5, 2), 1e-5) {
		t.Fatalf("child at %v, want (5,2)", got)
	}
	// The grandchild: the child's y axis is the parent's y scaled by 3,
	// which the parent turns to point left and doubles: 6 units left.
	if got := tr.WorldPos(grand); !near(got, core.V2(-1, 2), 1e-5) {
		t.Fatalf("grandchild at %v, want (-1,2)", got)
	}
	// A point in the grandchild's space, through all three.
	x, y := tr.WorldOf(grand).Apply(1, 0)
	// The grandchild is turned 180° more: its x points along the parent's
	// -y → +x in the world... composed with the child's non-uniform scale.
	px, py := tr.WorldOf(child).Apply(0, 1) // the grandchild's origin, from the child
	gx, gy := tr.WorldOf(child).Apply(-1, 1)
	if !near(core.V2(px, py), tr.WorldPos(grand), 1e-5) || !near(core.V2(x, y), core.V2(gx, gy), 1e-5) {
		t.Fatalf("grandchild point (1,0) at (%v,%v), want (%v,%v)", x, y, gx, gy)
	}
	// Moving the parent moves everything below it at the next Update.
	tr.Local(parent).Pos = core.V2(0, 0)
	tr.Update()
	if got := tr.WorldPos(child); !near(got, core.V2(0, 2), 1e-5) {
		t.Fatalf("child after the parent moved: %v", got)
	}
	// A child whose parent is gone becomes a root with its local transform.
	tr.Despawn(parent)
	tr.Update()
	if got := tr.WorldPos(child); !near(got, core.V2(1, 0), 1e-6) {
		t.Fatalf("orphaned child at %v, want its local (1,0)", got)
	}
	if got := tr.WorldPos(grand); !near(got, core.V2(1, 3), 1e-5) { // the child's y scale is 3
		t.Fatalf("grandchild of an orphan at %v, want (1,3)", got)
	}
	// Dead handles are harmless.
	if tr.Local(parent) != nil || !tr.WorldOf(parent).IsIdentity() {
		t.Fatal("a dead handle still has a transform")
	}
}

// The conventions: world origin at the viewport centre, y up on screen,
// one unit = PixelsPerUnit × Zoom logical pixels, physical = logical ×
// Scale.
func TestCameraConventions(t *testing.T) {
	c := Camera{PixelsPerUnit: 32, Zoom: 2, Width: 800, Height: 600, Scale: 1.5}
	if got := c.WorldToScreen(core.V2(0, 0)); !near(got, core.V2(400, 300), 1e-4) {
		t.Fatalf("world origin on screen at %v", got)
	}
	if got := c.WorldToScreen(core.V2(1, 1)); !near(got, core.V2(464, 236), 1e-4) {
		t.Fatalf("(1,1) on screen at %v, want 64 px right and 64 px up", got)
	}
	if got := c.WorldToPixel(core.V2(1, 1)); !near(got, core.V2(696, 354), 1e-3) {
		t.Fatalf("(1,1) in pixels at %v, want 1.5× the screen point", got)
	}
	// The camera's position is the centre; its rotation turns the view
	// counter-clockwise: turned 90°, the camera's up points to world -x,
	// so a point one unit +x appears one pixel below the centre.
	c = Camera{Pos: core.V2(10, -4), Rot: math32.Pi / 2, Width: 100, Height: 100}
	if got := c.WorldToScreen(core.V2(10, -4)); !near(got, core.V2(50, 50), 1e-4) {
		t.Fatalf("camera position on screen at %v", got)
	}
	if got := c.WorldToScreen(core.V2(11, -4)); !near(got, core.V2(50, 51), 1e-4) {
		t.Fatalf("one unit +x with the view turned 90° ccw at %v, want straight down", got)
	}
	// Zero values mean 1.
	if got := (Camera{Width: 2, Height: 2}).WorldToScreen(core.V2(1, 0)); !near(got, core.V2(2, 1), 1e-6) {
		t.Fatalf("zero-value camera: %v", got)
	}
	// The visible box covers the viewport.
	min, max := (Camera{PixelsPerUnit: 10, Width: 200, Height: 100}).VisibleBounds()
	if !near(min, core.V2(-10, -5), 1e-4) || !near(max, core.V2(10, 5), 1e-4) {
		t.Fatalf("visible bounds %v %v", min, max)
	}
}

// World → screen → world and world → pixel → world round-trip under
// translation, zoom, rotation and non-integer DPI scales.
func TestCameraRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	r := func(lo, hi float32) float32 { return lo + rng.Float32()*(hi-lo) }
	for i := 0; i < 2000; i++ {
		c := Camera{
			Pos:           core.V2(r(-1e3, 1e3), r(-1e3, 1e3)),
			Rot:           r(-4, 4),
			Zoom:          []float32{0.25, 0.37, 1, 3, 7.5}[i%5],
			PixelsPerUnit: []float32{1, 16, 32, 100}[i%4],
			Width:         r(100, 3000), Height: r(100, 2000),
			Scale: []float32{1, 1.25, 1.5, 1.75, 2.25}[i%5],
		}
		p := core.V2(c.Pos.X+r(-50, 50), c.Pos.Y+r(-50, 50))
		// Tolerance: float32 at the point's magnitude.
		tol := 1e-5 * (1 + math32.Abs(p.X) + math32.Abs(p.Y)) * 4
		if back := c.ScreenToWorld(c.WorldToScreen(p)); !near(back, p, tol) {
			t.Fatalf("screen round trip %d: %v → %v (camera %+v)", i, p, back, c)
		}
		if back := c.PixelToWorld(c.WorldToPixel(p)); !near(back, p, tol) {
			t.Fatalf("pixel round trip %d: %v → %v (camera %+v)", i, p, back, c)
		}
		s := core.V2(r(0, c.Width), r(0, c.Height))
		if back := c.WorldToScreen(c.ScreenToWorld(s)); !near(back, s, 1e-5*(1+c.Width+c.Height+math32.Abs(c.Pos.X*c.PixelsPerUnit*c.Zoom)+math32.Abs(c.Pos.Y*c.PixelsPerUnit*c.Zoom))*4) {
			t.Fatalf("screen → world → screen %d: %v → %v", i, s, back)
		}
		// A pixel is exactly Scale logical pixels.
		lp, pp := c.WorldToScreen(p), c.WorldToPixel(p)
		if !near(pp, core.V2(lp.X*c.Scale, lp.Y*c.Scale), 1e-5*(1+math32.Abs(pp.X)+math32.Abs(pp.Y))*4) {
			t.Fatalf("pixel %v is not %v × screen %v", pp, c.Scale, lp)
		}
	}
}
