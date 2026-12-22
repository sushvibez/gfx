package render

// Irradiance probes on the GPU (roadmap G3-16): one storage buffer
// (Renderer3D.probes.buf, binding 20 of the material pass's group 0)
// holding the volumes and their probes, written when the set is given
// (SetProbes) and never by a frame. The material shader reads it where it
// used to take the frame's ambient term alone: probe_light below is
// ProbeSet.Light in WGSL.
//
// The binding budget (WebGPU's default limits, which a browser holds a
// page to): the material shader's fragment stage reads 8 storage buffers
// with this one (the frame block, the materials, the lights, the
// clusters, the trace scene's three, the probes) of the 8 a stage may,
// and 16 sampled textures of 16. Nothing more can be bound there: what
// comes next has to share a buffer. This one is laid out for that: the
// head's y, z and w are free to say where another section starts in cube.
// TestProbeBindingBudget counts them from the source.

import (
	"encoding/binary"
	"math"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// probeHeadBytes is the buffer before the probes: a head of four words,
// the box that holds every volume (two vectors) and MaxProbeVolumes
// volumes of 80 bytes.
const probeHeadBytes = 16 + 32 + MaxProbeVolumes*80

// probeWGSL is the probes' half of the material shader.
const probeWGSL = `
// Irradiance probes (probes.go, whose ProbeSet.Light is this in Go). A
// volume is a box with a lattice of probes, one at the centre of each
// cell; a probe is six vectors: the light on a matt surface facing +x, -x,
// +y, -y, +z and -z.
struct ProbeVol {
    lo : vec4f,        // xyz the box's low corner
    hi : vec4f,        // xyz its high corner
    fade_lo : vec4f,   // xyz how far past each low face the volume's light fades out, in metres (never 0)
    fade_hi : vec4f,   // and past each high face
    n : vec4u,         // xyz probes along x, y and z (1 or more), w the volume's first probe
}
struct Probes {
    head : vec4u,                // x how many volumes (0: none, and nothing else is read)
    lo : vec4f,                  // xyz the low corner of the box that holds every volume and its fades
    hi : vec4f,                  // xyz its high corner
    vols : array<ProbeVol, 8>,
    cube : array<vec4f>,         // six a probe
}
@group(0) @binding(20) var<storage, read> probes : Probes;
const PROBE_VOLUMES = 8u;
// A face of a probe that would give a surface less than this share of its
// light is not read (Probe.Ambient leaves it out too): a wall square to
// the axes reads one face of each probe, not three.
const PROBE_FACE_MIN = 0.001;

// One face of the eight probes round a point, blended: at is that face of
// the low corner's probe in cube, step how far on the next probe along x,
// y and z is (0 past the outermost, where the nearest one's light holds),
// f the point's place between them.
fn probe_face(at : u32, step : vec3u, f : vec3f) -> vec3f {
    let c00 = mix(probes.cube[at].xyz, probes.cube[at + step.x].xyz, f.x);
    let c10 = mix(probes.cube[at + step.y].xyz, probes.cube[at + step.y + step.x].xyz, f.x);
    let c01 = mix(probes.cube[at + step.z].xyz, probes.cube[at + step.z + step.x].xyz, f.x);
    let c11 = mix(probes.cube[at + step.z + step.y].xyz, probes.cube[at + step.z + step.y + step.x].xyz, f.x);
    return mix(mix(c00, c10, f.y), mix(c01, c11, f.y), f.z);
}

// The indirect light at a point on a surface facing n: the volumes' light
// where the point is inside one, outdoor (the frame's own ambient term
// there) where it is in none, between the two across a volume's fade.
fn probe_light(world : vec3f, n : vec3f, outdoor : vec3f) -> vec3f {
    // Outside every volume and its fades (most of an open level): two
    // vectors read, and done.
    if (any(world < probes.lo.xyz) || any(world > probes.hi.xyz)) { return outdoor; }
    var sum = vec3f(0.0);
    var total = 0.0;
    // Of a probe's six faces, the three the surface is turned toward, by
    // the squares of its normal's components.
    let sq = n * n;
    let face = vec3u(select(0u, 1u, n.x < 0.0), select(2u, 3u, n.y < 0.0), select(4u, 5u, n.z < 0.0));
    let count = min(probes.head.x, PROBE_VOLUMES);
    for (var v = 0u; v < count; v++) {
        let pv = probes.vols[v];
        let wv = (1.0 - smoothstep(vec3f(0.0), pv.fade_lo.xyz, pv.lo.xyz - world)) *
                 (1.0 - smoothstep(vec3f(0.0), pv.fade_hi.xyz, world - pv.hi.xyz));
        let w = wv.x * wv.y * wv.z;
        if (w <= 0.0) { continue; }
        // The eight probes round the point: a probe stands at the centre of
        // its cell, and past the outermost the nearest one's light holds.
        let cells = vec3f(pv.n.xyz);
        let u = clamp((world - pv.lo.xyz) / (pv.hi.xyz - pv.lo.xyz) * cells - 0.5, vec3f(0.0), cells - 1.0);
        let fl = floor(u);
        let f = u - fl;
        let i0 = vec3u(fl);
        let i1 = min(i0 + vec3u(1u), pv.n.xyz - vec3u(1u));
        let at = (pv.n.w + (i0.z * pv.n.y + i0.y) * pv.n.x + i0.x) * 6u;
        let step = vec3u(6u, pv.n.x * 6u, pv.n.x * pv.n.y * 6u) * (i1 - i0);
        var e = vec3f(0.0);
        if (sq.x > PROBE_FACE_MIN) { e += probe_face(at + face.x, step, f) * sq.x; }
        if (sq.y > PROBE_FACE_MIN) { e += probe_face(at + face.y, step, f) * sq.y; }
        if (sq.z > PROBE_FACE_MIN) { e += probe_face(at + face.z, step, f) * sq.z; }
        sum += e * w;
        total += w;
    }
    if (total <= 0.0) { return outdoor; }
    if (total < 1.0) { return outdoor * (1.0 - total) + sum; }
    return sum / total;
}
`

// ProbeStats is the probe set a renderer holds.
type ProbeStats struct {
	Volumes, Probes int
	Bytes           int // of the set in its GPU buffer
}

// probeState is the renderer's probes: the buffer the material shader
// reads, and what is in it.
type probeState struct {
	buf   *gpu.Buffer
	stats ProbeStats
}

// SetProbes gives the renderer the baked indirect light of the scene
// (BakeProbes, DecodeProbeSet): from the next frame, material draws inside
// a probe volume take its light in place of the frame's ambient term
// (FrameSettings.Ambient, SkyAmbient, SkyLight and what dims it), and
// blend into that term across the volume's fades. The material's own
// occlusion and traced occlusion dim it as they dim the ambient term.
// nil, or a set with no volumes, takes the probes away, and the picture is
// what it was without them. The set is copied to the GPU here and now, so
// call it when a level loads or is baked again, not every frame; a frame
// pays nothing on the CPU for it. A set past the budgets (ProbeSet.Check)
// is refused and the renderer keeps what it had.
func (r *Renderer3D) SetProbes(set *ProbeSet) error {
	if err := set.Check(); err != nil {
		return err
	}
	volumes := 0
	if set != nil {
		volumes = len(set.Volumes)
	}
	// One probe's room at least: the shader's array may not be empty.
	b := make([]byte, 0, probeHeadBytes+max(set.Count(), 1)*probeFloats*4)
	u := func(v uint32) { b = binary.LittleEndian.AppendUint32(b, v) }
	f := func(v float32) { u(math.Float32bits(v)) }
	v4 := func(v core.Vec3) { f(v.X); f(v.Y); f(v.Z); f(0) }
	fade := func(v core.Vec3) core.Vec3 {
		return core.V3(max(v.X, probeFadeMin), max(v.Y, probeFadeMin), max(v.Z, probeFadeMin))
	}
	u(uint32(volumes))
	u(0)
	u(0)
	u(0)
	// The box that holds every volume and its fades: outside it a pixel
	// reads nothing more. (With no volumes it is never read.)
	var lo, hi core.Vec3
	for i := 0; i < volumes; i++ {
		v := &set.Volumes[i]
		vlo, vhi := v.Min.Sub(fade(v.FadeMin)), v.Max.Add(fade(v.FadeMax))
		if i == 0 {
			lo, hi = vlo, vhi
		}
		lo = core.V3(min(lo.X, vlo.X), min(lo.Y, vlo.Y), min(lo.Z, vlo.Z))
		hi = core.V3(max(hi.X, vhi.X), max(hi.Y, vhi.Y), max(hi.Z, vhi.Z))
	}
	v4(lo)
	v4(hi)
	first := 0
	for i := 0; i < MaxProbeVolumes; i++ {
		if i >= volumes {
			b = append(b, make([]byte, 80)...)
			continue
		}
		v := &set.Volumes[i]
		v4(v.Min)
		v4(v.Max)
		v4(fade(v.FadeMin))
		v4(fade(v.FadeMax))
		u(uint32(v.Counts[0]))
		u(uint32(v.Counts[1]))
		u(uint32(v.Counts[2]))
		u(uint32(first))
		first += v.Count()
	}
	for i := 0; i < volumes; i++ {
		for _, pr := range set.Volumes[i].Probes {
			for k := range pr {
				f(pr[k][0])
				f(pr[k][1])
				f(pr[k][2])
				f(0)
			}
		}
	}
	for len(b) < probeHeadBytes+probeFloats*4 {
		b = append(b, 0)
	}
	if r.probes.buf == nil || r.probes.buf.Size() < len(b) {
		rel(r.probes.buf)
		r.probes.buf = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, len(b))
		if r.minstBuf != nil {
			r.rebuildMDraws() // the material bind groups hold the buffer
		}
	}
	r.queue.WriteBuffer(r.probes.buf, 0, b)
	r.probes.stats = ProbeStats{Volumes: volumes, Probes: set.Count()}
	if volumes > 0 {
		r.probes.stats.Bytes = set.Bytes()
	}
	return nil
}

// ProbeStats reports the probe set the renderer holds (SetProbes): all
// zero when it has none.
func (r *Renderer3D) ProbeStats() ProbeStats { return r.probes.stats }
