package particles

import (
	"math"
	"testing"
	"unsafe"
)

// The reviewer's tests of the seeded emitter's rules (roadmap G3-29), all
// on the CPU: the counts an emitter reports without reading its buffer
// against a count over the oracle's slots, the compute pass's slot
// arithmetic against Emitter.Step, and the corners of the parameters.

// reviewG329Corners are descriptions at the corners of the rules.
func reviewG329Corners() map[string]EmitterParams {
	base := func(seed uint32, capacity int) EmitterParams {
		return EmitterParams{
			Seed: seed, Capacity: capacity, Rate: 300, Burst: 7,
			Pos: [3]float32{0, 1, 0}, Extent: [3]float32{0.2, 0.1, 0.2}, Dir: [3]float32{0.3, 1, -0.2}, Cone: 0.5,
			Speed: [2]float32{2, 5}, Life: [2]float32{0.4, 1.2},
			Gravity: [3]float32{0, -9.8, 0}, Wind: [3]float32{1, 0, 0}, Drag: 0.5,
		}
	}
	m := map[string]EmitterParams{}
	set := func(name string, capacity int, f func(p *EmitterParams)) {
		p := base(uint32(len(m)+1), capacity)
		f(&p)
		m[name] = p
	}
	set("plain", 256, func(p *EmitterParams) {})
	set("rate 0, burst only", 64, func(p *EmitterParams) { p.Rate, p.Burst = 0, 40 })
	set("rate 0, burst of the capacity", 64, func(p *EmitterParams) { p.Rate, p.Burst = 0, 64 })
	set("rate 0, burst over the capacity", 64, func(p *EmitterParams) { p.Rate, p.Burst = 0, 150 })
	set("no spawns at all", 16, func(p *EmitterParams) { p.Rate, p.Burst = 0, 0 })
	set("negative rate and burst", 16, func(p *EmitterParams) { p.Rate, p.Burst = -5, -3 })
	set("rate far over the capacity", 7, func(p *EmitterParams) { p.Rate, p.Burst = 100000, 3 })
	set("capacity 1", 1, func(p *EmitterParams) {})
	set("capacity 1, slow", 1, func(p *EmitterParams) { p.Rate, p.Burst = 2, 0 })
	set("capacity 37", 37, func(p *EmitterParams) {})
	set("capacity 65", 65, func(p *EmitterParams) { p.Rate = 90 })
	set("capacity 100, long lives", 100, func(p *EmitterParams) { p.Life = [2]float32{3, 5} })
	set("one lifetime", 128, func(p *EmitterParams) { p.Life = [2]float32{0.5, 0.5} })
	set("a life of one tick", 32, func(p *EmitterParams) { p.Life = [2]float32{1.0 / 60, 1.0 / 60} })
	set("no life given", 32, func(p *EmitterParams) { p.Life = [2]float32{} })
	set("lifetimes the wrong way round", 64, func(p *EmitterParams) { p.Life = [2]float32{1, 0.2} })
	set("a fraction of a spawn a tick", 16, func(p *EmitterParams) { p.Rate, p.Burst = 7, 0 })
	set("a spawn every three seconds", 4, func(p *EmitterParams) { p.Rate, p.Burst, p.Life = 0.3, 0, [2]float32{2, 9} })
	set("a short tick", 200, func(p *EmitterParams) { p.Tick = 1.0 / 240 })
	set("a long tick", 20, func(p *EmitterParams) { p.Tick, p.Life = 0.1, [2]float32{0.1, 0.7} })
	set("exactly the capacity a tick", 60, func(p *EmitterParams) { p.Rate, p.Burst = 3600, 0 })
	set("zero cone, no drag", 64, func(p *EmitterParams) { p.Cone, p.Drag = 0, 0 })
	set("ground, no bounce", 64, func(p *EmitterParams) { p.HasGround, p.Ground, p.Bounce = true, 0.5, 0 })
	set("ground, full bounce", 64, func(p *EmitterParams) { p.HasGround, p.Ground, p.Bounce = true, 0.5, 1 })
	return m
}

