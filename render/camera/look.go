package camera

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// LookInput is one step's input to FirstPerson.Update and FreeFly.Update.
// The zero value is no input.
type LookInput struct {
	// Look is the pointer's travel (pixels, x right and y down) or a
	// stick's deflection times a rate times dt; the model's Sensitivity
	// turns it into radians.
	Look core.Vec2
	// Move is the wish to move, each axis in [−1, 1]: X to the right, Y
	// up, Z forward. Longer than 1 is shortened to 1, so a diagonal is
	// no faster.
	Move core.Vec3
	// Fast asks for the model's fast speed (a run, a boost).
	Fast bool
}

func (in LookInput) move() core.Vec3 {
	if l := in.Move.Length(); l > 1 {
		return in.Move.Scale(1 / l)
	}
	return in.Move
}

// FirstPerson is a walker's eyes: mouse look with a pitch clamp over a
// position on the ground. Yaw turns to the right about +Y and pitch
// looks up (YawPitch), so yaw 0 faces −Z.
//
// It knows nothing of walls or floors. A game with collision keeps Speed
// zero, moves Pos itself along Heading, and lets Update do the look; a
// viewer sets Speed and lets Update walk Pos over the horizontal plane.
type FirstPerson struct {
	Pos   core.Vec3 // the feet
	Yaw   float32
	Pitch float32

	// EyeHeight lifts the eye above Pos. Bob is added to the eye on top
	// of it, in the walker's frame (X right, Y up, Z back): the game
	// sets it each step from its own gait (a head bob, a landing dip, a
	// lean) and it never reaches Pos.
	EyeHeight float32
	Bob       core.Vec3

	// Sensitivity is radians per unit of LookInput.Look. InvertY makes
	// pushing forward look down.
	Sensitivity float32
	InvertY     bool
	// MinPitch and MaxPitch bound Pitch.
	MinPitch, MaxPitch float32

	// Speed and FastSpeed are the walk and run in world units per
	// second; zero leaves Pos to the game.
	Speed, FastSpeed float32

	FovY, Near, Far float32
}

// NewFirstPerson is a walker at pos with eyes at 1.7, looking along −Z:
// 0.0022 rad per pixel, pitch within ±1.45, a 70° field of view, and no
// speed of its own.
func NewFirstPerson(pos core.Vec3) FirstPerson {
	return FirstPerson{
		Pos: pos, EyeHeight: 1.7, Sensitivity: 0.0022,
		MinPitch: -1.45, MaxPitch: 1.45,
		FovY: 70 * math32.Pi / 180, Near: 0.1, Far: 1000,
	}
}

// Update turns by the look input and, with a Speed, walks.
func (f *FirstPerson) Update(dt float32, in LookInput) {
	f.Yaw, f.Pitch = look(f.Yaw, f.Pitch, in.Look, f.Sensitivity, f.InvertY, f.MinPitch, f.MaxPitch)
	speed := f.Speed
	if in.Fast && f.FastSpeed > 0 {
		speed = f.FastSpeed
	}
	if speed > 0 {
		m := in.move()
		fwd, right := f.Heading(), f.Right()
		f.Pos = f.Pos.Add(fwd.Scale(m.Z * speed * dt)).Add(right.Scale(m.X * speed * dt))
		f.Pos.Y += m.Y * speed * dt
	}
}

// Heading is the horizontal direction the walker faces (a unit vector
// with no Y): what a game moves along.
func (f *FirstPerson) Heading() core.Vec3 {
	s, c := math32.Sincos(f.Yaw)
	return core.V3(s, 0, -c)
}

// Right is the horizontal direction to the walker's right.
func (f *FirstPerson) Right() core.Vec3 {
	s, c := math32.Sincos(f.Yaw)
	return core.V3(c, 0, s)
}

