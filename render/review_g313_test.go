//go:build !js

package render

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"math"
	"math/bits"
	"math/rand"
	"os"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// Reviewer tests for roadmap G3-13, round 1 (budgeted, cached shadow map
// updates). Each says what it holds; the ones that fail are findings of
// the review note (.loop/review-G3-13-r1.md).

// A frame under a limit whose sun's pass is put off while the sun's volume
// moves (a walking camera: the ordinary case of a budget) writes the held
// matrix over the frame block. The docs say nothing of the budget
// allocates (docs/3d.md, DESIGN.md: "Nothing of it allocates";
// TestAllocsShadowBudget holds a frame whose volume stands still, so the
// write never happens there).
func TestReviewG313HeldFrameAllocs(t *testing.T) {
	s := newBudgetScene(t)
	s.r.SetShadowBudget(1)
	f := 0
	var heldSun, heldSky int
	frame := func() {
		f++
		// The camera walks: the sun's volume and the sky map's move with it.
		d := core.V3(0.83*float32(f), 0, 0)
		s.area = d
		s.beginFrom(s.eye.Add(d), d)
		s.field()
		s.slabs([MaxSpotShadows]int{f, f, f, f})
		s.render()
		st := s.r.ShadowStats()
		sun, sky := s.r.shadowMatrices()
		if st.DeferredSet&setSun != 0 && sun != s.r.lastLightVP {
			heldSun++
		}
		if st.DeferredSet&setSky != 0 && sky != s.r.lastRainVP {
			heldSky++
		}
	}
	got := frameAllocs(frame)
	if heldSun == 0 || heldSky == 0 {
		t.Fatalf("the sun's map was held with another matrix in %d frames, the sky map in %d: the measure is not of held frames", heldSun, heldSky)
	}
	t.Logf("a frame under a limit of 1 with the camera walking: %.1f allocs (the sun's map held in %d frames of %d, the sky map in %d)", got, heldSun, f, heldSky)
	if got > budget3DAnimated {
		t.Errorf("a frame that holds a deferred map's matrix allocates %.1f a frame, budget %d (shadowHold writes locals with Queue.WriteBuffer, not WriteBlock)", got, budget3DAnimated)
	}
}

// reviewPostScene is the budget scene with a renderer for Post's HDR scene
// target, lit alike, and a Post with light shafts.
func reviewPostScene(t *testing.T) (*cacheScene, *Post) {
	s := newBudgetScene(t)
	r, err := New3D(s.dev, s.q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Release)
	fs := s.r.FrameSettingsOf()
	fs.Tonemap = TonemapHDR
	r.SetFrameSettings(fs)
	s.r = r
	post, err := NewPost(s.dev, s.q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(post.Release)
	post.Settings.FXAA = false
	post.Resize(cacheW, cacheW)
	post.Atmosphere = Atmosphere{Shafts: 0.02, Falloff: 1000, MaxDistance: 140, SunDir: s.sun, Sun: [3]float32{3, 3, 3}}
	return s, post
}

// postFrame records the renderer's frame into Post's scene target and
// Post's passes into the scene's target, and submits both.
func (s *cacheScene) postFrame(post *Post) {
	keep := s.r.KeepDepth
	s.r.KeepDepth = true
	enc := s.dev.CreateCommandEncoder()
	if err := s.r.Render(enc, post.SceneView(), post.DepthView(), gpu.Color{A: 1}); err != nil {
		s.t.Fatal(err)
	}
	s.r.KeepDepth = keep
	post.Render(enc, s.view)
	s.q.Submit(enc.Finish())
}

// UseSunShadow "replaces what UseShadow gave" (its comment): a Post that
// takes its lights, sky map and movers from a Renderer3D and the sun's map
// from another renderer keeps that renderer's matrix through Render. On
// main it does; here Post.Render starts with syncShadowMatrices, which
// takes the Renderer3D's matrix again whenever UseShadow named one, with
// or without a budget.
func TestReviewG313UseSunShadowAfterUseShadow(t *testing.T) {
	s, post := reviewPostScene(t)
	post.Projection = core.Mat4Perspective(0.9, 1, 0.5, 200)
	post.View = core.Mat4LookAt(s.eye, s.look, core.V3(0, 1, 0))
	// Another renderer's sun map and its matrix.
	tex := s.dev.CreateShadowMap(64)
	view := tex.CreateView()
	t.Cleanup(func() { view.Release(); tex.Release() })
	var foreign core.Mat4
	foreign[0], foreign[9], foreign[6], foreign[14], foreign[15] = 1.0/50, 1.0/50, -1.0/100, 0.5, 1

	if s.r.ShadowBudget() != 0 {
		t.Fatal("a budget is set")
	}
	s.begin()
	s.field()
	post.UseShadow(s.r)              // the lights, the sky map, the movers
	post.UseSunShadow(view, foreign) // "replaces what UseShadow gave"
	s.postFrame(post)
	if post.shadowView != view {
		t.Fatal("the foreign map is not the one Post read")
	}
	if post.lightVP != foreign {
		t.Errorf("Post.Render read the foreign sun map with the Renderer3D's light matrix: UseSunShadow's matrix is lost (no budget set)")
	}
}

// ShadowStats.Draws is the draw calls the depth passes recorded: held
// against the GPU call counter, with unskinned and skinned material
// casters and a plain draw, with every dirty pass drawn and under a limit.
// (The main pass draws every item once: nothing is culled here.)
func TestReviewG313StatsDrawsAreTheCalls(t *testing.T) {
	t.Cleanup(swapGPUSkinning(true))
	for _, limit := range []int{0, 2} {
		s := newBudgetScene(t)
		s.r.ModelMaterials = true
		s.r.SetShadowBudget(limit)
		m, err := s.r.BuildModel(skinnedBarDoc())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Release)
		for f := 0; f < 12; f++ {
			if f < 8 {
				bend(m, 0.1*float32(f))
			}
			s.begin()
			s.field()
			g := min(f, 8)
			s.slabs([MaxSpotShadows]int{g, g, g, g})
			m.Draw(s.r, core.Mat4Translate(core.V3(budgetLampX[1]+2, 0, 0)).Mul(core.Mat4Scale(core.V3(2, 2, 2))))
			s.r.Draw(s.r.CubeMesh(), core.Mat4Translate(core.V3(1, 2, 6)), RGBA{R: 0.2, G: 0.6, B: 0.3, A: 1})
			items := int64(s.r.Draws())
			d, _ := s.render()
			st := s.r.ShadowStats()
			if got := d - items; got != int64(st.Draws) {
				t.Errorf("limit %d, frame %d: the depth passes recorded %d draw calls, ShadowStats.Draws says %d (%v)", limit, f, got, st.Draws, st)
			}
			if st.Passes != st.Reused+st.Redrawn+st.Deferred {
				t.Errorf("limit %d, frame %d: %v does not add up", limit, f, st)
			}
		}
	}
}

// A skinned figure's limb that leaves the bind pose's bounds: the bar
// stands under lamp 1, outside lamp 2's volume; bent over, its upper half
// reaches into lamp 2's. Lamp 2's pass is redrawn then, and once more
// when the bar straightens (to take the limb out of its map), and the
// pictures are those of a renderer that draws every pass. (With the bind
// pose's bounds in place of the posed ones every other test passes.)
func TestReviewG313SkinnedLimbCrossesVolumes(t *testing.T) {
	t.Cleanup(swapGPUSkinning(true))
	angles := []float32{0, 0, -2.0, -2.0, 0, 0}
	want := []uint8{setAll, 0, setSun | setSpot(1) | setSpot(2), 0, setSun | setSpot(1) | setSpot(2), 0}
	run := func(everyPass bool) *cacheScene {
		s := newBudgetScene(t)
		s.r.noShadowCache = everyPass
		s.r.ModelMaterials = true
		m, err := s.r.BuildModel(skinnedBarDoc())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Release)
		for i, a := range angles {
			bend(m, a)
			s.begin()
			s.field()
			m.Draw(s.r, core.Mat4Translate(core.V3(-0.5, 0, 0)).Mul(core.Mat4Scale(core.V3(2, 2, 2))))
			s.shoot()
			if st := s.r.ShadowStats(); !everyPass && st.RedrawnSet != want[i] {
				t.Errorf("frame %d (bend %.1f): redrew [%s], want [%s]", i, a, ShadowPassNames(st.RedrawnSet), ShadowPassNames(want[i]))
			}
		}
		return s
	}
	plain, cached := run(true), run(false)
	for i := range angles {
		if !bytes.Equal(plain.pix[i], cached.pix[i]) {
			n, worst := pixelDiff(plain.pix[i], cached.pix[i], 0)
			t.Errorf("frame %d: differs from every pass drawn in %d pixels (by up to %d)", i, n, worst)
		}
	}
	if bytes.Equal(cached.pix[1], cached.pix[2]) {
		t.Error("the bend shows nothing")
	}
}