func reviewG329Bytes(s []EmitterParticle) []byte {
	if len(s) == 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), len(s)*int(unsafe.Sizeof(s[0])))
}

// Overflow and the live count, exactly: at every tick of every corner the
// counts worked out from the seed alone (SpawnTotal, ReplacedInStep,
// LiveAt: what a GPU emitter reports with no readback) are the counts over
// the stepped oracle's slots, a slot holds only a spawn of its own
// residue born when birthOf says, and no more are live than there are
// slots.
func TestReviewG329CountsAgainstSlots(t *testing.T) {
	for name, p := range reviewG329Corners() {
		e := NewEmitter(p)
		n := p.Slots()
		lo, hi := p.LifeTicks()
		if lo < 1 || hi < lo {
			t.Fatalf("%s: lifetimes of %d to %d ticks", name, lo, hi)
		}
		var replaced uint64
		for s := uint32(0); s < 400; s++ {
			replaced += p.ReplacedInStep(s)
			e.Step()
			live := 0
			for i := range e.Parts {
				q := &e.Parts[i]
				if q.Life == 0 {
					continue
				}
				live++
				// The spawn index is kept mod 2^32; these runs stay far below it.
				if int(q.Index)%n != i || q.Life < lo || q.Life > hi || e.Tick-q.Birth >= q.Life || q.Birth == 0 || q.Birth > e.Tick {
					t.Fatalf("%s, tick %d, slot %d: %+v", name, e.Tick, i, *q)
				}
				if b := p.birthOf(uint64(q.Index)); b != q.Birth {
					t.Fatalf("%s: spawn %d was born at tick %d, birthOf says %d", name, q.Index, q.Birth, b)
				}
			}
			if live > n || live != e.Live() {
				t.Fatalf("%s, tick %d: %d live in %d slots (Live says %d)", name, e.Tick, live, n, e.Live())
			}
			if got := p.LiveAt(e.Tick); got != live {
				t.Fatalf("%s, tick %d: LiveAt says %d live, the slots hold %d", name, e.Tick, got, live)
			}
			if replaced != e.Replaced {
				t.Fatalf("%s, tick %d: ReplacedInStep adds up to %d, the run replaced %d", name, e.Tick, replaced, e.Replaced)
			}
			if p.SpawnTotal(e.Tick) != e.Spawned {
				t.Fatalf("%s, tick %d: SpawnTotal %d, the run spawned %d", name, e.Tick, p.SpawnTotal(e.Tick), e.Spawned)
			}
		}
		// What was born either died, was replaced, or is alive: with one
		// lifetime of a tick nothing can be replaced by a later tick's spawn.
		if e.Replaced > e.Spawned {
			t.Fatalf("%s: %d replaced of %d spawned", name, e.Replaced, e.Spawned)
		}
	}
}

// birthOf against a search of SpawnTotal, for every spawn of rates that
// are whole, fractional and far under one a tick.
func TestReviewG329BirthOf(t *testing.T) {
	for _, c := range []struct {
		rate  float32
		burst int
		tick  float32
		ticks uint32
	}{{300, 7, 0, 300}, {7, 0, 0, 2000}, {0.3, 2, 0, 20000}, {59.99, 0, 0, 3000}, {60, 0, 0, 3000}, {60.01, 1, 0, 3000},
		{100000, 3, 0, 40}, {0, 50, 0, 10}, {1000, 0, 1.0 / 240, 900}, {33.3, 5, 0.1, 500}} {
		p := EmitterParams{Rate: c.rate, Burst: c.burst, Tick: c.tick, Capacity: 8}
		var k uint64
		for b := uint32(1); b <= c.ticks; b++ {
			if p.SpawnTotal(b) < p.SpawnTotal(b-1) {
				t.Fatalf("rate %g: SpawnTotal falls from tick %d to %d", c.rate, b-1, b)
			}
			for ; k < p.SpawnTotal(b); k++ {
				if got := p.birthOf(k); got != b {
					t.Fatalf("rate %g, burst %d: spawn %d is born at tick %d, birthOf says %d", c.rate, c.burst, k, b, got)
				}
			}
		}
		if c.rate > 0 && k == uint64(max(c.burst, 0)) {
			t.Fatalf("rate %g: nothing spawned after the burst in %d ticks", c.rate, c.ticks)
		}
	}
}

