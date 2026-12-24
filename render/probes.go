package render

// Irradiance probes (roadmap G3-16): the indirect light of a place, baked
// once and read by the material shader in place of the constant ambient
// term. A probe holds the light a matt surface at one point would take
// facing each of the six axis directions (an ambient cube, as Half-Life 2
// lit its models): exact for a surface square to an axis, which most of a
// built world is, and blended by the squares of the normal's components
// between them. Probes stand in volumes the caller places: a box with a
// lattice of probes in it, one at the centre of each cell. A surface
// inside the box takes the light of the eight probes round it, blended by
// distance; past a face of the box the volume's light fades into the
// frame's own ambient term (FrameSettings.Ambient, SkyLight, …) over that
// face's fade distance, so walking out through a doorway shows no step.
//
// This file is the data and its CPU reading (ProbeSet.Light, which is
// what the shader computes, and what the tests hold the shader to);
// probebake.go fills the probes from a trace scene, probefile.go saves
// and loads them, probegpu.go hands them to the material shader.
//
// What it is not: see docs/3d.md ("Baked indirect light") for the
// limitations: diffuse only, static, no occlusion between a probe and the
// surface it lights.

import (
	"errors"
	"fmt"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// The budgets of a ProbeSet a renderer takes (Renderer3D.SetProbes): the
// shader's loop over the volumes stops at MaxProbeVolumes, and the probes
// of all of them together fit one buffer of MaxProbes (393,216 bytes at
// 96 a probe).
const (
	MaxProbeVolumes = 8
	MaxProbes       = 4096
)

// probeFadeMin is the shortest fade a face has, in metres: a fade of zero
// is a step, which a pixel on the face itself would flicker across.
const probeFadeMin = 1e-3

// Probe is the indirect light at a point: what a matt surface there takes
// facing +x, -x, +y, -y, +z and -z, as red, green and blue in the units of
// FrameSettings.Ambient (the irradiance over π: a surface's colour times it
// is what the surface sends back).
type Probe [6][3]float32

// probeAxes are the directions a probe's six faces look in.
var probeAxes = [6]core.Vec3{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}, {Z: 1}, {Z: -1}}

// Add adds light of the given radiance arriving from direction dir (a unit
// vector pointing away from the probe), weighted by the solid angle it
// stands for: each face takes it by the cosine to its own direction.
func (p *Probe) Add(dir core.Vec3, radiance [3]float32, solidAngle float32) {
	for f := range p {
		if c := dir.Dot(probeAxes[f]); c > 0 {
			w := c * solidAngle / math32.Pi
			p[f][0] += radiance[0] * w
			p[f][1] += radiance[1] * w
			p[f][2] += radiance[2] * w
		}
	}
}

// Ambient is the light the probe puts on a matt surface facing the unit
// vector n: the three faces n is turned toward, weighted by the squares of
// its components. Exact for a surface square to an axis. Turned between
// axes it is an approximation, and how good depends on the light, not on
// how far the faces differ: under a sky that lights evenly from above
// alone a face tilted 60° from level takes 0.625 of the sky's light where
// 0.75 is due, an eighth of that light, which is the worst tilt
// (TestProbeAmbient); a face turned squarely to a small light that stands
// between two axes takes 71% of what is due and between three 58%, the
// faces it stands between holding the same; and a face such a light just
// fails to reach takes up to 38% of it. Whatever the light, the error is
// no more than 42.3% of all the light arriving at the point, which the
// six faces added together are never less than (TestProbeAmbientError).
// A face that would give less than a thousandth of its light
// (probeFaceMin) is left out, as the shader leaves it unread.
func (p *Probe) Ambient(n core.Vec3) [3]float32 {
	fx, fy, fz := 0, 2, 4
	if n.X < 0 {
		fx = 1
	}
	if n.Y < 0 {
		fy = 3
	}
	if n.Z < 0 {
		fz = 5
	}
	x, y, z := n.X*n.X, n.Y*n.Y, n.Z*n.Z
	if x <= probeFaceMin {
		x = 0
	}
	if y <= probeFaceMin {
		y = 0
	}
	if z <= probeFaceMin {
		z = 0
	}
	return [3]float32{
		p[fx][0]*x + p[fy][0]*y + p[fz][0]*z,
		p[fx][1]*x + p[fy][1]*y + p[fz][1]*z,
		p[fx][2]*x + p[fy][2]*y + p[fz][2]*z,
	}
}

