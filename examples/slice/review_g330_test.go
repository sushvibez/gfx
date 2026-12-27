//go:build linux || windows

package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/particles"
)

// Reviewer's tests for roadmap G3-30, round 1: the slice's emitter from
// cooked content that is not what its own cook writes, on a renderer that
// has had a slice, and at ticks reached with frames at any cadence.

// TestReviewG330CookerAddedLater: an output directory cooked once without
// the emitter cooker (the emitter taken as plain data, which the slice
// refuses, saying that the cook has to name the cooker) and then cooked
// again with it, nothing else changed, holds an emitter: the incremental
// cook does not reuse the entry the other cooker made.
func TestReviewG330CookerAddedLater(t *testing.T) {
	out := t.TempDir()
	if _, _, err := content.CookReport("content", out, content.Options{NoMetaWrite: true}); err != nil {
		t.Fatal(err)
	}
	m, rep, err := content.CookReport("content", out, cookOptions())
	if err != nil {
		t.Fatal(err)
	}
	e := m.Find(content.PathID("fx/sparks.emitter.json"))
	if e == nil || e.Kind != render.EmitterKind {
		t.Fatalf("after the cook that names the cooker the entry is %+v (cooked %v)", e, rep.Cooked)
	}
	if strings.Join(rep.Cooked, ",") != "fx/sparks.emitter.json" {
		t.Errorf("the second cook cooked %v, want the emitter alone", rep.Cooked)
	}
	c, err := openCooked(out)
	if err != nil {
		t.Fatal(err)
	}
	level, err := readJSON[levelDoc](c, "level.json")
	if err != nil {
		t.Fatal(err)
	}
	if p, err := c.emitterParams(level.Emitter); err != nil || p.Rate != 240 {
		t.Fatalf("the slice on that cook: %+v (%v)", p, err)
	}
	// And back: the cooker dropped again, the entry is data again.
	m, _, err = content.CookReport("content", out, content.Options{NoMetaWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	if e := m.Find(content.PathID("fx/sparks.emitter.json")); e == nil || e.Kind != "data" {
		t.Errorf("the cooker dropped again, the entry is %+v", e)
	}
}

// rvLooseEmitterCooker writes a manifest entry of kind "emitter" whose
// file is whatever the source held: a cook by another tool, or by a
// cooker of another version, that did not validate.
type rvLooseEmitterCooker struct{ render.EmitterCooker }

func (rvLooseEmitterCooker) Cook(a content.Asset) (map[string][]byte, error) {
	return map[string][]byte{render.EmitterOutput: a.Data}, nil
}

// TestReviewG330CookedFormCheckedAtLoad: the slice validates the cooked
// emitter again when it loads it. A package whose manifest says "emitter"
// over a file that is not one (a negative rate, bounds inside out, a
// later version, not JSON at all, a capacity over the limit) is refused,
// by the source's name and the reason, before an emitter is made.
func TestReviewG330CookedFormCheckedAtLoad(t *testing.T) {
	for name, c := range map[string]struct{ text, want string }{
		"a negative rate":   {`{"version":1,"rate":-5}`, "rate -5 is negative"},
		"bounds inside out": {`{"version":1,"rate":5,"boundsLo":[1,0,0],"boundsHi":[0,1,1]}`, "the bounds are inverted"},
		"a later version":   {`{"version":2,"rate":5}`, "version 2"},
		"not JSON":          {"sparks", "not a JSON object"},
		"too many slots":    {`{"version":1,"capacity":2000000}`, "capacity 2000000 is over"},
		"an unknown field":  {`{"version":1,"rate":5,"curve":[0,1]}`, `unknown field "curve"`},
	} {
		src := t.TempDir()
		copyTree(t, "content", src)
		if err := os.WriteFile(filepath.Join(src, "fx", "sparks.emitter.json"), []byte(c.text), 0o644); err != nil {
			t.Fatal(err)
		}
		out := t.TempDir()
		opts := content.Options{NoMetaWrite: true, Cookers: append([]content.Cooker{rvLooseEmitterCooker{}}, content.DefaultCookers()...)}
		if _, err := content.Cook(src, out, opts); err != nil {
			t.Fatal(err)
		}
		ck, err := openCooked(out)
		if err != nil {
			t.Fatal(err)
		}
		level, err := readJSON[levelDoc](ck, "level.json")
		if err != nil {
			t.Fatal(err)
		}
		p, err := ck.emitterParams(level.Emitter)
		if err == nil || !strings.Contains(err.Error(), "fx/sparks.emitter.json") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: the slice took it as %+v (%v), want a refusal that says %q", name, p, err, c.want)
		}
		if p != (particles.EmitterParams{}) {
			t.Errorf("%s: refused, with a description: %+v", name, p)
		}
	}
}

// TestReviewG330HandEditedCook: a cooked emitter changed by hand in the
// output directory (a good emitter file, other values) under the manifest
// the cook wrote. What does the slice run?
func TestReviewG330HandEditedCook(t *testing.T) {
	out := t.TempDir()
	m, err := content.Cook("content", out, cookOptions())
	if err != nil {
		t.Fatal(err)
	}
	e := m.Find(content.PathID("fx/sparks.emitter.json"))
	path := filepath.Join(out, filepath.FromSlash(e.Outputs[0].Path))
	good, _ := os.ReadFile(path)
	edited := strings.Replace(string(good), `"rate":240`, `"rate":999`, 1)
	if edited == string(good) {
		t.Fatalf("the cooked file has no rate of 240: %s", good)
	}
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := openCooked(out)
	if err != nil {
		t.Logf("the pack does not open: %v", err)
		return
	}
	level, err := readJSON[levelDoc](c, "level.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.emitterParams(level.Emitter)
	t.Logf("a cooked emitter edited by hand (rate 999 under the cook's manifest): the slice reads rate %v, err %v", p.Rate, err)
	if err == nil {
		t.Errorf("the slice runs a cooked emitter that is not the one its manifest lists (rate %v): the output's hash is not checked when a cook's directory is read", p.Rate)
	}
}

// TestReviewG330TwoSlicesOneRenderer: sliceEmitters, the package's map of
// each renderer's emitter. A second slice on a renderer gets an emitter
// of its own that runs; the first slice's is released by it (the first
// slice then has none, and its report says so); a slice on a new renderer
// after the first renderer was released works; and the map keeps an entry
// for every renderer there has been.
//
// Changed in the fix round (the implementer, not the reviewer): this
// test's own finding, m7, asked for the map to go and the slice to own
// its emitter, and the test read the map, so it could not stand as
// written. Three lines changed; every other assertion is the reviewer's:
//
//   - `before := len(sliceEmitters)` is gone, and the last line,
//     `t.Logf("sliceEmitters held %d renderers before the test and holds
//     %d after it: both released ones are still keys", before,
//     len(sliceEmitters))`, with it: there is no map to count.
//   - `s1.release()` stands before the second newSlice. The first slice's
//     emitter is now released by the first slice, not by the making of a
//     second one, so the two assertions that follow ("the first slice's
//     emitter is still the renderer's after a second slice", "the first
//     slice reports on an emitter it no longer has") hold of a slice that
//     was released, which is what a caller has to do before it starts
//     another on the same renderer (shadows_test.go does).
//
// What two slices alive on one renderer do (each keeps its emitter and
// both are drawn) is in the implementer's TestSliceOwnsItsEmitter.
func TestReviewG330TwoSlicesOneRenderer(t *testing.T) {
	long(t) // three slices on two devices: 6 s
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
	s1.release()
	s2, err := newSlice(c, o.r3)
	if err != nil {
		t.Fatal(err)
	}
	if s2.emitter == nil || s2.emitter == e1 || s2.emitter.Stats().Capacity != 2048 {
		t.Fatalf("the second slice's emitter: %+v", s2.emitter)
	}
	if st := e1.Stats(); st.Capacity != 0 || st.GPU {
		t.Errorf("the first slice's emitter is still the renderer's after a second slice: %+v", st)
	}
	if _, err := s1.emitterReport(); err == nil {
		t.Error("the first slice reports on an emitter it no longer has")
	} else {
		t.Logf("the first slice after the second was made: %v", err)
	}
	if _, err := frameAt(o, s2, 40); err != nil {
		t.Fatal(err)
	}
	slots, err := s2.emitter.ReadState()
	if err != nil {
		t.Fatal(err)
	}
	oracle := particles.NewEmitter(s2.emitter.Params())
	for i := 0; i < 40; i++ {
		oracle.Step()
	}
	if got, want := stateOf(slots), stateOf(oracle.Parts); got.Hash != want.Hash || got.Live != want.Live || s2.emitter.Stats().Tick != 40 {
		t.Errorf("the second slice's emitter at tick 40: %d live (%016x), the CPU rule %d (%016x)", got.Live, got.Hash, want.Live, want.Hash)
	}
	// The renderer goes first; then another slice on another.
	o.r3.Release()
	if st := s2.emitter.Stats(); st.Capacity != 0 {
		t.Errorf("the renderer released, the slice's emitter is %+v", st)
	}
	o2, s3, err := startWith(c, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := frameAt(o2, s3, 10); err != nil {
		t.Fatal(err)
	}
	if st := s3.emitter.Stats(); st.Tick != 10 || st.Capacity != 2048 {
		t.Errorf("a slice on a new renderer: %+v", st)
	}
	o2.r3.Release()
}

// TestReviewG330EmitterTickIsTheRoutes: at route tick 300 the emitter is
// at tick 300 with nothing dropped and the CPU rule's slots, whether
// every tick was drawn, every third, every twentieth, or none.
func TestReviewG330EmitterTickIsTheRoutes(t *testing.T) {
	long(t) // four walks, a device each: 11 s
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	const last = 300
	var want emitterState
	for _, every := range []int{0, 1, 3, 20} {
		o, s, err := startWith(c, 0)
		if err != nil {
			t.Fatal(err)
		}
		if every > 0 {
			for s.tick < last {
				s.step()
				if s.tick%every == 0 {
					if err := o.frame(s); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		if _, err := frameAt(o, s, last); err != nil {
			t.Fatal(err)
		}
		st := s.emitter.Stats()
		slots, err := s.emitter.ReadState()
		if err != nil {
			t.Fatal(err)
		}
		got := stateOf(slots)
		if want.Hash == 0 {
			oracle := particles.NewEmitter(s.emitter.Params())
			for i := 0; i < last; i++ {
				oracle.Step()
			}
			want = stateOf(oracle.Parts)
		}
		if st.Tick != last || st.Dropped != 0 || st.Pending != 0 || got.Hash != want.Hash || got.Live != want.Live {
			t.Errorf("a frame every %d ticks: tick %d, dropped %d, pending %d, %d live (%016x); the CPU rule: %d live (%016x)",
				every, st.Tick, st.Dropped, st.Pending, got.Live, got.Hash, want.Live, want.Hash)
		}
		o.r3.Release()
	}
}

// TestReviewG330FirstEmitterFrame: the route's first frames by CPU time,
// with the emitter hidden and then shown. The renderer builds the
// particle pass and the emitter's draw pipelines (a shader module and two
// render pipelines) the first time an emitter is drawn, inside that frame;
// PipelineCounts, the figure -check prints as "on the render path", counts
// material pipelines and does not see them. The slice's first frame is
// that frame (the emitter is in the view from route tick 1), so the first
// frame of a slice that warmed its pipelines waits for them all the same.
// The bound is loose on purpose (a shared GPU): the frame that first draws
// the emitter may take ten times the first frame without it, and 50 ms.
//
// Changed after the merge (2026-12-25, not by the reviewer): a third
// condition was added to the two the reviewer wrote, `shown >
// 50*time.Millisecond && shown > 10*hidden`, which stand as they were. On
// CI's software GPU they failed main and board/magaj at 2a97ee7 with
// nothing built in the frame (runs 51723741576 and 51723734098, after the
// same commit had passed on its own branch): there every frame of the
// slice takes 50 to 150 ms and the first one alone returns in 0.6 ms, so
// the first frame that draws the emitter, at 66 and 74 ms, was an
// ordinary frame (the twenty before it: p50 49 and 61 ms, worst 140 and
// 154) and still over both bounds. A frame that waits for pipelines
// stands out from the frames round it as well: on the laptop, before the
// fix, about 400 ms among frames of 2 to 5. So it must also take three
// times the slowest of the forty frames round it. That no frame builds
// an emitter's pipeline is held without a clock by the events in
// render's TestReviewG330R2 tests and TestEmitter3DWarm.
func TestReviewG330FirstEmitterFrame(t *testing.T) {
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	o, s, err := startWith(c, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer o.r3.Release()
	frame := func() time.Duration {
		t.Helper()
		s.step()
		start := time.Now()
		if err := o.frame(s); err != nil {
			t.Fatal(err)
		}
		return time.Since(start)
	}
	s.emitter.Hidden = true
	hidden := frame() // the slice's first frame, without the emitter
	var quiet []time.Duration
	for i := 0; i < 20; i++ {
		quiet = append(quiet, frame())
	}
	s.emitter.Hidden = false
	shown := frame() // the first frame that draws the emitter
	if st := s.emitter.Stats(); st.Culled {
		t.Skip("the emitter is not in the view at the route's start")
	}
	var after []time.Duration
	for i := 0; i < 20; i++ {
		after = append(after, frame())
	}
	sort.Slice(quiet, func(i, j int) bool { return quiet[i] < quiet[j] })
	sort.Slice(after, func(i, j int) bool { return after[i] < after[j] })
	warm, onPath := o.r3.PipelineCounts()
	r := func(d time.Duration) time.Duration { return d.Round(10 * time.Microsecond) }
	t.Logf("first frame, emitter hidden: %v (the next 20: p50 %v, worst %v); the first frame that draws the emitter: %v (the next 20: p50 %v, worst %v); PipelineCounts: %d warmed, %d on the render path",
		r(hidden), r(quiet[10]), r(quiet[19]), r(shown), r(after[10]), r(after[19]), warm, onPath)
	if around := max(quiet[19], after[19]); shown > 50*time.Millisecond && shown > 10*hidden && shown > 3*around {
		t.Errorf("the first frame that draws the slice's emitter takes %v of CPU time; the slice's first frame without it takes %v, and PipelineCounts says %d pipelines were built on the render path", r(shown), r(hidden), onPath)
	}
}

// ---- Round 2 (the fix round, 0b5968c..4078b0d) ----

// TestReviewG330R2CookedSizeAndNull: the two refusals the fix round gave
// the decoder (a null inside a vector, more than 64 KiB of text) hold of
// the cooked form when the slice loads it, by the source's name, and of
// a source when the slice's own cook cooks it, by the file's name.
func TestReviewG330R2CookedSizeAndNull(t *testing.T) {
	for name, c := range map[string]struct{ text, want string }{
		"a null in the bounds": {`{"version":1,"rate":5,"boundsLo":[null,0,0],"boundsHi":[1,1,1]}`, "boundsLo: null where number 1 of 3"},
		"over the size":        {`{"version":1,"rate":` + strings.Repeat(" ", 70000) + `5}`, "bytes of text"},
	} {
		src := t.TempDir()
		copyTree(t, "content", src)
		if err := os.WriteFile(filepath.Join(src, "fx", "sparks.emitter.json"), []byte(c.text), 0o644); err != nil {
			t.Fatal(err)
		}
		// The slice's cook refuses the source.
		if _, err := content.Cook(src, t.TempDir(), cookOptions()); err == nil || !strings.Contains(err.Error(), "fx/sparks.emitter.json") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: the slice's cook: %v, want the file's name and %q", name, err, c.want)
		}
		// A cook that did not look: the slice refuses the cooked form.
		out := t.TempDir()
		opts := content.Options{NoMetaWrite: true, Cookers: append([]content.Cooker{rvLooseEmitterCooker{}}, content.DefaultCookers()...)}
		if _, err := content.Cook(src, out, opts); err != nil {
			t.Fatal(err)
		}
		ck, err := openCooked(out)
		if err != nil {
			t.Fatal(err)
		}
		level, err := readJSON[levelDoc](ck, "level.json")
		if err != nil {
			t.Fatal(err)
		}
		p, err := ck.emitterParams(level.Emitter)
		if err == nil || !strings.Contains(err.Error(), "fx/sparks.emitter.json") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: the slice took the cooked form as %+v (%v), want a refusal that says %q", name, p, err, c.want)
		}
	}
}

// TestReviewG330R2WhatAReleaseGivesBack: the slice owns its emitter and
// release gives it back. Counted by the device's bytes: what a slice
// takes of the device when it is made on a renderer that has had one,
// what its release returns, and so what a released slice leaves with the
// renderer (its models and textures, which "go with the renderer"). The
// emitter must be all of what release returns and nothing of what is
// left; the rest is logged for the note. And two slices alive on one
// renderer: both emitters are the renderer's, and the first's stands
// still in the second's frames (it is stepped by its own slice only).
func TestReviewG330R2WhatAReleaseGivesBack(t *testing.T) {
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	o, s1, err := startWith(c, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer o.r3.Release()
	if _, err := frameAt(o, s1, 20); err != nil {
		t.Fatal(err)
	}
	one := o.dev.AllocatedBytes()
	s2, err := newSlice(c, o.r3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := frameAt(o, s2, 20); err != nil {
		t.Fatal(err)
	}
	two := o.dev.AllocatedBytes()
	if st1, st2 := s1.emitter.Stats(), s2.emitter.Stats(); st1.Tick != 20 || st2.Tick != 20 || st1.Capacity != 2048 || st2.Capacity != 2048 {
		t.Errorf("two slices alive: the first's emitter %+v, the second's %+v", st1, st2)
	}
	if _, err := frameAt(o, s2, 40); err != nil {
		t.Fatal(err)
	}
	if st1, st2 := s1.emitter.Stats(), s2.emitter.Stats(); st1.Tick != 20 || st2.Tick != 40 {
		t.Errorf("the second slice walked on: the first's emitter is at tick %d (want 20, it is not the second's to step), the second's at %d", st1.Tick, st2.Tick)
	}
	two = max(two, o.dev.AllocatedBytes())
	s2.release()
	afterTwo := o.dev.AllocatedBytes()
	s1.release()
	none := o.dev.AllocatedBytes()
	const slots = 2048 * 48
	t.Logf("device bytes: one slice %d; a second slice on the same renderer +%d; its release gives back %d (the emitter's slots are %d); the first's release %d; two released slices leave %d with the renderer of the %d the two held",
		one, two-one, two-afterTwo, slots, afterTwo-none, none, two)
	for name, back := range map[string]int64{"the second": two - afterTwo, "the first": afterTwo - none} {
		if back < slots || back > slots+4096 {
			t.Errorf("%s slice's release gave back %d bytes, want its emitter's (%d and two small blocks)", name, back, slots)
		}
	}
}
