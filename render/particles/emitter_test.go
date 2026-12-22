package particles

import (
	"slices"
	"testing"
)

func testEmitter(seed uint32, capacity int) EmitterParams {
	return EmitterParams{
		Seed: seed, Capacity: capacity, Rate: 300, Burst: 7,
		Pos: [3]float32{0, 1, 0}, Extent: [3]float32{0.2, 0, 0.2}, Dir: [3]float32{0, 1, 0}, Cone: 0.5,
		Speed: [2]float32{2, 5}, Life: [2]float32{0.4, 1.2},
		Gravity: [3]float32{0, -9.8, 0}, Wind: [3]float32{1, 0, 0}, Drag: 0.5,
		HasGround: true, Ground: 0, Bounce: 0.4,
	}
}

func run(p EmitterParams, steps int) *Emitter {
	e := NewEmitter(p)
	for i := 0; i < steps; i++ {
		e.Step()
	}
	return e
}

// One seed gives the same particles on every run; another seed does not.
func TestEmitterDeterminism(t *testing.T) {
	a, b, c := run(testEmitter(11, 512), 200), run(testEmitter(11, 512), 200), run(testEmitter(12, 512), 200)
	if !slices.Equal(a.Parts, b.Parts) || a.Spawned != b.Spawned || a.Replaced != b.Replaced {
		t.Fatal("two runs with one seed differ")
	}
	if slices.Equal(a.Parts, c.Parts) {
		t.Fatal("a different seed gives the same particles")
	}
	if a.Live() == 0 || a.Spawned != 7+1000 {
		t.Fatalf("live %d, spawned %d, want some and 1007", a.Live(), a.Spawned)
	}
}

// Restart replays from the seed.
func TestEmitterRestart(t *testing.T) {
	e := run(testEmitter(5, 256), 90)
	want := slices.Clone(e.Parts)
	spawned, replaced := e.Spawned, e.Replaced
	e.Restart()
	if e.Live() != 0 || e.Tick != 0 || e.Spawned != 0 || e.Replaced != 0 {
		t.Fatal("Restart left state behind")
	}
	for i := 0; i < 90; i++ {
		e.Step()
	}
	if !slices.Equal(e.Parts, want) || e.Spawned != spawned || e.Replaced != replaced {
		t.Fatal("the replay after Restart differs")
	}
}

// Past the capacity the oldest is replaced and counted, never more live
// than there are slots, and the count from the seed alone (what a GPU
// emitter reports without reading its buffer) is the count of the run.
func TestEmitterOverflow(t *testing.T) {
	for _, capacity := range []int{1, 3, 16, 64, 4096} {
		p := testEmitter(9, capacity)
		e := NewEmitter(p)
		var fromSeed uint64
		for s := uint32(0); s < 240; s++ {
			fromSeed += p.ReplacedInStep(s)
			e.Step()
			if e.Live() > capacity {
				t.Fatalf("capacity %d: %d live", capacity, e.Live())
			}
			if fromSeed != e.Replaced {
				t.Fatalf("capacity %d, step %d: %d replaced by the seed's count, %d in the run", capacity, s, fromSeed, e.Replaced)
			}
			if got := p.LiveAt(e.Tick); got != e.Live() {
				t.Fatalf("capacity %d, step %d: %d live by the seed's count, %d in the run", capacity, s, got, e.Live())
			}
		}
		if capacity <= 64 && e.Replaced == 0 {
			t.Fatalf("capacity %d: nothing was replaced at 300 a second", capacity)
		}
		if capacity == 4096 && e.Replaced != 0 {
			t.Fatalf("capacity 4096: %d replaced with room to spare", e.Replaced)
		}
	}
}