// probeFaceMin is the share of a face's light under which the face is not
// read (PROBE_FACE_MIN in the shader).
const probeFaceMin = 1e-3

// probeFloats is the float32s a probe takes on the GPU: six vectors, the
// fourth component of each unused.
const probeFloats = 24

// ProbeVolume is a box of probes: Counts[0]·Counts[1]·Counts[2] of them,
// one at the centre of each cell of the box cut that many ways along x, y
// and z. Inside the box a surface takes the volume's light whole; past a
// face the light fades out over that face's fade distance (FadeMin for the
// faces at Min, FadeMax for those at Max; a smoothstep, so where this
// volume fades alone the blend moves by at most 1.5/fade of the difference
// between its light and the frame's a metre, the shortest fade's past an
// edge or a corner; ProbeSet.Light says what holds where the fades of
// several volumes overlap).
// Give a face behind a wall a fade no longer than the wall is thick, so
// the room's light does not show on the wall's far side, and the face
// across an opening a few metres.
//
// The box is axis-aligned. A point beyond the outermost probes takes the
// nearest ones' light (the lattice is not extrapolated).
type ProbeVolume struct {
	Min, Max core.Vec3
	Counts   [3]int
	// FadeMin and FadeMax are the fade distances in metres past the three
	// faces at Min and the three at Max (zero is a millimetre: a step).
	FadeMin, FadeMax core.Vec3
	// Probes holds the probes, x fastest, then y, then z
	// (ProbeVolume.Index). BakeProbes fills it.
	Probes []Probe
}

// Count is how many probes the volume's lattice has.
func (v *ProbeVolume) Count() int { return v.Counts[0] * v.Counts[1] * v.Counts[2] }

// Index is where probe (i, j, k) along x, y and z lies in Probes.
func (v *ProbeVolume) Index(i, j, k int) int { return (k*v.Counts[1]+j)*v.Counts[0] + i }

// Position is where probe (i, j, k) stands: the centre of its cell.
func (v *ProbeVolume) Position(i, j, k int) core.Vec3 {
	s := v.Max.Sub(v.Min)
	return core.V3(
		v.Min.X+s.X*(float32(i)+0.5)/float32(v.Counts[0]),
		v.Min.Y+s.Y*(float32(j)+0.5)/float32(v.Counts[1]),
		v.Min.Z+s.Z*(float32(k)+0.5)/float32(v.Counts[2]))
}

