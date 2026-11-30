package scene2d

import (
	"math"
	"reflect"
	"testing"

	"github.com/sushvibez/gfx/core"
)

func sparks(seed uint64) *ParticleEmitter {
	return &ParticleEmitter{Seed: seed, Rate: 30, Burst: 5, Max: 40, Life: [2]float32{0.5, 1.5},
		Speed: [2]float32{1, 3}, Direction: math.Pi / 2, Spread: 0.6, Gravity: core.V2(0, -9.8)}
}

// run steps an emitter at 60 Hz for n ticks and returns every event.
func runParticles(e *ParticleEmitter, n int) []ParticleEvent {
	var ev []ParticleEvent
	for i := 0; i < n; i++ {
		ev = e.Step(1.0/60, ev)
	}
	return ev
}

// TestParticlesSeedReproduces (roadmap G2-18): the same seed gives the
// same spawn and death events, with the same times and positions, on a
// second emitter and after Restart; another seed does not.
func TestParticlesSeedReproduces(t *testing.T) {
	a, b := sparks(7), sparks(7)
	ea, eb := runParticles(a, 300), runParticles(b, 300)
	if len(ea) == 0 || !reflect.DeepEqual(ea, eb) {
		t.Fatalf("same seed: %d and %d events, equal %v", len(ea), len(eb), reflect.DeepEqual(ea, eb))
	}
	a.Restart()
	if again := runParticles(a, 300); !reflect.DeepEqual(again, ea) {
		t.Error("Restart did not replay the run")
	}
	if other := runParticles(sparks(8), 300); reflect.DeepEqual(other, ea) {
		t.Error("another seed gave the same events")
	}
}

// TestParticlesTimers: the burst at the first step, then Rate spawns a
// second; each particle dies once, after a lifetime within range; deaths
// come before spawns within a step; the cap drops spawns, counted.
func TestParticlesTimers(t *testing.T) {
	e := sparks(1)
	e.Max = 1000
	ev := runParticles(e, 120) // 2 s
	spawned := map[uint64]float64{}
	died := map[uint64]float64{}
	first := 0
	lastKind := map[float64]ParticleEventKind{}
	for _, x := range ev {
		switch x.Kind {
		case ParticleSpawn:
			if x.Time == 0 {
				first++
			}
			spawned[x.ID] = x.Time
		case ParticleDeath:
			if _, ok := died[x.ID]; ok {
				t.Fatalf("particle %d died twice", x.ID)
			}
			died[x.ID] = x.Time
			if age := x.Time - spawned[x.ID]; age < 0.5-1e-6 || age > 1.5+1.0/60+1e-6 {
				t.Errorf("particle %d lived %.3f s, outside [0.5, 1.5] (plus a tick)", x.ID, age)
			}
		}
		if k := lastKind[x.Time]; k == ParticleSpawn && x.Kind == ParticleDeath {
			t.Fatalf("a death after a spawn within the step at %.3f", x.Time)
		}
		lastKind[x.Time] = x.Kind
	}
	if first != 5 || len(spawned) != 5+60 {
		t.Errorf("burst %d, spawned %d in 2 s; want 5 and 5 + 60", first, len(spawned))
	}
	if e.Live() != len(spawned)-len(died) {
		t.Errorf("live %d, spawned %d, died %d", e.Live(), len(spawned), len(died))
	}
	// Capped: never more than Max live, the excess counted.
	c := sparks(1)
	c.Max, c.Rate = 10, 120
	peak := 0
	for i := 0; i < 120; i++ {
		c.Step(1.0/60, nil)
		peak = max(peak, c.Live())
	}
	if peak != 10 || c.Dropped == 0 {
		t.Errorf("capped: peak %d live, %d dropped", peak, c.Dropped)
	}
	// A capped run is still a function of the seed.
	d := sparks(1)
	d.Max, d.Rate = 10, 120
	c.Restart()
	if !reflect.DeepEqual(runParticles(c, 120), runParticles(d, 120)) {
		t.Error("capped runs differ")
	}
}

// TestParticlesSubmit: live particles go to the queue on the emitter's
// layer, with IDs offset by IDBase, fading when asked.
func TestParticlesSubmit(t *testing.T) {
	e := sparks(3)
	e.Layer, e.Order, e.IDBase, e.Fade = 2, 1, 1000, true
	runParticles(e, 30)
	var q SpriteQueue
	e.Submit(&q)
	items := q.Sorted()
	if len(items) != e.Live() || len(items) == 0 {
		t.Fatalf("%d items for %d live", len(items), e.Live())
	}
	faded := 0
	for _, it := range items {
		if it.Layer != 2 || it.Order != 1 || it.ID <= 1000 || it.Sprite.Tint.A <= 0 || it.Sprite.Tint.A > 1 {
			t.Fatalf("item %+v", it)
		}
		if it.Sprite.Tint.A < 1 {
			faded++
		}
	}
	if faded == 0 {
		t.Error("no particle faded with age")
	}
}