// reviewG329Dispatch is the compute pass's emit_step written out in Go
// from the WGSL, for one dispatch over every slot: the integers in u32
// arithmetic as the shader does them, the floats by the oracle's own
// Integrate and Spawn (so a difference is one of slots, ticks or spawn
// indices, not of rounding).
func reviewG329Dispatch(p *EmitterParams, parts []EmitterParticle, blk *EmitterSimBlock) {
	n := blk.Capacity
	for i := uint32(0); i < uint32(len(parts)); i++ {
		if i >= n {
			continue
		}
		q := parts[i]
		if blk.Flags&1 != 0 {
			q = EmitterParticle{}
		}
		for s := uint32(0); s < EmitterMaxTicks; s++ {
			if s >= blk.Ticks {
				break
			}
			now := blk.Tick0 + s + 1
			if q.Life != 0 {
				p.Integrate(&q)
				if now-q.Birth >= q.Life {
					q = EmitterParticle{}
				}
			}
			sp := blk.Spawns[s]
			first := (i + n - sp[0]) % n
			if first < sp[1] {
				k := sp[2] + first + ((sp[1]-1-first)/n)*n
				q = p.Spawn(uint64(k), now)
				// emit_spawn: life_lo + hash % life_span, from the block.
				q.Life = blk.LifeLo + EmitRand(blk.Seed, k, 0)%blk.LifeSpan
			}
		}
		parts[i] = q
	}
}

// The compute pass's slot arithmetic is Emitter.Step's: the same slots
// byte for byte after dispatches of one to eight ticks at every corner,
// with a restart in the middle, and where the spawn index passes 2^32 and
// the tick 2^24.
func TestReviewG329DispatchIsStep(t *testing.T) {
	batches := []int{1, 8, 3, 8, 8, 2, 7, 5, 8, 4, 6}
	check := func(name string, p EmitterParams, tick0 uint32, ticks int) {
		o := &Emitter{P: p, Parts: make([]EmitterParticle, p.Slots()), Tick: tick0, Spawned: p.SpawnTotal(tick0)}
		parts := make([]EmitterParticle, p.Slots())
		tick := tick0
		for i := 0; int(tick-tick0) < ticks; i++ {
			n := batches[i%len(batches)]
			blk := p.SimBlock(tick, n, false)
			if int(blk.Ticks) != n || blk.LifeSpan == 0 || int(blk.Capacity) != p.Slots() {
				t.Fatalf("%s: block %+v for %d ticks", name, blk, n)
			}
			reviewG329Dispatch(&p, parts, &blk)
			for s := 0; s < n; s++ {
				o.Step()
			}
			tick += uint32(n)
			for slot := range parts {
				if parts[slot] != o.Parts[slot] {
					t.Fatalf("%s, tick %d, slot %d: the dispatch leaves %+v, Step %+v", name, tick, slot, parts[slot], o.Parts[slot])
				}
			}
		}
	}
	for name, p := range reviewG329Corners() {
		check(name, p, 0, 200)
	}
	// The spawn index passes 2^32 inside the run (100 a tick).
	p := reviewG329Corners()["plain"]
	p.Rate, p.Burst = 6000, 0
	const at = (1 << 32) / 100
	if a, b := p.SpawnTotal(at-20), p.SpawnTotal(at+20); a >= 1<<32 || b <= 1<<32 {
		t.Fatalf("the run does not pass spawn 2^32: %d to %d", a, b)
	}
	check("spawn 2^32", p, at-20, 60)
	p.Capacity = 37
	check("spawn 2^32, 37 slots", p, at-20, 60)
	// Ticks past 2^24 and 2^31, where a float or a signed tick would slip.
	p = reviewG329Corners()["capacity 100, long lives"]
	check("tick 2^24", p, 1<<24-9, 400)
	check("tick 2^31", p, 1<<31-9, 400)

	// A restart: the block's flag empties what the slots held.
	p = reviewG329Corners()["plain"]
	parts := make([]EmitterParticle, p.Slots())
	for tick := uint32(0); tick < 80; tick += 8 {
		blk := p.SimBlock(tick, 8, false)
		reviewG329Dispatch(&p, parts, &blk)
	}
	blk := p.SimBlock(0, 5, true)
	reviewG329Dispatch(&p, parts, &blk)
	o := NewEmitter(p)
	for s := 0; s < 5; s++ {
		o.Step()
	}
	for slot := range parts {
		if parts[slot] != o.Parts[slot] {
			t.Fatalf("after a restart, slot %d: %+v, a fresh run has %+v", slot, parts[slot], o.Parts[slot])
		}
	}
	// More ticks than a dispatch takes are cut, not taken.
	if b := p.SimBlock(3, 50, false); b.Ticks != EmitterMaxTicks {
		t.Fatalf("a block of 50 ticks takes %d", b.Ticks)
	}
	if b := p.SimBlock(3, -2, false); b.Ticks != 0 {
		t.Fatalf("a block of -2 ticks takes %d", b.Ticks)
	}
}

