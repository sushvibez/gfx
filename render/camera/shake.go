package camera

import (
	"math"

	"github.com/sushvibez/gfx/core"
)

// Shake is trauma-based camera shake. Events add trauma (an impact 0.3,
// an explosion nearby 0.8); it drains at Decay per second; the shake at
// any moment is trauma² times smooth noise, so small knocks barely
// register and big ones are violent, and it always fades out smoothly.
//
// The noise depends only on Seed and the time fed to Update, so a replay
// shakes the same way. Apply returns a shaken copy of the camera it is
// given and changes nothing else: the model underneath never drifts, and
// with no trauma the copy is the camera, bit for bit.
type Shake struct {
	// Trauma is the current level, 0 to 1.
	Trauma float32
	// Decay is how much trauma drains per second.
	Decay float32
	// Frequency is how many times a second the noise changes direction,
	// roughly (Hz).
	Frequency float32
	// MaxOffset is the translation at full shake along the camera's own
	// right, up and back; MaxAngles the rotation (radians) in pitch,
	// yaw and roll.
	MaxOffset, MaxAngles core.Vec3
	// Seed picks the noise.
	Seed uint32

	time float64
}

// NewShake is a shake that lasts about a second from full trauma, at
// 15 Hz, with up to 0.15 units of travel, 2° of pitch and yaw and 3° of
// roll.
func NewShake(seed uint32) Shake {
	return Shake{
		Decay: 1, Frequency: 15, Seed: seed,
		MaxOffset: core.V3(0.15, 0.15, 0.05),
		MaxAngles: core.V3(0.035, 0.035, 0.052),
	}
}

// Add adds trauma, up to 1.
func (s *Shake) Add(trauma float32) { s.Trauma = clamp(s.Trauma+trauma, 0, 1) }

// Update advances the noise by dt seconds and drains the trauma.
func (s *Shake) Update(dt float32) {
	s.time += float64(dt)
	s.Trauma = clamp(s.Trauma-s.Decay*dt, 0, 1)
}

// Amount is the current shake, trauma², from 0 to 1.
func (s *Shake) Amount() float32 { return s.Trauma * s.Trauma }

// Apply returns c shaken by the current amount.
func (s *Shake) Apply(c Camera) Camera {
	a := s.Amount()
	if a <= 0 {
		return c
	}
	t := s.time * float64(s.Frequency)
	q := c.rot()
	off := core.V3(
		s.MaxOffset.X*a*noise(s.Seed, 0, t),
		s.MaxOffset.Y*a*noise(s.Seed, 1, t),
		s.MaxOffset.Z*a*noise(s.Seed, 2, t),
	)
	c.Pos = c.Pos.Add(q.Rotate(off))
	pitch := core.QuatAxisAngle(core.V3(1, 0, 0), s.MaxAngles.X*a*noise(s.Seed, 3, t))
	yaw := core.QuatAxisAngle(core.V3(0, 1, 0), s.MaxAngles.Y*a*noise(s.Seed, 4, t))
	roll := core.QuatAxisAngle(core.V3(0, 0, 1), s.MaxAngles.Z*a*noise(s.Seed, 5, t))
	c.Rot = q.Mul(yaw.Mul(pitch).Mul(roll)).Normalize()
	return c
}

// noise is smooth value noise in [−1, 1] for one channel: a hashed value
// at every whole t, eased between.
func noise(seed, channel uint32, t float64) float32 {
	i := math.Floor(t)
	f := float32(t - i)
	n := uint32(int64(i))
	a, b := lattice(seed, channel, n), lattice(seed, channel, n+1)
	return a + (b-a)*f*f*(3-2*f)
}

func lattice(seed, channel, i uint32) float32 {
	h := seed ^ (channel+1)*0x9E3779B9 ^ i*0x85EBCA6B
	h ^= h >> 16
	h *= 0x7FEB352D
	h ^= h >> 15
	h *= 0x846CA68B
	h ^= h >> 16
	return float32(h>>8)/float32(1<<23) - 1
}
