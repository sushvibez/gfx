//go:build linux || windows

package main

import (
	"fmt"
	"hash/fnv"
	"math"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/particles"
)

// The level's particle emitter (roadmap G3-30): level.json names one
// emitter resource and where it stands; the slice reads the resource from
// the cooked content (the package's, when it runs installed), makes a
// render.Emitter3D of it and steps it one tick a route tick, so that at
// route tick T the emitter is at its tick T whatever the frames were, and
// its particles are those its seed and the saved description give. -check
// prints the description it ran and what the emitter's buffer held at the
// route's end.

// emitterDoc is level.json's "emitter".
type emitterDoc struct {
	Name   string     `json:"name"`
	Source string     `json:"source"` // the emitter resource, by its source path
	Pos    [3]float32 `json:"pos"`    // where the emitter's own frame stands
}

// cookOptions is how the slice's content is cooked, here and by its
// tests: the built-in cookers behind render's emitter cooker, which has
// to see a *.emitter.json before the data cooker takes it as plain data.
func cookOptions() content.Options {
	return content.Options{NoMetaWrite: true, Cookers: append([]content.Cooker{render.EmitterCooker{}}, content.DefaultCookers()...)}
}

// emitterParams reads the level's emitter resource from the cooked
// content. A cook that did not make an emitter of it is refused: the file
// would read all the same, unvalidated and not what the package's
// manifest says it is.
func (c *cooked) emitterParams(d *emitterDoc) (particles.EmitterParams, error) {
	id := c.idOf(d.Source)
	c.mu.Lock()
	e, ok := c.pack.Entry(id)
	c.mu.Unlock()
	if !ok {
		return particles.EmitterParams{}, fmt.Errorf("slice: the level's emitter %s is not in the content", d.Source)
	}
	if e.Kind != render.EmitterKind {
		return particles.EmitterParams{}, fmt.Errorf("slice: %s was cooked as %q, not as an emitter (the cook has to name render.EmitterCooker)", d.Source, e.Kind)
	}
	data, err := c.read(d.Source)
	if err != nil {
		return particles.EmitterParams{}, err
	}
	p, err := render.DecodeEmitter(data)
	if err != nil {
		return p, fmt.Errorf("slice: %s: %w", d.Source, err)
	}
	return p, nil
}

// loadEmitter makes the level's emitter, if it has one. The slice owns
// it: the renderer draws an emitter for as long as it lives, whoever made
// it, so a slice that is done gives it back (release), and one whose
// renderer is released first is left with an emitter that ignores every
// call.
func (s *slice) loadEmitter() error {
	d := s.level.Emitter
	if d == nil {
		return nil
	}
	p, err := s.c.emitterParams(d)
	if err != nil {
		return err
	}
	if s.emitter, err = s.r3.NewEmitter(p); err != nil {
		return fmt.Errorf("slice: %s: %w", d.Source, err)
	}
	s.emitter.SetOrigin(particles.Vec3{X: float64(d.Pos[0]), Y: float64(d.Pos[1]), Z: float64(d.Pos[2])})
	return nil
}

// release ends the slice: what it made that its renderer keeps drawing
// with no draw call from the slice, which is its emitter, is released.
// (Its models and materials are drawn only by the slice's own calls and
// go with the renderer.) Another slice may then be made on the renderer;
// two slices alive on one renderer would each have their emitter in its
// picture. A released slice steps and draws without one, and reports
// none.
func (s *slice) release() {
	if s.emitter != nil {
		s.emitter.Release()
		s.emitter = nil
	}
}

// stepEmitter takes the emitter one tick (step). A frame simulates what
// is pending, up to particles.EmitterMaxTicks; when the route is run
// ahead with no frames (frameAt), the steps are simulated here before
// more than that are waiting, so none is ever dropped and the emitter's
// tick is the route's after every frame.
func (s *slice) stepEmitter() {
	if s.emitter == nil {
		return
	}
	s.emitter.Step(1)
	if s.emitter.Stats().Pending >= particles.EmitterMaxTicks {
		s.emitter.Flush()
	}
}

// emitterState is what an emitter's slots hold, read back or stepped on
// the CPU: how many particles are live, the box they are in, and a hash
// of which spawn is in which slot with its birth tick and its life (whole
// numbers, which the GPU and the CPU rule agree on exactly).
type emitterState struct {
	Live   int
	Lo, Hi [3]float32
	Hash   uint64
}

func stateOf(slots []particles.EmitterParticle) emitterState {
	st := emitterState{}
	inf := float32(math.Inf(1))
	st.Lo, st.Hi = [3]float32{inf, inf, inf}, [3]float32{-inf, -inf, -inf}
	h := fnv.New64a()
	var b [12]byte
	for i := range slots {
		q := &slots[i]
		for k, v := range [3]uint32{q.Index, q.Birth, q.Life} {
			b[k*4], b[k*4+1], b[k*4+2], b[k*4+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
		}
		h.Write(b[:])
		if q.Life == 0 {
			continue
		}
		st.Live++
		for a := 0; a < 3; a++ {
			st.Lo[a], st.Hi[a] = min(st.Lo[a], q.Pos[a]), max(st.Hi[a], q.Pos[a])
		}
	}
	if st.Live == 0 {
		st.Lo, st.Hi = [3]float32{}, [3]float32{}
	}
	st.Hash = h.Sum64()
	return st
}

// emitterReport is -check's line about the emitter: the description it
// ran (the rate and the bounds, as the content has them) and its state
// now, read back from the GPU.
func (s *slice) emitterReport() (string, error) {
	e := s.emitter
	if e == nil {
		return "", fmt.Errorf("slice: no emitter to report on (the level has none, or the slice is released)")
	}
	slots, err := e.ReadState()
	if err != nil {
		return "", err
	}
	p, st, got := e.Params(), e.Stats(), stateOf(slots)
	return fmt.Sprintf("emitter %s (%s): rate %g, bounds %v to %v, seed %d; tick %d, spawned %d, replaced %d, dropped %d; state: %d live of %d slots inside %.2f to %.2f, slots %016x",
		s.level.Emitter.Name, s.level.Emitter.Source, p.Rate, p.BoundsLo, p.BoundsHi, p.Seed,
		st.Tick, st.Spawned, st.Replaced, st.Dropped, got.Live, st.Capacity, got.Lo, got.Hi, got.Hash), nil
}
