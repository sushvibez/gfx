// Package camera holds the camera value the 3D renderer is fed from and
// the models that move one: Orbit (viewers, editors, CAD), FirstPerson,
// Follow (chase behind a moving thing) and FreeFly (editors, debugging),
// with Shake and Blend to layer on any of them.
//
// Everything is plain values over core's math: no GPU, no window, no
// clock. A model is a struct of exported settings and state with an
// Update(dt, input) that advances it by dt seconds; the same sequence of
// calls gives the same bits, so cameras replay with the simulation
// (core.FixedStep) or run on frame time, as the caller chooses. Input is
// abstract (angles, axes, factors); appinput turns app mouse events into
// it. No Update allocates.
//
// Conventions, the ones core's matrices and Renderer3D already use:
// right-handed world with +Y up; a camera looks along its local −Z with
// +X right and +Y up; projections map depth to WebGPU's [0, 1] (near 0,
// far 1) and NDC y points up; pixels are measured from the view's top
// left with y down. Angles are radians, time is seconds.
//
//	cam := orbit.Camera()                                // or any model's
//	r3.Begin(cam.ViewProj(aspect), lightDir, cam.Pos)    // Renderer3D
//	proj, view := cam.Proj(aspect), cam.View()           // render.Post wants them apart
//
// Temporal anti-aliasing's sub-pixel offset is not part of a Camera:
// Renderer3D.Jitter applies it to the view-projection given to Begin.
package camera

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Camera is a pose and a projection.
type Camera struct {
	Pos core.Vec3
	// Rot turns camera space into world space: the camera looks along
	// Rot·(0,0,−1) with Rot·(0,1,0) up. The zero quaternion is read as
	// the identity.
	Rot core.Quat

	// FovY is the vertical field of view of a perspective camera.
	FovY float32
	// Ortho selects the orthographic projection; OrthoHeight is then the
	// world height the view shows (its width follows from the aspect).
	Ortho       bool
	OrthoHeight float32
	// Near and Far are distances along the view direction. A perspective
	// Near must be positive; an orthographic Near may be negative, so
	// that what lies behind Pos is not clipped.
	Near, Far float32
}

// Perspective is a camera at the origin looking along −Z.
func Perspective(fovY, near, far float32) Camera {
	return Camera{Rot: core.QuatIdentity(), FovY: fovY, Near: near, Far: far}
}

// Orthographic is an orthographic camera at the origin looking along −Z,
// showing height world units from top to bottom.
func Orthographic(height, near, far float32) Camera {
	return Camera{Rot: core.QuatIdentity(), Ortho: true, OrthoHeight: height, Near: near, Far: far}
}

// LookRotation is the rotation of a camera that looks along forward with
// up as close to its +Y as that allows. A forward along up (or of no
// length) has no answer; it gets some rotation that still looks along
// forward, the identity for no forward at all.
func LookRotation(forward, up core.Vec3) core.Quat {
	f := forward.Normalize()
	if f == (core.Vec3{}) {
		return core.QuatIdentity()
	}
	s := f.Cross(up)
	if s.Dot(s) < 1e-12 {
		// forward is along up: any side will do, as long as it is steady.
		s = f.Cross(core.V3(1, 0, 0))
		if s.Dot(s) < 1e-12 {
			s = f.Cross(core.V3(0, 0, 1))
		}
	}
	s = s.Normalize()
	u := s.Cross(f)
	return quatFromBasis(s, u, f.Neg())
}

// LookAt is the rotation of a camera at eye looking at target.
func LookAt(eye, target, up core.Vec3) core.Quat {
	return LookRotation(target.Sub(eye), up)
}

// YawPitch is the rotation of a camera that has turned yaw to the right
// about +Y and then looks pitch above the horizon: it looks along
// (sin yaw·cos pitch, sin pitch, −cos yaw·cos pitch), so yaw 0, pitch 0
// is −Z. FirstPerson and FreeFly use it.
func YawPitch(yaw, pitch float32) core.Quat {
	sy, cy := math32.Sincos(-yaw / 2)
	sp, cp := math32.Sincos(pitch / 2)
	// (rotation about Y) · (rotation about X)
	return core.Quat{X: cy * sp, Y: sy * cp, Z: -sy * sp, W: cy * cp}
}

// quatFromBasis is the rotation whose matrix has columns x, y, z (an
// orthonormal right-handed basis).
func quatFromBasis(x, y, z core.Vec3) core.Quat {
	var q core.Quat
	if tr := x.X + y.Y + z.Z; tr > 0 {
		s := math32.Sqrt(tr+1) * 2
		q = core.Quat{X: (y.Z - z.Y) / s, Y: (z.X - x.Z) / s, Z: (x.Y - y.X) / s, W: s / 4}
	} else if x.X > y.Y && x.X > z.Z {
		s := math32.Sqrt(1+x.X-y.Y-z.Z) * 2
		q = core.Quat{X: s / 4, Y: (y.X + x.Y) / s, Z: (z.X + x.Z) / s, W: (y.Z - z.Y) / s}
	} else if y.Y > z.Z {
		s := math32.Sqrt(1+y.Y-x.X-z.Z) * 2
		q = core.Quat{X: (y.X + x.Y) / s, Y: s / 4, Z: (z.Y + y.Z) / s, W: (z.X - x.Z) / s}
	} else {
		s := math32.Sqrt(1+z.Z-x.X-y.Y) * 2
		q = core.Quat{X: (z.X + x.Z) / s, Y: (z.Y + y.Z) / s, Z: s / 4, W: (x.Y - y.X) / s}
	}
	return q.Normalize()
}

