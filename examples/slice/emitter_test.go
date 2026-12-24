//go:build linux || windows

package main

import (
	"bytes"
	"image"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/particles"
)

// TestSliceEmitter (roadmap G3-30): the slice runs the emitter its
// content holds. The source is in the one form an editor's save writes
// (so a save changes only the lines edited); cooked, it is an emitter in
// the manifest; the slice's emitter has the source's description; at
// route tick 150, reached with no frame on the way, it is at its own tick
// 150 with no step dropped, and its buffer holds what the CPU rule gives
// for that description and seed (which spawn is in which slot exactly,
// the particles' box to a centimetre); the frame shows it, inside its
// bounds' outline and nowhere else; and over the whole route its
// particles stay inside the bounds the file gives.
func TestSliceEmitter(t *testing.T) {
	needGPU(t)
	const source = "fx/sparks.emitter.json"
	src, err := os.ReadFile("content/" + source)
	if err != nil {
		t.Fatal(err)
	}
	want, err := render.DecodeEmitter(src)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := render.EncodeEmitter(want); err != nil || !bytes.Equal(text, src) {
		t.Fatalf("content/%s is not in the form a save writes (%v):\n%s", source, err, text)
	}
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := c.pack.Entry(c.idOf(source)); !ok || e.Kind != render.EmitterKind || e.ID != content.PathID(source) {
		t.Fatalf("the cooked emitter's entry: %+v", e)
	}
	o, s, err := startWith(c, 0)
	if err != nil {
		t.Fatal(err)
	}
	if s.emitter == nil || s.level.Emitter == nil || s.level.Emitter.Source != source {
		t.Fatalf("the slice has no emitter of %s: %+v", source, s.level.Emitter)
	}
	if got := s.emitter.Params(); got != want {
		t.Fatalf("the slice's emitter has %+v, want the content's %+v", got, want)
	}

	const tick = 150
	pix, err := frameAt(o, s, tick)
	if err != nil {
		t.Fatal(err)
	}
	shown := append([]byte(nil), pix...)
	st := s.emitter.Stats()
	if st.Tick != tick || st.Pending != 0 || st.Dropped != 0 || st.Culled || st.Spawned != want.SpawnTotal(tick) {
		t.Fatalf("at route tick %d the emitter's stats are %+v", tick, st)
	}
	slots, err := s.emitter.ReadState()
	if err != nil {
		t.Fatal(err)
	}
	got := stateOf(slots)
	oracle := particles.NewEmitter(want)
	for i := 0; i < tick; i++ {
		oracle.Step()
	}
	exp := stateOf(oracle.Parts)
	if got.Hash != exp.Hash || got.Live != exp.Live || got.Live != s.emitter.Live() {
		t.Fatalf("the buffer holds %d live particles (slots %016x), the CPU rule %d (%016x)", got.Live, got.Hash, exp.Live, exp.Hash)
	}
	for a := 0; a < 3; a++ {
		if math.Abs(float64(got.Lo[a]-exp.Lo[a])) > 0.01 || math.Abs(float64(got.Hi[a]-exp.Hi[a])) > 0.01 {
			t.Fatalf("the particles' box is %v to %v, the CPU rule's %v to %v", got.Lo, got.Hi, exp.Lo, exp.Hi)
		}
	}

	// The picture: what the emitter adds, against its bounds' outline.
	s.emitter.Hidden = true
	if err := o.frame(s); err != nil {
		t.Fatal(err)
	}
	hidden, err := o.dev.ReadTexture(o.q, o.target, shotW, shotH)
	if err != nil {
		t.Fatal(err)
	}
	s.emitter.Hidden = false
	vp, _ := s.camera(shotW, shotH)
	box := image.Rectangle{}
	for corner := 0; corner < 8; corner++ {
		p := s.level.Emitter.Pos
		for a := 0; a < 3; a++ {
			if corner>>a&1 == 0 {
				p[a] += want.BoundsLo[a]
			} else {
				p[a] += want.BoundsHi[a]
			}
		}
		cl := vp.MulVec4(core.Vec4{X: p[0], Y: p[1], Z: p[2], W: 1})
		x, y := int((cl.X/cl.W+1)/2*shotW), int((1-cl.Y/cl.W)/2*shotH)
		r := image.Rect(x, y, x+1, y+1)
		if corner == 0 {
			box = r
		}
		box = box.Union(r)
	}
	lit, outside := 0, 0
	for y := 0; y < shotH; y++ {
		for x := 0; x < shotW; x++ {
			i := (y*shotW + x) * 4
			if int(shown[i])-int(hidden[i]) > 8 || int(shown[i+1])-int(hidden[i+1]) > 8 || int(shown[i+2])-int(hidden[i+2]) > 8 {
				lit++
				if !image.Pt(x, y).In(box.Inset(-3)) {
					outside++
				}
			}
		}
	}
	if lit < 100 || outside != 0 {
		t.Fatalf("the emitter lights %d pixels of the frame, %d of them outside its bounds' outline %v", lit, outside, box)
	}

	// The bounds hold the emitter for the whole route.
	run := particles.NewEmitter(want)
	for i := 0; i < s.route.length(); i++ {
		run.Step()
		for k := range run.Parts {
			q := &run.Parts[k]
			if q.Life == 0 {
				continue
			}
			for a := 0; a < 3; a++ {
				if q.Pos[a] < want.BoundsLo[a] || q.Pos[a] > want.BoundsHi[a] {
					t.Fatalf("tick %d: a particle at %v is outside the bounds %v to %v", run.Tick, q.Pos, want.BoundsLo, want.BoundsHi)
				}
			}
		}
	}
	t.Logf("tick %d: %d live particles of %d spawned, inside %.2f to %.2f (bounds %v to %v); %d pixels lit, the outline %v",
		tick, got.Live, st.Spawned, got.Lo, got.Hi, want.BoundsLo, want.BoundsHi, lit, box)

	// -check's line says what ran.
	line, err := s.emitterReport()
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"emitter sparks (fx/sparks.emitter.json): rate 240, bounds [-2 0 -2] to [2 1.6 2], seed 16; tick 150, spawned 600, replaced 0, dropped 0;", " live of 2048 slots inside "} {
		if !strings.Contains(line, part) {
			t.Errorf("the report %q lacks %q", line, part)
		}
	}
}