// A random run of some 260 frames: lamps switch their shadows on and off,
// move, change range and cone, the sky map comes and goes, slabs move, are
// taken away and put back, the sun's volume moves, the maps are
// invalidated and resized, and the limit changes (negative, none, 1 to 4,
// 7). Three renderers draw it: one that draws every pass every frame, one
// with the cache and no limit, one under the limit.
//
// Held on every frame: the cached picture is the every-pass picture
// (nothing is stale without a limit); the stats add up and name each pass
// once; Draws + DrawsLeft is what every pass drawn records; no pass is put
// off more Renders in a row than MaxWait; no more than Limit are drawn
// beside the forced ones; a pass is forced only for one of the four stated
// reasons, and a map that holds nothing or a slot whose lamp changed is
// always drawn; while the limit is off nothing is deferred and the picture
// is the unlimited one. Every 40 frames the scene stands still for
// MaxWait+1 frames, after which the limited picture is the unlimited one
// and nothing more is drawn.
func TestReviewG313BudgetRandomWalk(t *testing.T) {
	rng := rand.New(rand.NewSource(313))
	plain, ref, lim := newBudgetScene(t), newBudgetScene(t), newBudgetScene(t)
	plain.r.noShadowCache = true
	all := []*cacheScene{plain, ref, lim}
	var at [MaxSpotShadows]int
	var lampVer [MaxSpotShadows]int
	shadow := [MaxSpotShadows]bool{true, true, true, true}
	var hidden [MaxSpotShadows]bool // a slab that is not drawn
	wet, size, limit := true, 2048, 0
	area := core.Vec3{}
	var valid, hadPrev [shadowPasses]bool
	var waited [shadowPasses]int
	var drawnIdent [shadowPasses]int
	frames, deferredFrames, forcedAtBound, forcedOther := 0, 0, 0, 0
	maxWaitSeen := 0

	still := false
	frame := func(f int) ShadowStats {
		// Which passes the frame has, and which lamp sits in each slot.
		var used [shadowPasses]bool
		var ident [shadowPasses]int
		used[maskSun] = true
		slot := 0
		for k := range shadow {
			if shadow[k] {
				used[maskSpot+slot] = true
				ident[maskSpot+slot] = (k+1)*100000 + lampVer[k]
				slot++
			}
		}
		used[maskSky] = wet
		passes := 0
		for _, u := range used {
			if u {
				passes++
			}
		}
		var stats [3]ShadowStats
		for i, s := range all {
			fs := s.r.FrameSettingsOf()
			fs.Wetness = 0
			if wet {
				fs.Wetness = 0.6
			}
			s.r.SetFrameSettings(fs)
			s.r.SetShadowMapSize(size)
			for k := range s.spots {
				// A lamp's change is its place, then its range, then its cone.
				v := lampVer[k]
				s.spots[k].Shadow = shadow[k]
				s.spots[k].Pos.Z = 0.1 * float32((v+2)/3)
				s.spots[k].Range = 20 + float32((v+1)/3)
				s.spots[k].Angle = 0.5 + 0.004*float32(v/3)
			}
			s.area = area
			s.begin()
			s.field()
			for k, step := range at {
				if !hidden[k] {
					s.slab(k, step)
				}
			}
			if s == lim && limit > 0 && !still {
				s.render() // its picture is compared only without a limit and standing still
				s.pix = append(s.pix, nil)
			} else {
				s.shoot()
			}
			stats[i] = s.r.ShadowStats()
		}
		n := len(ref.pix) - 1
		if !bytes.Equal(plain.pix[n], ref.pix[n]) {
			d, worst := pixelDiff(plain.pix[n], ref.pix[n], 0)
			t.Errorf("frame %d: the cached picture (no limit) differs from every pass drawn in %d pixels (by up to %d): %v", f, d, worst, stats[1])
		}
		st := stats[2]
		want := max(limit, 0)
		bad := func(format string, a ...any) {
			t.Helper()
			t.Errorf("frame %d, limit %d: "+format+": %v", append(append([]any{f, limit}, a...), st)...)
		}
		if st.Limit != want || lim.r.ShadowBudget() != want {
			bad("Limit is %d, ShadowBudget() %d", st.Limit, lim.r.ShadowBudget())
		}
		if st.Passes != passes || st.Passes != st.Reused+st.Redrawn+st.Deferred {
			bad("want %d passes that add up", passes)
		}
		if bits.OnesCount8(st.RedrawnSet) != st.Redrawn || bits.OnesCount8(st.DeferredSet) != st.Deferred || bits.OnesCount8(st.ForcedSet) != st.Forced ||
			st.ForcedSet&^st.RedrawnSet != 0 || st.RedrawnSet&st.DeferredSet != 0 {
			bad("the sets and the counts disagree")
		}
		if got := stats[0]; st.Draws+st.DrawsLeft != got.Draws || stats[1].Draws+stats[1].DrawsLeft != got.Draws {
			bad("Draws+DrawsLeft is %d (no limit: %d), every pass drawn records %d", st.Draws+st.DrawsLeft, stats[1].Draws+stats[1].DrawsLeft, got.Draws)
		}
		if want == 0 {
			if st.Deferred != 0 || st.Forced != 0 || st.MaxWait != 0 || st.OldestDeferred != 0 {
				bad("without a limit")
			}
			if !bytes.Equal(lim.pix[n], ref.pix[n]) {
				bad("without a limit the picture is not the unlimited renderer's")
			}
		} else {
			if st.MaxWait != (passes+want-1)/want-1 {
				bad("MaxWait, want %d", (passes+want-1)/want-1)
			}
			if st.Redrawn-st.Forced > want {
				bad("%d drawn inside the limit", st.Redrawn-st.Forced)
			}
			if st.OldestDeferred > st.MaxWait {
				bad("OldestDeferred past MaxWait")
			}
		}
		oldest := 0
		for p := 0; p < shadowPasses; p++ {
			bit := uint8(1) << p
			if !used[p] {
				if (st.RedrawnSet|st.DeferredSet)&bit != 0 {
					bad("pass %s is not in the frame", ShadowPassNames(bit))
				}
				hadPrev[p], waited[p] = false, 0
				continue
			}
			lampChanged := p >= maskSpot && p < maskSky && ident[p] != drawnIdent[p]
			if (!valid[p] || lampChanged) && st.RedrawnSet&bit == 0 {
				bad("pass %s was not drawn though its map holds nothing or its lamp changed", ShadowPassNames(bit))
			}
			if st.ForcedSet&bit != 0 {
				switch {
				case !valid[p] || !hadPrev[p] || lampChanged:
					forcedOther++
				case waited[p] >= st.MaxWait:
					forcedAtBound++
				default:
					bad("pass %s forced for none of the stated reasons (it had waited %d)", ShadowPassNames(bit), waited[p])
				}
			}
			switch {
			case st.RedrawnSet&bit != 0:
				valid[p], drawnIdent[p], waited[p] = true, ident[p], 0
			case st.DeferredSet&bit != 0:
				waited[p]++
				if waited[p] > st.MaxWait {
					bad("pass %s put off %d Renders in a row", ShadowPassNames(bit), waited[p])
				}
				oldest = max(oldest, waited[p])
			default:
				waited[p] = 0
			}
			hadPrev[p] = true
		}
		if oldest != st.OldestDeferred {
			bad("OldestDeferred, counted %d", oldest)
		}
		frames++
		if st.Deferred > 0 {
			deferredFrames++
		}
		maxWaitSeen = max(maxWaitSeen, st.OldestDeferred)
		return st
	}

	f := 0
	for round := 0; round < 6; round++ {
		for i := 0; i < 40; i++ {
			if rng.Intn(5) == 0 {
				limit = [...]int{-1, 0, 1, 1, 1, 2, 2, 3, 4, 7}[rng.Intn(10)]
				lim.r.SetShadowBudget(limit)
			}
			for k := range shadow {
				if rng.Intn(20) == 0 {
					shadow[k] = !shadow[k]
				}
				if rng.Intn(20) == 0 {
					lampVer[k]++
				}
				if rng.Intn(5) < 2 {
					at[k]++
				}
				if rng.Intn(15) == 0 {
					hidden[k] = !hidden[k]
				}
			}
			if rng.Intn(20) == 0 {
				wet = !wet
			}
			if rng.Intn(6) == 0 {
				area.X += 0.3
			}
			if rng.Intn(50) == 0 {
				for _, s := range all {
					s.r.InvalidateShadows()
				}
				valid = [shadowPasses]bool{}
			}
			if rng.Intn(50) == 0 {
				size = 3072 - size
				valid[maskSun] = false
			}
			frame(f)
			f++
		}
		// Standing still: caught up within MaxWait Renders, then nothing.
		st := frame(f)
		f++
		for i := 0; i < st.MaxWait; i++ {
			frame(f)
			f++
		}
		still = true
		st = frame(f)
		still = false
		f++
		n := len(ref.pix) - 1
		if st.Redrawn != 0 || st.Deferred != 0 {
			t.Errorf("round %d, limit %d: still drawing after standing still for MaxWait+1 frames: %v", round, limit, st)
		}
		if !bytes.Equal(lim.pix[n], ref.pix[n]) {
			d, worst := pixelDiff(lim.pix[n], ref.pix[n], 0)
			t.Errorf("round %d, limit %d: caught up, the picture differs from the unlimited one in %d pixels (by up to %d)", round, limit, d, worst)
		}
		for _, s := range all {
			s.pix, s.drew = s.pix[:0], s.drew[:0]
		}
	}
	t.Logf("%d frames, %d with a deferred pass, longest wait %d; forced: %d at the bound, %d for a map or a lamp", frames, deferredFrames, maxWaitSeen, forcedAtBound, forcedOther)
	if deferredFrames < 30 || forcedOther == 0 {
		t.Errorf("the walk deferred in %d frames and forced %d passes: it does not exercise the budget", deferredFrames, forcedOther)
	}
}

// Casters coming and going over 400 frames under a limit: the cache's own
// lists stop growing, and the spots' skinned bind groups stay the four.
func TestReviewG313NoGrowth(t *testing.T) {
	t.Cleanup(swapGPUSkinning(true))
	s := newBudgetScene(t)
	s.r.ModelMaterials = true
	s.r.SetShadowBudget(2)
	m, err := s.r.BuildModel(skinnedBarDoc())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Release)
	var capAt [2]int
	var binds [2]int
	countBinds := func() int {
		n := 0
		for _, b := range s.r.sc.binds {
			if b != nil {
				n++
			}
		}
		return n
	}
	for f := 0; f < 400; f++ {
		bend(m, 0.05*float32(f%20))
		s.begin()
		s.field()
		// Up to 40 extra casters appear and leave.
		for i := 0; i < (f*7)%41; i++ {
			s.r.DrawMaterial(s.r.CubeMesh(), core.Mat4Translate(core.V3(float32(i%20)-10, 2, float32(i/20))), s.red)
		}
		if f%3 != 0 { // the figure leaves every third frame
			x := budgetLampX[f/50%4] + 2
			m.Draw(s.r, core.Mat4Translate(core.V3(x, 0, 0)).Mul(core.Mat4Scale(core.V3(2, 2, 2))))
		}
		s.render()
		if f == 249 || f == 399 { // (by frame 200 the figure has stood under every lamp)
			capAt[f/300], binds[f/300] = cap(s.r.sc.item)+cap(s.r.sc.out), countBinds()
		}
	}
	t.Logf("cache lists' capacity after 250 frames %d, after 400 %d; skinned spot bind groups %d and %d", capAt[0], capAt[1], binds[0], binds[1])
	if capAt[1] != capAt[0] || binds[1] != binds[0] || binds[1] > MaxSpotShadows {
		t.Errorf("growth between frame 250 and 400: capacity %d to %d, bind groups %d to %d", capAt[0], capAt[1], binds[0], binds[1])
	}
}