func (c Camera) rot() core.Quat {
	if c.Rot == (core.Quat{}) {
		return core.QuatIdentity()
	}
	return c.Rot
}

// Basis is the camera's right, up and forward directions in the world.
func (c Camera) Basis() (right, up, forward core.Vec3) {
	m := c.rot().Mat4()
	return core.V3(m[0], m[1], m[2]), core.V3(m[4], m[5], m[6]), core.V3(-m[8], -m[9], -m[10])
}

// Forward is the direction the camera looks along.
func (c Camera) Forward() core.Vec3 {
	_, _, f := c.Basis()
	return f
}

// View is the world-to-camera matrix (what core.Mat4LookAt builds).
func (c Camera) View() core.Mat4 {
	r, u, f := c.Basis()
	return core.Mat4{
		r.X, u.X, -f.X, 0,
		r.Y, u.Y, -f.Y, 0,
		r.Z, u.Z, -f.Z, 0,
		-r.Dot(c.Pos), -u.Dot(c.Pos), f.Dot(c.Pos), 1,
	}
}

// Proj is the projection for an aspect ratio (width over height):
// core.Mat4Perspective(FovY, aspect, Near, Far), or core.Mat4Ortho over
// OrthoHeight.
func (c Camera) Proj(aspect float32) core.Mat4 {
	if c.Ortho {
		hh := c.OrthoHeight / 2
		return core.Mat4Ortho(-hh*aspect, hh*aspect, -hh, hh, c.Near, c.Far)
	}
	return core.Mat4Perspective(c.FovY, aspect, c.Near, c.Far)
}

// ViewProj is Proj(aspect)·View(), what Renderer3D.Begin takes (with Pos
// as its camera position).
func (c Camera) ViewProj(aspect float32) core.Mat4 {
	return c.Proj(aspect).Mul(c.View())
}

// halfExtent is half the view's height at distance 1 (perspective) or at
// any distance (orthographic).
func (c Camera) halfExtent() float32 {
	if c.Ortho {
		return c.OrthoHeight / 2
	}
	return math32.Tan(c.FovY / 2)
}

// Ray is the world ray through pixel (x, y) of a w×h view, for picking:
// from Pos in perspective, from the pixel's point on the plane through
// Pos in orthographic. dir is a unit vector.
func (c Camera) Ray(x, y, w, h float32) (origin, dir core.Vec3) {
	nx, ny := 2*x/w-1, 1-2*y/h
	right, up, fwd := c.Basis()
	hh := c.halfExtent()
	side := right.Scale(nx * hh * w / h).Add(up.Scale(ny * hh))
	if c.Ortho {
		return c.Pos.Add(side), fwd
	}
	return c.Pos, fwd.Add(side).Normalize()
}

// Project is where world point p lands in a w×h view: X and Y in pixels
// (which may lie outside the view), Z the depth-buffer value (0 at Near,
// 1 at Far). ok is false for a point a perspective camera cannot see
// because it is at or behind the camera's plane; X and Y mean nothing
// then.
func (c Camera) Project(p core.Vec3, w, h float32) (px core.Vec3, ok bool) {
	right, up, fwd := c.Basis()
	d := p.Sub(c.Pos)
	x, y, z := d.Dot(right), d.Dot(up), d.Dot(fwd)
	hh := c.halfExtent()
	var depth float32
	if c.Ortho {
		depth = (z - c.Near) / (c.Far - c.Near)
	} else {
		if z <= 0 {
			return core.Vec3{}, false
		}
		hh *= z
		depth = c.Far * (z - c.Near) / (z * (c.Far - c.Near))
	}
	nx, ny := x/(hh*w/h), y/hh
	return core.V3((nx+1)*w/2, (1-ny)*h/2, depth), true
}

// WorldPerPixel is the world size of one pixel of a view viewH pixels
// tall, at distance dist along the view (any distance in orthographic):
// what a pan or a screen-sized handle scales by.
func (c Camera) WorldPerPixel(dist, viewH float32) float32 {
	if c.Ortho {
		return c.OrthoHeight / viewH
	}
	return 2 * dist * math32.Tan(c.FovY/2) / viewH
}

// Target is the pose of the thing a camera follows or rides on.
type Target struct {
	Pos core.Vec3
	Rot core.Quat // the zero quaternion is read as the identity
	Vel core.Vec3 // world units per second, for look-ahead; may be zero
}

func (t Target) rot() core.Quat {
	if t.Rot == (core.Quat{}) {
		return core.QuatIdentity()
	}
	return t.Rot
}

// Mounted is base carried rigidly by t: at offset in t's space, turned by
// rot from t's own orientation. A cockpit, hood or FPV camera, with base
// supplying the projection.
func Mounted(t Target, offset core.Vec3, rot core.Quat, base Camera) Camera {
	q := t.rot()
	if rot == (core.Quat{}) {
		rot = core.QuatIdentity()
	}
	base.Pos = t.Pos.Add(q.Rotate(offset))
	base.Rot = q.Mul(rot).Normalize()
	return base
}

func clamp(v, lo, hi float32) float32 { return min(max(v, lo), hi) }

// wrapPi brings an angle difference into [−π, π].
func wrapPi(d float32) float32 {
	d = math32.Mod(d, 2*math32.Pi)
	if d > math32.Pi {
		d -= 2 * math32.Pi
	}
	if d < -math32.Pi {
		d += 2 * math32.Pi
	}
	return d
}

// decay is e^(−rate·dt), the fraction of something left after dt when it
// drains at rate per second.
func decay(rate, dt float32) float32 { return math32.Exp(-rate * dt) }