// reviewG329At builds the oracle's slots at a tick from the seed alone
// (which spawn holds each slot, whether it is still alive), the particles
// where they were born: enough for every count.
func reviewG329At(p EmitterParams, tick uint32) *Emitter {
	e := &Emitter{P: p, Parts: make([]EmitterParticle, p.Slots()), Tick: tick, Spawned: p.SpawnTotal(tick)}
	n := uint64(len(e.Parts))
	for i := uint64(0); i < n; i++ {
		if e.Spawned <= i {
			continue
		}
		k := e.Spawned - 1 - (e.Spawned-1-i)%n // the last spawn of residue i
		if b := p.birthOf(k); tick-b < p.lifeOf(k) {
			e.Parts[i] = p.Spawn(k, b)
		}
	}
	return e
}

// The counts stay exact where the spawn index no longer fits 32 bits and
// the tick is in the millions: the slots rebuilt from the seed at such a
// tick (checked against a stepped run where one can be stepped), then
// stepped on, agree with LiveAt and ReplacedInStep at every tick.
func TestReviewG329CountsAtLargeTicks(t *testing.T) {
	// The rebuilding itself, against a run from tick 0.
	for name, p := range reviewG329Corners() {
		o := NewEmitter(p)
		for s := 0; s < 333; s++ {
			o.Step()
		}
		r := reviewG329At(p, 333)
		for slot := range o.Parts {
			a, b := o.Parts[slot], r.Parts[slot]
			if a.Life != b.Life || a.Birth != b.Birth || a.Index != b.Index {
				t.Fatalf("%s, slot %d: stepped to spawn %d (born %d, life %d), rebuilt as spawn %d (born %d, life %d)", name, slot, a.Index, a.Birth, a.Life, b.Index, b.Birth, b.Life)
			}
		}
	}
	for _, c := range []struct {
		name     string
		capacity int
		rate     float32
		life     [2]float32
		tick0    uint32
	}{
		{"spawn 2^32, overflowing", 50, 6000, [2]float32{0.4, 1.2}, (1<<32)/100 - 30},
		{"spawn 2^32, not overflowing", 4096, 3000, [2]float32{0.4, 1.2}, (1<<32)/50 - 30},
		{"spawn 2^33, 37 slots", 37, 6000, [2]float32{0.1, 0.9}, (1<<33)/100 - 30},
		{"tick 2^31", 64, 100, [2]float32{0.4, 1.2}, 1<<31 - 30},
		{"near the last tick", 64, 100, [2]float32{0.4, 1.2}, math.MaxUint32 - 200},
	} {
		p := EmitterParams{Seed: 77, Capacity: c.capacity, Rate: c.rate, Burst: 5, Life: c.life}
		e := reviewG329At(p, c.tick0)
		if got, want := p.LiveAt(e.Tick), e.Live(); got != want {
			t.Fatalf("%s, tick %d: LiveAt says %d live, the slots hold %d", c.name, e.Tick, got, want)
		}
		for s := 0; s < 90; s++ {
			before := e.Replaced
			want := p.ReplacedInStep(e.Tick)
			e.Step()
			if got := e.Replaced - before; got != want {
				t.Fatalf("%s, step %d: %d replaced, ReplacedInStep says %d", c.name, e.Tick-1, got, want)
			}
			if got, want := p.LiveAt(e.Tick), e.Live(); got != want {
				t.Fatalf("%s, tick %d: LiveAt says %d live, the slots hold %d", c.name, e.Tick, got, want)
			}
			if e.Live() > c.capacity {
				t.Fatalf("%s: %d live in %d slots", c.name, e.Live(), c.capacity)
			}
		}
	}
}