// check says what is wrong with the volume's shape, if anything. filled
// asks for the probes too: that there are as many as the lattice has and
// that every value of theirs is a light (finite, zero or more).
func (v *ProbeVolume) check(filled bool) error {
	for a := 0; a < 3; a++ {
		if v.Counts[a] < 1 || v.Counts[a] > MaxProbes {
			return fmt.Errorf("render: a probe volume has %d probes along axis %d", v.Counts[a], a)
		}
	}
	s := v.Max.Sub(v.Min)
	if !(s.X > 0 && s.Y > 0 && s.Z > 0) || !finite3(v.Min) || !finite3(v.Max) {
		return fmt.Errorf("render: a probe volume's box runs from %v to %v", v.Min, v.Max)
	}
	if !finite3(v.FadeMin) || !finite3(v.FadeMax) || min(v.FadeMin.X, v.FadeMin.Y, v.FadeMin.Z, v.FadeMax.X, v.FadeMax.Y, v.FadeMax.Z) < 0 {
		return fmt.Errorf("render: a probe volume's fades are %v and %v", v.FadeMin, v.FadeMax)
	}
	// (In 64 bits: three counts of 4096 are 2^36, which an int of 32 holds as 0.)
	if n := int64(v.Counts[0]) * int64(v.Counts[1]) * int64(v.Counts[2]); n > MaxProbes {
		return fmt.Errorf("render: a probe volume of %d probes (at most %d)", n, MaxProbes)
	}
	if !filled {
		return nil
	}
	if len(v.Probes) != v.Count() {
		return fmt.Errorf("render: a probe volume of %d×%d×%d holds %d probes", v.Counts[0], v.Counts[1], v.Counts[2], len(v.Probes))
	}
	// Every value is a light: a number, finite, not negative. One that is
	// not would be a black or a blown patch in the picture round its probe,
	// with nothing to say why.
	for i := range v.Probes {
		for f := range v.Probes[i] {
			for c, x := range v.Probes[i][f] {
				if !(finite32(x) && x >= 0) {
					return fmt.Errorf("render: probe %d of a volume holds %v on face %d, channel %d: not a light (a finite number, zero or more)", i, x, f, c)
				}
			}
		}
	}
	return nil
}

func probeSmooth(edge, x float32) float32 {
	t := min(max(x/max(edge, probeFadeMin), 0), 1)
	return t * t * (3 - 2*t)
}

// Weight is how much of the volume's light a point takes: 1 inside the
// box, falling to 0 over each face's fade distance outside it.
func (v *ProbeVolume) Weight(p core.Vec3) float32 {
	w := (1 - probeSmooth(v.FadeMin.X, v.Min.X-p.X)) * (1 - probeSmooth(v.FadeMax.X, p.X-v.Max.X))
	w *= (1 - probeSmooth(v.FadeMin.Y, v.Min.Y-p.Y)) * (1 - probeSmooth(v.FadeMax.Y, p.Y-v.Max.Y))
	w *= (1 - probeSmooth(v.FadeMin.Z, v.Min.Z-p.Z)) * (1 - probeSmooth(v.FadeMax.Z, p.Z-v.Max.Z))
	return w
}

// Ambient is the volume's light at p on a matt surface facing the unit
// vector n, in the units of FrameSettings.Ambient: the eight probes round
// p, blended along each axis by where p lies between them. So along an
// axis it moves no faster than two neighbouring probes along that axis
// differ over their spacing, and in a direction between the axes no faster
// than the three axes' slopes together, as a box's sides add to its
// diagonal: up to √2 times one axis's across a cell's face and √3 through
// a cell (TestProbeLatticeSlope).
func (v *ProbeVolume) Ambient(p, n core.Vec3) [3]float32 {
	if len(v.Probes) != v.Count() || len(v.Probes) == 0 {
		return [3]float32{}
	}
	var i0, i1 [3]int
	var f [3]float32
	pc, lo, hi := [3]float32{p.X, p.Y, p.Z}, [3]float32{v.Min.X, v.Min.Y, v.Min.Z}, [3]float32{v.Max.X, v.Max.Y, v.Max.Z}
	for a := 0; a < 3; a++ {
		cells := float32(v.Counts[a])
		u := min(max((pc[a]-lo[a])/(hi[a]-lo[a])*cells-0.5, 0), cells-1)
		fl := math32.Floor(u)
		i0[a] = int(fl)
		i1[a] = min(i0[a]+1, v.Counts[a]-1)
		f[a] = u - fl
	}
	var out [3]float32
	for c := 0; c < 8; c++ {
		ix, wx := i0[0], 1-f[0]
		if c&1 != 0 {
			ix, wx = i1[0], f[0]
		}
		iy, wy := i0[1], 1-f[1]
		if c&2 != 0 {
			iy, wy = i1[1], f[1]
		}
		iz, wz := i0[2], 1-f[2]
		if c&4 != 0 {
			iz, wz = i1[2], f[2]
		}
		w := wx * wy * wz
		if w <= 0 {
			continue
		}
		a := v.Probes[v.Index(ix, iy, iz)].Ambient(n)
		out[0], out[1], out[2] = out[0]+a[0]*w, out[1]+a[1]*w, out[2]+a[2]*w
	}
	return out
}