// Two Renders of one Begin recorded into one encoder, under a limit (a
// second target of the same frame). The first puts the sun's pass off and
// holds its matrix; the second draws the pass after all and writes the
// frame's own matrix back. Queue writes land before the encoder's
// commands, so the first Render's main pass, which comes before the second
// Render's depth pass, reads the old map with the new matrix.
//
// Adapted in the fix round (m3), in one place: the test as written wanted
// the second Render to draw the sun's pass and the first target still to
// show the held volume, which one frame block cannot give two Renders of
// one encoder. The fix is the review's first option (decide once per
// Begin): a pass an earlier Render of the Begin holds stays put off, so
// the precondition below now wants the second Render to keep the sun's
// pass deferred where it wanted it redrawn. What the test holds, the
// first target's picture, is as written.
func TestReviewG313TwoRendersOneBegin(t *testing.T) {
	dry := func(s *cacheScene) *cacheScene {
		fs := s.r.FrameSettingsOf()
		fs.Wetness = 0
		s.r.SetFrameSettings(fs)
		return s
	}
	s, ref := dry(newBudgetScene(t)), dry(newBudgetScene(t))
	s.r.SetShadowBudget(1)
	_, view2, dview2, release := drawTargets(s.dev, cacheW, cacheW)
	t.Cleanup(release)
	queue := func(c *cacheScene, vol, slab int) {
		c.area, c.radius = core.V3(8+0.83*float32(vol), 0, 0.47*float32(vol)), 7+0.5*float32(vol%3)
		c.begin()
		c.field()
		c.slab(0, slab)
	}
	// Frame 0: everything drawn. Frame 1: the sun's volume and lamp 0's slab
	// both changed; the sun's pass goes first and lamp 0's waits.
	queue(s, 0, 0)
	s.shoot()
	queue(s, 1, 1)
	s.shoot()
	// Frame 2: both changed again. The first Render draws lamp 0's pass
	// (it has waited) and puts the sun's off; the second Render of the
	// same frame, into the same encoder, keeps it put off (see above; as
	// written: "draws the sun's").
	queue(s, 2, 2)
	enc := s.dev.CreateCommandEncoder()
	if err := s.r.Render(enc, s.view, s.dview, gpu.Color{A: 1}); err != nil {
		t.Fatal(err)
	}
	first := s.r.ShadowStats()
	if err := s.r.Render(enc, view2, dview2, gpu.Color{A: 1}); err != nil {
		t.Fatal(err)
	}
	second := s.r.ShadowStats()
	s.q.Submit(enc.Finish())
	got := s.pixels()
	t.Logf("first Render: %v", first)
	t.Logf("second Render: %v", second)
	if first.DeferredSet != setSun || second.DeferredSet != setSun || second.Redrawn != 0 {
		t.Fatalf("want the sun's pass put off by the first Render and kept so by the second")
	}
	// What the first target should show: the sun's map of frame 1's volume
	// read with that volume's matrix, lamp 0's map fresh.
	queue(ref, 1, 2)
	ref.shoot()
	if n, worst := pixelDiff(got, ref.pix[0], 0); n > 0 {
		t.Errorf("the first Render's picture differs from the held volume's in %d pixels (by up to %d): its deferred sun map was read with the matrix the second Render wrote back", n, worst)
	}
}

// Post reads a deferred sun's and sky map with the matrices they were
// drawn with, through the calls an application makes: UseShadow, the
// renderer's Render, Post.Render. (TestShadowBudgetHoldsSunVolume calls
// syncShadowMatrices itself, so it passes with the call taken out of
// Post.Render.)
func TestReviewG313PostRenderTakesHeldMatrices(t *testing.T) {
	s, post := reviewPostScene(t)
	s.r.SetShadowBudget(1)
	heldSun, heldSky := 0, 0
	for f := 0; f < 14; f++ {
		d := core.V3(0.83*float32(f), 0, 0)
		s.area = d
		eye := s.eye.Add(d)
		post.Projection = core.Mat4Perspective(0.9, 1, 0.5, 200)
		post.View = core.Mat4LookAt(eye, d, core.V3(0, 1, 0))
		s.beginFrom(eye, d)
		s.field()
		s.slabs([MaxSpotShadows]int{f, f, f, f})
		post.UseShadow(s.r)
		s.postFrame(post)
		st := s.r.ShadowStats()
		sun, sky := s.r.shadowMatrices()
		if st.DeferredSet&setSun != 0 && sun != s.r.lastLightVP {
			heldSun++
			if post.lightVP != sun {
				t.Errorf("frame %d: the sun's pass is deferred and Post.Render read its map with the frame's own matrix", f)
			}
		}
		if st.DeferredSet&setSky != 0 && sky != s.r.lastRainVP {
			heldSky++
			if post.rainVP != sky {
				t.Errorf("frame %d: the sky map's pass is deferred and Post.Render read it with the frame's own matrix", f)
			}
		}
		if st.DeferredSet&(setSun|setSky) == 0 && (post.lightVP != s.r.lastLightVP || post.rainVP != s.r.lastRainVP) {
			t.Errorf("frame %d: nothing of the sun's or the sky map's is deferred and Post holds other matrices than the frame's", f)
		}
	}
	if heldSun < 3 || heldSky < 3 {
		t.Fatalf("held the sun's map in %d frames and the sky map in %d", heldSun, heldSky)
	}
}

// An observation, not a failure: what else redraws a map. A caster that
// appears far outside every light's volume, queued before the others,
// moves their places in the instance buffer, which are in the signatures:
// every pass is redrawn though no map changes. (So "only affected lights"
// holds for a caster that moves, not for the frame's list changing.)
//
// Fix round (m5): the signatures no longer hold a draw's place or order,
// so both lines now log nothing redrawn. The test is left the observation
// it was; TestShadowCasterElsewhere asserts it.
func TestReviewG313UnrelatedCasterAppears(t *testing.T) {
	s := newBudgetScene(t)
	frame := func(extra bool) ShadowStats {
		s.begin()
		if extra {
			s.r.DrawMaterial(s.r.CubeMesh(), core.Mat4Translate(core.V3(900, 0, 900)), s.red)
		}
		s.field()
		s.slabs([MaxSpotShadows]int{})
		s.shoot()
		return s.r.ShadowStats()
	}
	frame(false)
	if st := frame(false); st.Redrawn != 0 {
		t.Fatalf("a static frame redrew: %v", st)
	}
	st := frame(true)
	t.Logf("a caster appeared 1.2 km away, outside every light's volume: %v", st)
	st = frame(false)
	t.Logf("and left again: %v", st)
	if !bytes.Equal(s.pix[1], s.pix[2]) || !bytes.Equal(s.pix[1], s.pix[3]) {
		t.Error("the far caster changed the picture: the observation is of something else")
	}
}

// reviewChainDoc is a tube of joints rings, each ring bound to a joint of
// its own (a flat skeleton), 0.2 m apart.
func reviewChainDoc(joints int) *gltf.Document {
	var p gltf.Primitive
	p.Material = -1
	corners := []core.Vec2{{X: -0.2, Y: -0.2}, {X: 0.2, Y: -0.2}, {X: 0.2, Y: 0.2}, {X: -0.2, Y: 0.2}}
	for ri := 0; ri < joints; ri++ {
		for _, c := range corners {
			p.Positions = append(p.Positions, core.V3(c.X, 0.2*float32(ri), c.Y))
			p.Normals = append(p.Normals, core.V3(c.X, 0, c.Y).Normalize())
			p.UVs = append(p.UVs, core.Vec2{})
			p.Joints = append(p.Joints, [4]uint16{uint16(ri), 0, 0, 0})
			p.Weights = append(p.Weights, [4]float32{1, 0, 0, 0})
		}
	}
	for ri := 0; ri+1 < joints; ri++ {
		for ci := 0; ci < 4; ci++ {
			a, b := uint32(ri*4+ci), uint32(ri*4+(ci+1)%4)
			p.Indices = append(p.Indices, a, b, a+4, b, b+4, a+4)
		}
	}
	doc := &gltf.Document{
		Meshes: []gltf.Mesh{{Name: "chain", Primitives: []gltf.Primitive{p}}},
		Nodes:  []gltf.Node{{Name: "chainMesh", Mesh: 0, Skin: 0, Local: core.Mat4Identity()}},
		Roots:  []int{0},
		Skins:  []gltf.Skin{{}},
	}
	for j := 0; j < joints; j++ {
		doc.Nodes = append(doc.Nodes, gltf.Node{Name: "j", Mesh: -1, Skin: -1, Local: core.Mat4Identity()})
		doc.Roots = append(doc.Roots, j+1)
		doc.Skins[0].Joints = append(doc.Skins[0].Joints, j+1)
		doc.Skins[0].InverseBind = append(doc.Skins[0].InverseBind, core.Mat4Identity())
	}
	return doc
}

// What the signatures cost with skinned casters in the frame (log only; a
// time taken beside other work on the machine): 600 draws of a 64-joint
// figure against 600 unskinned draws, six passes, by shadowSignatures
// alone, and that it allocates nothing once warm. TestShadowSignatureCost
// has no skinned caster and TestAllocsShadowBudget one of two joints.
func TestReviewG313SkinnedSignatureCost(t *testing.T) {
	t.Cleanup(swapGPUSkinning(true))
	const draws, runs = 600, 100
	per := func(skinned bool) (time.Duration, float64) {
		s := newBudgetScene(t)
		s.r.ModelMaterials = true
		m, err := s.r.BuildModel(reviewChainDoc(64))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Release)
		queue := func() {
			s.begin()
			s.field()
			for i := 0; i < draws; i++ {
				at := core.Mat4Translate(core.V3(float32(i%30)-15, 0, float32(i/30)-10))
				if skinned {
					m.Draw(s.r, at)
				} else {
					s.r.DrawMaterial(s.r.CubeMesh(), at, s.grey)
				}
			}
		}
		for f := 0; f < 3; f++ {
			queue()
			s.render()
		}
		queue()
		s.r.orderDraws()
		start := time.Now()
		for i := 0; i < runs; i++ {
			s.r.shadowSignatures()
		}
		d := time.Since(start) / runs
		allocs := testing.AllocsPerRun(20, s.r.shadowSignatures)
		s.render()
		return d, allocs
	}
	plain, pa := per(false)
	skin, sa := per(true)
	t.Logf("shadowSignatures, six passes, %d draws: unskinned %v (%.0f allocs), a 64-joint figure %v (%.0f allocs): %.1f× (other work on the machine)", draws, plain, pa, skin, sa, float64(skin)/float64(plain))
	if pa != 0 || sa != 0 {
		t.Errorf("the signatures allocate: %.0f unskinned, %.0f skinned", pa, sa)
	}
}

