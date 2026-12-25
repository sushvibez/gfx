package particles

import "math"

// The seeded emitter (roadmap G3-29): the rules a GPU emitter's compute
// pass follows, written out on the CPU as the oracle its buffer is checked
// against. Nothing here touches the GPU.
//
// The rules:
//
//   - Time is a count of fixed ticks (Tick seconds each). Step s takes the
//     state at tick s to tick s+1: every live particle is integrated
//     (gravity, drag toward the wind, the ground), then dies if its age
//     has reached its life, then this step's spawns are written.
//   - Spawns are numbered from 0. Step s spawns the indices
//     [SpawnTotal(s), SpawnTotal(s+1)): Burst in step 0, then Rate a
//     second. Spawn k goes to slot k mod Capacity, so a slot's work in a
//     step depends on nothing but the slot, the tick and the seed: no
//     free list, no atomics, a fixed bound.
//   - Overflow replaces the oldest: when spawn k arrives and spawn
//     k-Capacity is still alive in its slot, that one is gone and counted
//     in Replaced. (Dropping the new one instead needs to know which slots
//     are free, which on the GPU is a compaction or a readback.) The count
//     is exact on the CPU without reading the buffer (ReplacedInStep): a
//     particle's birth and life are functions of its index and the seed.
//   - The tick is a uint32 and is not meant to wrap: 2.3 years of ticks at
//     60 Hz (50 days at a 1 ms Tick). At the wrap the spawn count starts
//     again from zero and every slot respawns at once; Restart before it.
//   - Any finite description runs in bounded time (roadmap G3-30: a file
//     can hold any number). The spawn count is a uint64 that stops at its
//     largest value, and the emitter then spawns no more until Restart:
//     that takes over 2^32 spawns a tick (2.6e11 a second at 60 Hz) to
//     reach before the tick wraps. A step writes at most Capacity
//     particles whatever the rate, the last of the step's spawns to fall
//     on each slot; the others are counted as spawned and as replaced.
//     Of more than 2^32-1 spawns in one step only the first 2^32-1 are
//     candidates (the compute pass's count is a u32). The width of the
//     speed range is at most the largest float32.
//   - Everything a particle draws at birth is EmitRand(Seed, k, channel),
//     an integer hash, the same in WGSL (EmitterState). Restart returns
//     to tick 0; the same seed and ticks give the same particles.

// EmitterParams describes an emitter. Vectors are x, y, z in metres, y up.
type EmitterParams struct {
	Seed     uint32
	Capacity int     // slots; fixed at creation (zero: 65536)
	Tick     float32 // seconds a tick (zero: 1/60)
	Rate     float32 // particles a second
	Burst    int     // particles spawned in the first step

	Pos    [3]float32 // the emitter's centre
	Extent [3]float32 // spawns are spread over a box of this size round Pos
	Dir    [3]float32 // the axis of the velocity cone (zero: up)
	Cone   float32    // its half angle (rad)
	Speed  [2]float32 // initial speed range (m/s)
	Life   [2]float32 // lifetime range (s); at least one tick

	Gravity [3]float32 // m/s²
	Wind    [3]float32 // the air's velocity (m/s)
	// Drag pulls the velocity toward the wind's, 1/s. The step is explicit
	// (the shader's and the oracle's alike): keep Drag·Tick under 1, 60 a
	// second at the default tick. Over 1 the velocity overshoots the wind
	// and swings round it every tick; over 2 it grows without bound.
	Drag      float32
	HasGround bool // particles are kept above Ground (y)
	Ground    float32
	Bounce    float32 // the part of the downward speed returned at the ground

	Kind     Kind          // Puff (lit smoke), Chip (a lit flake) or Glow (an unlit dot: sparks)
	Size     [2]float32    // radius at birth and at the end (m)
	Color    [2][4]float32 // colour and opacity at birth and at the end
	Emit     [2]float32    // self-emission at birth and at the end (a Glow's radiance is Color·Emit)
	Additive bool          // added to the picture, not blended over it
	BoundsLo [3]float32    // the box the particles stay in, for culling
	BoundsHi [3]float32
}

// EmitterParticle is one slot's state, as the GPU buffer holds it (48 B).
// Life is zero for a slot that holds no live particle.
type EmitterParticle struct {
	Pos   [3]float32
	Birth uint32 // the tick it was born at
	Vel   [3]float32
	Life  uint32 // ticks it lives
	Index uint32 // its spawn index
	_     [3]uint32
}