// A lifetime longer than a tick counter holds (for ever: +Inf, or a large
// number of seconds) is still a lifetime of at least one tick, as
// LifeTicks says, and what is spawned is alive: a life of zero ticks is an
// empty slot to the compute pass and to every count.
func TestReviewG329LifeOutOfRange(t *testing.T) {
	inf := float32(math.Inf(1))
	for _, life := range [][2]float32{{inf, inf}, {1, inf}, {1e30, 1e30}, {math.MaxFloat32, math.MaxFloat32}, {7.2e7, 7.2e7}} {
		p := EmitterParams{Seed: 3, Capacity: 16, Burst: 8, Life: life}
		lo, hi := p.LifeTicks()
		if lo < 1 || hi < lo {
			t.Errorf("a life of %v s is %d to %d ticks", life, lo, hi)
			continue
		}
		e := NewEmitter(p)
		for s := 0; s < 50; s++ {
			e.Step()
		}
		if e.Live() != 8 || p.LiveAt(e.Tick) != 8 {
			t.Errorf("a life of %v s: %d of a burst of 8 are alive after 50 ticks (LiveAt: %d)", life, e.Live(), p.LiveAt(e.Tick))
		}
		if b := p.SimBlock(0, 1, false); b.LifeLo < 1 || b.LifeSpan < 1 {
			t.Errorf("a life of %v s: the compute pass is told %d ticks and a span of %d", life, b.LifeLo, b.LifeSpan)
		}
	}
}

// Restart gives the same bytes again at every corner, and an emitter that
// has not stepped holds nothing.
func TestReviewG329RestartReplays(t *testing.T) {
	for name, p := range reviewG329Corners() {
		e := NewEmitter(p)
		if e.Live() != 0 || e.Tick != 0 || e.Spawned != 0 {
			t.Fatalf("%s: a new emitter holds %d live at tick %d", name, e.Live(), e.Tick)
		}
		for s := 0; s < 150; s++ {
			e.Step()
		}
		first := append([]byte(nil), reviewG329Bytes(e.Parts)...)
		spawned, replaced := e.Spawned, e.Replaced
		e.Restart()
		if e.Live() != 0 || e.Tick != 0 || e.Spawned != 0 || e.Replaced != 0 {
			t.Fatalf("%s: after Restart %d live, tick %d, %d spawned, %d replaced", name, e.Live(), e.Tick, e.Spawned, e.Replaced)
		}
		for s := 0; s < 150; s++ {
			e.Step()
		}
		if string(first) != string(reviewG329Bytes(e.Parts)) || e.Spawned != spawned || e.Replaced != replaced {
			t.Fatalf("%s: the replay after Restart differs from the first run", name)
		}
	}
}