// A deferred sun's map under a soft sun (FrameSettings.SunSoftness): the
// frame block's softness and shadow texel are the held volume's too, so
// the picture is the held volume's to the byte. (With a hard sun the
// shader reads neither, and TestShadowBudgetHoldsSunVolume's sun is hard:
// it passes with those two members left the frame's own.)
func TestReviewG313HoldsSoftSun(t *testing.T) {
	setup := func(limit int) *cacheScene {
		s := newBudgetScene(t)
		fs := s.r.FrameSettingsOf()
		fs.Wetness = 0
		fs.SunSoftness = 0.3 // (wide, so that 192 pixels show it)
		s.r.SetFrameSettings(fs)
		s.r.SetShadowBudget(limit)
		return s
	}
	frame := func(s *cacheScene, vol, slab int) ShadowStats {
		// The volume changes size every frame, and moves.
		s.area, s.radius = core.V3(4+0.83*float32(vol), 0, 0.47*float32(vol)), 9+3*float32(vol%3)
		s.begin()
		s.field()
		s.slab(0, slab)
		s.shoot()
		return s.r.ShadowStats()
	}
	ref, held := setup(0), setup(1)
	checked := 0
	for f := 0; f < 9; f++ {
		st := frame(held, f, f)
		if f == 0 || st.DeferredSet != setSun {
			frame(ref, f, f)
			continue
		}
		frame(ref, f-1, f) // the volume the sun's map holds, lamp 0's map fresh
		checked++
		if n, worst := pixelDiff(held.pix[f], ref.pix[f], 0); n > 0 {
			t.Errorf("frame %d: the sun's pass deferred under a soft sun: %d pixels differ from the held volume's picture (by up to %d)", f, n, worst)
		}
	}
	if checked < 3 {
		t.Fatalf("the sun's pass was deferred in %d frames", checked)
	}
	// And the softness shows: a hard sun gives another picture.
	hard := setup(0)
	fs := hard.r.FrameSettingsOf()
	fs.SunSoftness = 0
	hard.r.SetFrameSettings(fs)
	frame(hard, 0, 0)
	if n, _ := pixelDiff(hard.pix[0], ref.pix[0], 4); n < 20 {
		t.Errorf("the soft sun differs from the hard one in %d pixels: the scene does not show softness", n)
	}
}

// One model drawn twice in a frame, in two poses (its palette has two
// places in the frame's buffer): when the second pose alone changes, the
// passes that hold the second figure are redrawn and no other, and the
// picture is the every-pass one. (The palette's hash is kept from one item
// to the next by palette and place; nothing else holds the place's part:
// with the place left out of that key every other test passes.)
func TestReviewG313OneModelTwoPoses(t *testing.T) {
	t.Cleanup(swapGPUSkinning(true))
	second := []float32{0.3, 0.3, 0.9, 0.9}
	want := []uint8{setAll, 0, setSun | setSpot(2), 0}
	run := func(everyPass bool) *cacheScene {
		s := newBudgetScene(t)
		s.r.noShadowCache = everyPass
		s.r.ModelMaterials = true
		m, err := s.r.BuildModel(skinnedBarDoc())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Release)
		for i, b := range second {
			s.begin()
			s.field()
			bend(m, 0.2)
			m.Draw(s.r, core.Mat4Translate(core.V3(budgetLampX[1]+2, 0, 0)).Mul(core.Mat4Scale(core.V3(2, 2, 2))))
			bend(m, b)
			m.Draw(s.r, core.Mat4Translate(core.V3(budgetLampX[2]+2, 0, 0)).Mul(core.Mat4Scale(core.V3(2, 2, 2))))
			s.shoot()
			if st := s.r.ShadowStats(); !everyPass && st.RedrawnSet != want[i] {
				t.Errorf("frame %d: redrew [%s], want [%s]", i, ShadowPassNames(st.RedrawnSet), ShadowPassNames(want[i]))
			}
		}
		return s
	}
	plain, cached := run(true), run(false)
	for i := range second {
		if !bytes.Equal(plain.pix[i], cached.pix[i]) {
			n, worst := pixelDiff(plain.pix[i], cached.pix[i], 0)
			t.Errorf("frame %d: differs from every pass drawn in %d pixels (by up to %d)", i, n, worst)
		}
	}
	if bytes.Equal(plain.pix[1], plain.pix[2]) {
		t.Error("the second figure's pose shows nothing")
	}
}

// TestReviewG313Compare renders the same frames on main and on the branch
// with the default (no) shadow budget and prints a hash of each picture,
// so the two runs can be diffed. It uses only what main has, so the same
// function can be put in a file of its own in a worktree of main. Set
// G313_CMP=1 to run it. Round 1: scenes A, B and C came out the same on
// both (178 pictures); D differs in 64 of 85, which is the stated change
// (the spots' maps now hold skinned material casters).
func TestReviewG313Compare(t *testing.T) {
	if os.Getenv("G313_CMP") == "" {
		t.Skip("set G313_CMP=1")
	}
	emit := func(scene string, s *cacheScene) {
		for i, p := range s.pix {
			fmt.Printf("HASH %s %03d %x\n", scene, i, sha256.Sum256(p))
		}
	}
	// A: unskinned casters, a mover, the camera and the sun's volume moving.
	{
		s := newCacheScene(t)
		for f := 0; f < 8; f++ {
			d := core.V3(0.37*float32(f), 0, 0.21*float32(f))
			if f >= 4 {
				s.area, s.look = d, d
			}
			s.beginFrom(s.eye.Add(d), s.look)
			s.static(60)
			s.mover(f)
			s.shoot()
		}
		emit("A-unskinned", s)
	}
	sweep := func(name string, hdr, lampShadows bool) {
		t.Cleanup(swapGPUSkinning(true))
		s := newCacheScene(t)
		if hdr {
			fs := s.r.FrameSettingsOf()
			fs.Tonemap = TonemapHDR
			s.r.SetFrameSettings(fs)
		}
		for i := range s.spots {
			s.spots[i].Shadow = lampShadows
		}
		// The sun's volume stands to the right: the bar walks into it.
		s.area, s.radius = core.V3(8, 0, 0), 6
		m, err := s.r.BuildModel(skinnedBarDoc())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Release)
		for xi := 0; xi <= 16; xi++ {
			for _, a := range []float32{0, 0.8, -0.8, 1.4, -1.4} {
				bend(m, a)
				s.begin()
				s.static(30)
				x := -2 + 0.5*float32(xi)
				m.Draw(s.r, core.Mat4Translate(core.V3(x, 0, 2)).Mul(core.Mat4Scale(core.V3(2, 2, 2))))
				s.shoot()
			}
		}
		emit(name, s)
	}
	sweep("B-skinned-plain", false, true)
	sweep("C-skinned-material-no-lamp-shadows", true, false)
	sweep("D-skinned-material-lamp-shadows", true, true)
}

// ---------------------------------------------------------------------
// Round 2: the fix round (094d371, 9380077, 24b7bd2, 07a3e42).
// ---------------------------------------------------------------------

// r2Kit is what a scene of the signature cases draws with.
type r2Kit struct {
	cut, kept *Material // masked: cut away whole (alpha under the cutoff), and kept whole
	sphere    *Mesh
	bar       *Model
}

func newR2Kit(t *testing.T, s *cacheScene) *r2Kit {
	k := &r2Kit{
		cut:    &Material{Color: RGBA{R: 0.8, G: 0.2, B: 0.1, A: 0.3}, Roughness: 0.7},
		kept:   &Material{Color: RGBA{R: 0.8, G: 0.2, B: 0.1, A: 0.9}, Roughness: 0.7},
		sphere: s.r.SphereMesh(),
	}
	t.Cleanup(k.cut.Release)
	t.Cleanup(k.kept.Release)
	m, err := s.r.BuildModel(skinnedBarDoc())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Release)
	k.bar = m
	return k
}

