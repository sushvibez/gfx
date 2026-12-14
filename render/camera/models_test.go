package camera

import (
	"math"
	"math/rand"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// ---- first person, free fly ----

func TestFirstPerson(t *testing.T) {
	f := NewFirstPerson(core.V3(5, 0, 5))
	f.Sensitivity = 0.002
	f.Update(1.0/60, LookInput{Look: core.V2(100, 50)})
	if math32.Abs(f.Yaw-0.2) > 1e-6 || math32.Abs(f.Pitch+0.1) > 1e-6 {
		t.Errorf("look: yaw %v pitch %v, want 0.2, −0.1 (right and down)", f.Yaw, f.Pitch)
	}
	c := f.Camera()
	if fw := c.Forward(); fw.X <= 0 || fw.Y >= 0 || fw.Z >= 0 {
		t.Errorf("looking right and down from −Z gives %v", fw)
	}
	if c.Pos != core.V3(5, 1.7, 5) {
		t.Errorf("eye at %v", c.Pos)
	}
	f.Update(1.0/60, LookInput{Look: core.V2(0, -1e6)})
	if f.Pitch != f.MaxPitch {
		t.Errorf("pitch %v not clamped to %v", f.Pitch, f.MaxPitch)
	}
	f.InvertY = true
	f.Update(1.0/60, LookInput{Look: core.V2(0, -1e6)})
	if f.Pitch != f.MinPitch {
		t.Errorf("inverted: pitch %v, want %v", f.Pitch, f.MinPitch)
	}
	// Sensitivity scales the look; the position is the game's.
	g := NewFirstPerson(core.Vec3{})
	g.Sensitivity = 0.004
	g.Update(1.0/60, LookInput{Look: core.V2(100, 0), Move: core.V3(1, 0, 1)})
	if math32.Abs(g.Yaw-0.4) > 1e-6 || g.Pos != (core.Vec3{}) {
		t.Errorf("yaw %v pos %v", g.Yaw, g.Pos)
	}
	// Yaw stays within ±π over a long spin.
	for i := 0; i < 10000; i++ {
		g.Update(1.0/60, LookInput{Look: core.V2(37, 0)})
	}
	if g.Yaw > math32.Pi || g.Yaw < -math32.Pi {
		t.Errorf("yaw wandered to %v", g.Yaw)
	}

	// With a speed it walks the horizontal plane along its heading, a
	// diagonal no faster, looking up or not.
	w := NewFirstPerson(core.Vec3{})
	w.Speed, w.FastSpeed = 2, 6
	w.Yaw, w.Pitch = math32.Pi/2, 1.2 // facing +X, looking up
	for i := 0; i < 60; i++ {
		w.Update(1.0/60, LookInput{Move: core.V3(0, 0, 1)})
	}
	if !v3near(w.Pos, core.V3(2, 0, 0), 1e-4) {
		t.Errorf("walked to %v, want (2, 0, 0)", w.Pos)
	}
	w.Pos = core.Vec3{}
	for i := 0; i < 60; i++ {
		w.Update(1.0/60, LookInput{Move: core.V3(1, 0, 1), Fast: true})
	}
	if math32.Abs(w.Pos.Length()-6) > 1e-3 || math32.Abs(w.Pos.Y) > 1e-6 {
		t.Errorf("ran a diagonal to %v (length %v), want 6", w.Pos, w.Pos.Length())
	}

	// The bob moves the eye in the walker's frame and never the feet.
	b := NewFirstPerson(core.V3(1, 0, 1))
	b.Yaw = math32.Pi / 2 // facing +X: right is +Z
	b.Bob = core.V3(0.1, -0.05, 0.2)
	if e := b.Eye(); !v3near(e, core.V3(1-0.2, 1.7-0.05, 1+0.1), 1e-6) {
		t.Errorf("bobbed eye at %v", e)
	}
	b.Update(1, LookInput{})
	if b.Pos != core.V3(1, 0, 1) {
		t.Errorf("the bob moved the feet to %v", b.Pos)
	}
}

func TestFreeFly(t *testing.T) {
	f := NewFreeFly(core.Vec3{})
	f.Speed, f.FastSpeed = 4, 40
	f.Pitch = 0.5
	for i := 0; i < 120; i++ {
		f.Update(1.0/120, LookInput{Move: core.V3(0, 0, 1)})
	}
	want := core.V3(0, 4*math32.Sin(0.5), -4*math32.Cos(0.5)) // it flies where it looks
	if !v3near(f.Pos, want, 1e-3) {
		t.Errorf("flew to %v, want %v", f.Pos, want)
	}
	f = NewFreeFly(core.Vec3{})
	f.Speed = 4
	f.Update(0.5, LookInput{Move: core.V3(1, 1, 0), Fast: true})
	if !v3near(f.Pos, core.V3(25, 25, 0).Scale(0.5/math32.Sqrt(2)), 1e-3) {
		t.Errorf("fast strafe and climb reached %v", f.Pos)
	}

	// Smoothing: it eases off, and the path is the same at any step.
	run := func(hz int) (core.Vec3, core.Vec3) {
		f := NewFreeFly(core.Vec3{})
		f.Speed, f.Smoothing = 6, 0.15
		dt := 1 / float32(hz)
		for i := 0; i < hz; i++ { // a second forward
			f.Update(dt, LookInput{Move: core.V3(0, 0, 1)})
		}
		for i := 0; i < hz/2; i++ { // half a second to the right
			f.Update(dt, LookInput{Move: core.V3(1, 0, 0)})
		}
		mid := f.Pos
		for i := 0; i < 2*hz; i++ { // let go
			f.Update(dt, LookInput{})
		}
		return mid, f.Pos
	}
	m30, e30 := run(30)
	m60, e60 := run(60)
	m240, e240 := run(240)
	if !v3near(m30, m240, 2e-3) || !v3near(m60, m240, 2e-3) || !v3near(e30, e240, 2e-3) || !v3near(e60, e240, 2e-3) {
		t.Errorf("smoothed flight depends on the step:\n 30 Hz %v %v\n 60 Hz %v %v\n240 Hz %v %v", m30, e30, m60, e60, m240, e240)
	}
	if !v3near(e240, core.V3(3, 0, -6), 0.02) {
		t.Errorf("glided to %v, want (3, 0, −6): the full travel, late", e240)
	}
}

// ---- follow ----

// path is a target that weaves and climbs at about 12 units a second.
func path(tm float32) Target {
	pos := core.V3(12*tm, 2+math32.Sin(tm*0.8), 6*math32.Sin(tm*0.9))
	vel := core.V3(12, 0.8*math32.Cos(tm*0.8), 5.4*math32.Cos(tm*0.9))
	return Target{Pos: pos, Vel: vel, Rot: LookRotation(vel, core.V3(0, 1, 0))}
}

func runFollow(f Follow, hz int, seconds float32, sample func(f *Follow)) {
	dt := 1 / float32(hz)
	n := int(seconds*float32(hz) + 0.5)
	for i := 0; i <= n; i++ {
		f.Update(dt, path(float32(i)*dt))
		if i%(hz/10) == 0 {
			sample(&f)
		}
	}
}

// The spring gives the same trajectory at 30, 60 and 240 steps a second.
func TestFollowFrameRateIndependent(t *testing.T) {
	for _, yawOnly := range []bool{false, true} {
		base := NewFollow(core.V3(0, 2.5, 7))
		base.LookOffset = core.V3(0, 1, 0)
		base.SmoothTime, base.LookSmoothTime, base.LookAhead = 0.3, 0.1, 0.25
		base.YawOnly = yawOnly
		var traj [3][]Camera
		for i, hz := range []int{30, 60, 240} {
			runFollow(base, hz, 6, func(f *Follow) { traj[i] = append(traj[i], f.Camera()) })
		}
		if len(traj[0]) != len(traj[2]) || len(traj[1]) != len(traj[2]) || len(traj[2]) < 60 {
			t.Fatalf("sample counts %d %d %d", len(traj[0]), len(traj[1]), len(traj[2]))
		}
		var worstPos, worstDir, travelled float32
		for k := range traj[2] {
			ref := traj[2][k]
			for _, tr := range traj[:2] {
				worstPos = max(worstPos, tr[k].Pos.Sub(ref.Pos).Length())
				worstDir = max(worstDir, tr[k].Forward().Sub(ref.Forward()).Length())
			}
			if k > 0 {
				travelled += ref.Pos.Sub(traj[2][k-1].Pos).Length()
			}
		}
		t.Logf("yawOnly=%v: over %.0f units, 30/60 Hz stray from 240 Hz by at most %.4f units and %.5f rad", yawOnly, travelled, worstPos, worstDir)
		// Over some 75 units of travel the paths agree to millimetres and
		// the view direction to hundredths of a degree.
		if travelled < 60 {
			t.Fatalf("the camera only travelled %v", travelled)
		}
		if worstPos > 0.005 || worstDir > 0.0005 {
			t.Errorf("yawOnly=%v: 30/60 Hz stray from 240 Hz by %v units, %v rad", yawOnly, worstPos, worstDir)
		}
	}
}

// A stopped target: the camera settles on its place without overshoot,
// critically damped, on the documented time scale.
func TestFollowSettles(t *testing.T) {
	f := NewFollow(core.V3(0, 2, 6))
	f.SmoothTime = 0.4
	tg := Target{}
	f.Update(1.0/60, tg) // placed at once
	if f.Eye() != core.V3(0, 2, 6) {
		t.Fatalf("first update left the camera at %v", f.Eye())
	}
	tg.Pos = core.V3(10, 0, 0) // the target jumps; the camera eases over
	f.Update(1e-6, tg)
	var at1, at2 float32
	prev := float32(0)
	for i := 1; i <= 600; i++ {
		f.Update(1.0/120, tg)
		x := f.Eye().X
		if x < prev-1e-5 || x > 10+1e-4 {
			t.Fatalf("step %d: x went %v -> %v (overshoot or reversal)", i, prev, x)
		}
		prev = x
		if i == 48 {
			at1 = x / 10
		}
		if i == 96 {
			at2 = x / 10
		}
	}
	// 1 − (1 + 2)e⁻² = 0.594 after one time constant, 1 − 5e⁻⁴ = 0.908 after two.
	if math32.Abs(at1-0.594) > 0.01 || math32.Abs(at2-0.908) > 0.01 {
		t.Errorf("closed %v after SmoothTime and %v after twice that, want 0.594 and 0.908", at1, at2)
	}
	if !v3near(f.Eye(), core.V3(10, 2, 6), 1e-3) {
		t.Errorf("settled at %v", f.Eye())
	}
	// It looks at the target.
	if px, ok := f.Camera().Project(tg.Pos, 100, 100); !ok || math32.Abs(px.X-50) > 0.01 || math32.Abs(px.Y-50) > 0.01 {
		t.Errorf("target projects to %v", px)
	}
	// At a steady speed it trails by speed × SmoothTime.
	g := NewFollow(core.V3(0, 0, 5))
	g.SmoothTime = 0.4
	for i := 0; i <= 600; i++ {
		g.Update(1.0/60, Target{Pos: core.V3(0, 0, -8*float32(i)/60)})
	}
	if lag := g.Eye().Z - (-80 + 5); math32.Abs(lag-3.2) > 0.01 {
		t.Errorf("trails by %v at 8 units a second, want 3.2", lag)
	}
	// Reset places it again; a rigid follow is always in place.
	g.Reset()
	g.Update(1.0/60, Target{Pos: core.V3(100, 0, 0)})
	if g.Eye() != core.V3(100, 0, 5) {
		t.Errorf("after Reset the camera is at %v", g.Eye())
	}
	g.SmoothTime = 0
	g.Update(1.0/60, Target{Pos: core.V3(200, 0, 0)})
	if g.Eye() != core.V3(200, 0, 5) {
		t.Errorf("rigid follow is at %v", g.Eye())
	}
}

func TestFollowYawOnlyAndLookAhead(t *testing.T) {
	// A target facing +X and banked hard: the level camera stays behind
	// and above, the full one rolls with it.
	rot := YawPitch(math32.Pi/2, 0).Mul(core.QuatAxisAngle(core.V3(0, 0, 1), 1.2))
	f := NewFollow(core.V3(0, 2, 6))
	f.YawOnly = true
	f.Update(1.0/60, Target{Rot: rot})
	if !v3near(f.Eye(), core.V3(-6, 2, 0), 1e-4) {
		t.Errorf("level camera at %v, want (−6, 2, 0)", f.Eye())
	}
	f.YawOnly = false
	f.Reset()
	f.Update(1.0/60, Target{Rot: rot})
	if v3near(f.Eye(), core.V3(-6, 2, 0), 0.5) {
		t.Errorf("the full frame did not bank: %v", f.Eye())
	}
	// Look-ahead leads into the velocity.
	g := NewFollow(core.V3(0, 0, 10))
	g.LookAhead = 0.5
	g.Update(1.0/60, Target{Vel: core.V3(4, 0, 0)})
	if fw := g.Camera().Forward(); math32.Abs(fw.X/-fw.Z-0.2) > 1e-5 {
		t.Errorf("looking along %v, want 2 units to the right at 10", fw)
	}
}

// The obstacle callback pulls the camera in at once, to Padding short of
// the hit, and lets it back out gradually; the spring underneath is
// untouched.
func TestFollowObstacle(t *testing.T) {
	wall := float32(-1) // no wall
	f := NewFollow(core.V3(0, 0, 10))
	f.Padding, f.MinDistance, f.ReleaseTime = 0.5, 1, 0.5
	f.Obstacle = func(from, to core.Vec3) (float32, bool) {
		// A wall across z = wall, between the target and the camera.
		if wall < 0 || (from.Z-wall)*(to.Z-wall) >= 0 {
			return 0, false
		}
		return (wall - from.Z) / (to.Z - from.Z), true
	}
	f.Update(1.0/60, Target{})
	if f.Eye() != core.V3(0, 0, 10) {
		t.Fatalf("clear: camera at %v", f.Eye())
	}
	wall = 4
	f.Update(1.0/60, Target{})
	if !v3near(f.Eye(), core.V3(0, 0, 3.5), 1e-5) {
		t.Errorf("wall at 4, padding 0.5: camera at %v", f.Eye())
	}
	wall = 0.7 // nearer than MinDistance allows
	f.Update(1.0/60, Target{})
	if !v3near(f.Eye(), core.V3(0, 0, 1), 1e-5) {
		t.Errorf("wall at 0.7: camera at %v, want the minimum distance", f.Eye())
	}
	wall = -1
	f.Update(1.0/60, Target{})
	if z := f.Eye().Z; z <= 1 || z > 2 {
		t.Errorf("one step after the wall went: z = %v, want a gradual release", z)
	}
	for i := 0; i < 600; i++ {
		f.Update(1.0/60, Target{})
	}
	if !v3near(f.Eye(), core.V3(0, 0, 10), 1e-3) {
		t.Errorf("released to %v", f.Eye())
	}
	// The release is the same at any step.
	release := func(hz int) float32 {
		g := f
		g.Reset()
		wall = 4
		g.Update(1/float32(hz), Target{})
		wall = -1
		for i := 0; i < hz/2; i++ {
			g.Update(1/float32(hz), Target{})
		}
		return g.Eye().Z
	}
	if a, b := release(30), release(240); math32.Abs(a-b) > 1e-3 {
		t.Errorf("release after half a second: %v at 30 Hz, %v at 240 Hz", a, b)
	}
}

// ---- shake ----

func TestShake(t *testing.T) {
	base := Perspective(1, 0.1, 100)
	base.Pos, base.Rot = core.V3(1, 2, 3), YawPitch(0.7, -0.2)

	s := NewShake(42)
	if s.Apply(base) != base {
		t.Fatal("no trauma: Apply changed the camera")
	}
	s.Add(0.9)
	s.Add(0.9)
	if s.Trauma != 1 {
		t.Fatalf("trauma %v, want capped at 1", s.Trauma)
	}
	other, reseeded := s, s
	reseeded.Seed = 43
	var moved, turned, differs bool
	var prev Camera
	for i := 0; i < 200; i++ {
		s.Update(1.0 / 120)
		other.Update(1.0 / 120)
		reseeded.Update(1.0 / 120)
		c := s.Apply(base)
		if c != other.Apply(base) {
			t.Fatal("the same seed and steps gave different shakes")
		}
		if c != reseeded.Apply(base) {
			differs = true
		}
		a := s.Amount()
		if want := s.Trauma * s.Trauma; a != want {
			t.Fatalf("amount %v, want trauma² = %v", a, want)
		}
		if a > 0 {
			// Within the stated bounds, scaled by trauma².
			local := base.Rot.Conjugate().Rotate(c.Pos.Sub(base.Pos))
			if math32.Abs(local.X) > s.MaxOffset.X*a+1e-5 || math32.Abs(local.Y) > s.MaxOffset.Y*a+1e-5 || math32.Abs(local.Z) > s.MaxOffset.Z*a+1e-5 {
				t.Fatalf("offset %v beyond %v × %v", local, s.MaxOffset, a)
			}
			if ang := math32.Acos(min(c.Forward().Dot(base.Forward()), 1)); ang > (s.MaxAngles.X+s.MaxAngles.Y)*a+1e-3 {
				t.Fatalf("turned %v rad at amount %v", ang, a)
			}
			moved = moved || c.Pos != base.Pos
			turned = turned || c.Rot != base.Rot
			// Smooth: consecutive steps are close.
			if i > 0 && c.Pos.Sub(prev.Pos).Length() > 0.05 {
				t.Fatalf("step %d jumped %v", i, c.Pos.Sub(prev.Pos).Length())
			}
			if math32.Abs(c.Rot.X*c.Rot.X+c.Rot.Y*c.Rot.Y+c.Rot.Z*c.Rot.Z+c.Rot.W*c.Rot.W-1) > 1e-5 {
				t.Fatal("shaken rotation is not a unit quaternion")
			}
			// The projection is the base's.
			if c.FovY != base.FovY || c.Near != base.Near || c.Far != base.Far {
				t.Fatal("shake changed the projection")
			}
		}
		prev = c
	}
	if !moved || !turned || !differs {
		t.Errorf("moved=%v turned=%v differs-by-seed=%v", moved, turned, differs)
	}
	// Decay 1 from trauma 1: spent after a second, and the camera is the
	// base again, bit for bit.
	if s.Trauma != 0 || s.Apply(base) != base {
		t.Errorf("after 200 steps of 1/120: trauma %v, camera %+v", s.Trauma, s.Apply(base))
	}
	// The decay does not depend on the step.
	a, b := NewShake(1), NewShake(1)
	a.Add(1)
	b.Add(1)
	for i := 0; i < 15; i++ {
		a.Update(1.0 / 30)
	}
	for i := 0; i < 120; i++ {
		b.Update(1.0 / 240)
	}
	if math32.Abs(a.Trauma-b.Trauma) > 1e-4 || math32.Abs(a.Trauma-0.5) > 1e-4 {
		t.Errorf("trauma after half a second: %v at 30 Hz, %v at 240 Hz", a.Trauma, b.Trauma)
	}
}

func TestNoise(t *testing.T) {
	var sum float64
	var lo, hi float32
	for i := 0; i < 20000; i++ {
		n := noise(9, uint32(i%6), float64(i)*0.137)
		if n < -1 || n > 1 {
			t.Fatalf("noise %v out of range", n)
		}
		lo, hi = min(lo, n), max(hi, n)
		sum += float64(n)
	}
	if lo > -0.9 || hi < 0.9 || math.Abs(sum/20000) > 0.05 {
		t.Errorf("noise range [%v, %v], mean %v", lo, hi, sum/20000)
	}
	// Continuous across the lattice points.
	if d := math32.Abs(noise(9, 0, 4.999999) - noise(9, 0, 5.000001)); d > 1e-4 {
		t.Errorf("noise jumps %v across a lattice point", d)
	}
}

// ---- blend ----

func TestLerpAndBlend(t *testing.T) {
	a := Perspective(0.8, 0.1, 100)
	a.Pos, a.Rot = core.V3(0, 1, 5), YawPitch(0, 0)
	b := Perspective(1.4, 0.5, 400)
	b.Pos, b.Rot = core.V3(10, 3, -5), YawPitch(math32.Pi/2, 0.4)

	if Lerp(a, b, 0) != a || Lerp(a, b, -1) != a || Lerp(a, b, 1) != b || Lerp(a, b, 2) != b {
		t.Fatal("endpoints are not exact")
	}
	m := Lerp(a, b, 0.5)
	if !v3near(m.Pos, core.V3(5, 2, 0), 1e-6) || math32.Abs(m.FovY-1.1) > 1e-6 || math32.Abs(m.Near-0.3) > 1e-6 || math32.Abs(m.Far-250) > 1e-4 {
		t.Errorf("midpoint %+v", m)
	}
	// Slerp: halfway round the arc, equally far from both ends.
	da, db := math32.Acos(m.Forward().Dot(a.Forward())), math32.Acos(m.Forward().Dot(b.Forward()))
	if math32.Abs(da-db) > 1e-4 || da < 0.5 {
		t.Errorf("midpoint is %v rad from a and %v from b", da, db)
	}

	// Perspective to orthographic: the pose blends, the projection cuts
	// at the midpoint.
	o := Orthographic(8, -20, 60)
	o.Pos, o.Rot = b.Pos, b.Rot
	early, late := Lerp(a, o, 0.49), Lerp(a, o, 0.5)
	if early.Ortho || early.FovY != a.FovY || early.Near != a.Near || !late.Ortho || late.OrthoHeight != 8 || late.Near != -20 {
		t.Errorf("cut: before %+v, after %+v", early, late)
	}
	if !v3near(early.Pos, a.Pos.Lerp(o.Pos, 0.49), 1e-6) {
		t.Errorf("the pose did not blend across the cut: %v", early.Pos)
	}
	// Two orthographic cameras blend their heights.
	o2 := o
	o2.OrthoHeight = 16
	if h := Lerp(o, o2, 0.25).OrthoHeight; math32.Abs(h-10) > 1e-6 {
		t.Errorf("ortho height %v", h)
	}

	bl := Blend{Duration: 0.5}
	if bl.Mix(a, b) != a || bl.Done() {
		t.Fatal("a fresh blend is not at its first camera")
	}
	var last float32
	steps := 0
	for !bl.Done() {
		bl.Update(1.0 / 64)
		w := bl.Weight()
		if w < last || w > 1 {
			t.Fatalf("weight went %v -> %v", last, w)
		}
		last = w
		if steps++; steps > 100 {
			t.Fatal("blend never ended")
		}
	}
	if steps != 32 || bl.Weight() != 1 || bl.Mix(a, b) != b {
		t.Errorf("after %d steps: weight %v", steps, bl.Weight())
	}
	bl.Restart()
	bl.Ease = core.EaseLinear
	bl.Update(0.125)
	if math32.Abs(bl.Weight()-0.25) > 1e-6 {
		t.Errorf("linear blend at a quarter: %v", bl.Weight())
	}
	// No duration is a cut.
	if cut := (Blend{}); !cut.Done() || cut.Mix(a, b) != b {
		t.Error("a blend with no duration is not a cut")
	}
}

// ---- determinism and allocations ----

// script drives every model with the same pseudo-random input and
// returns everything they produced.
func script(hz int) []Camera {
	rng := rand.New(rand.NewSource(99))
	r := func() float32 { return rng.Float32()*2 - 1 }
	dt := 1 / float32(hz)
	o := NewOrbit(core.V3(0, 1, 0), 8)
	o.Damping = 4
	fp := NewFirstPerson(core.Vec3{})
	fp.Speed = 3
	fly := NewFreeFly(core.V3(0, 5, 0))
	fly.Smoothing = 0.2
	fo := NewFollow(core.V3(0, 2, 6))
	fo.LookAhead, fo.LookSmoothTime, fo.ReleaseTime, fo.Padding = 0.2, 0.1, 0.3, 0.2
	fo.Obstacle = func(from, to core.Vec3) (float32, bool) { return 0.6, to.X > 20 && to.X < 30 }
	sh := NewShake(7)
	bl := Blend{Duration: 2}
	var out []Camera
	for i := 0; i < 5*hz; i++ {
		in := OrbitInput{}
		if i%7 < 3 {
			in = OrbitInput{Rotate: core.V2(r()*0.05, r()*0.05), Pan: core.V2(r()*0.01, r()*0.01), Dolly: r() * 0.02, Held: true}
		}
		if i == 2*hz {
			o.SetView(ViewIso, 0.5)
		}
		o.Update(dt, in)
		li := LookInput{Look: core.V2(r()*8, r()*8), Move: core.V3(r(), r(), r()), Fast: i%50 < 10}
		fp.Update(dt, li)
		fly.Update(dt, li)
		fo.Update(dt, path(float32(i)*dt))
		if i%90 == 0 {
			sh.Add(0.6)
		}
		sh.Update(dt)
		bl.Update(dt)
		out = append(out, o.Camera(), fp.Camera(), fly.Camera(), sh.Apply(fo.Camera()), bl.Mix(fly.Camera(), fo.Camera()))
	}
	return out
}

// The same inputs give the same bits.
func TestDeterministic(t *testing.T) {
	a, b := script(60), script(60)
	if len(a) != len(b) || len(a) == 0 {
		t.Fatal("scripts differ in length")
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("run 2 differs at output %d: %+v vs %+v", i, a[i], b[i])
		}
		for _, x := range []float32{a[i].Pos.X, a[i].Pos.Y, a[i].Pos.Z, a[i].Rot.X, a[i].Rot.Y, a[i].Rot.Z, a[i].Rot.W} {
			if math32.IsNaN(x) || math32.IsInf(x, 0) {
				t.Fatalf("output %d is not finite: %+v", i, a[i])
			}
		}
	}
}