// Every particle is born where and how its index says, lives its ticks
// and stays above the ground.
func TestEmitterParticles(t *testing.T) {
	p := testEmitter(3, 1024)
	e := NewEmitter(p)
	lo, hi := p.LifeTicks()
	for s := 0; s < 150; s++ {
		e.Step()
		for i, q := range e.Parts {
			if q.Life == 0 {
				continue
			}
			if int(q.Index)%len(e.Parts) != i || q.Life < lo || q.Life > hi || e.Tick-q.Birth >= q.Life {
				t.Fatalf("step %d slot %d: %+v", s, i, q)
			}
			if p.birthOf(uint64(q.Index)) != q.Birth {
				t.Fatalf("spawn %d born at %d, birthOf says %d", q.Index, q.Birth, p.birthOf(uint64(q.Index)))
			}
			if q.Pos[1] < p.Ground {
				t.Fatalf("spawn %d under the ground: %v", q.Index, q.Pos)
			}
		}
	}
	// A spawn's speed is in its range and inside the cone.
	for k := uint64(0); k < 500; k++ {
		q := p.Spawn(k, 1)
		v := q.Vel
		sp := v[0]*v[0] + v[1]*v[1] + v[2]*v[2]
		if sp < 2*2-1e-3 || sp > 5*5+1e-3 || v[1]*v[1] < sp*0.877*0.877-1e-3 {
			t.Fatalf("spawn %d: velocity %v outside the cone or the speed range", k, v)
		}
	}
}

// More spawns in a tick than there are slots: the last to fall on a slot
// stays, the rest are counted, at a cost bounded by the capacity.
func TestEmitterFlood(t *testing.T) {
	p := testEmitter(4, 8)
	p.Rate, p.Burst = 6000, 30 // 100 a tick into 8 slots
	e := NewEmitter(p)
	var fromSeed uint64
	for s := uint32(0); s < 20; s++ {
		fromSeed += p.ReplacedInStep(s)
		e.Step()
		if fromSeed != e.Replaced || p.LiveAt(e.Tick) != e.Live() || e.Live() != 8 {
			t.Fatalf("step %d: replaced %d (seed) %d (run), live %d (seed) %d (run)", s, fromSeed, e.Replaced, p.LiveAt(e.Tick), e.Live())
		}
		for i, q := range e.Parts {
			if uint64(q.Index) < e.Spawned-8 || int(q.Index)%8 != i || q.Birth != e.Tick {
				t.Fatalf("step %d slot %d holds spawn %d born at %d; %d spawned", s, i, q.Index, q.Birth, e.Spawned)
			}
		}
	}
	if e.Replaced != e.Spawned-8 {
		t.Fatalf("%d replaced of %d spawned into 8 slots", e.Replaced, e.Spawned)
	}
}

// The block the compute pass reads says where each tick's spawns go.
func TestEmitterSimBlock(t *testing.T) {
	p := testEmitter(4, 100)
	b := p.SimBlock(3, 20, true)
	if b.Ticks != EmitterMaxTicks || b.Flags != 3 || b.Capacity != 100 || b.Tick0 != 3 {
		t.Fatalf("block %+v", b)
	}
	for s, sp := range b.Spawns {
		k0, k1 := p.SpawnTotal(uint32(3+s)), p.SpawnTotal(uint32(4+s))
		if uint64(sp[0]) != k0%100 || uint64(sp[1]) != k1-k0 || sp[2] != uint32(k0) {
			t.Fatalf("tick %d: %v, spawns %d..%d", s, sp, k0, k1)
		}
	}
}

// A particle is drawn between its values at birth and at the end.
func TestEmitterSprite(t *testing.T) {
	p := testEmitter(4, 16)
	p.Kind, p.Size, p.Emit = Glow, [2]float32{0.1, 0.3}, [2]float32{4, 0}
	p.Color = [2][4]float32{{1, 0.5, 0, 1}, {0, 0.5, 1, 0}}
	q := EmitterParticle{Pos: [3]float32{1, 2, 3}, Birth: 10, Life: 20, Index: 5}
	s := p.Sprite(&q, 20, Vec3{X: 100})
	if s.Pos != (Vec3{X: 101, Y: 2, Z: 3}) || s.Age != 0.5 || s.Kind != Glow || s.Emit != 2 || s.Alpha != 0.5 ||
		s.Color != [3]float32{0.5, 0.5, 0.5} || s.Radius < 0.199 || s.Radius > 0.201 || s.Seed < 0 || s.Seed >= 1 {
		t.Fatalf("sprite %+v", s)
	}
}