// The signatures are now a sum of per-draw hashes without a draw's place
// or order (24b7bd2). The cases a sum could get wrong, each against a
// renderer that draws every pass: two draws that swap meshes at the same
// matrices; a masked and an opaque caster that swap, and two masks; an
// instanced draw permuted, split in two, and split with one part moved;
// the same draw queued twice, then once, then the other twice; a plain
// Draw and a material draw that swap places, two plain draws that swap
// meshes; a skinned figure against the same mesh drawn unskinned at the
// same matrix; one caster leaving a lamp's volume as another enters it.
// Held on every frame: the cached picture is the every-pass picture, and
// the stats' Draws + DrawsLeft is what every pass drawn records. Where the
// map must change the frame differs from the one before and something is
// redrawn; where the same draws come in another order nothing is.
func TestReviewG313R2SignatureCases(t *testing.T) {
	t.Cleanup(swapGPUSkinning(true))
	const lamp = 1
	at := func(dx, y, sy float32) core.Mat4 {
		return core.Mat4Translate(core.V3(budgetLampX[lamp]+dx, y, 0.5)).Mul(core.Mat4Scale(core.V3(1, sy, 1)))
	}
	A, B := at(-1.5, 3, 0.6), at(1.5, 3, 0.6)
	A2 := at(-0.6, 3, 0.6)
	C := core.Mat4Translate(core.V3(budgetLampX[2]+1, 3, 0.5)).Mul(core.Mat4Scale(core.V3(1, 0.6, 1)))
	far := core.Mat4Translate(core.V3(700, 3, 700))
	figure := core.Mat4Translate(core.V3(budgetLampX[lamp]+1, 0, 0.5)).Mul(core.Mat4Scale(core.V3(2, 2, 2)))
	blue := RGBA{R: 0.3, G: 0.5, B: 0.8, A: 1}
	type frame struct {
		name    string
		queue   func(s *cacheScene, k *r2Kit)
		changed bool // the maps must change: the picture differs from the frame before's and a pass is redrawn
		reuse   bool // the same casters: nothing is redrawn
	}
	frames := []frame{
		{name: "a cube and a sphere", queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A, s.red)
			s.r.DrawMaterial(k.sphere, B, s.red)
		}},
		{name: "the same", reuse: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A, s.red)
			s.r.DrawMaterial(k.sphere, B, s.red)
		}},
		{name: "their meshes swapped", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(k.sphere, A, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), B, s.red)
		}},
		{name: "the same two queued the other way round", reuse: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), B, s.red)
			s.r.DrawMaterial(k.sphere, A, s.red)
		}},
		{name: "a cut-away cube and an opaque one", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A, k.cut)
			s.r.DrawMaterial(s.r.CubeMesh(), B, s.red)
		}},
		{name: "their materials swapped", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), B, k.cut)
		}},
		{name: "two masks, one cut away and one kept", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A, k.cut)
			s.r.DrawMaterial(s.r.CubeMesh(), B, k.kept)
		}},
		{name: "the two masks swapped", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A, k.kept)
			s.r.DrawMaterial(s.r.CubeMesh(), B, k.cut)
		}},
		{name: "three instances of one draw", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawInstanced(s.r.CubeMesh(), []core.Mat4{A, B, C}, s.red)
		}},
		{name: "the instances in another order", queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawInstanced(s.r.CubeMesh(), []core.Mat4{C, A, B}, s.red)
		}},
		{name: "the draw split in two", queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A, s.red)
			s.r.DrawInstanced(s.r.CubeMesh(), []core.Mat4{B, C}, s.red)
		}},
		{name: "split in three, one part moved", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A2, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), B, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), C, s.red)
		}},
		{name: "one draw queued twice and another once", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), A, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), B, s.red)
		}},
		{name: "each once", queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), B, s.red)
		}},
		{name: "the other one twice", queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), B, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), B, s.red)
		}},
		{name: "the first twice and the other gone", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), A, s.red)
		}},
		{name: "the other twice and the first gone", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			// (Two pairs: hashes joined by exclusive or would cancel in both
			// frames, and the count is 2 in both.)
			s.r.DrawMaterial(s.r.CubeMesh(), B, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), B, s.red)
		}},
		{name: "a plain draw and a material draw", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.Draw(s.r.CubeMesh(), A, blue)
			s.r.DrawMaterial(s.r.CubeMesh(), B, s.red)
		}},
		{name: "the two swapped", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.Draw(s.r.CubeMesh(), B, blue)
			s.r.DrawMaterial(s.r.CubeMesh(), A, s.red)
		}},
		{name: "two plain draws", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.Draw(s.r.CubeMesh(), A, blue)
			s.r.Draw(k.sphere, B, blue)
		}},
		{name: "their meshes swapped", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.Draw(k.sphere, A, blue)
			s.r.Draw(s.r.CubeMesh(), B, blue)
		}},
		{name: "the same two queued the other way round", queue: func(s *cacheScene, k *r2Kit) {
			s.r.Draw(s.r.CubeMesh(), B, blue)
			s.r.Draw(k.sphere, A, blue)
		}},
		{name: "a skinned figure, bent", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			bend(k.bar, 1.0)
			k.bar.Draw(s.r, figure)
		}},
		{name: "its mesh drawn unskinned at the same matrix", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(k.bar.meshes[0], figure, s.red)
		}},
		{name: "the figure again, bent the other way", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			bend(k.bar, -1.0)
			k.bar.Draw(s.r, figure)
		}},
		{name: "a cube under the lamp and one far outside", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), A, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), far, s.red)
		}},
		{name: "the first gone far and the second come under the lamp, elsewhere", changed: true, queue: func(s *cacheScene, k *r2Kit) {
			s.r.DrawMaterial(s.r.CubeMesh(), far, s.red)
			s.r.DrawMaterial(s.r.CubeMesh(), B, s.red)
		}},
	}
	run := func(everyPass bool) (*cacheScene, []ShadowStats) {
		s := newBudgetScene(t)
		s.r.noShadowCache = everyPass
		s.r.ModelMaterials = true
		k := newR2Kit(t, s)
		var stats []ShadowStats
		for _, f := range frames {
			s.begin()
			s.field()
			f.queue(s, k)
			s.shoot()
			stats = append(stats, s.r.ShadowStats())
		}
		return s, stats
	}
	plain, all := run(true)
	cached, stats := run(false)
	for i, f := range frames {
		st := stats[i]
		if !bytes.Equal(plain.pix[i], cached.pix[i]) {
			n, worst := pixelDiff(plain.pix[i], cached.pix[i], 0)
			t.Errorf("frame %d (%s): the cached picture differs from every pass drawn in %d pixels (by up to %d): %v", i, f.name, n, worst, st)
		}
		if st.Draws+st.DrawsLeft != all[i].Draws {
			t.Errorf("frame %d (%s): Draws+DrawsLeft is %d, every pass drawn records %d", i, f.name, st.Draws+st.DrawsLeft, all[i].Draws)
		}
		if f.changed {
			if n, _ := pixelDiff(plain.pix[i], plain.pix[i-1], 8); n < 10 {
				t.Errorf("frame %d (%s): the picture differs from the frame before's in %d pixels: the case shows nothing", i, f.name, n)
			}
			if st.Redrawn == 0 {
				t.Errorf("frame %d (%s): nothing was redrawn", i, f.name)
			}
		}
		if f.reuse && st.Redrawn != 0 {
			t.Errorf("frame %d (%s): redrew [%s], want nothing", i, f.name, ShadowPassNames(st.RedrawnSet))
		}
		t.Logf("%2d %-62s redrew [%s]", i, f.name, ShadowPassNames(st.RedrawnSet))
	}
}

// Why the per-draw hashes are scattered (sigSpread) before they are added
// up: sigMix's last step is a product and a shift, so two draws can each
// change their last word (two floats of a model matrix) so that one hash
// goes up by 2^k and the other down by 2^k, and a plain sum would not
// move. The test makes exactly that change in the frame's instance records
// and holds that the sun's signature does move. (With sigSpread the
// identity it fails; no other test does.)
func TestReviewG313R2SpreadBeforeSum(t *testing.T) {
	s := newBudgetScene(t)
	s.begin()
	s.field()
	s.render()
	s.begin()
	s.field()
	s.r.orderDraws()
	s.r.shadowSignatures()
	sc := &s.r.sc
	const c = 0xff51afd7ed558ccd // sigMix's multiplier
	cinv := uint64(c)
	for i := 0; i < 6; i++ {
		cinv *= 2 - c*cinv // Newton: the inverse mod 2^64
	}
	if cinv*c != 1 {
		t.Fatal("no inverse")
	}
	unshift := func(h uint64) uint64 { return h ^ h>>32 } // the inverse of h ^ h>>32
	last := func(i int) uint64 {
		rows := &s.r.minst[s.r.mitems[i].base].rows
		return uint64(math.Float32bits(rows[10])) | uint64(math.Float32bits(rows[11]))<<32
	}
	setLast := func(i int, v uint64) {
		rows := &s.r.minst[s.r.mitems[i].base].rows
		rows[10], rows[11] = math.Float32frombits(uint32(v)), math.Float32frombits(uint32(v>>32))
	}
	// Two single unskinned opaque draws inside the sun's volume, and a bit k
	// that is clear in both halves of the first's product and set in the low
	// half of the second's alone.
	var cand []int
	for i := range s.r.mitems {
		it := &s.r.mitems[i]
		if it.count == 1 && it.spal == nil && !it.mask && !it.noCast && sc.out[i]&(1<<maskSun) == 0 {
			cand = append(cand, i)
		}
	}
	i1, i2, k := -1, -1, uint(0)
search:
	for _, a := range cand {
		for _, b := range cand {
			if a == b {
				continue
			}
			x1, x2 := unshift(sc.item[a]), unshift(sc.item[b])
			for bit := uint(0); bit < 32; bit++ {
				if x1>>bit&1 == 0 && x1>>(32+bit)&1 == 0 && x2>>bit&1 == 1 && x2>>(32+bit)&1 == 0 {
					i1, i2, k = a, b, bit
					break search
				}
			}
		}
	}
	if i1 < 0 {
		t.Fatal("no pair of draws and bit found")
	}
	h1, h2 := sc.item[i1], sc.item[i2]
	want0 := sc.want
	x1, x2 := unshift(h1), unshift(h2)
	// The state before the last word is (x·c⁻¹) ^ v; the new last words give
	// the products x1 + 2^k and x2 − 2^k.
	p1, p2 := x1*cinv^last(i1), x2*cinv^last(i2)
	old1, old2 := last(i1), last(i2)
	setLast(i1, p1^(x1+1<<k)*cinv)
	setLast(i2, p2^(x2-1<<k)*cinv)
	if last(i1) == old1 || last(i2) == old2 {
		t.Fatal("the last words did not change")
	}
	s.r.shadowSignatures()
	if sc.item[i1] != h1+1<<k || sc.item[i2] != h2-1<<k {
		t.Fatalf("the construction is off: the hashes moved by %#x and %#x, want +2^%d and -2^%d", sc.item[i1]-h1, sc.item[i2]-h2, k, k)
	}
	if sc.item[i1]+sc.item[i2] != h1+h2 {
		t.Fatal("the two hashes' plain sum moved")
	}
	if sc.want[maskSun] == want0[maskSun] {
		t.Errorf("two draws changed (their hashes by +2^%d and -2^%d) and the sun's signature did not: the hashes are added up unscattered", k, k)
	}
	setLast(i1, old1)
	setLast(i2, old2)
	s.render()
}

