package orbit

import (
	"math"
	"math/rand"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
)

// oldCamera is the camera as it was before it became a wrapper over
// render/camera, kept here so the wrapper can be held to the same
// matrices: the examples' screenshots depend on them.
type oldCamera struct {
	Target   core.Vec3
	Distance float32
	Yaw      float32
	Pitch    float32

	dragging     bool
	lastX, lastY float32
}

func (c *oldCamera) Handle(events []app.MouseEvent) {
	for _, m := range events {
		switch m.Kind {
		case app.MouseDown:
			if m.Button == 1 {
				c.dragging = true
				c.lastX, c.lastY = m.X, m.Y
			}
		case app.MouseUp, app.MouseCancel:
			if m.Button == 1 {
				c.dragging = false
			}
		case app.MouseMove:
			if c.dragging {
				c.Yaw += (m.X - c.lastX) * 0.008
				c.Pitch += (m.Y - c.lastY) * 0.008
				c.Pitch = min(max(c.Pitch, -1.5), 1.5)
				c.lastX, c.lastY = m.X, m.Y
			}
		case app.MouseScroll:
			c.Distance *= 1 + m.ScrollY*0.002
			c.Distance = min(max(c.Distance, 0.3), 200)
		}
	}
}

func (c *oldCamera) Eye() core.Vec3 {
	cp := math32.Cos(c.Pitch)
	return c.Target.Add(core.V3(
		c.Distance*cp*math32.Sin(c.Yaw),
		c.Distance*math32.Sin(c.Pitch),
		c.Distance*cp*math32.Cos(c.Yaw),
	))
}

func (c *oldCamera) ViewProj(w, h int) (core.Mat4, core.Vec3) {
	eye := c.Eye()
	view := core.Mat4LookAt(eye, c.Target, core.V3(0, 1, 0))
	proj := core.Mat4Perspective(math32.Pi/3, float32(w)/float32(h), 0.05, 500)
	return proj.Mul(view), eye
}

func sameMatrices(t *testing.T, what string, old *oldCamera, cam *Camera) {
	t.Helper()
	if old.Target != cam.Target || old.Distance != cam.Distance || old.Yaw != cam.Yaw || old.Pitch != cam.Pitch {
		t.Fatalf("%s: state differs: old %+v, new target %v distance %v yaw %v pitch %v",
			what, *old, cam.Target, cam.Distance, cam.Yaw, cam.Pitch)
	}
	for _, size := range [][2]int{{960, 640}, {640, 480}, {300, 900}, {1, 1}} {
		a, ea := old.ViewProj(size[0], size[1])
		b, eb := cam.ViewProj(size[0], size[1])
		if ea != eb || cam.Eye() != ea {
			t.Fatalf("%s: eye %v, old %v", what, eb, ea)
		}
		for i := range a {
			// The task's bound is 1e-6; the wrapper in fact reproduces the
			// old matrix bit for bit, which is what keeps screenshots
			// byte-identical, so hold it to that.
			if math.Abs(float64(a[i]-b[i])) > 1e-6 || a[i] != b[i] {
				t.Fatalf("%s: %dx%d view-projection[%d] = %v, old %v", what, size[0], size[1], i, b[i], a[i])
			}
		}
	}
}

// The wrapper gives the matrices the old camera gave, over a range of
// poses and after the same streams of mouse events.
func TestWrapperMatchesOldCamera(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	f := func(lo, hi float32) float32 { return lo + (hi-lo)*rng.Float32() }
	for i := 0; i < 500; i++ {
		target := core.V3(f(-50, 50), f(-50, 50), f(-50, 50))
		old := &oldCamera{Target: target, Distance: f(0.3, 200), Yaw: f(-7, 7), Pitch: f(-1.56, 1.56)}
		cam := &Camera{Target: target, Distance: old.Distance, Yaw: old.Yaw, Pitch: old.Pitch}
		sameMatrices(t, "pose", old, cam)

		// A stream of presses, moves, releases, cancels and wheel turns,
		// in batches as frames deliver them.
		for frame := 0; frame < 6; frame++ {
			var events []app.MouseEvent
			for n := rng.Intn(6); n > 0; n-- {
				e := app.MouseEvent{X: f(0, 900), Y: f(0, 600)}
				switch rng.Intn(8) {
				case 0:
					e.Kind, e.Button = app.MouseDown, 1+rng.Intn(3)
				case 1:
					e.Kind, e.Button = app.MouseUp, 1+rng.Intn(3)
				case 2:
					e.Kind, e.Button = app.MouseCancel, 1+rng.Intn(2)
				case 3:
					e.Kind, e.ScrollY = app.MouseScroll, f(-300, 300)
				default:
					e.Kind = app.MouseMove
				}
				events = append(events, e)
			}
			old.Handle(events)
			cam.Handle(events)
			sameMatrices(t, "after events", old, cam)
		}
	}
}

// The poses the examples start from.
func TestWrapperMatchesOldCameraExamplePoses(t *testing.T) {
	for _, p := range []oldCamera{
		{Distance: 5},
		{Distance: 6, Yaw: 0.6, Pitch: 0.35},
		{Target: core.V3(0, 1, 0), Distance: 4.5, Yaw: 0.5, Pitch: 0.3},
		{Target: core.V3(0, 0.9, 0), Distance: 3.2, Yaw: -0.4, Pitch: 1.5},
		{Distance: 200, Yaw: 3, Pitch: -1.5},
	} {
		old := p
		cam := &Camera{Target: p.Target, Distance: p.Distance, Yaw: p.Yaw, Pitch: p.Pitch}
		sameMatrices(t, "example pose", &old, cam)
	}
}