// Hash32 is the PCG output hash, the one integer hash the emitter uses on
// the CPU and in WGSL.
func Hash32(v uint32) uint32 {
	s := v*747796405 + 2891336453
	w := ((s >> ((s >> 28) + 4)) ^ s) * 277803737
	return (w >> 22) ^ w
}

// EmitRand is spawn k's random word for a channel (emitLife, …).
func EmitRand(seed, k, channel uint32) uint32 { return Hash32(Hash32(k^seed) + channel) }

// emitUnit is a word as a number in [0, 1), exact in float32.
func emitUnit(h uint32) float32 { return float32(h>>8) * (1.0 / 16777216) }

// The channels of EmitRand.
const (
	emitLife uint32 = iota
	emitSpeed
	emitCos
	emitPhi
	emitX
	emitY
	emitZ
	emitRot   // the sprite's turn in the screen plane
	emitShape // its own frame of the atlas
)

// EmitterDefaultCapacity is the slots an emitter has when its Capacity is
// zero.
const EmitterDefaultCapacity = 65536

// Slots is the emitter's capacity.
func (p *EmitterParams) Slots() int { return p.capacity() }

// TickSeconds is the length of a tick.
func (p *EmitterParams) TickSeconds() float32 { return p.tick() }

func (p *EmitterParams) capacity() int {
	if p.Capacity <= 0 {
		return EmitterDefaultCapacity
	}
	return p.Capacity
}

func (p *EmitterParams) tick() float32 {
	if p.Tick <= 0 {
		return 1.0 / 60
	}
	return p.Tick
}

// perTick is the spawns a tick the rate asks for.
func (p *EmitterParams) perTick() float64 {
	if p.Rate <= 0 {
		return 0
	}
	return float64(p.Rate) * float64(p.tick())
}

// SpawnTotal is the number of spawns in the steps before step s. It never
// goes down from one step to the next: a count past the largest uint64 is
// that value (the emitter has then spawned all it ever will).
func (p *EmitterParams) SpawnTotal(s uint32) uint64 {
	if s == 0 {
		return 0
	}
	burst := uint64(max(p.Burst, 0))
	room := math.MaxUint64 - burst
	// Compared as floats before the conversion, which Go leaves to the
	// platform out of range. float64(room) is the float64 nearest room,
	// above it or below; the next float64 under that one is under room
	// either way, so a count below float64(room) is at most room.
	rated := math.Floor(p.perTick() * float64(s))
	if !(rated < float64(room)) { // NaN too
		return math.MaxUint64
	}
	return burst + uint64(rated)
}

// stepSpawns is the most spawns of one step that are candidates for its
// slots: the count the compute pass is given is a u32 (SimBlock).
const stepSpawns = 1<<32 - 1

// speedSpan is the width of the speed range, at most the largest float32:
// a range from -3e38 to 3e38 is finite at both ends and not in its width.
func (p *EmitterParams) speedSpan() float32 {
	d := p.Speed[1] - p.Speed[0]
	switch {
	case d > math.MaxFloat32:
		return math.MaxFloat32
	case d < -math.MaxFloat32:
		return -math.MaxFloat32
	}
	return d
}

// LifeTicks is the range of lifetimes in ticks, each at least one and at
// most math.MaxUint32 (a Life of +Inf, or of more seconds than the tick
// counter holds, is that: as long as an emitter can run; a NaN is one
// tick).
func (p *EmitterParams) LifeTicks() (lo, hi uint32) {
	t := float64(p.tick())
	lo, hi = lifeTicks(float64(p.Life[0])/t), lifeTicks(float64(p.Life[1])/t)
	return lo, max(lo, hi)
}

// lifeTicks is a lifetime in ticks as a count: rounded, and clamped
// before the conversion, which Go leaves to the platform out of range.
func lifeTicks(ticks float64) uint32 {
	ticks = math.Round(ticks)
	switch {
	case !(ticks >= 1): // NaN too
		return 1
	case ticks >= math.MaxUint32:
		return math.MaxUint32
	}
	return uint32(ticks)
}

// lifeOf is spawn k's life in ticks.
func (p *EmitterParams) lifeOf(k uint64) uint32 {
	lo, hi := p.LifeTicks()
	return lo + EmitRand(p.Seed, uint32(k), emitLife)%(hi-lo+1)
}

// birthOf is the tick spawn k is born at (the step that spawns it, plus one).
func (p *EmitterParams) birthOf(k uint64) uint32 {
	n := uint32(1)
	if b := uint64(max(p.Burst, 0)); k >= b {
		if r := p.perTick(); r > 0 {
			n = uint32(min(max(math.Ceil(float64(k-b+1)/r), 1), math.MaxUint32))
		}
	}
	for n > 1 && p.SpawnTotal(n-1) > k {
		n--
	}
	for p.SpawnTotal(n) <= k {
		n++
	}
	return n
}