// Several Renders of one Begin under a limit, in every order a walk finds:
// one to three Renders a Begin, each into a target of its own, the limit
// changing between them (0, 1, 2, 3), the camera and with it the sun's
// volume and the sky map's moving every Begin, slabs moving under the
// lamps, the maps declared lost now and then between Begins. Two renderers
// draw it: one records all the Renders of a Begin into one encoder, the
// other submits an encoder for each Render, so that its queue writes land
// between its Renders. If a later Render of a Begin wrote anything an
// earlier one reads, the two would differ.
//
// Held: the two make the same decisions and the same pictures in every
// target; each Render's stats add up; a map is read with the matrix it was
// drawn with after every Render (the frame block holds the held matrix or
// the map was drawn with the frame's own); shadowMatrices, which Post
// takes, are those; a pass put off and not merely kept is never past
// MaxWait; no pass stays put off through more than five Begins in a row.
func TestReviewG313R2RendersOfOneBegin(t *testing.T) {
	rng := rand.New(rand.NewSource(1313))
	one, each := newBudgetScene(t), newBudgetScene(t)
	type target struct {
		tex         *gpu.Texture
		view, dview *gpu.TextureView
	}
	targets := func(s *cacheScene) [3]target {
		ts := [3]target{{s.target, s.view, s.dview}}
		for i := 1; i < 3; i++ {
			tex, view, dview, release := drawTargets(s.dev, cacheW, cacheW)
			t.Cleanup(release)
			ts[i] = target{tex, view, dview}
		}
		return ts
	}
	tOne, tEach := targets(one), targets(each)
	var steps [MaxSpotShadows]int
	var waited, begins [shadowPasses]int
	renders, kept, keptOver, maxBegins, deferredRenders := 0, 0, 0, 0, 0
	limit := 1
	one.r.SetShadowBudget(limit)
	each.r.SetShadowBudget(limit)
	const beginsOfWalk = 80
	for f := 0; f < beginsOfWalk; f++ {
		for k := range steps {
			if rng.Intn(5) < 3 {
				steps[k]++
			}
		}
		if rng.Intn(25) == 0 {
			one.r.InvalidateShadows()
			each.r.InvalidateShadows()
		}
		d := core.V3(0.83*float32(f), 0, 0.31*float32(f%7))
		for _, s := range []*cacheScene{one, each} {
			s.area = d
			s.beginFrom(s.eye.Add(d), d)
			s.field()
			s.slabs(steps)
		}
		n := 1 + rng.Intn(3)
		enc := one.dev.CreateCommandEncoder()
		var drawnIn, deferredIn uint8 // by any Render of this Begin, by its last
		for k := 0; k < n; k++ {
			if rng.Intn(3) == 0 {
				limit = [...]int{0, 1, 1, 1, 2, 3}[rng.Intn(6)]
				one.r.SetShadowBudget(limit)
				each.r.SetShadowBudget(limit)
			}
			sc := &one.r.sc
			keepSun := k > 0 && sc.sunHeld && sc.valid[maskSun]
			keepSky := k > 0 && sc.skyHeld && sc.valid[maskSky]
			if err := one.r.Render(enc, tOne[k].view, tOne[k].dview, gpu.Color{A: 1}); err != nil {
				t.Fatal(err)
			}
			e := each.dev.CreateCommandEncoder()
			if err := each.r.Render(e, tEach[k].view, tEach[k].dview, gpu.Color{A: 1}); err != nil {
				t.Fatal(err)
			}
			each.q.Submit(e.Finish())
			st := one.r.ShadowStats()
			renders++
			bad := func(format string, a ...any) {
				t.Helper()
				t.Errorf("Begin %d, Render %d of %d, limit %d: "+format+": %v", append(append([]any{f, k + 1, n, limit}, a...), st)...)
			}
			if st != each.r.ShadowStats() {
				bad("an encoder for each Render decides otherwise: %v", each.r.ShadowStats())
			}
			if st.Passes != shadowPasses || st.Passes != st.Reused+st.Redrawn+st.Deferred || st.Limit != limit {
				bad("the stats do not add up")
			}
			if bits.OnesCount8(st.RedrawnSet) != st.Redrawn || bits.OnesCount8(st.DeferredSet) != st.Deferred || bits.OnesCount8(st.ForcedSet) != st.Forced ||
				st.ForcedSet&^st.RedrawnSet != 0 || st.RedrawnSet&st.DeferredSet != 0 {
				bad("the sets and the counts disagree")
			}
			if limit > 0 && st.Redrawn-st.Forced > limit {
				bad("%d drawn inside the limit", st.Redrawn-st.Forced)
			}
			// A map is read with the matrix it was drawn with.
			if !sc.sunHeld && (sc.vp[maskSun] != one.r.lastLightVP || sc.radius != one.r.shadowRadius) {
				bad("the frame block holds the frame's own sun matrix and the sun's map was drawn with another")
			}
			if !sc.skyHeld && sc.vp[maskSky] != one.r.lastRainVP {
				bad("the lights block holds the frame's own sky matrix and the sky map was drawn with another")
			}
			if sun, sky := one.r.shadowMatrices(); sun != sc.vp[maskSun] || sky != sc.vp[maskSky] {
				bad("shadowMatrices are not the ones the maps were drawn with")
			}
			keeps := uint8(0)
			if keepSun {
				keeps |= setSun
			}
			if keepSky {
				keeps |= setSky
			}
			if keeps&^st.DeferredSet != 0 {
				bad("a map an earlier Render of the Begin holds [%s] was not kept", ShadowPassNames(keeps))
			}
			if keeps != 0 {
				kept++
				if st.OldestDeferred > st.MaxWait {
					keptOver++ // (the limit went up or off since the first Render: see the review note)
				}
			}
			if st.Deferred > 0 {
				deferredRenders++
			}
			for p := 0; p < shadowPasses; p++ {
				bit := uint8(1) << p
				switch {
				case st.DeferredSet&bit == 0:
					waited[p] = 0
				case keeps&bit == 0:
					waited[p]++
					if waited[p] > st.MaxWait {
						bad("pass %s put off %d Renders in a row that could have drawn it", ShadowPassNames(bit), waited[p])
					}
				}
			}
			drawnIn |= st.RedrawnSet
			deferredIn = st.DeferredSet
		}
		one.q.Submit(enc.Finish())
		for p := 0; p < shadowPasses; p++ {
			bit := uint8(1) << p
			if deferredIn&bit != 0 && drawnIn&bit == 0 {
				begins[p]++
				maxBegins = max(maxBegins, begins[p])
				if begins[p] > shadowPasses-1 {
					t.Errorf("Begin %d: pass %s has been put off through %d Begins in a row", f, ShadowPassNames(bit), begins[p])
				}
			} else {
				begins[p] = 0
			}
		}
		for k := 0; k < n; k++ {
			a, b := one.pixelsOf(tOne[k].tex), each.pixelsOf(tEach[k].tex)
			if !bytes.Equal(a, b) {
				d, worst := pixelDiff(a, b, 0)
				t.Errorf("Begin %d, target %d of %d: one encoder for the Begin and an encoder for each Render differ in %d pixels (by up to %d)", f, k+1, n, d, worst)
			}
		}
	}
	t.Logf("%d Renders of %d Begins, %d with a deferred pass, %d that kept a map an earlier Render of the Begin held (%d of them with OldestDeferred past MaxWait); longest run of Begins a pass was put off through: %d",
		renders, beginsOfWalk, deferredRenders, kept, keptOver, maxBegins)
	if kept < 20 {
		t.Errorf("only %d Renders kept a held map: the walk does not exercise it", kept)
	}
}