var sink Camera

// No Update, and nothing on the way to the matrices, allocates.
func TestNoAllocations(t *testing.T) {
	o := NewOrbit(core.V3(0, 1, 0), 8)
	o.Damping = 4
	fp := NewFirstPerson(core.Vec3{})
	fp.Speed = 3
	fly := NewFreeFly(core.V3(0, 5, 0))
	fly.Smoothing = 0.2
	fo := NewFollow(core.V3(0, 2, 6))
	fo.LookAhead, fo.LookSmoothTime, fo.ReleaseTime = 0.2, 0.1, 0.3
	hits := 0
	fo.Obstacle = func(from, to core.Vec3) (float32, bool) { hits++; return 0.5, hits%2 == 0 }
	sh := NewShake(7)
	sh.Decay = 0
	sh.Add(1)
	bl := Blend{Duration: 1e9}
	var mat core.Mat4
	i := 0
	cases := map[string]func(){
		"Orbit.Update": func() {
			o.Update(1.0/60, OrbitInput{Rotate: core.V2(0.01, 0.002), Pan: core.V2(0.001, 0), Dolly: 0.001})
			o.Update(1.0/60, OrbitInput{})
			sink, mat = o.Camera(), o.ViewProj(1.5)
		},
		"Orbit transition": func() {
			o.SetView(View(i%7), 0.2)
			o.Update(1.0/60, OrbitInput{})
			sink.Pos = o.FitBox(core.V3(-1, -1, -1), core.V3(1, 2, 3), 1.5, 0.1).Target
		},
		"FirstPerson.Update": func() {
			fp.Update(1.0/60, LookInput{Look: core.V2(3, 1), Move: core.V3(1, 0, 1)})
			sink = fp.Camera()
		},
		"FreeFly.Update": func() {
			fly.Update(1.0/60, LookInput{Look: core.V2(3, 1), Move: core.V3(1, 0.5, 1), Fast: true})
			sink = fly.Camera()
		},
		"Follow.Update": func() {
			fo.Update(1.0/60, path(float32(i)/60))
			sink = fo.Camera()
		},
		"Shake": func() {
			sh.Update(1.0 / 60)
			sink = sh.Apply(sink)
		},
		"Blend": func() {
			bl.Update(1.0 / 60)
			sink = bl.Mix(fly.Camera(), fo.Camera())
		},
		"Camera": func() {
			mat = sink.ViewProj(1.5)
			p, _ := sink.Project(core.V3(1, 2, 3), 800, 600)
			sink.Pos, _ = sink.Ray(p.X, p.Y, 800, 600)
		},
	}
	for name, f := range cases {
		if n := testing.AllocsPerRun(200, func() { f(); i++ }); n != 0 {
			t.Errorf("%s: %v allocations per run", name, n)
		}
	}
	_ = mat
}
