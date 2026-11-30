package scene2d

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

// 2D particles (roadmap G2-18): a CPU emitter whose every random choice
// comes from its own seeded generator, drawn as sprites on an explicit
// layer of a SpriteQueue.
//
// The rules:
//
//   - Step(dt) advances the emitter's clock by dt. Spawning is a timer:
//     at Rate particles a second, a particle is due each 1/Rate seconds
//     of emitter time (Burst more at the first step); deaths come when a
//     particle's age reaches its lifetime. Each step reports deaths first
//     (by particle ID), then spawns (in spawn order).
//   - Lifetimes, speeds and directions are drawn from the emitter's own
//     generator (SplitMix64 from Seed), in spawn order, so the same seed
//     and the same dt sequence give the same particles and the same events
//     on every run and platform. Restart replays from the seed.
//   - At most Max particles live at once (zero: 256); a spawn due while
//     full is dropped and counted in Dropped, and draws nothing from the
//     generator, so a capped run is still a function of the seed.
//   - Submit adds the live particles to a SpriteQueue on Layer with Order;
//     each item's ID is IDBase plus the particle's ID, so the frame order
//     is total (layers.go): a particle layer above a sprite layer covers
//     it, one below is covered, whatever the submission order.

// ParticleEventKind is a spawn or a death.
type ParticleEventKind uint8

const (
	ParticleSpawn ParticleEventKind = iota + 1
	ParticleDeath
)

// ParticleEvent is one particle's birth or death.
type ParticleEvent struct {
	Kind ParticleEventKind
	ID   uint64    // the particle, numbered from 1 in spawn order
	Time float64   // the emitter time of the step it happened in (seconds)
	Pos  core.Vec2 // where (a death: the last position)
}

// ParticleEmitter emits particles from Pos.
type ParticleEmitter struct {
	Seed  uint64
	Pos   core.Vec2
	Rate  float32 // particles a second
	Burst int     // particles spawned at the first step
	Max   int     // live particles at most (zero: 256)

	Life      [2]float32 // lifetime range, seconds
	Speed     [2]float32 // initial speed range, world units a second
	Direction float32    // radians (0: +x, π/2: up)
	Spread    float32    // the direction varies by ± this
	Gravity   core.Vec2  // acceleration, world units a second squared

	Layer, Order int
	IDBase       uint64 // added to particle IDs for the queue's tie-break
	Sprite       render.Sprite
	Scale        float32 // world units per sprite pixel (see SpriteItem)
	Fade         bool    // alpha falls linearly to zero over a lifetime

	Dropped int // spawns dropped because the emitter was full

	rng       uint64
	started   bool
	time      float64
	nextSpawn float64
	nextID    uint64
	live      []particle
}

type particle struct {
	id       uint64
	pos, vel core.Vec2
	age      float32
	life     float32
}

// Restart clears the particles and replays from the seed.
func (e *ParticleEmitter) Restart() {
	e.rng, e.started, e.time, e.nextSpawn, e.nextID, e.Dropped = e.Seed, false, 0, 0, 0, 0
	e.live = e.live[:0]
}

// Live is the number of live particles.
func (e *ParticleEmitter) Live() int { return len(e.live) }

// next is SplitMix64.
func (e *ParticleEmitter) next() uint64 {
	e.rng += 0x9e3779b97f4a7c15
	z := e.rng
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// between is a number in [lo, hi] from the generator.
func (e *ParticleEmitter) between(r [2]float32) float32 {
	u := float32(e.next()>>40) / float32(1<<24)
	return r[0] + (r[1]-r[0])*u
}

func (e *ParticleEmitter) max() int {
	if e.Max <= 0 {
		return 256
	}
	return e.Max
}

// Step advances the emitter by dt and appends what happened to events.
func (e *ParticleEmitter) Step(dt float32, events []ParticleEvent) []ParticleEvent {
	if !e.started {
		e.Restart()
		e.started = true
		for i := 0; i < e.Burst; i++ {
			events = e.spawn(events)
		}
	}
	if dt <= 0 {
		return events
	}
	e.time += float64(dt)
	// Move and age; the dead go (in ID order: live is in spawn order).
	kept := e.live[:0]
	for _, p := range e.live {
		p.vel = p.vel.Add(e.Gravity.Scale(dt))
		p.pos = p.pos.Add(p.vel.Scale(dt))
		p.age += dt
		if p.age >= p.life {
			events = append(events, ParticleEvent{Kind: ParticleDeath, ID: p.id, Time: e.time, Pos: p.pos})
			continue
		}
		kept = append(kept, p)
	}
	e.live = kept
	if e.Rate > 0 {
		period := 1 / float64(e.Rate)
		for e.nextSpawn+period <= e.time+1e-9 {
			e.nextSpawn += period
			events = e.spawn(events)
		}
	}
	return events
}

func (e *ParticleEmitter) spawn(events []ParticleEvent) []ParticleEvent {
	if len(e.live) >= e.max() {
		e.Dropped++
		return events
	}
	e.nextID++
	life := e.between(e.Life)
	speed := e.between(e.Speed)
	dir := e.Direction + e.between([2]float32{-e.Spread, e.Spread})
	p := particle{id: e.nextID, pos: e.Pos, vel: core.V2(math32.Cos(dir), math32.Sin(dir)).Scale(speed), life: max(life, 1e-6)}
	e.live = append(e.live, p)
	return append(events, ParticleEvent{Kind: ParticleSpawn, ID: p.id, Time: e.time, Pos: p.pos})
}

// Submit adds the live particles to the queue.
func (e *ParticleEmitter) Submit(q *SpriteQueue) {
	for _, p := range e.live {
		s := e.Sprite
		if e.Fade {
			a := 1 - p.age/p.life
			if s.Tint == (render.RGBA{}) {
				s.Tint = render.RGBA{R: 1, G: 1, B: 1, A: 1}
			}
			s.Tint.A *= a
		}
		q.Add(SpriteItem{Layer: e.Layer, Order: e.Order, ID: e.IDBase + p.id, Pos: p.pos, Sprite: s, Scale: e.Scale})
	}
}
