//go:build !js

package render

import (
	"bytes"
	"crypto/sha256"
	"fmt"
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
