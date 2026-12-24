//go:build linux || windows

package main

import (
	"bytes"
	"testing"

	"github.com/sushvibez/gfx/render"
)

// shadowStart opens the slice with the four lamps under a limit on the
// shadow maps redrawn a frame (0: none), as the command's -lamps and
// -shadow-budget do: on a device of its own, or with o given on that one's
// renderer, a second walk of the route after the first, whose slice the
// caller has released.
func shadowStart(t *testing.T, c *cooked, limit int, o *offscreen) (*offscreen, *slice) {
	t.Helper()
	sliceLamps, shadowBudget = true, limit
	defer func() { sliceLamps, shadowBudget = false, 0 }()
	var s *slice
	var err error
	if o == nil {
		o, s, err = startWith(c, 0)
	} else {
		o.r3.SetShadowBudget(limit)
		o.r3.InvalidateShadows() // the maps are the other walk's
		o.shadows = shadowTally{}
		s, err = newSlice(c, o.r3)
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(s.lamps) != render.MaxSpotShadows {
		t.Fatalf("%d lamps, want %d", len(s.lamps), render.MaxSpotShadows)
	}
	if got := o.r3.ShadowBudget(); got != limit {
		t.Fatalf("the renderer's limit is %d, want %d", got, limit)
	}
	return o, s
}

// shadowRun walks the route to tick last. Every frame's stats are held to
// the limit and to the bound they give, and every checkpoint on the way is
// checked. Then the walker is held still and the maps catch up within the
// bound, after which nothing is drawn. It returns the route's tally and
// the picture once caught up.
func shadowRun(t *testing.T, o *offscreen, s *slice, last int) (*shadowTally, []byte) {
	t.Helper()
	limit := o.r3.ShadowBudget()
	frame := func() render.ShadowStats {
		if err := o.frame(s); err != nil {
			t.Fatal(err)
		}
		st := o.r3.ShadowStats()
		if st.Limit != limit || limit > 0 && st.Redrawn-st.Forced > limit || st.OldestDeferred > st.MaxWait {
			t.Fatalf("limit %d, tick %d: %v", limit, s.tick, st)
		}
		return st
	}
	for s.tick < last {
		s.step()
		frame()
		for _, cp := range s.route.Checkpoints {
			if cp.Tick == s.tick {
				if err := s.checkpoint(cp); err != nil {
					t.Errorf("limit %d: %v", limit, err)
				}
			}
		}
	}
	tally := o.shadows
	// The route is over and nothing moves: the maps catch up within
	// the bound, and then nothing is drawn.
	s.stream.settle()
	wait := frame().MaxWait
	for i := 0; i < wait; i++ {
		frame()
	}
	if st := frame(); st.Redrawn != 0 || st.Deferred != 0 || st.Reused != st.Passes {
		t.Errorf("limit %d: %d frames after the walker stopped: %v", limit, wait+2, st)
	}
	pix, err := o.dev.ReadTexture(o.q, o.target, shotW, shotH)
	if err != nil {
		t.Fatal(err)
	}
	return &tally, pix
}

// sameShot reports a caught-up picture that is not the unlimited one's.
func sameShot(t *testing.T, limit int, pix, want []byte) {
	t.Helper()
	if bytes.Equal(pix, want) {
		return
	}
	n := 0
	for i := range pix {
		if pix[i] != want[i] {
			n++
		}
	}
	t.Errorf("limit %d: caught up, the last frame differs from the unlimited one in %d bytes", limit, n)
}

// TestSliceShadowBudgetStart is what the regression bucket keeps of
// TestSliceShadowBudget, which is long: the route's first 60 ticks (the
// walker walking east in the room, past the checkpoint at tick 30) with
// the four lamps, with a limit of 1 and without a limit. It holds that the
// slice's limit reaches the renderer, that no frame draws more than the
// limit (forced passes aside) or puts a pass off longer than the bound,
// that the walker's two passes take turns under the limit, and that the
// picture once the walker stands is the unlimited one's. The two walks
// share a device (opening one is most of what a walk costs), the unlimited
// one second on the same renderer; the stretch ends before the doorway's
// checkpoint, and there is no limit of 2: the long test has a device for
// each walk, the route to the yard with both cells streaming in and one
// out, and both limits (docs/headless-and-ci.md).
func TestSliceShadowBudgetStart(t *testing.T) {
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	const last = 60
	o, s := shadowStart(t, c, 1, nil)
	got, pix := shadowRun(t, o, s, last)
	t.Log(got)
	// The first walk is done: its slice gives back what the renderer would
	// go on drawing for it (the level's emitter), and the second walk has
	// the renderer to itself.
	s.release()
	_, s = shadowStart(t, c, 0, o)
	free, want := shadowRun(t, o, s, last)
	t.Log(free)
	if free.frames != last || free.passes != 1+render.MaxSpotShadows || free.deferred != 0 || free.forced != 0 {
		t.Errorf("no limit: %v", free)
	}
	// The walker moves in every tick, so the two passes that hold it (the
	// sun's, its own lamp's in slot 0) are drawn in every frame without a
	// limit (60 and 60 of 60 here); nine tenths is asked, as in the long
	// test, which leaves room for a tick whose pose comes out as the one
	// before.
	if n := free.frames; free.by[render.ShadowPassSun] < n*9/10 || free.by[render.ShadowPassSpot] < n*9/10 {
		t.Errorf("no limit: the walker's passes were drawn in %d (sun) and %d (its lamp) of %d frames", free.by[render.ShadowPassSun], free.by[render.ShadowPassSpot], n)
	}
	if got.limit != 1 || got.overLimit != 0 || got.oldest > got.maxWait || got.maxWait != got.passes-1 {
		t.Errorf("limit 1: %v", got)
	}
	// One pass a frame beside the first frame's five forced ones: the two
	// dirty passes take turns, so each is drawn in about half the frames (a
	// third is the least that is "turns" and not one pass starving) and
	// the other is put off in each.
	if got.redrawn-got.forced > got.frames || got.deferred < got.frames/2 {
		t.Errorf("limit 1: %d passes redrawn (%d forced) and %d deferred in %d frames", got.redrawn, got.forced, got.deferred, got.frames)
	}
	if n := got.frames; got.by[render.ShadowPassSun] < n/3 || got.by[render.ShadowPassSpot] < n/3 {
		t.Errorf("limit 1: the walker's passes were drawn in %d (sun) and %d (its lamp) of %d frames, want turns", got.by[render.ShadowPassSun], got.by[render.ShadowPassSpot], n)
	}
	// Taking turns halves the depth draws (the sun's pass holds most of
	// them, and it is drawn every other frame): six tenths of the unlimited
	// route's is asked, as in the long test.
	if got.draws*10 > free.draws*6 {
		t.Errorf("limit 1 recorded %d depth draws, the unlimited stretch %d: the walker's two passes should take turns", got.draws, free.draws)
	}
	sameShot(t, 1, pix, want)
}

// TestSliceShadowBudget (roadmap G3-13): the route's first 300 ticks (the
// room, the doorway, the yard: both cells stream in and one out) with the
// four lamps, without a limit on the shadow maps redrawn a frame and with
// limits of 1 and 2. The checkpoints pass either way. Without a limit the walker's
// passes (the sun's and its own lamp's) are redrawn as it moves and the
// other lamps' maps are reused; with one no frame redraws more than the
// limit (forced passes aside), no pass waits longer than the bound the
// stats give, and once the walker is held still the picture is the
// unlimited one's.
//
// Long: 7.8, 7.9 and 8.2 s in three runs of the package with the mark
// taken off (2026-12-24, an editor at 12 to 13 % of the GPU), 11.1 to
// 11.5 s in the first round's review under more load. It walks 300 ticks
// three times, each walk on a device of its own, and opening a device and
// the slice on it is most of a walk. TestSliceShadowBudgetStart is the
// regression bucket's part of it.
func TestSliceShadowBudget(t *testing.T) {
	long(t)
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	run := func(limit int) (*shadowTally, []byte) {
		o, s := shadowStart(t, c, limit, nil)
		return shadowRun(t, o, s, 300)
	}
	free, want := run(0)
	t.Log(free)
	if free.passes != 1+render.MaxSpotShadows || free.deferred != 0 || free.forced != 0 {
		t.Errorf("no limit: %v", free)
	}
	// The walker is in the sun's map and in its own lamp's (slot 0): those
	// are drawn as it moves. The other lamps' are drawn when a prop under
	// them streams in or out, a handful of times over the route. Measured:
	// 300 and 300 of 300 frames for the walker's two (nine tenths leaves
	// room for ticks whose pose repeats), and 3, 2 and 2 for the others; 20
	// is far above a prop or two coming and going and far below a map
	// redrawn as a matter of course (one frame in fifteen).
	if n := free.frames; free.by[render.ShadowPassSun] < n*9/10 || free.by[render.ShadowPassSpot] < n*9/10 {
		t.Errorf("no limit: the walker's passes were drawn in %d (sun) and %d (its lamp) of %d frames", free.by[render.ShadowPassSun], free.by[render.ShadowPassSpot], n)
	}
	for slot := 1; slot < render.MaxSpotShadows; slot++ {
		if n := free.by[render.ShadowPassSpot+slot]; n == 0 || n > 20 {
			t.Errorf("no limit: lamp %d's map was drawn %d times over the route, want a handful", slot, n)
		}
	}
	if free.reused < free.frames*2 {
		t.Errorf("no limit: %d passes reused over %d frames", free.reused, free.frames)
	}
	for _, limit := range []int{1, 2} {
		got, pix := run(limit)
		t.Log(got)
		if got.overLimit != 0 || got.oldest > got.maxWait || got.maxWait != (got.passes+limit-1)/limit-1 {
			t.Errorf("limit %d: %v", limit, got)
		}
		if got.deferred == 0 || got.redrawn-got.forced > limit*got.frames {
			t.Errorf("limit %d: %d passes deferred, %d redrawn (%d forced) in %d frames", limit, got.deferred, got.redrawn, got.forced, got.frames)
		}
		// Measured: 2,284 depth draws against 4,591 (a half: the walker's
		// two passes take turns). Six tenths allows the forced first frame
		// and the props' redraws.
		if limit == 1 && got.draws*10 > free.draws*6 {
			t.Errorf("limit 1 recorded %d depth draws, the unlimited route %d: the walker's two passes should take turns", got.draws, free.draws)
		}
		sameShot(t, limit, pix, want)
	}
}