// The allocations of a Begin with two Renders under a limit, a walking
// camera and a skinned caster: the second Render keeps the maps the first
// holds and writes their matrices again. None, over 24 Begins counted
// whole (not a mean).
func TestReviewG313R2HeldTwoRendersAllocs(t *testing.T) {
	t.Cleanup(swapGPUSkinning(true))
	s := newBudgetScene(t)
	s.r.ModelMaterials = true
	s.r.SetShadowBudget(1)
	m, err := s.r.BuildModel(skinnedBarDoc())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Release)
	_, view2, dview2, release := drawTargets(s.dev, cacheW, cacheW)
	t.Cleanup(release)
	f, keptSun, keptSky := 0, 0, 0
	frame := func() {
		f++
		bend(m, 0.05*float32(f%20))
		d := core.V3(0.83*float32(f%40), 0, 0)
		s.area = d
		s.beginFrom(s.eye.Add(d), d)
		s.field()
		s.slabs([MaxSpotShadows]int{f, f, f, f})
		m.Draw(s.r, core.Mat4Translate(core.V3(budgetLampX[1]+2, 0, 0)).Mul(core.Mat4Scale(core.V3(2, 2, 2))))
		enc := s.dev.CreateCommandEncoder()
		if err := s.r.Render(enc, s.view, s.dview, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		sun, sky := s.r.sc.sunHeld, s.r.sc.skyHeld
		if err := s.r.Render(enc, view2, dview2, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		st := s.r.ShadowStats()
		if sun && st.DeferredSet&setSun != 0 {
			keptSun++
		}
		if sky && st.DeferredSet&setSky != 0 {
			keptSky++
		}
		s.q.Submit(enc.Finish())
	}
	for i := 0; i < 6; i++ {
		frame()
	}
	const span = 24
	allocs := testing.AllocsPerRun(1, func() {
		keptSun, keptSky = 0, 0
		for i := 0; i < span; i++ {
			frame()
		}
	})
	t.Logf("%d Begins of two Renders under a limit of 1: %.0f allocs; the second Render kept a held sun's map in %d and a held sky map in %d", span, allocs, keptSun, keptSky)
	if keptSun < span/4 || keptSky < span/4 {
		t.Fatalf("the second Render kept a held sun's map in %d Begins and a held sky map in %d of %d: the measure is not of kept maps", keptSun, keptSky, span)
	}
	if allocs > span*budget3DAnimated {
		t.Errorf("%.0f allocations in %d Begins of two Renders, budget %d a frame", allocs, span, budget3DAnimated)
	}
}

// Who owns Post's sun matrix, through the calls an application makes (the
// renderer's Render, then Post.Render) under a limit that holds both maps:
// with UseShadow and UseSunShadow both called every frame the matrix is
// the caller's of that frame and the sky map's the one the renderer holds;
// with UseShadow alone again it is the renderer's held one and the map the
// renderer's; after UseShadow(nil) Render takes nothing. (The fix round's
// TestPostSunShadowOwner calls syncShadowMatrices on a Post that is never
// rendered.)
func TestReviewG313R2PostOwnerThroughRender(t *testing.T) {
	s, post := reviewPostScene(t)
	s.r.SetShadowBudget(1)
	tex := s.dev.CreateShadowMap(64)
	foreign := tex.CreateView()
	t.Cleanup(func() { foreign.Release(); tex.Release() })
	frame := func(f int, use func()) (sun, sky core.Mat4, heldSun, heldSky bool) {
		d := core.V3(0.83*float32(f), 0, 0)
		s.area = d
		eye := s.eye.Add(d)
		post.Projection = core.Mat4Perspective(0.9, 1, 0.5, 200)
		post.View = core.Mat4LookAt(eye, d, core.V3(0, 1, 0))
		s.beginFrom(eye, d)
		s.field()
		s.slabs([MaxSpotShadows]int{f, f, f, f})
		use()
		s.postFrame(post)
		sun, sky = s.r.shadowMatrices()
		return sun, sky, s.r.sc.sunHeld, s.r.sc.skyHeld
	}
	f := 0
	// Both, every frame.
	heldSky := 0
	for ; f < 12; f++ {
		var mine core.Mat4
		mine[0], mine[5], mine[10], mine[12], mine[15] = 0.02, 0.02, 0.01, 0.01*float32(f), 1
		_, sky, _, hs := frame(f, func() { post.UseShadow(s.r); post.UseSunShadow(foreign, mine) })
		if post.shadowView != foreign || post.lightVP != mine {
			t.Errorf("frame %d: UseShadow then UseSunShadow: Post.Render left another sun map or matrix than the caller's", f)
		}
		if post.rainVP != sky {
			t.Errorf("frame %d: the sky map's matrix is not the one the renderer reads its map with", f)
		}
		if hs && sky != s.r.lastRainVP {
			heldSky++
		}
	}
	if heldSky < 3 {
		t.Fatalf("the sky map was held in %d frames", heldSky)
	}
	// UseShadow alone: the renderer's again, the held one in a held frame.
	heldSun := 0
	for ; f < 24; f++ {
		sun, sky, hs, _ := frame(f, func() { post.UseShadow(s.r) })
		if post.shadowView != s.r.shadowView || post.lightVP != sun || post.rainVP != sky {
			t.Errorf("frame %d: UseShadow alone: Post's sun map or matrices are not the renderer's", f)
		}
		if hs && sun != s.r.lastLightVP {
			heldSun++
		}
	}
	if heldSun < 3 {
		t.Fatalf("the sun's map was held in %d frames", heldSun)
	}
	// UseSunShadow first, UseShadow after it: the renderer's.
	sun, _, _, _ := frame(f, func() { post.UseSunShadow(foreign, core.Mat4Identity()); post.UseShadow(s.r) })
	f++
	if post.shadowView != s.r.shadowView || post.lightVP != sun {
		t.Error("UseSunShadow then UseShadow: Post's sun map and matrix are not the renderer's")
	}
	// No renderer: Render takes nothing.
	before := post.lightVP
	frame(f, func() { post.UseShadow(nil) })
	if post.shadowView != nil || post.lightVP != before || post.sunFrom != nil {
		t.Error("UseShadow(nil): Post.Render still took a matrix or kept a map")
	}
}

// The one case in which a later Render of a Begin draws a pass an earlier
// one holds: the earlier Render's encoder was thrown away and the maps
// declared lost. Both held matrices are then written back, the sky map's
// too (TestShadowBudgetTwoRenders has no sky map: with the sky map's
// matrix left held it passes). The picture is the unlimited renderer's.
func TestReviewG313R2LostEncoderWritesBothBack(t *testing.T) {
	queue := func(s *cacheScene, f int) {
		d := core.V3(0.83*float32(f), 0, 0)
		s.area = d
		s.beginFrom(s.eye.Add(d), d)
		s.field()
		s.slabs([MaxSpotShadows]int{f, f, f, f})
	}
	s, ref := newBudgetScene(t), newBudgetScene(t)
	s.r.SetShadowBudget(1)
	checked := 0
	for f := 0; f < 16 && checked < 3; f++ {
		queue(s, f)
		enc := s.dev.CreateCommandEncoder()
		if err := s.r.Render(enc, s.view, s.dview, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		if !s.r.sc.sunHeld || !s.r.sc.skyHeld {
			s.q.Submit(enc.Finish())
			continue
		}
		// Both maps are held with matrices of their own: drop the encoder.
		enc.Finish()
		s.r.InvalidateShadows()
		s.shoot()
		st := s.r.ShadowStats()
		if st.Redrawn != st.Passes || s.r.sc.sunHeld || s.r.sc.skyHeld {
			t.Errorf("frame %d, after InvalidateShadows: %v, want every pass drawn and no matrix held", f, st)
		}
		queue(ref, f)
		ref.shoot()
		got, want := s.pix[len(s.pix)-1], ref.pix[len(ref.pix)-1]
		if n, worst := pixelDiff(got, want, 0); n > 0 {
			t.Errorf("frame %d: after a lost encoder the picture differs from the unlimited one in %d pixels (by up to %d): a held matrix was left in a block", f, n, worst)
		}
		checked++
	}
	if checked < 3 {
		t.Fatalf("both maps were held in %d frames", checked)
	}
}

// Two views share one renderer under a limit, a Begin each in turn, each
// with a sun volume of its own (shadowcache.go: "a renderer serving two
// cameras"; docs/3d.md said then: "views with a Begin each take turns at
// the sun's map as its volume changes hands", a sentence 2711338 took
// out). View A's volume holds nothing that
// moves; view B's holds two lamps with a slab moving under each, so three
// passes are dirty in B's Renders and two in A's whenever the map is A's.
//
// A pass's wait is counted in Renders in a row, and a Render that finds
// the map clean ends the row: A's Render finds the sun's map (A's volume)
// clean and sets the wait back to nothing, so in B's Render the sun's pass
// is always the youngest of the three and is put off, every time. View B
// reads the sun's map with A's volume for good: the bound of MaxWait
// Renders does not protect it, and the stats never show a wait over 1.
func TestReviewG313R2TwoViewsOneStarves(t *testing.T) {
	dry := func(s *cacheScene) *cacheScene {
		fs := s.r.FrameSettingsOf()
		fs.Wetness = 0 // no sky map
		s.r.SetFrameSettings(fs)
		return s
	}
	s, ref := dry(newBudgetScene(t)), dry(newBudgetScene(t))
	s.r.SetShadowBudget(1)
	volumes := [2]core.Vec3{{X: -12}, {X: 12}} // A over lamps 0 and 1, B over lamps 2 and 3
	queue := func(c *cacheScene, f int) {
		view := f % 2
		c.area, c.radius = volumes[view], 8
		look := volumes[view]
		c.beginFrom(c.eye.Add(look), look)
		c.field()
		c.slab(2, f)
		c.slab(3, f)
	}
	const begins = 80
	var sunDrawn [2]int
	stale, run, longest, oldest, maxWait := 0, 0, 0, 0, 0
	for f := 0; f < begins; f++ {
		view := f % 2
		queue(s, f)
		if f == begins-1 {
			s.shoot() // view B's last picture
		} else {
			s.render()
		}
		st := s.r.ShadowStats()
		if st.RedrawnSet&setSun != 0 {
			sunDrawn[view]++
		}
		if view == 1 && f >= 8 {
			if s.r.sc.vp[maskSun] != s.r.lastLightVP {
				stale++
				run++
				longest = max(longest, run)
			} else {
				run = 0
			}
			oldest, maxWait = max(oldest, st.OldestDeferred), st.MaxWait
		}
	}
	queue(ref, begins-1)
	ref.shoot()
	off, _ := pixelDiff(s.pix[0], ref.pix[0], 8)
	t.Logf("%d Begins, the views in turn, limit 1: the sun's pass drawn %d times for view A and %d for view B; after the first 8, view B read the sun's map with A's volume in %d of %d of its Renders, %d in a row at the longest; the stats' longest wait was %d of at most %d; view B's last picture is %d pixels off the unlimited one (of %d)",
		begins, sunDrawn[0], sunDrawn[1], stale, (begins-8)/2, longest, oldest, maxWait, off, cacheW*cacheW)
	if longest > maxWait+1 {
		t.Errorf("view B read the sun's map with the other view's volume through %d of its Renders in a row, under a bound of %d Renders (ShadowStats.MaxWait); the stats' longest wait was %d", longest, maxWait, oldest)
	}
}

// ---------------------------------------------------------------------
// Round 3: bd5b87b (a Render that finds a pass clean keeps its wait).
// ---------------------------------------------------------------------

// Several views share one renderer under a limit, a Begin each, each with
// a sun volume and a camera of its own, and something moves under every
// lamp, so every pass is dirty in every Render. shadowbudget.go and
// docs/3d.md said of every such view, until 2711338, that it "is put off
// by at most MaxWait of its own Renders, then has it drawn"; they say it
// now of the case where the other view's Render finds the map clean.
//
// With every pass dirty the passes are drawn in turn, and the order of the
// turns repeats. Where its period is a multiple of the views' own cycle
// the sun's turn falls on the same view every time, and the others never
// have the map drawn for them; the sky map's likewise. The wait says
// nothing of it: the pass is drawn on time, for another view. (Round 2's
// test, which passes since bd5b87b, is the case where the other view finds
// the map clean; this is the case where it does not. It fails the same
// with the wait cleared at a clean Render, as before bd5b87b: that commit
// did not make it.)
func TestReviewG313R3ViewsInTurn(t *testing.T) {
	volumes := map[byte]core.Vec3{'A': {X: -3}, 'B': {X: 3}, 'C': {Z: 3}}
	// (Adapted after round 3. As written every case had to take turns,
	// and four of the six did not: the review's finding. Its smallest
	// answer was taken: shadowbudget.go and docs/3d.md no longer promise
	// views a turn, and say which of these cases starve. So each case now
	// says what the review saw, and the test fails when a case comes out
	// the other way, either way: a renderer that learns to give views
	// their turn has the docs' sentence and these marks to change with
	// it.)
	type config struct {
		order   string // the views' Begins, over and over
		limit   int
		wet     bool // with the sky map: six passes, else five
		starves bool // a view never has a map drawn for it (the review, and the docs)
	}
	// (Six of the twelve cases of two orders more, limits 1 and 2, with and
	// without the sky map; the other six came out alike in the review: the
	// views starve wherever the turn is a multiple of their cycle.)
	configs := []config{
		{"AB", 1, true, true},   // a turn every 6 Renders: one view never has the sun's map, the other never the sky map
		{"AB", 1, false, false}, // every 5: turns
		{"AB", 2, true, false},  // every 3: turns
		{"AB", 2, false, true},  // every 2 here: one view never
		{"AAB", 1, true, true},  // every 6, the cycle 3: B never
		{"ABC", 2, true, true},  // every 3, the cycle 3: two views never
	}
	const renders, warm = 72, 12
	starved := 0
	for _, c := range configs {
		before := starved
		s := newBudgetScene(t)
		fs := s.r.FrameSettingsOf()
		if !c.wet {
			fs.Wetness = 0
		}
		s.r.SetFrameSettings(fs)
		s.r.SetShadowBudget(c.limit)
		maps := []int{maskSun}
		if c.wet {
			maps = append(maps, maskSky)
		}
		type tally struct{ drawn, run, longest int }
		got := map[byte]*[shadowPasses]tally{}
		maxWait, passes := 0, 0
		for f := 0; f < renders; f++ {
			view := c.order[f%len(c.order)]
			if got[view] == nil {
				got[view] = &[shadowPasses]tally{}
			}
			at := volumes[view]
			s.area = at
			s.beginFrom(s.eye.Add(at), at)
			s.field()
			s.slabs([MaxSpotShadows]int{f, f, f, f})
			s.render()
			st := s.r.ShadowStats()
			maxWait, passes = st.MaxWait, st.Passes
			if st.Reused != 0 && f > 0 {
				t.Fatalf("%s, limit %d: Render %d found a pass clean: the case is not of every pass dirty: %v", c.order, c.limit, f, st)
			}
			// (Round 4.) The stats show nothing of a view that starves:
			// no wait is past the bound in any Render of any case.
			if st.OldestDeferred > st.MaxWait {
				t.Errorf("%s, limit %d: Render %d: OldestDeferred past MaxWait: %v", c.order, c.limit, f, st)
			}
			if f < warm {
				continue
			}
			want := [shadowPasses]core.Mat4{maskSun: s.r.lastLightVP, maskSky: s.r.lastRainVP}
			for _, p := range maps {
				ty := &got[view][p]
				if st.RedrawnSet&(1<<p) != 0 {
					ty.drawn++
				}
				if s.r.sc.vp[p] != want[p] {
					ty.run++
					ty.longest = max(ty.longest, ty.run)
				} else {
					ty.run = 0
				}
			}
		}
		line := ""
		for _, view := range []byte("ABC") {
			g := got[view]
			if g == nil {
				continue
			}
			for _, p := range maps {
				ty := g[p]
				line += fmt.Sprintf(" %c/%s drawn %d, stale for %d of its Renders in a row;", view, ShadowPassNames(1<<p), ty.drawn, ty.longest)
				if ty.longest > maxWait {
					starved++
					t.Logf("views %s, limit %d, %d passes: view %c read the %s map of another view through %d of its own Renders in a row (it was drawn for it %d times in %d Renders), under a bound of %d",
						c.order, c.limit, passes, view, map[int]string{maskSun: "sun's", maskSky: "sky"}[p], ty.longest, ty.drawn, renders-warm, maxWait)
				}
			}
		}
		t.Logf("views %-3s limit %d, %d passes (MaxWait %d):%s", c.order, c.limit, passes, maxWait, line)
		if got := starved > before; got != c.starves {
			t.Errorf("views %s, limit %d, %d passes: a view left without its map: %v; the docs (docs/3d.md, shadowbudget.go) and this case say %v", c.order, c.limit, passes, got, c.starves)
		}
	}
	if starved == 0 {
		t.Log("no view was left without its map in any of the cases")
	}
}

// What keeping the wait across a clean Render costs one view. Passes come
// clean by themselves here as often as they can: every lamp's slab hops
// between two places and the camera between two places a few texels
// apart, at random, so a pass that was put off often finds its map right
// again without having been drawn, keeps its wait, and is dirty again
// later. Held in every Render after the first, under limits of 1, 2 and 3:
// nothing is forced, so no Render draws more passes than the limit; no
// wait is past MaxWait; and the passes that kept a wait while clean are
// counted, to say the walk does what it is for. Then everything stands
// still and the picture is the unlimited renderer's within MaxWait
// Renders.
func TestReviewG313R3KeptWaitStaysInsideTheLimit(t *testing.T) {
	for _, limit := range []int{1, 2, 3} {
		rng := rand.New(rand.NewSource(int64(31300 + limit)))
		s, ref := newBudgetScene(t), newBudgetScene(t)
		s.r.SetShadowBudget(limit)
		var steps [MaxSpotShadows]int
		camera := 0
		queue := func(c *cacheScene) {
			d := core.V3(0.83*float32(camera), 0, 0)
			c.area = d
			c.beginFrom(c.eye.Add(d), d)
			c.field()
			c.slabs(steps)
		}
		keptClean, deferred, most := 0, 0, 0
		const renders = 240
		for f := 0; f < renders; f++ {
			for k := range steps {
				if rng.Intn(2) == 0 {
					steps[k] ^= 1 // there and back
				}
			}
			if rng.Intn(3) == 0 {
				camera ^= 1
			}
			queue(s)
			s.render()
			st := s.r.ShadowStats()
			if f == 0 {
				continue
			}
			most = max(most, st.Redrawn)
			if st.Forced != 0 || st.Redrawn > limit {
				t.Errorf("limit %d, Render %d: %d passes drawn, %d of them outside the limit: %v", limit, f, st.Redrawn, st.Forced, st)
			}
			if st.OldestDeferred > st.MaxWait || st.Passes != st.Reused+st.Redrawn+st.Deferred {
				t.Errorf("limit %d, Render %d: %v", limit, f, st)
			}
			deferred += st.Deferred
			for p := 0; p < shadowPasses; p++ {
				bit := uint8(1) << p
				if (st.RedrawnSet|st.DeferredSet)&bit == 0 && s.r.sc.age[p] > 0 {
					keptClean++ // clean, with a wait kept
				}
			}
		}
		// Standing still.
		var st ShadowStats
		for i := 0; i <= s.r.ShadowStats().MaxWait; i++ {
			queue(s)
			s.render()
			st = s.r.ShadowStats()
			if st.Forced != 0 {
				t.Errorf("limit %d, standing still: %v", limit, st)
			}
		}
		queue(s)
		s.shoot()
		if st := s.r.ShadowStats(); st.Redrawn != 0 || st.Deferred != 0 {
			t.Errorf("limit %d: still drawing after standing still for MaxWait+1 Renders: %v", limit, st)
		}
		queue(ref)
		ref.shoot()
		if n, worst := pixelDiff(s.pix[0], ref.pix[0], 0); n > 0 {
			t.Errorf("limit %d: caught up, the picture differs from the unlimited one in %d pixels (by up to %d)", limit, n, worst)
		}
		t.Logf("limit %d: %d Renders, %d passes put off, %d times a pass was clean with a wait kept; the most passes drawn in a Render: %d", limit, renders, deferred, keptClean, most)
		if keptClean < renders/8 {
			t.Errorf("limit %d: a pass was clean with a wait kept only %d times: the walk does not exercise it", limit, keptClean)
		}
	}
}

// ---------------------------------------------------------------------
// Round 4: 2711338 (the docs no longer promise views a turn).
// ---------------------------------------------------------------------

// What docs/3d.md and shadowbudget.go say now of the view that starves:
// it "reads that view's volume (old map, old matrix: its shadows are
// right where that volume covers them) and never its own, and
// OldestDeferred shows nothing, because the pass is drawn on time".
//
// Two views, A and B, a Begin each in turn, no sky map, a limit of 2: the
// case of five passes in which the sun's map is never drawn for A
// (TestReviewG313R3ViewsInTurn). Beside it a renderer under the same
// limit whose camera goes the same way but whose sun volume is B's in
// every Begin. Every pass is dirty in every Render of both, so both draw
// the same passes in the same Renders. In A's Renders the first reads the
// sun's map with B's matrix, held, and its picture is the second's bit
// for bit: A sees what a view with B's volume sees, no more and no less.
// In no Render of either is OldestDeferred past MaxWait.
func TestReviewG313R4StarvedViewReadsTheOtherVolume(t *testing.T) {
	volumes := [2]core.Vec3{{X: -3}, {X: 3}} // A, B
	two, one := newBudgetScene(t), newBudgetScene(t)
	for _, s := range []*cacheScene{two, one} {
		fs := s.r.FrameSettingsOf()
		fs.Wetness = 0
		s.r.SetFrameSettings(fs)
		s.r.SetShadowBudget(2)
	}
	queue := func(s *cacheScene, f int, area core.Vec3) {
		at := volumes[f%2]
		s.area = area
		s.beginFrom(s.eye.Add(at), at)
		s.field()
		s.slabs([MaxSpotShadows]int{f, f, f, f})
		s.render()
	}
	const renders, warm = 40, 12
	var wantB core.Mat4
	compared, differs, oldest := 0, 0, 0
	for f := 0; f < renders; f++ {
		view := f % 2
		queue(two, f, volumes[view])
		queue(one, f, volumes[1])
		st, ref := two.r.ShadowStats(), one.r.ShadowStats()
		if st.OldestDeferred > st.MaxWait || ref.OldestDeferred > ref.MaxWait {
			t.Errorf("Render %d: OldestDeferred past MaxWait: %v; %v", f, st, ref)
		}
		oldest = max(oldest, st.OldestDeferred)
		if view == 1 {
			wantB = two.r.lastLightVP
			if one.r.lastLightVP != wantB {
				t.Fatalf("Render %d: the second renderer's sun volume is not view B's", f)
			}
		}
		if f < warm {
			continue
		}
		if st.RedrawnSet != ref.RedrawnSet || st.DeferredSet != ref.DeferredSet || st.Reused != 0 || ref.Reused != 0 {
			t.Fatalf("Render %d: the two renderers did not draw the same passes: %v; %v", f, st, ref)
		}
		if view == 1 {
			continue
		}
		// View A's Render.
		if two.r.lastLightVP == wantB {
			t.Fatalf("Render %d: the views' sun volumes are the same: nothing is held", f)
		}
		held, _ := two.r.shadowMatrices()
		if st.DeferredSet&(1<<maskSun) == 0 || two.r.sc.vp[maskSun] != wantB || held != wantB {
			t.Errorf("Render %d (view A): the sun's map is not view B's, read with B's matrix: %v", f, st)
		}
		compared++
		if n, worst := pixelDiff(two.pixels(), one.pixels(), 0); n > 0 {
			differs++
			t.Errorf("Render %d (view A): the picture differs from that of a view with B's sun volume in %d pixels (by up to %d)", f, n, worst)
		}
	}
	// And the volume matters to the picture: A with its own volume, from
	// a renderer with no limit, is another picture (else the comparison
	// above says nothing).
	own := newBudgetScene(t)
	fs := own.r.FrameSettingsOf()
	fs.Wetness = 0
	own.r.SetFrameSettings(fs)
	last := renders - 2 // view A's last Render
	queue(own, last, volumes[0])
	queue(two, last, volumes[0])
	n, worst := pixelDiff(two.pixels(), own.pixels(), 0)
	t.Logf("%d of view A's Renders compared, %d differ from a view with B's volume; the longest wait the stats showed: %d of at most %d; against A's own volume with no limit the starved picture differs in %d pixels (by up to %d)",
		compared, differs, oldest, two.r.ShadowStats().MaxWait, n, worst)
}
