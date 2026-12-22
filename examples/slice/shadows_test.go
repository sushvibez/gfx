//go:build linux || windows

package main

import (
	"bytes"
	"testing"

	"github.com/sushvibez/gfx/render"
)

// TestSliceShadowBudget (roadmap G3-13): the route's first 300 ticks (the
// room, the doorway, the yard: both cells stream in and one out) with the
// four lamps, without a limit on the shadow maps redrawn a frame and with
// limits of 1 and 2. The checkpoints pass either way. Without a limit the walker's
// passes (the sun's and its own lamp's) are redrawn as it moves and the
// other lamps' maps are reused; with one no frame redraws more than the
// limit (forced passes aside), no pass waits longer than the bound the
// stats give, and once the walker is held still the picture is the
// unlimited one's.
func TestSliceShadowBudget(t *testing.T) {
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	run := func(limit int) (*shadowTally, []byte) {
		sliceLamps, shadowBudget = true, limit
		defer func() { sliceLamps, shadowBudget = false, 0 }()
		o, s, err := startWith(c, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.lamps) != render.MaxSpotShadows {
			t.Fatalf("%d lamps, want %d", len(s.lamps), render.MaxSpotShadows)
		}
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
		for _, cp := range s.route.Checkpoints {
			if cp.Tick > 300 {
				break
			}
			for s.tick < cp.Tick {
				s.step()
				frame()
			}
			if err := s.checkpoint(cp); err != nil {
				t.Errorf("limit %d: %v", limit, err)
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
	free, want := run(0)
	t.Log(free)
	if free.passes != 1+render.MaxSpotShadows || free.deferred != 0 || free.forced != 0 {
		t.Errorf("no limit: %v", free)
	}
	// The walker is in the sun's map and in its own lamp's (slot 0): those
	// are drawn as it moves. The other lamps' are drawn when a prop under
	// them streams in or out, a handful of times over the route.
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
		if limit == 1 && got.draws*10 > free.draws*6 {
			t.Errorf("limit 1 recorded %d depth draws, the unlimited route %d: the walker's two passes should take turns", got.draws, free.draws)
		}
		if !bytes.Equal(pix, want) {
			n := 0
			for i := range pix {
				if pix[i] != want[i] {
					n++
				}
			}
			t.Errorf("limit %d: caught up, the last frame differs from the unlimited one in %d bytes", limit, n)
		}
	}
}