// Eye is the eye's position: Pos lifted by EyeHeight, plus Bob.
func (f *FirstPerson) Eye() core.Vec3 {
	e := f.Pos
	e.Y += f.EyeHeight
	if f.Bob != (core.Vec3{}) {
		e = e.Add(f.Right().Scale(f.Bob.X)).Sub(f.Heading().Scale(f.Bob.Z))
		e.Y += f.Bob.Y
	}
	return e
}

// Camera is the walker's view.
func (f *FirstPerson) Camera() Camera {
	return Camera{Pos: f.Eye(), Rot: YawPitch(f.Yaw, f.Pitch), FovY: f.FovY, Near: f.Near, Far: f.Far}
}

// look applies a look input to yaw and pitch. Yaw is kept within ±π so
// it loses no precision over a long session.
func look(yaw, pitch float32, d core.Vec2, sens float32, invert bool, lo, hi float32) (float32, float32) {
	if d == (core.Vec2{}) {
		return yaw, pitch
	}
	yaw += d.X * sens
	if yaw > math32.Pi || yaw < -math32.Pi {
		yaw = wrapPi(yaw)
	}
	if invert {
		pitch += d.Y * sens
	} else {
		pitch -= d.Y * sens
	}
	return yaw, min(max(pitch, lo), hi)
}

// FreeFly is the camera of editors and debugging: it looks like
// FirstPerson and flies where it looks, X of the move along its right,
// Z along its view and Y straight up the world.
type FreeFly struct {
	Pos   core.Vec3
	Yaw   float32
	Pitch float32

	Sensitivity        float32 // radians per unit of LookInput.Look
	InvertY            bool
	MinPitch, MaxPitch float32

	// Speed and FastSpeed are world units per second.
	Speed, FastSpeed float32
	// Smoothing, when positive, is the time (seconds) the velocity takes
	// to close about two thirds of the way to what the input asks: the
	// camera eases off and glides to a stop. Zero follows the input.
	Smoothing float32

	FovY, Near, Far float32

	vel core.Vec3
}

// NewFreeFly is a fly camera at pos looking along −Z: 5 units a second,
// 25 fast, 0.0022 rad per pixel, pitch within ±1.55.
func NewFreeFly(pos core.Vec3) FreeFly {
	return FreeFly{
		Pos: pos, Sensitivity: 0.0022, MinPitch: -1.55, MaxPitch: 1.55,
		Speed: 5, FastSpeed: 25,
		FovY: math32.Pi / 3, Near: 0.05, Far: 1000,
	}
}

// Update turns by the look input and flies by the move input.
func (f *FreeFly) Update(dt float32, in LookInput) {
	f.Yaw, f.Pitch = look(f.Yaw, f.Pitch, in.Look, f.Sensitivity, f.InvertY, f.MinPitch, f.MaxPitch)
	speed := f.Speed
	if in.Fast && f.FastSpeed > 0 {
		speed = f.FastSpeed
	}
	m := in.move()
	right, _, fwd := f.Camera().Basis()
	want := right.Scale(m.X * speed).Add(fwd.Scale(m.Z * speed))
	want.Y += m.Y * speed
	if f.Smoothing <= 0 {
		f.vel = want
		f.Pos = f.Pos.Add(want.Scale(dt))
		return
	}
	// The velocity closes on want exponentially; the position is the
	// exact integral, so the path does not depend on the step.
	k := decay(1/f.Smoothing, dt)
	off := f.vel.Sub(want)
	f.Pos = f.Pos.Add(want.Scale(dt)).Add(off.Scale((1 - k) * f.Smoothing))
	f.vel = want.Add(off.Scale(k))
}

// Velocity is the camera's current velocity.
func (f *FreeFly) Velocity() core.Vec3 { return f.vel }

// Camera is the fly camera's view.
func (f *FreeFly) Camera() Camera {
	return Camera{Pos: f.Pos, Rot: YawPitch(f.Yaw, f.Pitch), FovY: f.FovY, Near: f.Near, Far: f.Far}
}