// ReplacedInStep is the number of live particles step s's spawns replace,
// from the seed alone (no particle state): what a GPU emitter reports. It
// costs at most Capacity hashes, however many spawns the rate asks for.
func (p *EmitterParams) ReplacedInStep(s uint32) uint64 {
	k0, k1 := p.SpawnTotal(s), p.SpawnTotal(s+1)
	n := uint64(p.capacity())
	var replaced uint64
	if k1 <= k0 {
		return 0
	}
	// A spawn of this step whose slot this step has already filled. (By
	// the count: k0+n may be past the largest uint64.)
	first := k1 - k0 // the spawns that are a slot's first of this step
	if first > n {
		replaced = first - n
		first = n
	}
	// Those meet spawn k-n, born in an earlier step: is it alive?
	lo, _ := p.LifeTicks()
	for i := uint64(0); i < first; i++ {
		k := k0 + i
		if k < n {
			continue // the slot's first spawn ever
		}
		j := k - n
		if age := (s + 1) - p.birthOf(j); age < lo || age < p.lifeOf(j) {
			replaced++
		}
	}
	return replaced
}

// LiveAt is the number of live particles at a tick, from the seed alone:
// the spawns of the last Life[1] seconds that have neither died nor been
// replaced. It costs a hash for each of them, at most Capacity.
func (p *EmitterParams) LiveAt(tick uint32) int {
	_, hi := p.LifeTicks()
	total := p.SpawnTotal(tick)
	first := uint64(0) // the oldest spawn still in its slot
	if n := uint64(p.capacity()); total > n {
		first = total - n
	}
	live := 0
	for b := tick; b > 0 && tick-b < hi; b-- {
		k0, k1 := p.SpawnTotal(b-1), p.SpawnTotal(b) // born at tick b
		if k1 <= first {
			break
		}
		for k := max(k0, first); k < k1; k++ {
			if tick-b < p.lifeOf(k) {
				live++
			}
		}
	}
	return live
}

// Basis is the velocity cone's frame: its axis d and two unit vectors
// across it (what the compute pass is given).
func (p *EmitterParams) Basis() (t, b, d [3]float32) {
	x, y, z := float64(p.Dir[0]), float64(p.Dir[1]), float64(p.Dir[2])
	l := math.Sqrt(x*x + y*y + z*z)
	if l == 0 {
		x, y, z, l = 0, 1, 0, 1
	}
	x, y, z = x/l, y/l, z/l
	// Across the axis: from whichever world axis is least along it.
	ax, ay, az := 1.0, 0.0, 0.0
	if math.Abs(x) > 0.9 {
		ax, ay = 0, 1
	}
	tx, ty, tz := ay*z-az*y, az*x-ax*z, ax*y-ay*x
	tl := math.Sqrt(tx*tx + ty*ty + tz*tz)
	tx, ty, tz = tx/tl, ty/tl, tz/tl
	bx, by, bz := y*tz-z*ty, z*tx-x*tz, x*ty-y*tx
	return [3]float32{float32(tx), float32(ty), float32(tz)}, [3]float32{float32(bx), float32(by), float32(bz)}, [3]float32{float32(x), float32(y), float32(z)}
}

// coneSpan is 1 - cos(Cone): the range of the cosine of a spawn's angle
// from the cone's axis.
func (p *EmitterParams) coneSpan() float32 {
	h := math.Sin(float64(p.Cone) / 2)
	return float32(2 * h * h)
}

// Spawn is spawn k as it is born at tick birth.
func (p *EmitterParams) Spawn(k uint64, birth uint32) EmitterParticle {
	i := uint32(k)
	u := func(c uint32) float32 { return emitUnit(EmitRand(p.Seed, i, c)) }
	speed := p.Speed[0] + p.speedSpan()*u(emitSpeed)
	ct := 1 - p.coneSpan()*u(emitCos)
	st := float32(math.Sqrt(float64(max((1-ct)*(1+ct), 0))))
	phi := float64(u(emitPhi) * (2 * math.Pi))
	cp, sp := float32(math.Cos(phi))*st, float32(math.Sin(phi))*st
	t, b, d := p.Basis()
	var q EmitterParticle
	for a := 0; a < 3; a++ {
		q.Vel[a] = (t[a]*cp + b[a]*sp + d[a]*ct) * speed
		q.Pos[a] = p.Pos[a] + (u(emitX+uint32(a))-0.5)*p.Extent[a]
	}
	q.Birth, q.Life, q.Index = birth, p.lifeOf(k), i
	return q
}

