package particles

// The seeded emitter on the GPU: its slots in a storage buffer
// (EmitterParticle each), a compute pass that takes them through up to
// EmitterMaxTicks steps at once (EmitterSim: Emitter.Step in WGSL, slot by
// slot, nothing shared between slots), and a vertex stage that draws them
// from the same buffer through Shade (EmitterDraw). The blocks the two
// read are EmitterSimBlock and EmitterDrawBlock, filled on the CPU from
// the EmitterParams.

// EmitterMaxTicks is the most steps one dispatch of EmitterSim takes.
const EmitterMaxTicks = 8

// EmitterState is the WGSL both stages share: a slot's state and the
// integer hash (Hash32, EmitRand and emitUnit).
const EmitterState = `
// ---- gfx/render/particles: EmitterState ---------------------------------
struct EmitPart {
    pos : vec3f,         // in the emitter's frame (m)
    birth : u32,         // the tick it was born at
    vel : vec3f,
    life : u32,          // ticks it lives; 0: the slot is empty
    index : u32,         // its spawn index
    pad0 : u32,
    pad1 : u32,
    pad2 : u32,
}
fn emit_hash(v : u32) -> u32 {
    let s = v * 747796405u + 2891336453u;
    let w = ((s >> ((s >> 28u) + 4u)) ^ s) * 277803737u;
    return (w >> 22u) ^ w;
}
fn emit_rand(seed : u32, k : u32, channel : u32) -> u32 { return emit_hash(emit_hash(k ^ seed) + channel); }
fn emit_unit(h : u32) -> f32 { return f32(h >> 8u) * (1.0 / 16777216.0); }
`

// EmitterSim is the compute pass: entry point emit_step, workgroups of 64
// slots, group 0 binding 0 the slots and 1 the EmitterSimBlock. Each slot
// loops over the block's ticks (at most EmitterMaxTicks): integrate, die,
// take the last spawn of the tick that falls on it. Needs EmitterState.
const EmitterSim = `
// ---- gfx/render/particles: EmitterSim -----------------------------------
struct EmitSim {
    seed : u32,
    capacity : u32,
    ticks : u32,         // steps to take (at most EMIT_MAX_TICKS)
    tick0 : u32,         // the tick the slots are at
    life_lo : u32,       // lifetimes are life_lo + hash % life_span ticks
    life_span : u32,
    flags : u32,         // 1: every slot is empty first (restart), 2: the ground
    pad : u32,
    pos : vec4f,         // the emitter's centre, w: a tick (s)
    extent : vec4f,      // the spawn box, w: 1 - cos(cone)
    speed : vec4f,       // least speed, range, drag (1/s), bounce
    gravity : vec4f,     // w: the ground's y
    wind : vec4f,
    t : vec4f,           // the cone's frame: across,
    b : vec4f,           // across,
    d : vec4f,           // along
    spawns : array<vec4u, 8>,   // a tick's spawns: the first one's slot, how many, the first one's index
}
@group(0) @binding(0) var<storage, read_write> emit_state : array<EmitPart>;
@group(0) @binding(1) var<storage, read> emit_sim : EmitSim;

const EMIT_MAX_TICKS : u32 = 8u;

fn emit_spawn(k : u32, now : u32) -> EmitPart {
    let seed = emit_sim.seed;
    let speed = emit_sim.speed.x + emit_sim.speed.y * emit_unit(emit_rand(seed, k, 1u));
    let ct = 1.0 - emit_sim.extent.w * emit_unit(emit_rand(seed, k, 2u));
    let st = sqrt(max((1.0 - ct) * (1.0 + ct), 0.0));
    let phi = emit_unit(emit_rand(seed, k, 3u)) * 6.2831853;
    let dir = emit_sim.t.xyz * (cos(phi) * st) + emit_sim.b.xyz * (sin(phi) * st) + emit_sim.d.xyz * ct;
    let u = vec3f(emit_unit(emit_rand(seed, k, 4u)), emit_unit(emit_rand(seed, k, 5u)), emit_unit(emit_rand(seed, k, 6u)));
    var q : EmitPart;
    q.pos = emit_sim.pos.xyz + (u - 0.5) * emit_sim.extent.xyz;
    q.vel = dir * speed;
    q.birth = now;
    q.life = emit_sim.life_lo + emit_rand(seed, k, 0u) % emit_sim.life_span;
    q.index = k;
    return q;
}

@compute @workgroup_size(64)
fn emit_step(@builtin(global_invocation_id) gid : vec3u) {
    let i = gid.x;
    let n = emit_sim.capacity;
    if (i >= n) { return; }
    var q = emit_state[i];
    if ((emit_sim.flags & 1u) != 0u) { q = EmitPart(); }
    let dt = emit_sim.pos.w;
    for (var s = 0u; s < EMIT_MAX_TICKS; s++) {
        if (s >= emit_sim.ticks) { break; }
        let now = emit_sim.tick0 + s + 1u;
        if (q.life != 0u) {
            q.vel = q.vel + (emit_sim.gravity.xyz + (emit_sim.wind.xyz - q.vel) * emit_sim.speed.z) * dt;
            q.pos = q.pos + q.vel * dt;
            if ((emit_sim.flags & 2u) != 0u && q.pos.y < emit_sim.gravity.w) {
                q.pos.y = emit_sim.gravity.w;
                if (q.vel.y < 0.0) { q.vel.y = -q.vel.y * emit_sim.speed.w; }
            }
            if (now - q.birth >= q.life) { q = EmitPart(); }
        }
        // This tick's spawns fill slots sp.x, sp.x + 1, … (mod n); the
        // last one to fall on this slot is the one it keeps.
        let sp = emit_sim.spawns[s];
        let first = (i + n - sp.x) % n;
        if (first < sp.y) {
            q = emit_spawn(sp.z + first + ((sp.y - 1u - first) / n) * n, now);
        }
    }
    emit_state[i] = q;
}
`