// A cook that does not name the emitter cooker takes the emitter as plain
// data; the slice refuses that content, saying what the cook lacked, and
// content with no emitter file at all, by the file's name.
func TestSliceEmitterNeedsItsCooker(t *testing.T) {
	out := t.TempDir()
	if _, err := content.Cook("content", out, content.Options{NoMetaWrite: true}); err != nil {
		t.Fatal(err)
	}
	c, err := openCooked(out)
	if err != nil {
		t.Fatal(err)
	}
	level, err := readJSON[levelDoc](c, "level.json")
	if err != nil || level.Emitter == nil {
		t.Fatalf("the level's emitter: %+v (%v)", level, err)
	}
	if _, err := c.emitterParams(level.Emitter); err == nil || !strings.Contains(err.Error(), `cooked as "data"`) || !strings.Contains(err.Error(), "render.EmitterCooker") {
		t.Fatalf("an emitter cooked as data was taken: %v", err)
	}
	if _, err := c.emitterParams(&emitterDoc{Source: "fx/none.emitter.json"}); err == nil || !strings.Contains(err.Error(), "fx/none.emitter.json is not in the content") {
		t.Fatalf("an emitter the content lacks: %v", err)
	}
	c, err = cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	if p, err := c.emitterParams(level.Emitter); err != nil || p.Rate != 240 {
		t.Fatalf("the emitter from a cook that names its cooker: %+v (%v)", p, err)
	}
}

// TestSliceOwnsItsEmitter: the level's emitter is the slice's, made with
// it and released with it (release), and nothing else keeps it: no
// package-level record of renderers (roadmap G3-30, review round 1). Two
// slices alive on one renderer each have their emitter; releasing the
// first gives its buffers back to the device and leaves the second's
// running; a released slice steps without an emitter and has none to
// report; release twice, and release after the renderer is gone, do
// nothing.
func TestSliceOwnsItsEmitter(t *testing.T) {
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	o, s1, err := startWith(c, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := frameAt(o, s1, 20); err != nil {
		t.Fatal(err)
	}
	e1 := s1.emitter
	s2, err := newSlice(c, o.r3)
	if err != nil {
		t.Fatal(err)
	}
	e2 := s2.emitter
	if e1 == nil || e2 == nil || e1 == e2 || e1.Stats().Capacity != 2048 || e1.Stats().Tick != 20 || e2.Stats().Capacity != 2048 {
		t.Fatalf("two slices on one renderer: the first's emitter %+v, the second's %+v", e1.Stats(), e2.Stats())
	}
	const slots = 2048 * 48
	held := o.dev.AllocatedBytes()
	s1.release()
	if back := held - o.dev.AllocatedBytes(); back < slots || back > slots+4096 {
		t.Errorf("releasing a slice gave the device %d bytes back; its emitter's slots are %d", back, slots)
	}
	if st := e1.Stats(); s1.emitter != nil || st.Capacity != 0 || st.GPU {
		t.Errorf("a released slice's emitter: %+v (the slice still has one: %v)", st, s1.emitter != nil)
	}
	s1.step() // nothing to step, and nothing to trip on
	if _, err := s1.emitterReport(); err == nil || !strings.Contains(err.Error(), "released") {
		t.Errorf("a released slice's report: %v", err)
	}
	s1.release()
	if _, err := frameAt(o, s2, 30); err != nil {
		t.Fatal(err)
	}
	if st := e2.Stats(); st.Tick != 30 || st.Capacity != 2048 || s2.emitter != e2 {
		t.Errorf("the second slice's emitter after the first was released: %+v", st)
	}
	if line, err := s2.emitterReport(); err != nil || !strings.Contains(line, "tick 30,") {
		t.Errorf("the second slice's report: %q (%v)", line, err)
	}
	o.r3.Release()
	s2.release()
	if s2.emitter != nil || e2.Stats().Capacity != 0 {
		t.Errorf("a slice released after its renderer: %+v", e2.Stats())
	}
}
