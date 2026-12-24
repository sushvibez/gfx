//go:build !js

package render

// Reviewer's tests for board ticket #339 (round 1): what the three short
// tests that were added beside long ones can see, measured with the
// package's own test switches and no change to the code under test.

import (
	"os"
	"testing"
	"time"

	"github.com/sushvibez/gfx/gpu"
)

// reviewB339Warm is TestPostWarmDefaultLook's body for any look of
// postWarmLooks: a device of its own, Warm and WarmTraced, three frames.
func reviewB339Warm(t *testing.T, li int) (warmed, made pipeCount, took time.Duration) {
	t.Helper()
	look := postWarmLooks[li]
	t0 := time.Now()
	g := freshPostRig(t, 192, 120)
	errs := gpu.ErrorCount()
	post, err := NewPost(g.dev, g.q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	look.tune(post, g)
	c0 := pipeCounts()
	if err := post.Warm(post.Settings, post.Atmosphere); err != nil {
		t.Fatal(err)
	}
	if err := post.WarmTraced(g.fs); err != nil {
		t.Fatal(err)
	}
	warmed = pipeCounts().since(c0)
	post.Resize(192, 120)
	c0 = pipeCounts()
	for f := 0; f < 3; f++ {
		look.tune(post, g)
		g.r3.SetCloudShadow(post.CloudShadow())
		g.frame(t, post)
		g.read(t)
	}
	made = pipeCounts().since(c0)
	if err := post.Err(); err != nil {
		t.Error(err)
	}
	if n := gpu.ErrorCount(); n != errs {
		t.Errorf("%s: %d GPU errors", look.name, n-errs)
	}
	g.detach()
	post.Release()
	g.release()
	g.dev.Release()
	return warmed, made, time.Since(t0)
}

// TestPostWarmDefaultLook warms the default look, which has the bloom
// chain, the eye and ambient occlusion on and nothing else: two of the nine
// branches of Warm, and none of WarmTraced's (the rig's frame has no traced
// term on, so WarmTraced builds nothing there). The same test over the
// other look of the long test, every effect at once, goes through every
// branch of both: 26 pipelines where the default look warms 7. This is
// that test. It passes today, in 4.8 to 6.0 s on the reviewer's laptop
// where the default look takes 2.6 to 3.2 s, so by the rule it is long;
// with p.motionPipeline() or p.sheenPipeline() taken out of Warm and
// WarmTraced it fails and TestPostWarmDefaultLook passes.
func TestReviewB339WarmEverythingLook(t *testing.T) {
	long(t)
	const defaults = 7 // what TestPostWarmDefaultLook logs
	ew, em, et := reviewB339Warm(t, 1)
	t.Logf("everything on: Warm and WarmTraced built %d pipelines, the frames %d, in %v", ew.pipelines, em.pipelines, et.Round(time.Millisecond))
	if em != (pipeCount{}) {
		t.Errorf("everything on: after Warm the frames built %d modules and %d pipelines, want none", em.modules, em.pipelines)
	}
	if ew.pipelines <= defaults {
		t.Errorf("everything on warmed %d pipelines and the default look %d: nothing more was tested", ew.pipelines, defaults)
	}
}

// reviewB339Stray is moverFramesHeld's measurement without its verdict: the
// stray pixels of every frame from 8 on, least and most, and the largest
// mean difference from the frame as it is, at the picture's size (0) and
// at half of it reconstructed (1).
func reviewB339Stray(t *testing.T, cfg moverCfg, frames int) (lo, hi [2]int, werr [2]float64) {
	t.Helper()
	ref := cfg
	ref.frames = frames
	ref.set = func(s *PostSettings) { s.TAA = false }
	rf := moverFrames(t, ref)
	for k := 0; k < 2; k++ {
		c := cfg
		c.frames = frames
		if k == 1 {
			c.scale, c.recon = 0.5, true
		}
		got := moverFrames(t, c)
		lo[k] = 1 << 30
		for f := 8; f < frames; f++ {
			h, cl := strayPixels(got[f], rf[f], moverW, moverH)
			lo[k], hi[k] = min(lo[k], h+cl), max(hi[k], h+cl)
			_, e := maxDiff(got[f], rf[f], moverW, moverH)
			werr[k] = max(werr[k], e)
		}
	}
	return lo, hi, werr
}

// TestTAAFramesFirstFrames holds sixteen frames of the skinned figure and
// of the cut-out cards to the long runs' bounds. Its comment says what it
// would catch: the resolve as it was before it knew of movers, and the
// cards without motion vectors. Here each of those is switched on with the
// package's own switches (taaNoMovers, taaNoVelocity, taaKeepMovers) and
// the sixteen frames are measured against the bounds the short test holds:
// a fault is seen when some frame from 8 on is past the stray bound or the
// mean bound at one of the two sizes.
//
// The three faults the comment names are held here (long: nine runs of
// sixteen frames and more). With GFX_REVIEW_MEASURE=1 the frames as they
// are and three more switches are measured too, for the record: the
// rectangles left out with the vectors kept, and the uncovered left to the
// clip, stay within the short test's bounds in these sixteen frames.
func TestReviewB339FirstFramesSeeTheFaults(t *testing.T) {
	long(t)
	measure := os.Getenv("GFX_REVIEW_MEASURE") != ""
	defer func() { taaNoMovers, taaNoVelocity, taaKeepMovers, taaNoGone = false, false, false, false }()
	const frames = 16
	figure := [2]frameBound{{8, 0.6, 1.1}, {8, 0.7, 1.1}}
	cards := [2]frameBound{{40, 3, 3}, {40, 4, 3}}
	for _, c := range []struct {
		name            string
		cfg             func() moverCfg
		bounds          [2]frameBound
		noMovers, noVel bool
		noGone          bool
		want            bool // the short test is said to see it
	}{
		{"the figure, as it is", func() moverCfg { return moverCfg{velocity: true} }, figure, false, false, false, false},
		{"the figure, the resolve as before it knew of movers (no movers, no motion vectors, the uncovered left to the clip)", func() moverCfg { return moverCfg{velocity: true} }, figure, true, true, true, true},
		{"the figure, the resolve not told of movers or motion vectors", func() moverCfg { return moverCfg{velocity: true} }, figure, true, true, false, false},
		{"the figure, the movers' rectangles left out, motion vectors kept", func() moverCfg { return moverCfg{velocity: true} }, figure, true, false, false, false},
		{"the figure, motion vectors ignored (the movers' rectangles stand in)", func() moverCfg { return moverCfg{velocity: true} }, figure, false, true, false, true},
		{"the figure, the uncovered left to the clip", func() moverCfg { return moverCfg{velocity: true} }, figure, false, false, true, false},
		{"the cards, as they are", cutoutCards, cards, false, false, false, false},
		{"the cards, motion vectors ignored", cutoutCards, cards, false, true, false, true},
	} {
		if !c.want && !measure {
			continue
		}
		taaNoMovers, taaNoVelocity, taaNoGone = c.noMovers, c.noVel, c.noGone
		lo, hi, werr := reviewB339Stray(t, c.cfg(), frames)
		taaNoMovers, taaNoVelocity, taaNoGone = false, false, false
		seen := false
		for k := range 2 {
			if hi[k] > c.bounds[k].stray || werr[k] > c.bounds[k].err {
				seen = true
			}
		}
		t.Logf("%s: stray pixels a frame %d to %d at the picture's size (bound %d), %d to %d at half (bound %d); mean %.2f (%.2f) and %.2f (%.2f); the short test fails: %v",
			c.name, lo[0], hi[0], c.bounds[0].stray, lo[1], hi[1], c.bounds[1].stray, werr[0], c.bounds[0].err, werr[1], c.bounds[1].err, seen)
		if c.want && !seen {
			t.Errorf("%s: within TestTAAFramesFirstFrames's bounds in all of its frames: the short test would not see it", c.name)
		}
		if !c.noMovers && !c.noVel && !c.noGone && seen {
			t.Errorf("%s: past TestTAAFramesFirstFrames's bounds with nothing switched off", c.name)
		}
	}
}

// TestPostTogglesEverything holds the last frame of the toggled run to the
// run with every effect on from the start by a mean of 8 of 255 (the long
// test holds eleven of the fifteen effects to the bit, each by itself).
// This measures what a mean of 8 can see: the last frame with every effect
// on throughout, against the same with one effect left out throughout. An
// effect whose absence moves the mean by less than 8 could be lost by the
// toggling (in the lazy and the eager run alike) and the short test's
// comparison with the run that had it on would pass; what is then left to
// the short test for that effect is the frame-by-frame comparison of the
// lazy run with the eager one. No assertion beyond the measurement being
// one: the numbers are the review's.
func TestReviewB339WhatAMeanOfEightSees(t *testing.T) {
	if os.Getenv("GFX_REVIEW_MEASURE") == "" {
		t.Skip("set GFX_REVIEW_MEASURE=1 to measure (seventeen runs of the toggle frames)")
	}
	diff := func(a, b []byte) (worst int, mean float64) {
		sum := 0
		for i := range a {
			d := int(a[i]) - int(b[i])
			if d < 0 {
				d = -d
			}
			sum += d
			worst = max(worst, d)
		}
		return worst, float64(sum) / float64(len(a))
	}
	last := postToggleFrames - 1
	all := postToggleRun(t, postEverything(), false, true)[last]
	again := postToggleRun(t, postEverything(), false, true)[last]
	_, noise := diff(all, again)
	t.Logf("every effect on throughout, twice: the last frames differ by a mean of %.3f", noise)
	under := 0
	for skip, e := range postEffects {
		without := postEffect{name: "all but " + e.name, turn: true, on: func(p *Post, g *postRig) {
			for i, o := range postEffects {
				if i != skip {
					o.on(p, g)
				}
			}
			g.turn = true // as with every effect on: the camera turns
		}}
		worst, mean := diff(all, postToggleRun(t, without, false, true)[last])
		seen := mean > 8
		if !seen {
			under++
		}
		t.Logf("without %s: the last frame differs by up to %d/255, mean %.3f; a bound of 8 sees it: %v", e.name, worst, mean, seen)
	}
	t.Logf("%d of %d effects can be absent from the last frame within the short test's mean of 8", under, len(postEffects))
	if under == len(postEffects) && noise > 8 {
		t.Errorf("the measurement says nothing: two runs of the same look differ by %.3f", noise)
	}
}

// Round 2. The shader-module cache has two sides. That one source is
// compiled once is modulesSharedOnDevice's (TestPostWarmDefaultLook), by
// counts on a device of its own. The other side is the key: two sources
// must never get one module, whatever label they come under. The two
// tracing passes ask under one label for two sources (without and with the
// mesh traversal), so a cache keyed by label would give a scene with
// meshes the shader that does not trace them. With the key made the label
// for those two passes (a scratch copy, 2026-12-23) the whole -short suite
// passes and so does TestShaderModulesCompileOnce; this fails. It needs no
// device of its own and counts nothing that another test compiled: it
// compares the modules it is handed.
func TestReviewB339R2ModuleCacheKey(t *testing.T) {
	dev, _ := headlessDevice(t)
	errs := gpu.ErrorCount()
	const a = "@fragment fn fs() -> @location(0) vec4f { return vec4f(0.25); }\n"
	const b = "@fragment fn fs() -> @location(0) vec4f { return vec4f(0.75); }\n"
	get := func(label, src string) *gpu.ShaderModule {
		t.Helper()
		m, err := shaderModule(dev, label, src)
		if err != nil || m == nil {
			t.Fatalf("%s: %v", label, err)
		}
		return m
	}
	a1 := get("review-b339-one", a)
	c0 := pipeCounts()
	if again := get("review-b339-one", a); again != a1 {
		t.Error("one source asked for twice under one label is two modules")
	}
	if other := get("review-b339-two", a); other != a1 {
		t.Error("one source under two labels is two modules: the label is in the key")
	}
	if made := pipeCounts().since(c0); made.modules != 0 {
		t.Errorf("asking again for a source that is compiled compiled %d modules", made.modules)
	}
	if b1 := get("review-b339-one", b); b1 == a1 {
		t.Error("two sources under one label are one module: the source is not in the key")
	}
	// The passes that do ask under one label for two sources.
	for _, pass := range []struct{ label, body string }{
		{"post-bounce", postBounceWGSL},
		{"post-reflect", postReflectWGSL},
	} {
		plain := get(pass.label, postCommonWGSL+traceWGSL+traceNearestWGSL(false)+pass.body)
		mesh := get(pass.label, postCommonWGSL+traceWGSL+traceNearestWGSL(true)+pass.body)
		if plain == mesh {
			t.Errorf("%s: the pass without the mesh traversal and the one with it are one module", pass.label)
		}
	}
	if n := gpu.ErrorCount(); n != errs {
		t.Errorf("%d GPU errors", n-errs)
	}
}