// What a spawn draws from its index: its place inside the box, its speed
// inside its range, its direction inside the cone round a unit axis for
// any Dir (zero: up; along x, where the frame's other axis is chosen),
// exactly along it with no cone, and the cone's frame orthonormal.
func TestReviewG329SpawnCorners(t *testing.T) {
	dirs := [][3]float32{{}, {0, 1, 0}, {1, 0, 0}, {-1, 0, 0}, {0.95, 0.1, 0}, {0, 0, 5}, {0, -3, 0}, {1e-3, 2e-3, -1e-3}, {300, -200, 100}}
	for _, dir := range dirs {
		p := EmitterParams{Seed: 9, Dir: dir, Cone: 0.4, Speed: [2]float32{2, 5}, Pos: [3]float32{10, 20, 30}, Extent: [3]float32{2, 0, 4}}
		tt, bb, dd := p.Basis()
		dot := func(a, b [3]float32) float64 {
			return float64(a[0])*float64(b[0]) + float64(a[1])*float64(b[1]) + float64(a[2])*float64(b[2])
		}
		for _, v := range [][2][3]float32{{tt, tt}, {bb, bb}, {dd, dd}} {
			if math.Abs(dot(v[0], v[1])-1) > 1e-5 {
				t.Fatalf("dir %v: the frame %v %v %v is not of unit vectors", dir, tt, bb, dd)
			}
		}
		if math.Abs(dot(tt, bb)) > 1e-5 || math.Abs(dot(tt, dd)) > 1e-5 || math.Abs(dot(bb, dd)) > 1e-5 {
			t.Fatalf("dir %v: the frame %v %v %v is not orthogonal", dir, tt, bb, dd)
		}
		if l := math.Sqrt(dot(dir, dir)); l > 0 && math.Abs(dot(dd, dir)/l-1) > 1e-5 {
			t.Fatalf("dir %v: the cone's axis is %v", dir, dd)
		} else if l == 0 && dd != [3]float32{0, 1, 0} {
			t.Fatalf("no dir: the cone's axis is %v, not up", dd)
		}
		cosCone := math.Cos(0.4)
		for k := uint64(0); k < 400; k++ {
			q := p.Spawn(k, 1)
			sp := math.Sqrt(dot(q.Vel, q.Vel))
			if sp < 2-1e-4 || sp > 5+1e-4 {
				t.Fatalf("dir %v, spawn %d: speed %g outside 2 to 5", dir, k, sp)
			}
			if c := dot(q.Vel, dd) / sp; c < cosCone-1e-4 {
				t.Fatalf("dir %v, spawn %d: %g rad from the axis, outside the cone", dir, k, math.Acos(c))
			}
			if d := [3]float32{q.Pos[0] - 10, q.Pos[1] - 20, q.Pos[2] - 30}; d[0] < -1 || d[0] >= 1 || d[1] != 0 || d[2] < -2 || d[2] >= 2 {
				t.Fatalf("dir %v, spawn %d: born at %v, outside the box", dir, k, q.Pos)
			}
		}
		// No cone, one speed, no box: every spawn is the same.
		p.Cone, p.Speed, p.Extent = 0, [2]float32{3, 3}, [3]float32{}
		for k := uint64(0); k < 50; k++ {
			q := p.Spawn(k, 1)
			for a := 0; a < 3; a++ {
				if q.Vel[a] != dd[a]*3 || q.Pos[a] != p.Pos[a] {
					t.Fatalf("dir %v, no cone: spawn %d at %v moving %v, want %v along %v at 3 m/s", dir, k, q.Pos, q.Vel, p.Pos, dd)
				}
			}
		}
	}
}

