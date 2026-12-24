package render

// Irradiance probes on the GPU (roadmap G3-16): one storage buffer
// (Renderer3D.probes.buf, binding 20 of the material pass's group 0)
// holding the volumes and their probes, written when the set is given
// (SetProbes) and never by a frame. The material shader reads it where it
// used to take the frame's ambient term alone: probe_light below is
// ProbeSet.Light in WGSL.
//
// What a pixel pays (docs/3d.md, "GPU time", has the measurements): outside
// the box that holds every volume, the head and that box; inside it, two
// vectors for each volume it is outside of (the volume's own box with its
// fades, which is why a volume's record begins with it), and the probes
// only of the volumes it is in.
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
    box_lo : vec3f,    // the low corner of the box and its fades together: a point outside it takes nothing of the volume
    nxy : u32,         // probes along x (the low 16 bits) and along y (the high): 1 or more each
    box_hi : vec3f,    // that box's high corner
    nzf : u32,         // probes along z (the low 16 bits) and the volume's first probe (the high)
    lo : vec3f,        // the volume's own low corner
    fade_lo_x : f32,   // how far past its low x face the volume's light fades out, in metres (never 0)
    hi : vec3f,        // its high corner
    fade_lo_y : f32,   // and past its low y face
    fade_hi : vec3f,   // and past each high face
    fade_lo_z : f32,   // and past its low z face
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
    // Outside the box that holds every volume and its fades: two vectors
    // read, and done. (Inside that box and outside each volume, the yard
    // between two rooms, the loop below turns the point away a volume at a
    // time.)
    if (any(world < probes.lo.xyz) || any(world > probes.hi.xyz)) { return outdoor; }
    var sum = vec3f(0.0);
    var total = 0.0;
    // Of a probe's six faces, the three the surface is turned toward, by
    // the squares of its normal's components.
    let sq = n * n;
    let face = vec3u(select(0u, 1u, n.x < 0.0), select(2u, 3u, n.y < 0.0), select(4u, 5u, n.z < 0.0));
    let count = min(probes.head.x, PROBE_VOLUMES);
    for (var v = 0u; v < count; v++) {
        // A volume the point is outside of, fades and all, costs these two
        // vectors and no more: the first words of its record, before the
        // rest is read or a fade worked out. (A point this turns away has
        // a weight of exactly nothing below: ProbeVolume.reach.)
        if (any(world < probes.vols[v].box_lo) || any(world > probes.vols[v].box_hi)) { continue; }
        let pv = probes.vols[v];
        let wv = (1.0 - smoothstep(vec3f(0.0), vec3f(pv.fade_lo_x, pv.fade_lo_y, pv.fade_lo_z), pv.lo - world)) *
                 (1.0 - smoothstep(vec3f(0.0), pv.fade_hi, world - pv.hi));
        let w = wv.x * wv.y * wv.z;
        if (w <= 0.0) { continue; }
        // The eight probes round the point: a probe stands at the centre of
        // its cell, and past the outermost the nearest one's light holds.
        let pn = vec3u(pv.nxy & 0xffffu, pv.nxy >> 16u, pv.nzf & 0xffffu);
        let cells = vec3f(pn);
        let u = clamp((world - pv.lo) / (pv.hi - pv.lo) * cells - 0.5, vec3f(0.0), cells - 1.0);
        let fl = floor(u);
        let f = u - fl;
        let i0 = vec3u(fl);
        let i1 = min(i0 + vec3u(1u), pn - vec3u(1u));
        let at = ((pv.nzf >> 16u) + (i0.z * pn.y + i0.y) * pn.x + i0.x) * 6u;
        let step = vec3u(6u, pn.x * 6u, pn.x * pn.y * 6u) * (i1 - i0);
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

// How much of the indirect light at a point is the volumes': 1 inside
// one, 0 in none, the volumes' weights added up across their fades (what
// probe_light gives outdoor the rest of). What the frame would add that a
// bake already holds, the traced bounce, is added by what is left of it.
// It is a function of its own, the weights worked out a second time, so
// that a frame without that bounce runs probe_light as it was measured
// and pays nothing for this: passing the share out of probe_light cost
// every frame with probes 2% of its main pass (docs/3d.md, "GPU time").
fn probe_share(world : vec3f) -> f32 {
    if (any(world < probes.lo.xyz) || any(world > probes.hi.xyz)) { return 0.0; }
    var total = 0.0;
    let count = min(probes.head.x, PROBE_VOLUMES);
    for (var v = 0u; v < count; v++) {
        if (any(world < probes.vols[v].box_lo) || any(world > probes.vols[v].box_hi)) { continue; }
        let pv = probes.vols[v];
        let wv = (1.0 - smoothstep(vec3f(0.0), vec3f(pv.fade_lo_x, pv.fade_lo_y, pv.fade_lo_z), pv.lo - world)) *
                 (1.0 - smoothstep(vec3f(0.0), pv.fade_hi, world - pv.hi));
        total += wv.x * wv.y * wv.z;
    }
    return min(total, 1.0);
}
`

// reach is the box outside which the volume gives a point nothing: its own
// box and its fades. The shader tests a point against it before it reads
// anything else of the volume, and the test is exact, rounding included: a
// point below lo on an axis is a float below the rounded Min - fade, which
// is no more than Min - fade itself, so Min less the point is the fade or
// more, rounded too, and the weight (ProbeVolume.Weight, the shader's
// smoothstep) is exactly zero. TestProbeReachExact walks across the faces
// a float at a time.
func (v *ProbeVolume) reach() (lo, hi core.Vec3) {
	return core.V3(v.Min.X-max(v.FadeMin.X, probeFadeMin), v.Min.Y-max(v.FadeMin.Y, probeFadeMin), v.Min.Z-max(v.FadeMin.Z, probeFadeMin)),
		core.V3(v.Max.X+max(v.FadeMax.X, probeFadeMin), v.Max.Y+max(v.FadeMax.Y, probeFadeMin), v.Max.Z+max(v.FadeMax.Z, probeFadeMin))
}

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
// blend into that term across the volume's fades. Material draws only:
// a model's primitives without maps go down the plain path under an LDR
// camera, which reads no probes, unless ModelMaterials is set (set it
// for a scene with baked light), and the plain Draw* family, particles
// and emitters never read them. The material's own
// occlusion and traced occlusion dim it as they dim the ambient term.
// Where the light is baked, FrameSettings.TracedBounce adds nothing: a
// bake holds that bounce (FrameSettings.GlowSkyLight is still added).
// nil, or a set with no volumes, takes the probes away, the picture is
// what it was without them, and the buffer a set had grown is given back.
// The set is copied to the GPU here and now, and checked whole (every
// value of every probe), so call it when a level loads or is baked again,
// not every frame; a frame pays nothing on the CPU for it. A set past the
// budgets or holding what is not a light (ProbeSet.Check) is refused and
// the renderer keeps what it had.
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
	v3 := func(v core.Vec3) { f(v.X); f(v.Y); f(v.Z) }
	v4 := func(v core.Vec3) { v3(v); f(0) }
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
		vlo, vhi := set.Volumes[i].reach()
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
		// ProbeVol in the shader, 80 bytes: the box the volume reaches
		// first, which is all a pixel outside it reads. The counts and the
		// first probe are 16 bits each (a set holds MaxProbes, 4096).
		v := &set.Volumes[i]
		vlo, vhi := v.reach()
		flo, fhi := fade(v.FadeMin), fade(v.FadeMax)
		v3(vlo)
		u(uint32(v.Counts[0]) | uint32(v.Counts[1])<<16)
		v3(vhi)
		u(uint32(v.Counts[2]) | uint32(first)<<16)
		v3(v.Min)
		f(flo.X)
		v3(v.Max)
		f(flo.Y)
		v3(fhi)
		f(flo.Z)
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
	// The buffer grows to the largest set it is given and holds that
	// until the probes are taken away: then it goes back to the one
	// probe's room a renderer starts with.
	if r.probes.buf == nil || r.probes.buf.Size() < len(b) || (volumes == 0 && r.probes.buf.Size() > len(b)) {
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
// zero when it has none (the shader's buffer is then one probe's room,
// 784 bytes, which every renderer holds).
func (r *Renderer3D) ProbeStats() ProbeStats { return r.probes.stats }