// Sprite is a live particle as it is drawn at a tick: its size, colour
// and emission between their values at birth and at the end, its turn and
// its frame of the atlas from its index (what EmitterDraw does on the
// GPU). origin is where the emitter's frame stands in the world.
func (p *EmitterParams) Sprite(q *EmitterParticle, tick uint32, origin Vec3) Sprite {
	t := min(float32(tick-q.Birth)/float32(q.Life), 1)
	mix := func(a, b float32) float32 { return a + (b-a)*t }
	return Sprite{
		Pos:    Vec3{origin.X + float64(q.Pos[0]), origin.Y + float64(q.Pos[1]), origin.Z + float64(q.Pos[2])},
		Radius: float64(mix(p.Size[0], p.Size[1])),
		Color:  [3]float32{mix(p.Color[0][0], p.Color[1][0]), mix(p.Color[0][1], p.Color[1][1]), mix(p.Color[0][2], p.Color[1][2])},
		Alpha:  mix(p.Color[0][3], p.Color[1][3]),
		Emit:   mix(p.Emit[0], p.Emit[1]),
		Rot:    emitUnit(EmitRand(p.Seed, q.Index, emitRot)) * (2 * math.Pi),
		Kind:   p.Kind,
		Seed:   emitUnit(EmitRand(p.Seed, q.Index, emitShape)),
		Age:    t,
	}
}

// Sprites appends the live particles as drawn at the emitter's tick.
func (e *Emitter) Sprites(dst []Sprite, origin Vec3) []Sprite {
	for i := range e.Parts {
		if q := &e.Parts[i]; q.Life != 0 {
			dst = append(dst, e.P.Sprite(q, e.Tick, origin))
		}
	}
	return dst
}

// Integrate moves a live particle by one tick.
func (p *EmitterParams) Integrate(q *EmitterParticle) {
	dt := p.tick()
	for a := 0; a < 3; a++ {
		q.Vel[a] += (p.Gravity[a] + (p.Wind[a]-q.Vel[a])*p.Drag) * dt
		q.Pos[a] += q.Vel[a] * dt
	}
	if p.HasGround && q.Pos[1] < p.Ground {
		q.Pos[1] = p.Ground
		if q.Vel[1] < 0 {
			q.Vel[1] = -q.Vel[1] * p.Bounce
		}
	}
}

// Emitter is the CPU emitter: the oracle of the GPU one, and the fallback
// where a device has no compute.
type Emitter struct {
	P        EmitterParams
	Parts    []EmitterParticle // one a slot
	Tick     uint32            // steps taken
	Spawned  uint64            // spawns so far
	Replaced uint64            // live particles replaced by a spawn (overflow)
}

// NewEmitter makes an emitter at tick 0 with every slot empty.
func NewEmitter(p EmitterParams) *Emitter {
	return &Emitter{P: p, Parts: make([]EmitterParticle, p.capacity())}
}

// Restart returns the emitter to tick 0: the same steps replay the same
// particles.
func (e *Emitter) Restart() {
	clear(e.Parts)
	e.Tick, e.Spawned, e.Replaced = 0, 0, 0
}

// Live is the number of live particles.
func (e *Emitter) Live() int {
	n := 0
	for i := range e.Parts {
		if e.Parts[i].Life != 0 {
			n++
		}
	}
	return n
}

// Step advances the emitter by one tick. It writes at most a particle a
// slot, whatever the rate asks for: of the step's spawns (the first
// 2^32-1 of them, as in the compute pass) each slot keeps the last to
// fall on it, and the spawns before that one are only counted.
func (e *Emitter) Step() {
	p := &e.P
	now := e.Tick + 1
	for i := range e.Parts {
		q := &e.Parts[i]
		if q.Life == 0 {
			continue
		}
		p.Integrate(q)
		if now-q.Birth >= q.Life {
			*q = EmitterParticle{}
		}
	}
	n := uint64(len(e.Parts))
	k0, k1 := e.Spawned, p.SpawnTotal(now)
	if k1 > k0 && n > 0 {
		all := k1 - k0
		w := min(all, stepSpawns)
		end := k0 + w
		if w > n {
			// Every slot is spawned onto, and all but n of the spawns
			// onto a slot this step has already filled.
			e.Replaced += all - n
			k0 = end - n
		} else {
			e.Replaced += all - w
		}
		for k := k0; k < end; k++ {
			q := &e.Parts[k%n]
			if q.Life != 0 {
				e.Replaced++
			}
			*q = p.Spawn(k, now)
		}
	}
	e.Spawned, e.Tick = k1, now
}