// The blocks the shaders read have the sizes and offsets their WGSL
// structs have (EmitSim 288 B with the spawns at 160, EmitDraw 80 B,
// EmitPart 48 B), and the block says what the description says.
func TestReviewG329Blocks(t *testing.T) {
	var sim EmitterSimBlock
	var draw EmitterDrawBlock
	var part EmitterParticle
	if unsafe.Sizeof(sim) != 288 || unsafe.Offsetof(sim.Pos) != 32 || unsafe.Offsetof(sim.Wind) != 96 || unsafe.Offsetof(sim.Spawns) != 160 {
		t.Fatalf("EmitterSimBlock: %d B, pos at %d, wind at %d, spawns at %d", unsafe.Sizeof(sim), unsafe.Offsetof(sim.Pos), unsafe.Offsetof(sim.Wind), unsafe.Offsetof(sim.Spawns))
	}
	if unsafe.Sizeof(draw) != 80 || unsafe.Offsetof(draw.Tick) != 64 || unsafe.Offsetof(draw.Seed) != 72 {
		t.Fatalf("EmitterDrawBlock: %d B, tick at %d, seed at %d", unsafe.Sizeof(draw), unsafe.Offsetof(draw.Tick), unsafe.Offsetof(draw.Seed))
	}
	if unsafe.Sizeof(part) != 48 || unsafe.Offsetof(part.Birth) != 12 || unsafe.Offsetof(part.Vel) != 16 || unsafe.Offsetof(part.Life) != 28 || unsafe.Offsetof(part.Index) != 32 {
		t.Fatalf("EmitterParticle: %d B", unsafe.Sizeof(part))
	}
	if len(sim.Spawns) != EmitterMaxTicks || EmitterMaxTicks != 8 {
		t.Fatalf("the block carries %d ticks of spawns, the WGSL array 8, a dispatch %d", len(sim.Spawns), EmitterMaxTicks)
	}
	p := EmitterParams{
		Seed: 5, Capacity: 100, Rate: 600, Tick: 0.02, Pos: [3]float32{1, 2, 3}, Extent: [3]float32{4, 5, 6}, Cone: math.Pi / 2,
		Speed: [2]float32{2, 7}, Life: [2]float32{0.1, 0.5}, Gravity: [3]float32{0, -9, 1}, Wind: [3]float32{3, 0, 1}, Drag: 0.25,
		HasGround: true, Ground: -2, Bounce: 0.6,
	}
	b := p.SimBlock(10, 3, false)
	if b.Seed != 5 || b.Capacity != 100 || b.Ticks != 3 || b.Tick0 != 10 || b.LifeLo != 5 || b.LifeSpan != 21 || b.Flags != 2 ||
		b.Pos != [4]float32{1, 2, 3, 0.02} || b.Extent[0] != 4 || b.Extent[2] != 6 || math.Abs(float64(b.Extent[3])-1) > 1e-6 ||
		b.Speed != [4]float32{2, 5, 0.25, 0.6} || b.Gravity != [4]float32{0, -9, 1, -2} || b.Wind != [4]float32{3, 0, 1, 0} || b.AlongD != [4]float32{0, 1, 0, 0} {
		t.Fatalf("block %+v", b)
	}
	for s := 3; s < EmitterMaxTicks; s++ {
		if b.Spawns[s] != [4]uint32{} {
			t.Fatalf("the block for 3 ticks carries spawns for tick %d: %v", s, b.Spawns[s])
		}
	}
	p.Kind, p.Size, p.Emit, p.Color = Glow, [2]float32{0.1, 0.2}, [2]float32{3, 1}, [2][4]float32{{1, 0, 0, 1}, {0, 0, 1, 0}}
	d := p.DrawBlock(42, [3]float32{7, 8, 9})
	if d.Origin != [4]float32{7, 8, 9, 0} || d.Size != [4]float32{0.1, 0.2, 3, 1} || d.Col0 != p.Color[0] || d.Col1 != p.Color[1] || d.Tick != 42 || d.Kind != 2 || d.Seed != 5 {
		t.Fatalf("draw block %+v", d)
	}
}
