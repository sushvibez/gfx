package camera

import (
	"math/rand"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

func v3near(a, b core.Vec3, tol float32) bool { return a.Sub(b).Length() <= tol }

func matNear(t *testing.T, what string, a, b core.Mat4, tol float32) {
	t.Helper()
	for i := range a {
		if math32.Abs(a[i]-b[i]) > tol {
			t.Fatalf("%s: [%d] = %v, want %v\n got %v\nwant %v", what, i, a[i], b[i], a, b)
		}
	}
}

// The conventions the package states: a camera looks along −Z, View is
// core.Mat4LookAt, depth runs 0 at near to 1 at far, NDC y is up.
func TestConventions(t *testing.T) {
	c := Perspective(math32.Pi/3, 0.5, 100)
	if f := c.Forward(); !v3near(f, core.V3(0, 0, -1), 1e-6) {
		t.Fatalf("identity camera looks along %v, want −Z", f)
	}
	if (Camera{}).Forward() != core.V3(0, 0, -1) {
		t.Fatal("the zero rotation is not read as the identity")
	}
	rng := rand.New(rand.NewSource(3))
	for i := 0; i < 200; i++ {
		eye := core.V3(rng.Float32()*20-10, rng.Float32()*20-10, rng.Float32()*20-10)
		at := core.V3(rng.Float32()*20-10, rng.Float32()*4-2, rng.Float32()*20-10)
		if eye.Sub(at).Length() < 0.5 {
			continue
		}
		c.Pos, c.Rot = eye, LookAt(eye, at, core.V3(0, 1, 0))
		matNear(t, "View vs Mat4LookAt", c.View(), core.Mat4LookAt(eye, at, core.V3(0, 1, 0)), 2e-5)
	}
	// Depth: near maps to 0 and far to 1; a point up and to the right
	// lands right of and above the centre in NDC.
	c = Perspective(math32.Pi/3, 0.5, 100)
	vp := c.ViewProj(1.5)
	ndc := func(p core.Vec3) core.Vec3 {
		h := vp.MulVec4(core.V4(p.X, p.Y, p.Z, 1))
		return core.V3(h.X/h.W, h.Y/h.W, h.Z/h.W)
	}
	if z := ndc(core.V3(0, 0, -0.5)).Z; math32.Abs(z) > 1e-6 {
		t.Errorf("near plane depth %v, want 0", z)
	}
	if z := ndc(core.V3(0, 0, -100)).Z; math32.Abs(z-1) > 1e-5 {
		t.Errorf("far plane depth %v, want 1", z)
	}
	if p := ndc(core.V3(1, 1, -5)); p.X <= 0 || p.Y <= 0 {
		t.Errorf("a point up and right lands at NDC %v", p)
	}
	o := Orthographic(4, -10, 10)
	matNear(t, "ortho", o.Proj(2), core.Mat4Ortho(-4, 4, -2, 2, -10, 10), 0)
}

func TestYawPitchAndLookRotation(t *testing.T) {
	for _, a := range [][2]float32{{0, 0}, {0.7, 0.3}, {-2.5, -1.2}, {3.1, 1.5}, {1.5708, 0}} {
		yaw, pitch := a[0], a[1]
		want := core.V3(math32.Sin(yaw)*math32.Cos(pitch), math32.Sin(pitch), -math32.Cos(yaw)*math32.Cos(pitch))
		c := Camera{Rot: YawPitch(yaw, pitch)}
		right, up, fwd := c.Basis()
		if !v3near(fwd, want, 1e-6) {
			t.Errorf("YawPitch(%v, %v) looks along %v, want %v", yaw, pitch, fwd, want)
		}
		if math32.Abs(right.Y) > 1e-6 || up.Y < 0 {
			t.Errorf("YawPitch(%v, %v) rolls: right %v up %v", yaw, pitch, right, up)
		}
		q := LookRotation(want, core.V3(0, 1, 0))
		if f := (Camera{Rot: q}).Forward(); !v3near(f, want, 1e-6) {
			t.Errorf("LookRotation(%v) looks along %v", want, f)
		}
	}
	// Straight up and straight down still look where asked.
	for _, f := range []core.Vec3{{Y: 1}, {Y: -1}} {
		if got := (Camera{Rot: LookRotation(f, core.V3(0, 1, 0))}).Forward(); !v3near(got, f, 1e-6) {
			t.Errorf("LookRotation(%v) looks along %v", f, got)
		}
	}
}

func testCameras() []Camera {
	p := Perspective(1.1, 0.1, 300)
	p.Pos, p.Rot = core.V3(3, 2, 9), YawPitch(0.4, -0.3)
	o := Orthographic(12, -50, 80)
	o.Pos, o.Rot = core.V3(-4, 7, 2), YawPitch(-2.2, 0.9)
	return []Camera{p, o}
}

// Ray and Project are inverses: a point along the ray through a pixel
// projects back to that pixel, and the ray through a point's projection
// passes through the point.
func TestRayProjectInverse(t *testing.T) {
	const w, h = 1280, 720
	rng := rand.New(rand.NewSource(7))
	for _, c := range testCameras() {
		for i := 0; i < 500; i++ {
			x, y := rng.Float32()*w, rng.Float32()*h
			origin, dir := c.Ray(x, y, w, h)
			if math32.Abs(dir.Length()-1) > 1e-5 {
				t.Fatalf("ray direction length %v", dir.Length())
			}
			dist := 0.5 + rng.Float32()*60
			p := origin.Add(dir.Scale(dist))
			px, ok := c.Project(p, w, h)
			if !ok || math32.Abs(px.X-x) > 0.02 || math32.Abs(px.Y-y) > 0.02 {
				t.Fatalf("ortho=%v: pixel (%v, %v) at %v projects to %v ok=%v", c.Ortho, x, y, dist, px, ok)
			}
			// The pixel and depth agree with the matrices.
			hc := c.ViewProj(float32(w) / h).MulVec4(core.V4(p.X, p.Y, p.Z, 1))
			if math32.Abs(px.Z-hc.Z/hc.W) > 1e-4 {
				t.Fatalf("ortho=%v: depth %v, matrix says %v", c.Ortho, px.Z, hc.Z/hc.W)
			}
			if sx := (hc.X/hc.W + 1) * w / 2; math32.Abs(sx-px.X) > 0.05 {
				t.Fatalf("ortho=%v: x %v, matrix says %v", c.Ortho, px.X, sx)
			}
			if sy := (1 - hc.Y/hc.W) * h / 2; math32.Abs(sy-px.Y) > 0.05 {
				t.Fatalf("ortho=%v: y %v, matrix says %v", c.Ortho, px.Y, sy)
			}
			// And back: the ray through the projection passes through p.
			o2, d2 := c.Ray(px.X, px.Y, w, h)
			if miss := p.Sub(o2).Cross(d2).Length(); miss > 2e-3 {
				t.Fatalf("ortho=%v: ray through the projection misses the point by %v", c.Ortho, miss)
			}
		}
	}
	// Behind a perspective camera there is no projection.
	c := testCameras()[0]
	if _, ok := c.Project(c.Pos.Sub(c.Forward().Scale(3)), w, h); ok {
		t.Error("a point behind the camera projected")
	}
	// WorldPerPixel: one pixel up at that distance is that far in the world.
	a, _ := c.Project(c.Pos.Add(c.Forward().Scale(20)), w, h)
	_, up, _ := c.Basis()
	b, _ := c.Project(c.Pos.Add(c.Forward().Scale(20)).Add(up.Scale(c.WorldPerPixel(20, h))), w, h)
	if math32.Abs((a.Y-b.Y)-1) > 1e-3 {
		t.Errorf("WorldPerPixel moved the projection %v pixels, want 1", a.Y-b.Y)
	}
}

// Ray agrees with render.ScreenRay over the same camera's matrix, which
// is what Renderer3D.Pick is fed.
func TestRayMatchesScreenRay(t *testing.T) {
	const w, h = 1280, 720
	for _, c := range testCameras() {
		vp := c.ViewProj(float32(w) / h)
		for _, px := range [][2]float32{{0, 0}, {640, 360}, {1279, 13}, {200, 700}} {
			o1, d1 := c.Ray(px[0], px[1], w, h)
			o2, d2, ok := render.ScreenRay(vp, px[0], px[1], w, h)
			if !ok || !v3near(d1, d2, 1e-3) || o2.Sub(o1).Cross(d1).Length() > 2e-2 {
				t.Errorf("ortho=%v pixel %v: Ray %v %v, ScreenRay %v %v ok=%v", c.Ortho, px, o1, d1, o2, d2, ok)
			}
		}
	}
}

func TestMounted(t *testing.T) {
	tg := Target{Pos: core.V3(10, 2, -3), Rot: YawPitch(math32.Pi/2, 0)} // facing +X
	c := Mounted(tg, core.V3(0, 1, -2), core.Quat{}, Perspective(1, 0.1, 100))
	if !v3near(c.Pos, core.V3(12, 3, -3), 1e-5) {
		t.Errorf("mounted at %v, want 2 ahead (+X) and 1 up", c.Pos)
	}
	if !v3near(c.Forward(), core.V3(1, 0, 0), 1e-6) {
		t.Errorf("mounted camera looks along %v", c.Forward())
	}
	tilt := core.QuatAxisAngle(core.V3(1, 0, 0), 0.35)
	if f := Mounted(tg, core.Vec3{}, tilt, c).Forward(); math32.Abs(f.Y-math32.Sin(0.35)) > 1e-6 {
		t.Errorf("an uptilted mount looks along %v", f)
	}
}

// ---- orbit ----

func TestOrbitPoseAndMatrices(t *testing.T) {
	o := NewOrbit(core.V3(1, 0, 2), 10)
	o.Yaw, o.Pitch = 0, 0
	if e := o.Eye(); !v3near(e, core.V3(1, 0, 12), 1e-6) {
		t.Fatalf("eye %v, want on +Z of the target", e)
	}
	rng := rand.New(rand.NewSource(11))
	for i := 0; i < 300; i++ {
		o.Target = core.V3(rng.Float32()*10-5, rng.Float32()*10-5, rng.Float32()*10-5)
		o.Distance = 0.5 + rng.Float32()*30
		o.Yaw, o.Pitch = rng.Float32()*12-6, rng.Float32()*3-1.5
		o.Ortho = i%2 == 1
		// Exactly the look-at, and the Camera value agrees with it.
		if o.View() != core.Mat4LookAt(o.Eye(), o.Target, core.V3(0, 1, 0)) {
			t.Fatal("Orbit.View is not Mat4LookAt")
		}
		c := o.Camera()
		matNear(t, "Camera().View", c.View(), o.View(), 2e-5)
		matNear(t, "Camera().Proj", c.Proj(1.6), o.Proj(1.6), 1e-6)
		// The target is at the middle of the view.
		px, ok := c.Project(o.Target, 800, 500)
		if !ok || math32.Abs(px.X-400) > 0.01 || math32.Abs(px.Y-250) > 0.01 {
			t.Fatalf("target projects to %v", px)
		}
	}
}

// At the poles a look-at has no up; the orbit still gives a clean view:
// the top view has −Z up the screen.
func TestOrbitPoles(t *testing.T) {
	o := NewOrbit(core.Vec3{}, 10)
	o.MinPitch, o.MaxPitch = -math32.Pi/2, math32.Pi/2
	o.SetView(ViewTop, 0)
	if o.Pitch != math32.Pi/2 {
		t.Fatalf("top view pitch %v", o.Pitch)
	}
	v := o.View()
	for i, x := range v {
		if math32.IsNaN(x) || math32.IsInf(x, 0) {
			t.Fatalf("top view matrix [%d] = %v", i, x)
		}
	}
	up := v.MulDir(core.V3(0, 0, -1)) // world −Z in view space
	if !v3near(up, core.V3(0, 1, 0), 1e-5) {
		t.Errorf("top view: world −Z is %v in the view, want up", up)
	}
	matNear(t, "Camera().View at the pole", o.Camera().View(), v, 1e-5)
	// With the default limits the pitch stops short.
	d := NewOrbit(core.Vec3{}, 10)
	d.SetView(ViewTop, 0)
	if d.Pitch != d.MaxPitch {
		t.Errorf("top view under the default limits: pitch %v, want %v", d.Pitch, d.MaxPitch)
	}
}

func TestOrbitControls(t *testing.T) {
	o := NewOrbit(core.Vec3{}, 10)
	o.Rotate(0, 100)
	if o.Pitch != o.MaxPitch {
		t.Errorf("pitch %v not clamped to %v", o.Pitch, o.MaxPitch)
	}
	o.Rotate(0, -100)
	if o.Pitch != o.MinPitch {
		t.Errorf("pitch %v not clamped to %v", o.Pitch, o.MinPitch)
	}
	o.MinDistance, o.MaxDistance = 2, 50
	o.Dolly(1000)
	if o.Distance != 50 {
		t.Errorf("distance %v not clamped", o.Distance)
	}
	o.Dolly(1e-6)
	if o.Distance != 2 {
		t.Errorf("distance %v not clamped", o.Distance)
	}

	// Pan: the point that was under the pointer follows it.
	const w, h = 900, 600
	for _, ortho := range []bool{false, true} {
		o = NewOrbit(core.V3(1, 2, 3), 12)
		o.Ortho = ortho
		p := o.Target
		a, _ := o.Camera().Project(p, w, h)
		o.Update(1.0/60, OrbitInput{Pan: core.V2(90.0/h, -45.0/h)})
		b, _ := o.Camera().Project(p, w, h)
		if math32.Abs(b.X-a.X-90) > 0.05 || math32.Abs(b.Y-a.Y+45) > 0.05 {
			t.Errorf("ortho=%v: a pan of (90, −45) pixels moved the scene by (%v, %v)", ortho, b.X-a.X, b.Y-a.Y)
		}
	}

	// DollyAbout keeps the point where it is on screen.
	o = NewOrbit(core.V3(0, 1, 0), 12)
	p := core.V3(2, 1.5, -1)
	a, _ := o.Camera().Project(p, w, h)
	o.DollyAbout(p, 0.5)
	b, _ := o.Camera().Project(p, w, h)
	if math32.Abs(a.X-b.X) > 0.05 || math32.Abs(a.Y-b.Y) > 0.05 || o.Distance != 6 {
		t.Errorf("DollyAbout moved the point from %v to %v (distance %v)", a, b, o.Distance)
	}

	// Dolly input is the log of the factor.
	o = NewOrbit(core.Vec3{}, 10)
	o.Update(0, OrbitInput{Dolly: math32.Log(1.1)})
	if math32.Abs(o.Distance-11) > 1e-5 {
		t.Errorf("dolly by log 1.1 gave distance %v", o.Distance)
	}
}

// Switching to orthographic keeps the apparent size of what is at the
// target.
func TestOrbitOrthoKeepsSize(t *testing.T) {
	const w, h = 800, 600
	o := NewOrbit(core.V3(1, 1, 1), 7)
	right, up, _ := o.basis()
	p := o.Target.Add(right.Scale(1.3)).Add(up.Scale(-0.8)) // in the target's plane
	a, _ := o.Camera().Project(p, w, h)
	o.Ortho = true
	b, _ := o.Camera().Project(p, w, h)
	if math32.Abs(a.X-b.X) > 0.01 || math32.Abs(a.Y-b.Y) > 0.01 {
		t.Errorf("perspective %v, orthographic %v", a, b)
	}
	// Nothing near the eye is clipped in orthographic.
	if d, _ := o.Camera().Project(o.Eye().Add(core.V3(0.1, 0, 0)), w, h); d.Z <= 0 || d.Z >= 1 {
		t.Errorf("a point at the eye has depth %v in orthographic", d.Z)
	}
}

// Zoom to fit: every corner of the box is inside the view less the
// stated margin, the fit is tight, and the same holds for the sphere.
func TestOrbitFit(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	for i := 0; i < 400; i++ {
		o := NewOrbit(core.V3(9, 9, 9), 3)
		o.MinPitch, o.MaxPitch = -math32.Pi/2, math32.Pi/2
		o.Yaw, o.Pitch = rng.Float32()*8-4, rng.Float32()*3-1.5
		o.FovY = 0.4 + rng.Float32()
		o.Ortho = i%2 == 1
		aspect := 0.4 + rng.Float32()*2.2
		margin := rng.Float32() * 0.4
		lo := core.V3(rng.Float32()*10-5, rng.Float32()*10-5, rng.Float32()*10-5)
		hi := lo.Add(core.V3(0.1+rng.Float32()*8, 0.1+rng.Float32()*8, 0.1+rng.Float32()*8))

		o.SetPose(o.FitBox(lo, hi, aspect, margin))
		if !v3near(o.Target, lo.Add(hi).Scale(0.5), 1e-5) {
			t.Fatalf("fit target %v is not the box's centre", o.Target)
		}
		vp := o.ViewProj(aspect)
		limit := 1 - margin
		var most float32
		for c := 0; c < 8; c++ {
			p := lo
			if c&1 != 0 {
				p.X = hi.X
			}
			if c&2 != 0 {
				p.Y = hi.Y
			}
			if c&4 != 0 {
				p.Z = hi.Z
			}
			hc := vp.MulVec4(core.V4(p.X, p.Y, p.Z, 1))
			x, y, z := hc.X/hc.W, hc.Y/hc.W, hc.Z/hc.W
			if hc.W <= 0 || math32.Abs(x) > limit+1e-3 || math32.Abs(y) > limit+1e-3 || z < 0 || z > 1 {
				t.Fatalf("ortho=%v aspect %v margin %v: corner %v at NDC (%v, %v, %v), limit %v",
					o.Ortho, aspect, margin, p, x, y, z, limit)
			}
			most = max(most, math32.Abs(x), math32.Abs(y))
		}
		if most < limit-1e-3 {
			t.Fatalf("ortho=%v: fit is loose: corners reach %v of %v", o.Ortho, most, limit)
		}

		// The sphere: its silhouette stays inside the same bounds.
		center, radius := lo.Add(hi).Scale(0.5), hi.Sub(lo).Length()/2
		o.SetPose(o.FitSphere(center, radius, aspect, margin))
		vp = o.ViewProj(aspect)
		right, up, fwd := o.basis()
		most = 0
		for k := 0; k < 64; k++ {
			a := float32(k) * 2 * math32.Pi / 64
			for _, tilt := range []float32{0, 0.3, 0.6, 0.9, 1.2} {
				// Points on the sphere, leaning toward the eye where a
				// perspective silhouette lies.
				d := right.Scale(math32.Cos(a) * math32.Cos(tilt)).Add(up.Scale(math32.Sin(a) * math32.Cos(tilt))).Sub(fwd.Scale(math32.Sin(tilt)))
				p := center.Add(d.Scale(radius))
				hc := vp.MulVec4(core.V4(p.X, p.Y, p.Z, 1))
				x, y := hc.X/hc.W, hc.Y/hc.W
				if hc.W <= 0 || math32.Abs(x) > limit+1e-3 || math32.Abs(y) > limit+1e-3 {
					t.Fatalf("ortho=%v aspect %v margin %v: sphere point at NDC (%v, %v), limit %v", o.Ortho, aspect, margin, x, y, limit)
				}
				most = max(most, math32.Abs(x), math32.Abs(y))
			}
		}
		if most < limit-0.03 {
			t.Fatalf("ortho=%v: sphere fit is loose: reaches %v of %v", o.Ortho, most, limit)
		}
	}
}

func TestOrbitTransitions(t *testing.T) {
	o := NewOrbit(core.V3(1, 2, 3), 10)
	o.Yaw = 3
	want := OrbitPose{Target: core.V3(-4, 0, 1), Distance: 25, Yaw: -3, Pitch: 0.5}
	o.TransitionTo(want, 0.4)
	steps, lastYaw := 0, o.Yaw
	for o.Transitioning() {
		o.Update(1.0/60, OrbitInput{})
		if steps++; steps > 100 {
			t.Fatal("transition never ended")
		}
		if o.Transitioning() {
			if o.Yaw < lastYaw-1e-6 || o.Yaw > 3.4 {
				t.Fatalf("yaw went the long way round: %v", o.Yaw)
			}
			lastYaw = o.Yaw
		}
	}
	if o.Pose() != want {
		t.Errorf("landed on %+v, want exactly %+v", o.Pose(), want)
	}
	if steps < 24 || steps > 25 {
		t.Errorf("a 0.4 s transition took %d steps of 1/60", steps)
	}

	// Standard views, and input that takes the camera back.
	for v, dir := range map[View]core.Vec3{
		ViewFront: {Z: 1}, ViewBack: {Z: -1}, ViewRight: {X: 1}, ViewLeft: {X: -1},
		ViewIso: core.V3(1, 1, 1).Normalize(),
	} {
		o = NewOrbit(core.Vec3{}, 10)
		o.SetView(v, 0.3)
		for i := 0; i < 30; i++ {
			o.Update(1.0/60, OrbitInput{})
		}
		if o.Transitioning() || !v3near(o.Eye().Normalize(), dir, 1e-5) {
			t.Errorf("view %d: eye direction %v, want %v", v, o.Eye().Normalize(), dir)
		}
	}
	o = NewOrbit(core.Vec3{}, 10)
	o.SetView(ViewBack, 1)
	o.Update(0.1, OrbitInput{})
	o.Update(0.1, OrbitInput{Rotate: core.V2(0.01, 0)})
	if o.Transitioning() {
		t.Error("input did not end the transition")
	}
	// A linear ease is honoured.
	o = NewOrbit(core.Vec3{}, 10)
	o.Yaw, o.Pitch, o.Ease = 0, 0, core.EaseLinear
	o.TransitionTo(OrbitPose{Distance: 10, Yaw: 1}, 1)
	o.Update(0.25, OrbitInput{})
	if math32.Abs(o.Yaw-0.25) > 1e-6 {
		t.Errorf("linear ease at a quarter: yaw %v", o.Yaw)
	}
}

// Inertia: after a flick the orbit glides, and by the same amount
// whatever the step; held, or without damping, it stops dead.
func TestOrbitInertia(t *testing.T) {
	glide := func(hz int, held bool, damping float32) float32 {
		o := NewOrbit(core.Vec3{}, 10)
		o.Yaw, o.Damping = 0, damping
		dt := 1 / float32(hz)
		// The flick: 2 rad/s for a tenth of a second.
		for i := 0; i < hz/10; i++ {
			o.Update(dt, OrbitInput{Rotate: core.V2(2*dt, 0), Held: true})
		}
		for i := 0; i < 3*hz; i++ {
			o.Update(dt, OrbitInput{Held: held})
		}
		return o.Yaw
	}
	a, b, c := glide(30, false, 5), glide(60, false, 5), glide(240, false, 5)
	want := float32(0.2 + 2.0/5) // the flick's own travel, then speed/damping
	for _, y := range []float32{a, b, c} {
		if math32.Abs(y-want) > 2e-3 {
			t.Errorf("glide ended at yaw %v, want %v (30 Hz %v, 60 Hz %v, 240 Hz %v)", y, want, a, b, c)
		}
	}
	if y := glide(60, true, 5); math32.Abs(y-0.2) > 1e-5 {
		t.Errorf("held: yaw %v, want 0.2", y)
	}
	if y := glide(60, false, 0); math32.Abs(y-0.2) > 1e-5 {
		t.Errorf("no damping: yaw %v, want 0.2", y)
	}
}
