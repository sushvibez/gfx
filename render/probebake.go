package render

// The probe bake (roadmap G3-16): BakeProbes fills probe volumes from a
// trace scene, on the CPU. It is a path tracer over the same hierarchy and
// the same shapes the GPU traces (buildTrace; the walk below is traceWGSL
// in Go), with the reference tracer's light (PathTracer): matt shapes in
// their plain colour, the sun by a shadow ray at every surface a path
// meets, the sky's gradient where a path leaves. What a probe keeps is the
// light arriving at its point from the surfaces and the sky round it; the
// sun's own direct light is not in it (the rasteriser lights surfaces with
// that itself, through its shadow map).
//
// A bake is a job run on request (when the level changes), not a frame's
// work: its cost is Probes · Rays paths of up to Bounces + 1 rays and a
// shadow ray each, on one goroutine. It is deterministic: the same scene,
// volumes and ProbeBake give the same probes to the bit on one machine
// (every probe draws from its own stream of numbers, seeded by Seed and
// the probe's place, so neither the order of the probes nor of the
// volumes matters).

import (
	"errors"
	"fmt"
	"time"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// ProbeBake is the light a bake gathers and how carefully.
type ProbeBake struct {
	// SunDir is the direction the sun's light travels, and Sun its light
	// on a surface facing it (FrameSettings.Sun; zero bakes the sky's
	// light alone).
	SunDir core.Vec3
	Sun    [3]float32
	// SkyTop and SkyHorizon are the sky's radiance overhead and at the
	// horizon (and below it), the reference tracer's gradient. SkyLight
	// gives the FrameSettings.SkyLight that lights open ground the same.
	SkyTop, SkyHorizon [3]float32
	// Bounces is how many surfaces in a row a path from a probe may be lit
	// at (1 to 8; 0 means 3). The reference tracer (PathTracer) at one
	// more is the same light on what the probes light: its first surface
	// is the one seen, which here the rasteriser draws.
	Bounces int
	// Rays is how many directions a probe looks in (0 means 1024, at most
	// 65536). The noise of a probe falls as its square root.
	Rays int
	// Seed chooses the directions and the paths' turns.
	Seed uint64
	// Progress, when it is set, is called after each probe, on the
	// goroutine that bakes, with how many probes are done and how many the
	// bake has: a full set at 4096 rays takes most of a minute. The bake
	// goes on while it returns true; when it returns false BakeProbes
	// stops there and returns ErrProbeBakeStopped and no set. It changes
	// nothing in what is baked.
	Progress func(done, total int) bool
}

// ErrProbeBakeStopped is what BakeProbes returns when ProbeBake.Progress
// stopped it.
var ErrProbeBakeStopped = errors.New("render: the probe bake was stopped")

// SkyLight is the FrameSettings.SkyLight under which open, level ground
// takes the light this bake's sky gives it: the gradient gathered over
// the upper hemisphere, over π.
func (b ProbeBake) SkyLight() RGBA {
	// ∫ mix(h, t, μ^0.42) · 2μ dμ over 0…1 = h + (t − h) · 2 / 2.42.
	const k = 2 / 2.42
	return RGBA{
		R: b.SkyHorizon[0] + (b.SkyTop[0]-b.SkyHorizon[0])*k,
		G: b.SkyHorizon[1] + (b.SkyTop[1]-b.SkyHorizon[1])*k,
		B: b.SkyHorizon[2] + (b.SkyTop[2]-b.SkyHorizon[2])*k,
		A: 1,
	}
}

// ProbeBakeStats is what a bake did.
type ProbeBakeStats struct {
	Volumes, Probes int
	Rays            int           // rays traced, shadow rays included
	Bytes           int           // what the set takes on the GPU
	Time            time.Duration // the bake's wall time
}

func (b ProbeBake) normalized() ProbeBake {
	if b.Bounces <= 0 {
		b.Bounces = 3
	}
	b.Bounces = min(b.Bounces, 8)
	if b.Rays <= 0 {
		b.Rays = 1024
	}
	b.Rays = min(b.Rays, 65536)
	return b
}

// check says what is wrong with the bake's light, if anything: a sun or a
// sky that is not a light (a number, finite, zero or more), or a sun's
// direction that is not a direction.
func (b ProbeBake) check() error {
	if !finite3(b.SunDir) {
		return fmt.Errorf("render: a probe bake's sun shines along %v", b.SunDir)
	}
	for _, l := range []struct {
		what string
		v    [3]float32
	}{{"sun", b.Sun}, {"sky overhead", b.SkyTop}, {"sky at the horizon", b.SkyHorizon}} {
		for _, x := range l.v {
			if !(finite32(x) && x >= 0) {
				return fmt.Errorf("render: a probe bake's %s is %v: not a light (finite numbers, zero or more)", l.what, l.v)
			}
		}
	}
	return nil
}

// BakeProbes bakes the light of a trace scene (the shapes
// Renderer3D.SetTraceScene takes) into the given volumes: it returns a set
// holding a copy of each with its probes filled. It needs no GPU. The
// volumes' boxes, counts and fades are the caller's; the budgets of
// ProbeSet.Check apply.
//
// What cannot be baked is an error, not a set of bad probes: a sun or a
// sky that is not finite or is negative, a shape whose place or colour is
// not finite, and a result ProbeSet.Check refuses (the set is checked
// before it is returned, so what BakeProbes returns, Renderer3D.SetProbes
// takes). It runs on the calling goroutine until it is done, or until
// ProbeBake.Progress stops it.
func BakeProbes(scene []TraceInstance, vols []ProbeVolume, cfg ProbeBake) (*ProbeSet, ProbeBakeStats, error) {
	start := time.Now()
	cfg = cfg.normalized()
	if err := cfg.check(); err != nil {
		return nil, ProbeBakeStats{}, err
	}
	for i := range scene {
		for _, x := range scene[i].Model {
			if !finite32(x) {
				return nil, ProbeBakeStats{}, fmt.Errorf("render: shape %d of a probe bake's scene is placed by a matrix that is not finite", i)
			}
		}
		for _, x := range scene[i].Color {
			if !finite32(x) {
				return nil, ProbeBakeStats{}, fmt.Errorf("render: shape %d of a probe bake's scene has the colour %v", i, scene[i].Color)
			}
		}
	}
	set := &ProbeSet{Volumes: make([]ProbeVolume, len(vols))}
	if len(vols) > MaxProbeVolumes {
		return nil, ProbeBakeStats{}, (&ProbeSet{Volumes: vols}).Check()
	}
	total := 0
	for i := range vols {
		if err := vols[i].check(false); err != nil {
			return nil, ProbeBakeStats{}, err
		}
		set.Volumes[i] = vols[i]
		set.Volumes[i].Probes = make([]Probe, vols[i].Count())
		total += vols[i].Count()
	}
	if total > MaxProbes {
		return nil, ProbeBakeStats{}, set.Check()
	}
	b := probeBaker{scene: newTraceCPU(scene), cfg: cfg}
	if l := cfg.SunDir.Length(); l > 1e-6 && cfg.Sun[0]+cfg.Sun[1]+cfg.Sun[2] > 0 {
		b.toSun, b.sunOn = cfg.SunDir.Scale(-1/l), true
	}
	done := 0
	for vi := range set.Volumes {
		v := &set.Volumes[vi]
		for k := 0; k < v.Counts[2]; k++ {
			for j := 0; j < v.Counts[1]; j++ {
				for i := 0; i < v.Counts[0]; i++ {
					pos := v.Position(i, j, k)
					// The stream is the probe's own: seeded by where it
					// stands, not by its number in the bake.
					b.rng = probeRNG(cfg.Seed ^ uint64(math32.Float32bits(pos.X))*0x9e3779b97f4a7c15 ^
						uint64(math32.Float32bits(pos.Y))*0xc2b2ae3d27d4eb4f ^ uint64(math32.Float32bits(pos.Z))*0x165667b19e3779f9)
					v.Probes[v.Index(i, j, k)] = b.probe(pos)
					done++
					if cfg.Progress != nil && !cfg.Progress(done, total) {
						return nil, ProbeBakeStats{}, ErrProbeBakeStopped
					}
				}
			}
		}
	}
	// The gate every set passes on its way to a renderer, here too: light
	// that overflowed on its way round the scene is an error now, not a
	// black patch later.
	if err := set.Check(); err != nil {
		return nil, ProbeBakeStats{}, fmt.Errorf("render: the bake's result is not a probe set: %w", err)
	}
	return set, ProbeBakeStats{Volumes: len(vols), Probes: total, Rays: b.rays, Bytes: set.Bytes(), Time: time.Since(start)}, nil
}

type probeBaker struct {
	scene *traceCPU
	cfg   ProbeBake
	toSun core.Vec3
	sunOn bool
	rng   probeRNG
	rays  int
}

// probeRNG is splitmix64: a stream of numbers from a seed.
type probeRNG uint64

func (r *probeRNG) next() uint64 {
	*r += 0x9e3779b97f4a7c15
	z := uint64(*r)
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// float is a number in [0, 1).
func (r *probeRNG) float() float32 { return float32(r.next()>>40) / (1 << 24) }

// probe gathers the light arriving at pos: Rays directions spread evenly
// over the sphere (a Fibonacci lattice, turned at random about the
// vertical and shifted, so each probe's set is its own), a path along
// each.
func (b *probeBaker) probe(pos core.Vec3) Probe {
	var out Probe
	n := b.cfg.Rays
	turn, shift := b.rng.float()*2*math32.Pi, b.rng.float()
	const golden = 2.399963229728653 // π(3 − √5)
	w := 4 * math32.Pi / float32(n)
	for i := 0; i < n; i++ {
		z := 1 - 2*(float32(i)+shift)/float32(n)
		r := math32.Sqrt(max(1-z*z, 0))
		a := turn + golden*float32(i)
		dir := core.V3(r*math32.Cos(a), z, r*math32.Sin(a))
		out.Add(dir, b.path(pos, dir), w)
	}
	return out
}

// path is the light arriving along a ray: PathTracer's loop, with the
// probe's ray in the place of the eye's.
func (b *probeBaker) path(ro, rd core.Vec3) [3]float32 {
	var light [3]float32
	through := [3]float32{1, 1, 1}
	for bounce := 0; bounce <= b.cfg.Bounces; bounce++ {
		b.rays++
		h, ok := b.scene.nearest(ro, rd, 0.01, 4000)
		if !ok {
			sky := b.sky(rd)
			light[0], light[1], light[2] = light[0]+through[0]*sky[0], light[1]+through[1]*sky[1], light[2]+through[2]*sky[2]
			break
		}
		if bounce >= b.cfg.Bounces {
			break // the path ends on a surface: no more light
		}
		p := ro.Add(rd.Scale(h.t)).Add(h.n.Scale(0.02))
		through[0], through[1], through[2] = through[0]*h.color[0], through[1]*h.color[1], through[2]*h.color[2]
		if b.sunOn {
			if nl := h.n.Dot(b.toSun); nl > 0 {
				b.rays++
				if !b.scene.any(p, b.toSun, 0.01, 4000) {
					k := nl / math32.Pi
					light[0] += through[0] * b.cfg.Sun[0] * k
					light[1] += through[1] * b.cfg.Sun[1] * k
					light[2] += through[2] * b.cfg.Sun[2] * k
				}
			}
		}
		if through[0]+through[1]+through[2] <= 0 {
			break // a black surface sends nothing on
		}
		// On: a direction over the surface, weighted by the cosine.
		a := b.rng.float() * 2 * math32.Pi
		z := b.rng.float()*2 - 1
		r := math32.Sqrt(max(1-z*z, 0))
		rd = h.n.Add(core.V3(r*math32.Cos(a), r*math32.Sin(a), z).Scale(0.98)).Normalize()
		ro = p
	}
	return light
}

// sky is the reference tracer's path_sky.
func (b *probeBaker) sky(rd core.Vec3) [3]float32 {
	t := math32.Pow(max(rd.Y, 0), 0.42)
	h, top := b.cfg.SkyHorizon, b.cfg.SkyTop
	return [3]float32{h[0] + (top[0]-h[0])*t, h[1] + (top[1]-h[1])*t, h[2] + (top[2]-h[2])*t}
}

// ---- the tracer, in Go ------------------------------------------------------

// traceCPU is a trace scene walked on the CPU: buildTrace's arrays, and
// traceWGSL's trace_any and trace_nearest (meshes included) over them.
type traceCPU struct {
	nodes []traceNode
	insts []traceInst
	tris  []traceTri
}

func newTraceCPU(insts []TraceInstance) *traceCPU {
	n, i, t := buildTrace(insts)
	return &traceCPU{nodes: n, insts: i, tris: t}
}

// The walks' bounds, as in the shader.
const (
	traceSteps = 1024
	traceLeaf  = 64
)

type traceHit struct {
	t     float32
	n     core.Vec3
	color [3]float32
}

// slab says whether a ray passes through a box between tmin and tmax. A
// ray along an axis is tested by where it starts on that axis.
func traceSlab(ro, rd core.Vec3, nd *traceNode, tmin, tmax float32) bool {
	o, d := [3]float32{ro.X, ro.Y, ro.Z}, [3]float32{rd.X, rd.Y, rd.Z}
	for a := 0; a < 3; a++ {
		if d[a] == 0 {
			if o[a] < nd.min[a] || o[a] > nd.max[a] {
				return false
			}
			continue
		}
		t0, t1 := (nd.min[a]-o[a])/d[a], (nd.max[a]-o[a])/d[a]
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		tmin, tmax = max(tmin, t0), min(tmax, t1)
		if tmin > tmax {
			return false
		}
	}
	return true
}

// local takes a ray into a shape's own space, where it keeps its parameter.
func (it *traceInst) local(ro, rd core.Vec3) (lo, ld core.Vec3) {
	r := &it.rows
	lo = core.V3(r[0][0]*ro.X+r[0][1]*ro.Y+r[0][2]*ro.Z+r[0][3], r[1][0]*ro.X+r[1][1]*ro.Y+r[1][2]*ro.Z+r[1][3], r[2][0]*ro.X+r[2][1]*ro.Y+r[2][2]*ro.Z+r[2][3])
	ld = core.V3(r[0][0]*rd.X+r[0][1]*rd.Y+r[0][2]*rd.Z, r[1][0]*rd.X+r[1][1]*rd.Y+r[1][2]*rd.Z, r[2][0]*rd.X+r[2][1]*rd.Y+r[2][2]*rd.Z)
	return lo, ld
}

// traceSpan is the part of a ray inside a shape so far, and the face it
// came in through (zero: none, the ray started inside).
type traceSpan struct {
	a, b float32
	n    core.Vec3
}

// cut keeps the part of the span inside the half-space n·p <= d.
func (s *traceSpan) cut(lo, ld, n core.Vec3, d float32) {
	denom := n.Dot(ld)
	dist := d - n.Dot(lo)
	if math32.Abs(denom) < 1e-9 {
		if dist < 0 {
			s.b = -1e30
		}
		return
	}
	t := dist / denom
	if denom > 0 {
		s.b = min(s.b, t)
	} else if t > s.a {
		s.a, s.n = t, n
	}
}

// The wedge's slanted sides.
var (
	traceWedgeA = core.V3(0.4472136, 0, 0.8944272)
	traceWedgeB = core.V3(0.4472136, 0, -0.8944272)
)

// enter is trace_enter: the span of the ray inside the shape.
func (c *traceCPU) enter(it *traceInst, ro, rd core.Vec3, tmin, tmax float32) traceSpan {
	lo, ld := it.local(ro, rd)
	s := traceSpan{a: tmin, b: tmax}
	shape := TraceShape(it.meta[0])
	if shape == TraceMesh {
		t, n, ok := c.mesh(uint32(it.mesh[0]), lo, ld, tmin, tmax, false)
		if !ok {
			s.b = -1e30
			return s
		}
		if n.Dot(ld) > 0 {
			n = n.Neg()
		}
		s.a, s.b, s.n = t, t, n
		return s
	}
	s.cut(lo, ld, core.V3(0, 1, 0), 0.5)
	s.cut(lo, ld, core.V3(0, -1, 0), 0.5)
	if shape == TraceCylinder {
		a := ld.X*ld.X + ld.Z*ld.Z
		b := lo.X*ld.X + lo.Z*ld.Z
		cc := lo.X*lo.X + lo.Z*lo.Z - 1
		if a < 1e-12 {
			if cc > 0 {
				s.b = -1e30
			}
			return s
		}
		disc := b*b - a*cc
		if disc < 0 {
			s.b = -1e30
			return s
		}
		q := math32.Sqrt(disc)
		if t0 := (-b - q) / a; t0 > s.a {
			s.a = t0
			p := lo.Add(ld.Scale(t0))
			s.n = core.V3(p.X, 0, p.Z)
		}
		s.b = min(s.b, (-b+q)/a)
		return s
	}
	s.cut(lo, ld, core.V3(-1, 0, 0), 0.5)
	if shape == TraceWedge {
		s.cut(lo, ld, traceWedgeA, 0.2236068)
		s.cut(lo, ld, traceWedgeB, 0.2236068)
		return s
	}
	s.cut(lo, ld, core.V3(1, 0, 0), 0.5)
	s.cut(lo, ld, core.V3(0, 0, 1), 0.5)
	s.cut(lo, ld, core.V3(0, 0, -1), 0.5)
	return s
}

// mesh is trace_mesh: a ray against a mesh's triangles, in the mesh's own
// space. It returns the nearest hit's parameter and the triangle's normal
// (not unit, not turned); with any set it stops at the first hit.
func (c *traceCPU) mesh(root uint32, lo, ld core.Vec3, tmin, tmax float32, any bool) (float32, core.Vec3, bool) {
	var hitN core.Vec3
	best, found := tmax, false
	var stack [24]uint32
	stack[0] = root
	sp := 1
	for steps := 0; sp > 0 && steps < traceSteps; steps++ {
		sp--
		if int(stack[sp]) >= len(c.nodes) {
			continue
		}
		nd := &c.nodes[stack[sp]]
		if !traceSlab(lo, ld, nd, tmin, best) {
			continue
		}
		if nd.count > 0 {
			for k := uint32(0); k < min(nd.count, traceLeaf) && int(nd.left+k) < len(c.tris); k++ {
				tr := &c.tris[nd.left+k]
				v0, e1, e2 := core.V3(tr.v0[0], tr.v0[1], tr.v0[2]), core.V3(tr.e1[0], tr.e1[1], tr.e1[2]), core.V3(tr.e2[0], tr.e2[1], tr.e2[2])
				pv := ld.Cross(e2)
				det := e1.Dot(pv)
				if math32.Abs(det) < 1e-12 {
					continue
				}
				tv := lo.Sub(v0)
				u := tv.Dot(pv) / det
				if u < 0 || u > 1 {
					continue
				}
				qv := tv.Cross(e1)
				v := ld.Dot(qv) / det
				if v < 0 || u+v > 1 {
					continue
				}
				if t := e2.Dot(qv) / det; t > tmin && t < best {
					best, hitN, found = t, e1.Cross(e2), true
					if any {
						return best, hitN, true
					}
				}
			}
		} else if sp < 22 {
			stack[sp], stack[sp+1] = nd.left, nd.left+1
			sp += 2
		}
	}
	return best, hitN, found
}

// nearest is trace_nearest: the nearest surface on a ray between tmin and
// tmax, its normal and its colour.
func (c *traceCPU) nearest(ro, rd core.Vec3, tmin, tmax float32) (traceHit, bool) {
	var hit traceHit
	if len(c.nodes) == 0 {
		return hit, false
	}
	best, found := tmax, false
	var stack [32]uint32
	sp := 1
	for steps := 0; sp > 0 && steps < traceSteps; steps++ {
		sp--
		nd := &c.nodes[stack[sp]]
		if !traceSlab(ro, rd, nd, tmin, best) {
			continue
		}
		if nd.count > 0 {
			for k := uint32(0); k < min(nd.count, traceLeaf); k++ {
				it := &c.insts[nd.left+k]
				s := c.enter(it, ro, rd, tmin, best)
				// A ray that starts inside a shape came in through no face.
				if s.a <= s.b && s.n.Dot(s.n) > 0 {
					best, found = s.a, true
					r := &it.rows
					hit.t = s.a
					hit.n = core.V3(r[0][0]*s.n.X+r[1][0]*s.n.Y+r[2][0]*s.n.Z, r[0][1]*s.n.X+r[1][1]*s.n.Y+r[2][1]*s.n.Z, r[0][2]*s.n.X+r[1][2]*s.n.Y+r[2][2]*s.n.Z).Normalize()
					hit.color = [3]float32{it.meta[1], it.meta[2], it.meta[3]}
				}
			}
		} else if sp < 30 {
			stack[sp], stack[sp+1] = nd.left, nd.left+1
			sp += 2
		}
	}
	return hit, found
}

// any is trace_any: whether anything stands on the ray between tmin and
// tmax. Unlike nearest, a ray that starts inside a shape is stopped by it.
func (c *traceCPU) any(ro, rd core.Vec3, tmin, tmax float32) bool {
	if len(c.nodes) == 0 {
		return false
	}
	var stack [32]uint32
	sp := 1
	for steps := 0; sp > 0 && steps < traceSteps; steps++ {
		sp--
		nd := &c.nodes[stack[sp]]
		if !traceSlab(ro, rd, nd, tmin, tmax) {
			continue
		}
		if nd.count > 0 {
			for k := uint32(0); k < min(nd.count, traceLeaf); k++ {
				it := &c.insts[nd.left+k]
				if TraceShape(it.meta[0]) == TraceMesh {
					lo, ld := it.local(ro, rd)
					if _, _, ok := c.mesh(uint32(it.mesh[0]), lo, ld, tmin, tmax, true); ok {
						return true
					}
					continue
				}
				if s := c.enter(it, ro, rd, tmin, tmax); s.a <= s.b {
					return true
				}
			}
		} else if sp < 30 {
			stack[sp], stack[sp+1] = nd.left, nd.left+1
			sp += 2
		}
	}
	return false
}