// ProbeSet is the baked indirect light of a scene: its probe volumes.
type ProbeSet struct {
	Volumes []ProbeVolume
}

// Count is how many probes the set holds.
func (s *ProbeSet) Count() int {
	n := 0
	if s != nil {
		for i := range s.Volumes {
			n += s.Volumes[i].Count()
		}
	}
	return n
}

// Bytes is what the set takes on the GPU: the volumes' head and 96 bytes
// a probe.
func (s *ProbeSet) Bytes() int { return probeHeadBytes + s.Count()*probeFloats*4 }

// Check says whether a renderer can take the set: at most MaxProbeVolumes
// volumes and MaxProbes probes, every volume a box with its probes, and
// every probe's values finite and not negative (a NaN, an infinity or a
// negative light is refused: DecodeProbeSet and Renderer3D.SetProbes call
// this, so neither a damaged file nor a bad bake reaches the shader). It
// reads every value, 18 a probe: a load's work, not a frame's.
func (s *ProbeSet) Check() error {
	if s == nil {
		return nil
	}
	if len(s.Volumes) > MaxProbeVolumes {
		return fmt.Errorf("render: %d probe volumes (at most %d)", len(s.Volumes), MaxProbeVolumes)
	}
	for i := range s.Volumes {
		if err := s.Volumes[i].check(true); err != nil {
			return err
		}
	}
	if n := s.Count(); n > MaxProbes {
		return fmt.Errorf("render: %d probes (at most %d)", n, MaxProbes)
	}
	return nil
}

// Weight is how much of the probes' light a point takes, 0 to 1: the
// volumes' weights there, added up and held at 1.
func (s *ProbeSet) Weight(p core.Vec3) float32 {
	var total float32
	if s != nil {
		for i := range s.Volumes {
			total += s.Volumes[i].Weight(p)
		}
	}
	return min(total, 1)
}

// Light is the indirect light at p on a matt surface facing n, in the
// units of FrameSettings.Ambient: the volumes' light where p is inside
// one, outdoor (what the frame's own ambient term gives there) where it is
// in none, and between the two across a volume's fade. Where volumes
// overlap they share the point by their weights. It is what the material
// shader computes a pixel; a caller lighting something itself (a particle,
// a sprite) can ask it the same.
//
// It has no step in it. Where one volume fades over F metres the light
// moves by no more than 1.5/F of the difference between that volume's
// light and the frame's a metre. Where the fades of several overlap each
// is under way at once: the light moves by no more than the sum of their
// 1.5/F times the largest difference between the lights that meet there,
// the volumes' and the frame's (TestProbeOverlapBound; two rooms a metre
// apart that fade over 2 m each, one holding 1 and the other 0 under a
// frame's 0.5, move it 0.4265 a metre between them, 1.14 times what
// either fade alone allows).
func (s *ProbeSet) Light(p, n core.Vec3, outdoor [3]float32) [3]float32 {
	if s == nil {
		return outdoor
	}
	var sum [3]float32
	var total float32
	for i := range s.Volumes {
		v := &s.Volumes[i]
		w := v.Weight(p)
		if w <= 0 {
			continue
		}
		a := v.Ambient(p, n)
		sum[0], sum[1], sum[2] = sum[0]+a[0]*w, sum[1]+a[1]*w, sum[2]+a[2]*w
		total += w
	}
	switch {
	case total <= 0:
		return outdoor
	case total < 1:
		k := 1 - total
		return [3]float32{outdoor[0]*k + sum[0], outdoor[1]*k + sum[1], outdoor[2]*k + sum[2]}
	}
	return [3]float32{sum[0] / total, sum[1] / total, sum[2] / total}
}

var errProbeFile = errors.New("render: not a probe file")