// EmitterDraw is the emitter's vertex stage: entry point vs_emitter, one
// instance a slot (an empty slot's quad is outside the clip volume), group
// 1 binding 1 the slots and 2 the EmitterDrawBlock, beside Shade's atlas
// and depth. It builds a Part from the slot (size, colour and emission
// between birth and the end, turn and atlas frame from the spawn index)
// and hands it to Shade's part_vertex, so the fragment stages, the soft
// depth fade and the renderer's lighting hooks are Shade's. Needs
// EmitterState and Shade.
const EmitterDraw = `
// ---- gfx/render/particles: EmitterDraw ----------------------------------
struct EmitDraw {
    origin : vec4f,      // the emitter's frame, relative to the camera
    size : vec4f,        // radius at birth and at the end, emission at birth and at the end
    col0 : vec4f,        // colour and opacity at birth
    col1 : vec4f,        // and at the end
    tick : u32,          // the tick the slots are at
    kind : u32,
    seed : u32,
    pad : u32,
}
@group(1) @binding(1) var<storage, read> emit_parts : array<EmitPart>;
@group(1) @binding(2) var<storage, read> emit_draw : EmitDraw;

@vertex
fn vs_emitter(@builtin(vertex_index) vid : u32, @builtin(instance_index) iid : u32) -> PartOut {
    let q = emit_parts[iid];
    if (q.life == 0u) {
        var none : PartOut;
        none.pos = vec4f(2.0, 2.0, 2.0, 1.0);
        return none;
    }
    let t = min(f32(emit_draw.tick - q.birth) / f32(q.life), 1.0);
    var p : Part;
    p.pos = vec4f(q.pos + emit_draw.origin.xyz, mix(emit_draw.size.x, emit_draw.size.y, t));
    p.col = mix(emit_draw.col0, emit_draw.col1, t);
    p.misc = vec4f(mix(emit_draw.size.z, emit_draw.size.w, t),
                   emit_unit(emit_rand(emit_draw.seed, q.index, 7u)) * 6.2831853,
                   f32(emit_draw.kind),
                   emit_unit(emit_rand(emit_draw.seed, q.index, 8u)));
    p.ext = vec4f(t, 0.0, 0.0, 0.0);
    return part_vertex(p, vid);
}
`

// EmitterSimBlock mirrors the WGSL EmitSim (288 B).
type EmitterSimBlock struct {
	Seed, Capacity, Ticks, Tick0   uint32
	LifeLo, LifeSpan, Flags, _     uint32
	Pos, Extent, Speed, Gravity    [4]float32
	Wind, AcrossT, AcrossB, AlongD [4]float32
	Spawns                         [EmitterMaxTicks][4]uint32
}

// SimBlock is the block that takes the slots from tick0 through ticks
// steps (at most EmitterMaxTicks; more are cut). reset empties every slot
// first.
func (p *EmitterParams) SimBlock(tick0 uint32, ticks int, reset bool) EmitterSimBlock {
	ticks = max(min(ticks, EmitterMaxTicks), 0)
	n := uint64(p.capacity())
	lo, hi := p.LifeTicks()
	t, b, d := p.Basis()
	v4 := func(v [3]float32, w float32) [4]float32 { return [4]float32{v[0], v[1], v[2], w} }
	blk := EmitterSimBlock{
		Seed: p.Seed, Capacity: uint32(n), Ticks: uint32(ticks), Tick0: tick0,
		LifeLo: lo, LifeSpan: hi - lo + 1,
		Pos:     v4(p.Pos, p.tick()),
		Extent:  v4(p.Extent, p.coneSpan()),
		Speed:   [4]float32{p.Speed[0], p.Speed[1] - p.Speed[0], p.Drag, p.Bounce},
		Gravity: v4(p.Gravity, p.Ground),
		Wind:    v4(p.Wind, 0),
		AcrossT: v4(t, 0), AcrossB: v4(b, 0), AlongD: v4(d, 0),
	}
	if reset {
		blk.Flags |= 1
	}
	if p.HasGround {
		blk.Flags |= 2
	}
	for s := 0; s < ticks; s++ {
		k0, k1 := p.SpawnTotal(tick0+uint32(s)), p.SpawnTotal(tick0+uint32(s)+1)
		blk.Spawns[s] = [4]uint32{uint32(k0 % n), uint32(min(k1-k0, 1<<32-1)), uint32(k0), 0}
	}
	return blk
}

// EmitterDrawBlock mirrors the WGSL EmitDraw (80 B).
type EmitterDrawBlock struct {
	Origin, Size, Col0, Col1 [4]float32
	Tick, Kind, Seed, _      uint32
}

// DrawBlock is the block that draws the slots as they are at tick, the
// emitter's frame standing at origin relative to the camera.
func (p *EmitterParams) DrawBlock(tick uint32, origin [3]float32) EmitterDrawBlock {
	return EmitterDrawBlock{
		Origin: [4]float32{origin[0], origin[1], origin[2], 0},
		Size:   [4]float32{p.Size[0], p.Size[1], p.Emit[0], p.Emit[1]},
		Col0:   p.Color[0], Col1: p.Color[1],
		Tick: tick, Kind: uint32(p.Kind), Seed: p.Seed,
	}
}
