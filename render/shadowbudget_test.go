//go:build !js

package render

import (
	"bytes"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// budgetLampX is where the budget scene's four lamps hang, 8 m up and 10 m
// apart: each one's volume (a square 9.6 m wide on the floor) holds its
// own patch and none of its neighbours'.
var budgetLampX = [MaxSpotShadows]float32{-15, -5, 5, 15}

// The sets the tests name.
const (
	setSun = uint8(1) << ShadowPassSun
	setSky = uint8(1) << ShadowPassSky
	setAll = uint8(1)<<shadowPasses - 1
)

func setSpot(k int) uint8 { return 1 << (ShadowPassSpot + k) }

// newBudgetScene is the cache scene with four shadow-casting lamps side by
// side, so with the sun and the sky map a frame has six depth passes.
func newBudgetScene(t *testing.T) *cacheScene {
	s := newCacheScene(t)
	s.spots = s.spots[:0]
	for _, x := range budgetLampX {
		s.spots = append(s.spots, SpotLight{Pos: core.V3(x, 8, 0), Dir: core.V3(0, -1, 0), Color: RGBA{R: 1, G: 1, B: 1, A: 1},
			Energy: 60, Range: 20, Angle: 0.5, Shadow: true})
	}
	s.eye, s.radius = core.V3(0, 26, 30), 26
	return s
}

// field queues the floor and a row of cubes under each lamp.
func (s *cacheScene) field() {
	cube := s.r.CubeMesh()
	s.r.DrawMaterial(cube, core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(80, 1, 60))), s.grey)
	for _, x := range budgetLampX {
		for i := 0; i < 6; i++ {
			at := core.V3(x-2.5+float32(i), 0.4, float32(i%3)*1.6-2.4)
			s.r.DrawMaterial(cube, core.Mat4Translate(at).Mul(core.Mat4Scale(core.V3(0.5, 0.8, 0.5))), s.grey)
		}
	}
}

// slab queues a slab hanging under lamp k alone, at a place that depends
// on step: inside the sun's volume and the sky map's too.
func (s *cacheScene) slab(k, step int) {
	x := budgetLampX[k] + 1.5*math32.Sin(float32(step)*0.9)
	s.r.DrawMaterial(s.r.CubeMesh(), core.Mat4Translate(core.V3(x, 3, 0.5)).Mul(core.Mat4Scale(core.V3(1, 0.2, 1))), s.red)
}

// slabs queues one slab under every lamp.
func (s *cacheScene) slabs(steps [MaxSpotShadows]int) {
	for k, step := range steps {
		s.slab(k, step)
	}
}

// A static frame redraws no depth pass; a caster moving under one lamp
// redraws the passes whose volume holds it and no other; a lamp that
// changes redraws its own pass alone, and so does the sun. Every picture
// is the one a renderer that draws every pass every frame makes.
func TestShadowStatsInvalidation(t *testing.T) {
	type step struct {
		name  string
		do    func(s *cacheScene, steps *[MaxSpotShadows]int)
		drawn uint8
	}
	steps := []step{
		{"the first frame", func(*cacheScene, *[MaxSpotShadows]int) {}, setAll},
		{"nothing changed", func(*cacheScene, *[MaxSpotShadows]int) {}, 0},
		{"the slab under lamp 2 moved", func(_ *cacheScene, at *[MaxSpotShadows]int) { at[2]++ }, setSun | setSpot(2) | setSky},
		{"nothing changed again", func(*cacheScene, *[MaxSpotShadows]int) {}, 0},
		{"the slabs under lamps 0 and 3 moved", func(_ *cacheScene, at *[MaxSpotShadows]int) { at[0]++; at[3]++ }, setSun | setSpot(0) | setSpot(3) | setSky},
		{"lamp 1 moved", func(s *cacheScene, _ *[MaxSpotShadows]int) { s.spots[1].Pos.Z = 0.7 }, setSpot(1)},
		{"lamp 3 turned", func(s *cacheScene, _ *[MaxSpotShadows]int) { s.spots[3].Dir = core.V3(0.1, -1, 0) }, setSpot(3)},
		{"the sun moved", func(s *cacheScene, _ *[MaxSpotShadows]int) { s.sun = core.V3(0.3, -1, -0.5) }, setSun},
		{"nothing changed at the end", func(*cacheScene, *[MaxSpotShadows]int) {}, 0},
	}
	run := func(everyPass bool) (*cacheScene, []ShadowStats) {
		s := newBudgetScene(t)
		s.r.noShadowCache = everyPass
		var at [MaxSpotShadows]int
		var stats []ShadowStats
		for _, st := range steps {
			st.do(s, &at)
			s.begin()
			s.field()
			s.slabs(at)
			s.shoot()
			stats = append(stats, s.r.ShadowStats())
		}
		return s, stats
	}
	plain, _ := run(true)
	cached, stats := run(false)
	for i, st := range steps {
		got := stats[i]
		t.Logf("%-36s %v", st.name+":", got)
		if got.Passes != shadowPasses || got.Reused+got.Redrawn+got.Deferred != got.Passes {
			t.Errorf("%s: %d passes (%d reused, %d redrawn, %d deferred), want %d that add up", st.name, got.Passes, got.Reused, got.Redrawn, got.Deferred, shadowPasses)
		}
		if got.RedrawnSet != st.drawn {
			t.Errorf("%s: redrew [%s], want [%s]", st.name, ShadowPassNames(got.RedrawnSet), ShadowPassNames(st.drawn))
		}
		if got.Deferred != 0 || got.Forced != 0 || got.Limit != 0 || got.MaxWait != 0 {
			t.Errorf("%s: without a limit: %+v", st.name, got)
		}
		if st.drawn == 0 && (got.Draws != 0 || got.DrawsLeft == 0 || got.Reused != shadowPasses) {
			t.Errorf("%s: a static frame recorded %d depth draws and left %d (reused %d passes)", st.name, got.Draws, got.DrawsLeft, got.Reused)
		}
		if !bytes.Equal(plain.pix[i], cached.pix[i]) {
			n, worst := pixelDiff(plain.pix[i], cached.pix[i], 0)
			t.Errorf("%s: the picture differs from every pass drawn in %d pixels (by up to %d)", st.name, n, worst)
		}
	}
}

// With a limit of n and six dirty passes a Render draws exactly n of them,
// the longest-waiting first; no pass is put off more than ceil(6/n) − 1
// Renders in a row; and once the casters stand still the maps catch up
// within that many Renders, to the picture a renderer without a limit
// shows.
func TestShadowBudget(t *testing.T) {
	const moving = 13 // the slabs move in frames 1…moving
	for limit := 1; limit <= shadowPasses; limit++ {
		wait := (shadowPasses+limit-1)/limit - 1
		ref, s := newBudgetScene(t), newBudgetScene(t)
		s.r.SetShadowBudget(limit)
		if s.r.ShadowBudget() != limit {
			t.Fatalf("ShadowBudget() = %d, want %d", s.r.ShadowBudget(), limit)
		}
		frame := func(s *cacheScene, f int) ShadowStats {
			at := min(f, moving)
			s.begin()
			s.field()
			s.slabs([MaxSpotShadows]int{at, at, at, at})
			s.shoot()
			return s.r.ShadowStats()
		}
		var last [shadowPasses]int // the frame each pass was drawn in last
		order := ""
		lagged := false
		for f := 0; f <= moving+wait+1; f++ {
			frame(ref, f)
			st := frame(s, f)
			if st.Limit != limit || st.MaxWait != wait || st.Passes != shadowPasses {
				t.Fatalf("limit %d, frame %d: %+v, want limit %d, at most %d waits, %d passes", limit, f, st, limit, wait, shadowPasses)
			}
			if st.OldestDeferred > st.MaxWait {
				t.Errorf("limit %d, frame %d: a pass has waited %d Renders, the bound is %d", limit, f, st.OldestDeferred, st.MaxWait)
			}
			for p := 0; p < shadowPasses; p++ {
				if st.RedrawnSet&(1<<p) != 0 {
					last[p] = f
				} else if f <= moving && f-last[p] > wait {
					t.Errorf("limit %d, frame %d: pass %s was last drawn in frame %d, more than %d Renders ago", limit, f, ShadowPassNames(1<<p), last[p], wait)
				}
			}
			switch {
			case f == 0:
				// Nothing holds anything yet: every pass is forced.
				if st.Redrawn != shadowPasses || st.Forced != shadowPasses || st.ForcedSet != setAll {
					t.Errorf("limit %d, the first frame: %v, want every pass forced", limit, st)
				}
			case f <= moving:
				if st.Redrawn != limit || st.Forced != 0 || st.Deferred != shadowPasses-limit || st.Reused != 0 {
					t.Errorf("limit %d, frame %d: %v, want exactly %d redrawn and %d deferred", limit, f, st, limit, shadowPasses-limit)
				}
				if st.Deferred > 0 && st.DrawsLeft == 0 {
					t.Errorf("limit %d, frame %d: deferred passes left no draws: %v", limit, f, st)
				}
				order += ShadowPassNames(st.RedrawnSet)
				lagged = lagged || !bytes.Equal(ref.pix[f], s.pix[f])
			case f < moving+wait:
				if st.Redrawn > limit || st.Forced != 0 {
					t.Errorf("limit %d, frame %d (catching up): %v", limit, f, st)
				}
			case f == moving+wait:
				if st.Deferred != 0 {
					t.Errorf("limit %d: %d passes still deferred %d Renders after the last move: %v", limit, st.Deferred, wait, st)
				}
				if !bytes.Equal(ref.pix[f], s.pix[f]) {
					n, worst := pixelDiff(ref.pix[f], s.pix[f], 0)
					t.Errorf("limit %d: caught up, the picture differs from the unlimited one in %d pixels (by up to %d)", limit, n, worst)
				}
			default:
				if st.Redrawn != 0 || st.Reused != shadowPasses {
					t.Errorf("limit %d, the frame after catching up: %v, want every pass reused", limit, st)
				}
			}
		}
		if limit < shadowPasses && !lagged {
			t.Errorf("limit %d: no frame differs from the unlimited renderer's, though passes were deferred", limit)
		}
		if limit == shadowPasses && lagged {
			t.Errorf("limit %d holds every pass: the pictures must be the unlimited renderer's", limit)
		}
		if limit == 1 {
			// The longest-waiting first, and among equals the sun's, the
			// spots' in slot order, the sky map's: a round.
			if want := "S0123KS0123KS"; order != want {
				t.Errorf("limit 1 drew %q, want %q", order, want)
			}
		}
		t.Logf("limit %d: at most %d Renders' wait; the moving frames drew %s", limit, wait, order)
	}
}

// What cannot wait is drawn outside the limit and counted as forced: a map
// that holds nothing (the first frame, InvalidateShadows, a resized map),
// a spot slot whose light changed, and a slot that comes back into use.
func TestShadowBudgetForced(t *testing.T) {
	s := newBudgetScene(t)
	s.r.SetShadowBudget(1)
	var at [MaxSpotShadows]int
	frame := func() ShadowStats {
		s.begin()
		s.field()
		s.slabs(at)
		s.shoot()
		return s.r.ShadowStats()
	}
	settle := func() {
		for i := 0; i < shadowPasses; i++ {
			frame()
		}
		if st := s.r.ShadowStats(); st.Redrawn != 0 || st.Deferred != 0 {
			t.Fatalf("not settled after %d frames: %v", shadowPasses, st)
		}
	}
	check := func(name string, st ShadowStats, forced, drawn, deferred uint8) {
		t.Helper()
		t.Logf("%-40s %v", name+":", st)
		if st.ForcedSet != forced || st.RedrawnSet != drawn || st.DeferredSet != deferred {
			t.Errorf("%s: forced [%s] redrew [%s] deferred [%s], want [%s] [%s] [%s]", name,
				ShadowPassNames(st.ForcedSet), ShadowPassNames(st.RedrawnSet), ShadowPassNames(st.DeferredSet),
				ShadowPassNames(forced), ShadowPassNames(drawn), ShadowPassNames(deferred))
		}
		if st.Redrawn-st.Forced > st.Limit {
			t.Errorf("%s: %d passes drawn within a limit of %d", name, st.Redrawn-st.Forced, st.Limit)
		}
	}
	check("the first frame", frame(), setAll, setAll, 0)
	settle()

	s.r.InvalidateShadows()
	check("after InvalidateShadows", frame(), setAll, setAll, 0)
	settle()

	// Lamp 2 moves while the slabs under lamps 0 and 1 do: its pass is
	// forced, and the limit still lets one of the others through.
	s.spots[2].Pos.Z = 0.6
	at[0]++
	at[1]++
	check("a lamp moved, two casters too", frame(), setSpot(2), setSpot(2)|setSun, setSpot(0)|setSpot(1)|setSky)
	check("the frame after", frame(), 0, setSpot(0), setSpot(1)|setSky)
	settle()

	s.r.SetShadowMapSize(1024)
	at[3]++
	check("the sun's map resized, a caster moved", frame(), setSun, setSun|setSpot(3), setSky)
	settle()

	// Lamp 3 casts no shadow for a frame (its slot is out of use), then
	// casts again over a slab that has moved meanwhile.
	s.spots[3].Shadow = false
	if st := frame(); st.Passes != shadowPasses-1 || st.Redrawn != 0 {
		t.Errorf("a lamp's shadow switched off: %v, want %d passes and none drawn", st, shadowPasses-1)
	}
	s.spots[3].Shadow = true
	at[3]++
	check("a slot back in use", frame(), setSpot(3), setSpot(3)|setSun, setSky)
}

// The bound holds when the frame's passes become fewer while some wait:
// a pass that has waited as long as the shorter bound allows is drawn
// outside the limit.
func TestShadowBudgetFewerPasses(t *testing.T) {
	s := newBudgetScene(t)
	s.r.SetShadowBudget(1)
	var at [MaxSpotShadows]int
	frame := func() ShadowStats {
		for k := range at {
			at[k]++ // every slab moves every frame
		}
		s.begin()
		s.field()
		s.slabs(at)
		s.shoot()
		st := s.r.ShadowStats()
		if st.OldestDeferred > st.MaxWait || st.Redrawn-st.Forced > st.Limit {
			t.Errorf("%v", st)
		}
		return st
	}
	frame() // all six, forced
	frame() // the sun's; five wait
	st := frame()
	if st.RedrawnSet != setSpot(0) || st.OldestDeferred != 2 || st.MaxWait != 5 {
		t.Fatalf("the third frame: %v, want lamp 0's pass drawn and the others waiting", st)
	}
	// The lamps stop casting: two passes are left, the sun's (put off
	// once) and the sky map's (twice), and the bound is one Render where it
	// was five. The limit draws the sky map's; the sun's, at the bound, is
	// drawn outside it.
	for i := range s.spots {
		s.spots[i].Shadow = false
	}
	st = frame()
	t.Log(st)
	if st.Passes != 2 || st.MaxWait != 1 || st.RedrawnSet != setSun|setSky || st.ForcedSet != setSun || st.Deferred != 0 {
		t.Errorf("with two passes left: %v, want the sky map's drawn by the limit and the sun's outside it", st)
	}
	// From there the two take turns, each put off once.
	turns := ""
	for i := 0; i < 4; i++ {
		st = frame()
		if st.Forced != 0 || st.Deferred != 1 || st.OldestDeferred != 1 {
			t.Errorf("taking turns: %v", st)
		}
		turns += ShadowPassNames(st.RedrawnSet)
	}
	if turns != "SKSK" {
		t.Errorf("the two passes drew %q, want SKSK", turns)
	}
}

// A deferred sun's map is read with the matrix it was drawn with: the
// picture is the one of the volume the map holds, to the byte, where
// reading it with the frame's own matrix (noHold) is another picture.
func TestShadowBudgetHoldsSunVolume(t *testing.T) {
	// The sun's volume moves and changes size every frame, far from the
	// slab that moves under lamp 0: two dirty passes a frame, one drawn.
	volume := func(f int) (core.Vec3, float32) {
		return core.V3(8+0.83*float32(f), 0, 0.47*float32(f)), 7 + 0.5*float32(f%3)
	}
	dry := func(s *cacheScene) *cacheScene {
		fs := s.r.FrameSettingsOf()
		fs.Wetness = 0 // no sky map: the sun's and the lamps' passes alone
		s.r.SetFrameSettings(fs)
		return s
	}
	frame := func(s *cacheScene, vol, slab int) ShadowStats {
		s.area, s.radius = volume(vol)
		s.begin()
		s.field()
		s.slab(0, slab)
		s.shoot()
		return s.r.ShadowStats()
	}
	ref, held, loose := dry(newBudgetScene(t)), dry(newBudgetScene(t)), dry(newBudgetScene(t))
	held.r.SetShadowBudget(1)
	loose.r.SetShadowBudget(1)
	loose.r.sc.noHold = true
	const frames = 9
	differs := 0
	for f := 0; f < frames; f++ {
		st := frame(held, f, f)
		frame(loose, f, f)
		// Frame 0 draws everything; then the sun's pass and lamp 0's take
		// turns, the sun's first.
		want := map[bool]uint8{true: setSun, false: setSpot(0)}[f%2 == 1]
		if f == 0 {
			want = setSun | setSpot(0) | setSpot(1) | setSpot(2) | setSpot(3)
		}
		if st.RedrawnSet != want {
			t.Fatalf("frame %d: redrew [%s], want [%s]: %v", f, ShadowPassNames(st.RedrawnSet), ShadowPassNames(want), st)
		}
		if f == 0 || f%2 == 1 {
			frame(ref, f, f) // (so that ref's shots number as the others')
			continue
		}
		// An even frame: the sun's map is the one drawn the frame before,
		// lamp 0's is fresh. The same frame with that volume, unlimited:
		frame(ref, f-1, f)
		sun, _ := held.r.shadowMatrices()
		if sun != ref.r.lastLightVP || sun == held.r.lastLightVP {
			t.Errorf("frame %d: the held matrix is not the one the sun's map was drawn with", f)
		}
		// Post's shafts read the map with the same matrix.
		var post Post
		post.UseShadow(held.r)
		if post.lightVP != held.r.lastLightVP {
			t.Fatalf("frame %d: UseShadow did not take the frame's own matrix", f)
		}
		post.syncShadowMatrices()
		if post.lightVP != sun {
			t.Errorf("frame %d: Post reads the deferred map with another matrix than the main pass", f)
		}
		if !bytes.Equal(held.pix[f], ref.pix[f]) {
			n, worst := pixelDiff(held.pix[f], ref.pix[f], 0)
			t.Errorf("frame %d: the picture with the sun's pass deferred differs from the held volume's in %d pixels (by up to %d)", f, n, worst)
		}
		// Without the hold the four frames are 92, 133, 137 and 3,428 pixels
		// off (the laptop's GPU; the held ones are 0 off, above): 50 is
		// about half the least of them.
		n, _ := pixelDiff(loose.pix[f], ref.pix[f], 8)
		t.Logf("frame %d: read with the frame's own matrix the deferred map is %d pixels off the held volume's picture", f, n)
		if n > 50 {
			differs++
		}
	}
	if differs < (frames-1)/2 {
		t.Errorf("read with the frame's own matrix, the deferred map gave the held volume's picture in all but %d frames: the test does not tell the hold apart", differs)
	}
}

// The sky map's pass can wait while the camera moves: the map is read with
// the matrix it was drawn with, so the dry patch under a roof stays under
// the roof, where the frame's own matrix would shift it with the camera.
func TestShadowBudgetHoldsSkyMap(t *testing.T) {
	setup := func(limit int, noHold bool) *cacheScene {
		s := newBudgetScene(t)
		fs := s.r.FrameSettingsOf()
		fs.Wetness = 1
		s.r.SetFrameSettings(fs)
		s.spots = s.spots[:0] // the sun's pass and the sky map's alone
		s.r.SetShadowBudget(limit)
		s.r.sc.noHold = noHold
		return s
	}
	// The camera slides sideways 3 m a frame, and the sun's volume moves
	// too: both passes are dirty every frame.
	frame := func(s *cacheScene, f int) ShadowStats {
		d := core.V3(3*float32(f), 0, 0)
		s.area = core.V3(0.31*float32(f), 0, 0)
		s.beginFrom(s.eye.Add(d), core.V3(0, 0, 0).Add(d.Scale(0.2)))
		s.r.DrawMaterial(s.r.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(80, 1, 60))), s.grey)
		// A roof over the middle of the floor.
		s.r.DrawMaterial(s.r.CubeMesh(), core.Mat4Translate(core.V3(0, 5, 0)).Mul(core.Mat4Scale(core.V3(12, 0.3, 12))), s.red)
		s.shoot()
		return s.r.ShadowStats()
	}
	ref, held, loose := setup(0, false), setup(1, false), setup(1, true)
	var heldDiff, looseDiff, deferred int
	for f := 0; f < 8; f++ {
		frame(ref, f)
		st := frame(held, f)
		frame(loose, f)
		if st.DeferredSet != setSky {
			continue // the sun's turn to wait, or the first frame
		}
		deferred++
		if _, sky := held.r.shadowMatrices(); sky == held.r.lastRainVP {
			t.Errorf("frame %d: the sky map's pass is deferred and the held matrix is the frame's own", f)
		}
		h, _ := pixelDiff(held.pix[f], ref.pix[f], 12)
		l, _ := pixelDiff(loose.pix[f], ref.pix[f], 12)
		heldDiff, looseDiff = heldDiff+h, looseDiff+l
	}
	t.Logf("%d frames with the sky map's pass deferred: %d pixels off the unlimited picture with the map's own matrix, %d with the frame's", deferred, heldDiff, looseDiff)
	if deferred < 3 {
		t.Fatalf("the sky map's pass was deferred in %d frames", deferred)
	}
	// Measured: 0 pixels off with the hold, 2,969 without, over the four
	// frames. 200 asks that the frame's own matrix be visibly wrong at all,
	// an eighth that the hold take nearly all of that away; both are far
	// from the figures, and neither is derived from anything finer.
	if looseDiff < 200 || heldDiff*8 > looseDiff {
		t.Errorf("the dry patch moved: %d pixels off with the map's own matrix, %d with the frame's", heldDiff, looseDiff)
	}
}

// unskinnedBarDoc is skinnedBarDoc's bar without its skeleton: the shape
// the skinned one has at rest.
func unskinnedBarDoc() *gltf.Document {
	doc := skinnedBarDoc()
	p := &doc.Meshes[0].Primitives[0]
	p.Joints, p.Weights = nil, nil
	doc.Nodes = doc.Nodes[:1]
	doc.Nodes[0].Skin = -1
	doc.Roots = []int{0}
	doc.Skins = nil
	return doc
}

// A figure skinned on the GPU, drawn through the material path: standing
// still it costs no depth pass, posed differently it redraws the passes
// whose volume holds it and no other (the sun's and its lamp's, not the
// other lamps', not the sky map's), and a pose written again unchanged is
// not a change. Its lamp casts its shadow: the picture is the one of the
// same bar unskinned, and every picture is the one with every pass drawn.
func TestShadowSkinnedCaster(t *testing.T) {
	t.Cleanup(swapGPUSkinning(true))
	type shot struct {
		name  string
		do    func(m *Model, at *core.Vec3)
		drawn uint8
	}
	shots := []shot{
		{"the first frame", func(*Model, *core.Vec3) {}, setAll},
		{"standing still", func(*Model, *core.Vec3) {}, 0},
		{"posed differently", func(m *Model, _ *core.Vec3) { bend(m, 0.4) }, setSun | setSpot(1)},
		{"the pose held", func(*Model, *core.Vec3) {}, 0},
		{"the same pose written again", func(m *Model, _ *core.Vec3) { bend(m, 0.4) }, 0},
		{"moved under lamp 2", func(_ *Model, at *core.Vec3) { at.X = budgetLampX[2] + 2 }, setSun | setSpot(1) | setSpot(2)},
		{"posed differently there", func(m *Model, _ *core.Vec3) { bend(m, 0.7) }, setSun | setSpot(2)},
		{"still again", func(*Model, *core.Vec3) {}, 0},
	}
	run := func(everyPass bool, doc *gltf.Document, lampShadows bool) *cacheScene {
		s := newBudgetScene(t)
		s.r.noShadowCache = everyPass
		s.r.ModelMaterials = true // the material path: lit by the lamps, in their maps
		for i := range s.spots {
			s.spots[i].Shadow = lampShadows
		}
		m, err := s.r.BuildModel(doc)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Release)
		// Two metres off lamp 1's axis, so the lamp throws its shadow
		// along the floor.
		at := core.V3(budgetLampX[1]+2, 0, 0)
		for _, sh := range shots {
			if doc.Skins != nil {
				sh.do(m, &at)
			}
			s.begin()
			s.field()
			m.Draw(s.r, core.Mat4Translate(at).Mul(core.Mat4Scale(core.V3(2, 2, 2))))
			s.shoot()
			if doc.Skins == nil {
				break // the bar at rest is all the unskinned twin shows
			}
		}
		return s
	}
	plain, cached := run(true, skinnedBarDoc(), true), run(false, skinnedBarDoc(), true)
	if len(cached.r.items) != 0 {
		t.Fatalf("the figure is not on the material path: %d plain draws", len(cached.r.items))
	}
	for i, sh := range shots {
		if got := cached.drew[i]; got != ShadowPassNames(sh.drawn) {
			t.Errorf("%s: redrew [%s], want [%s]", sh.name, got, ShadowPassNames(sh.drawn))
		}
		if !bytes.Equal(plain.pix[i], cached.pix[i]) {
			n, worst := pixelDiff(plain.pix[i], cached.pix[i], 0)
			t.Errorf("%s: the picture differs from every pass drawn in %d pixels (by up to %d)", sh.name, n, worst)
		}
	}
	t.Logf("drew %q", cached.drew)

	// The lamp's shadow of the figure: on the floor beyond it, seen from
	// the lamp, the light is gone; with the lamps' shadows off it is there.
	vp := core.Mat4Perspective(0.9, 1, 0.5, 200).Mul(core.Mat4LookAt(cached.eye, cached.look, core.V3(0, 1, 0)))
	at := func(pix []byte, p core.Vec3) float64 {
		c := vp.MulVec4(core.V4(p.X, p.Y, p.Z, 1))
		return lumAt(pix, cacheW, int((c.X/c.W*0.5+0.5)*cacheW), int((0.5-c.Y/c.W*0.5)*cacheW))
	}
	open := run(false, skinnedBarDoc(), false)
	inShadow := core.V3(budgetLampX[1]+3.2, 0, 0)
	// Measured: 90 in the lamp's shadow against 132 without (0.68; the sun
	// and the ambient light it still). 0.8 is between that and 1, no
	// shadow at all.
	if lit, dark := at(open.pix[1], inShadow), at(cached.pix[1], inShadow); dark > 0.8*lit {
		t.Errorf("the lamp casts no shadow of the skinned figure: the floor behind it reads %.0f, %.0f with the lamps' shadows off", dark, lit)
	} else {
		t.Logf("the floor behind the figure: %.0f in its lamp's shadow, %.0f with the lamps' shadows off", dark, lit)
	}
	// And it is the shadow of that shape: the bar without its skeleton
	// gives the same picture.
	rigid := run(false, unskinnedBarDoc(), true)
	if n, worst := pixelDiff(rigid.pix[0], cached.pix[1], 2); n > 0 {
		t.Errorf("the skinned bar at rest differs from the unskinned bar in %d pixels (by up to %d)", n, worst)
	}
}

// What the budget and the skinned casters add to a frame allocates
// nothing: the signatures and the choice of passes of six depth passes
// with a walking figure among the casters, and the whole frame. The camera
// walks, so the sun's volume and the sky map's move every frame and a
// frame that puts either pass off writes its held matrix over the frame's
// (shadowHold): the ordinary frame of a budget, and the write that
// allocated twice a frame while it was Queue.WriteBuffer of a local.
func TestAllocsShadowBudget(t *testing.T) {
	t.Cleanup(swapGPUSkinning(true))
	s := newBudgetScene(t)
	s.r.ModelMaterials = true
	s.r.SetShadowBudget(2)
	m, err := s.r.BuildModel(skinnedBarDoc())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Release)
	f := 0
	queue := func() {
		f++
		bend(m, 0.05*float32(f%20))
		d := core.V3(0.83*float32(f%40), 0, 0)
		s.area = d
		s.beginFrom(s.eye.Add(d), d)
		s.field()
		s.slabs([MaxSpotShadows]int{f, f, f, f})
		m.Draw(s.r, core.Mat4Translate(core.V3(budgetLampX[1]+2, 0, 0)).Mul(core.Mat4Scale(core.V3(2, 2, 2))))
	}
	var deferred, forced, heldSun, heldSky, frames int
	frame := func() {
		queue()
		s.render()
		st := s.r.ShadowStats()
		deferred, forced, frames = deferred+st.Deferred, forced+st.Forced, frames+1
		// A held frame: the pass is put off and its map's matrix is not the
		// frame's, so shadowHold wrote it.
		if s.r.sc.sunHeld {
			heldSun++
		}
		if s.r.sc.skyHeld {
			heldSky++
		}
	}
	for i := 0; i < 5; i++ {
		frame() // warm
	}
	// Every allocation of 24 frames, not their mean: testing.AllocsPerRun
	// rounds a mean down, and a write that allocates in the two frames of
	// three that hold a map would read as 0 a frame.
	const span = 24
	whole := testing.AllocsPerRun(1, func() {
		deferred, forced, heldSun, heldSky, frames = 0, 0, 0, 0, 0 // (of the span that is counted: AllocsPerRun runs one before it)
		for i := 0; i < span; i++ {
			frame()
		}
	})
	if deferred == 0 {
		t.Error("no pass was deferred: the measure is not of a frame under its limit")
	}
	// Under a limit of 2 with six dirty passes each waits two frames in
	// three, so about two frames in three hold each map: a third of the
	// frames is the least that says the held writes are in the measure.
	if heldSun < frames/3 || heldSky < frames/3 {
		t.Errorf("the sun's map was held with its own matrix in %d of %d frames and the sky map in %d: the measure is not of held frames", heldSun, frames, heldSky)
	}
	queue()
	s.r.orderDraws()
	sigs := testing.AllocsPerRun(50, s.r.shadowSignatures)
	stats := testing.AllocsPerRun(50, func() { _ = s.r.ShadowStats() })
	s.render()
	t.Logf("six depth passes under a limit of 2 with a skinned caster and a walking camera: %.0f allocs in %d frames (signatures and choice %.0f a frame, ShadowStats %.0f); %d passes deferred, %d forced; the sun's map held in %d frames, the sky map in %d",
		whole, span, sigs, stats, deferred, forced, heldSun, heldSky)
	if whole > span*budget3DAnimated || sigs != 0 || stats != 0 {
		t.Errorf("allocations: %.0f in %d frames (budget %d a frame), the signatures and choice %.0f a frame, ShadowStats %.0f", whole, span, budget3DAnimated, sigs, stats)
	}
}

// Who the sun's matrix in Post belongs to, in every order of UseShadow and
// UseSunShadow: the renderer UseShadow named, whose matrix Post.Render
// takes as the renderer's Render left it (a held one under a budget), until
// UseSunShadow gives another map, whose matrix is then the caller's and
// stays through Render; the sky map's is the renderer's throughout. The
// renderer here holds both maps with matrices that are not the frame's, so
// each of the three answers (held, the frame's own, the caller's) is
// another matrix.
func TestPostSunShadowOwner(t *testing.T) {
	s := newBudgetScene(t)
	s.r.SetShadowBudget(1)
	// The camera walks until a frame holds the sun's map and the sky map
	// both with matrices of their own.
	walk := func(f int) {
		d := core.V3(0.83*float32(f), 0, 0)
		s.area = d
		s.beginFrom(s.eye.Add(d), d)
		s.field()
		s.slabs([MaxSpotShadows]int{f, f, f, f})
	}
	f := 0
	for ; f < 12; f++ {
		walk(f)
		s.render()
		if s.r.sc.sunHeld && s.r.sc.skyHeld {
			break
		}
	}
	heldSun, heldSky := s.r.shadowMatrices()
	if !s.r.sc.sunHeld || !s.r.sc.skyHeld || heldSun == s.r.lastLightVP || heldSky == s.r.lastRainVP {
		t.Fatalf("no frame of %d holds both maps with their own matrices", f)
	}
	tex := s.dev.CreateShadowMap(64)
	foreign := tex.CreateView()
	t.Cleanup(func() { foreign.Release(); tex.Release() })
	var m1, m2 core.Mat4
	m1[0], m1[5], m1[10], m1[15] = 0.02, 0.02, 0.01, 1
	m2 = m1
	m2[12] = 0.25

	cases := []struct {
		name    string
		calls   func(p *Post)
		map_    *gpu.TextureView
		sun     core.Mat4
		skyHeld bool
	}{
		{"UseShadow", func(p *Post) { p.UseShadow(s.r) }, s.r.shadowView, heldSun, true},
		{"UseShadow, UseSunShadow", func(p *Post) { p.UseShadow(s.r); p.UseSunShadow(foreign, m1) }, foreign, m1, true},
		{"UseSunShadow, UseShadow", func(p *Post) { p.UseSunShadow(foreign, m1); p.UseShadow(s.r) }, s.r.shadowView, heldSun, true},
		{"UseSunShadow alone", func(p *Post) { p.UseSunShadow(foreign, m1) }, foreign, m1, false},
		{"both, every frame", func(p *Post) {
			p.UseShadow(s.r)
			p.UseSunShadow(foreign, m1)
			p.syncShadowMatrices() // a frame's Render
			p.UseShadow(s.r)
			p.UseSunShadow(foreign, m2)
		}, foreign, m2, true},
		{"UseShadow, UseSunShadow(nil)", func(p *Post) { p.UseShadow(s.r); p.UseSunShadow(nil, core.Mat4{}) }, nil, core.Mat4{}, true},
		{"UseShadow, UseSunShadow, UseShadow(nil)", func(p *Post) {
			p.UseShadow(s.r)
			p.UseSunShadow(foreign, m1)
			p.syncShadowMatrices()
			p.UseShadow(nil)
		}, nil, m1, false},
	}
	for _, c := range cases {
		var p Post
		c.calls(&p)
		// Render's first step, twice: a second frame without another call
		// changes nothing.
		for i := 0; i < 2; i++ {
			p.syncShadowMatrices()
			if p.shadowView != c.map_ {
				t.Errorf("%s: Post reads another sun map than the last call gave", c.name)
			}
			if p.lightVP != c.sun {
				t.Errorf("%s: after Render's sync %d the sun's matrix is not its owner's", c.name, i+1)
			}
			if c.skyHeld && p.rainVP != heldSky {
				t.Errorf("%s: after Render's sync %d the sky map's matrix is not the one the renderer holds", c.name, i+1)
			}
			if !c.skyHeld && p.rainVP != (core.Mat4{}) {
				t.Errorf("%s: a sky map's matrix with no renderer named", c.name)
			}
		}
	}

	// The renderer's map is made again (SetShadowMapSize) after UseShadow:
	// the matrix is still the renderer's, as of its next Render. (Telling
	// the owner by comparing Post's map with the renderer's would stop
	// here and leave the matrix UseShadow saw.)
	var p Post
	p.UseShadow(s.r)
	seen := p.lightVP
	s.r.SetShadowMapSize(1024)
	walk(f + 3)
	s.render()
	if s.r.ShadowStats().ForcedSet&setSun == 0 {
		t.Fatalf("a new map was not drawn at once: %v", s.r.ShadowStats())
	}
	p.syncShadowMatrices()
	if p.lightVP != s.r.lastLightVP || p.lightVP == seen {
		t.Error("after the renderer's map was resized, Post's sun matrix is not the renderer's any more")
	}
}

// Two Renders of one Begin under a limit, recorded into one encoder (the
// same frame into two targets). The frame block is one buffer, so both
// read one light matrix: when the first puts the sun's pass off and holds
// its matrix, the second keeps the pass put off, and both pictures are the
// held volume's, to the byte. The Render of the next Begin draws the pass.
// And the one case in which a later Render of the Begin does draw it: the
// first Render's encoder was thrown away and the maps declared lost, and
// then the frame's own matrix is written back over the held one.
func TestShadowBudgetTwoRenders(t *testing.T) {
	dry := func(s *cacheScene) *cacheScene {
		fs := s.r.FrameSettingsOf()
		fs.Wetness = 0 // no sky map: the sun's and the lamps' passes alone
		s.r.SetFrameSettings(fs)
		return s
	}
	// The sun's volume in frames 0, 1 and 2: over the two lamps on the
	// right, then moved a little, then over the two in the middle, where a
	// tower stands between the lamps: it is in frame 2's volume and outside
	// frame 1's, so its shadow says which of the two a picture was drawn
	// with.
	volumes := [3]core.Vec3{{X: 8}, {X: 8.83, Z: 0.47}, {X: -1}}
	queue := func(c *cacheScene, vol, slab int) {
		c.area, c.radius = volumes[vol], 7+0.5*float32(vol)
		c.begin()
		c.field()
		c.r.DrawMaterial(c.r.CubeMesh(), core.Mat4Translate(core.V3(-3, 3, -3)).Mul(core.Mat4Scale(core.V3(3, 6, 3))), c.red)
		c.slab(0, slab)
	}
	// Frame 0 draws everything; in frame 1 the sun's volume and lamp 0's
	// slab both changed, the sun's pass goes first and lamp 0's waits; in
	// frame 2 both changed again: lamp 0's pass is drawn and the sun's put
	// off, its map still frame 1's volume.
	upTo2 := func() *cacheScene {
		s := dry(newBudgetScene(t))
		s.r.SetShadowBudget(1)
		queue(s, 0, 0)
		s.shoot()
		queue(s, 1, 1)
		s.shoot()
		queue(s, 2, 2)
		return s
	}
	ref := dry(newBudgetScene(t))
	queue(ref, 1, 2)
	ref.shoot() // the held volume with lamp 0's map fresh
	queue(ref, 2, 2)
	ref.shoot() // the frame's own volume
	// The tower's shadow is 127 pixels of the picture on the laptop's GPU
	// (by more than 8 levels); half of that is asked for, so that a few
	// edge pixels cannot stand for "the other volume" below.
	apart, _ := pixelDiff(ref.pix[0], ref.pix[1], 8)
	t.Logf("the held volume's picture and the frame's own differ in %d pixels", apart)
	if apart < 60 {
		t.Fatalf("the two volumes' pictures differ in %d pixels: the test cannot tell the matrices apart", apart)
	}

	s := upTo2()
	target2, view2, dview2, release := drawTargets(s.dev, cacheW, cacheW)
	t.Cleanup(release)
	enc := s.dev.CreateCommandEncoder()
	var st [2]ShadowStats
	for i, to := range [2][2]*gpu.TextureView{{s.view, s.dview}, {view2, dview2}} {
		if err := s.r.Render(enc, to[0], to[1], gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		st[i] = s.r.ShadowStats()
		t.Logf("Render %d of the Begin: %v", i+1, st[i])
	}
	s.q.Submit(enc.Finish())
	if st[0].RedrawnSet != setSpot(0) || st[0].DeferredSet != setSun {
		t.Fatalf("the first Render: %v, want lamp 0's pass drawn and the sun's put off", st[0])
	}
	if st[1].Redrawn != 0 || st[1].DeferredSet != setSun {
		t.Errorf("the second Render of the Begin: %v, want the sun's pass kept put off and nothing drawn", st[1])
	}
	if st[1].OldestDeferred != st[0].OldestDeferred {
		t.Errorf("the second Render counted towards the sun's wait: %d Renders, %d after the first", st[1].OldestDeferred, st[0].OldestDeferred)
	}
	for i, got := range [][]byte{s.pixels(), s.pixelsOf(target2)} {
		if n, worst := pixelDiff(got, ref.pix[0], 0); n > 0 {
			t.Errorf("target %d of the frame differs from the held volume's picture in %d pixels (by up to %d)", i+1, n, worst)
		}
	}
	// The next Begin: the sun's pass has waited and is drawn.
	queue(s, 2, 2)
	s.shoot()
	if got := s.r.ShadowStats(); got.RedrawnSet != setSun {
		t.Errorf("the Begin after: %v, want the sun's pass drawn", got)
	}
	if n, worst := pixelDiff(s.pix[len(s.pix)-1], ref.pix[1], 0); n > 0 {
		t.Errorf("the Begin after: the picture differs from the unlimited one in %d pixels (by up to %d)", n, worst)
	}

	// The same frame, the first Render's encoder thrown away and the maps
	// declared lost: the second Render draws every pass with the frame's
	// own matrix, which shadowHold writes back over the held one.
	s = upTo2()
	enc = s.dev.CreateCommandEncoder()
	if err := s.r.Render(enc, s.view, s.dview, gpu.Color{A: 1}); err != nil {
		t.Fatal(err)
	}
	if !s.r.sc.sunHeld {
		t.Fatal("the first Render did not hold the sun's matrix")
	}
	enc.Finish() // and never submitted
	s.r.InvalidateShadows()
	s.shoot()
	if got := s.r.ShadowStats(); got.RedrawnSet&setSun == 0 || got.ForcedSet&setSun == 0 || s.r.sc.sunHeld {
		t.Errorf("after InvalidateShadows: %v, want the sun's pass drawn at once and no matrix held", got)
	}
	if n, worst := pixelDiff(s.pix[len(s.pix)-1], ref.pix[1], 0); n > 0 {
		t.Errorf("after InvalidateShadows the picture differs from the frame's own volume's in %d pixels (by up to %d): the held matrix was left in the frame block", n, worst)
	}
}

// A depth pass is redrawn for what is in its light's volume and nothing
// else: a caster that appears far outside every volume, queued before all
// the others so that every later draw changes places in the frame's lists
// and (its material being another) in the draw order, redraws no pass; nor
// do the same draws queued in another order, or lines drawn before the
// plain casters. A caster that appears under one lamp redraws that lamp's
// pass, the sun's and the sky map's. The frame has single draws, an
// instanced draw, a figure skinned on the GPU and a plain draw, and every
// picture is the one with every pass drawn.
func TestShadowCasterElsewhere(t *testing.T) {
	t.Cleanup(swapGPUSkinning(true))
	type step struct {
		name                        string
		far, reversed, lines, under bool
		drawn                       uint8
	}
	steps := []step{
		{name: "the first frame", drawn: setAll},
		{name: "nothing changed"},
		{name: "a caster appears 1.2 km away, queued first", far: true},
		{name: "it stays", far: true},
		{name: "it leaves"},
		{name: "the same draws in another order", reversed: true},
		{name: "and back"},
		{name: "lines before the plain caster", lines: true},
		{name: "the far caster and the other order at once", far: true, reversed: true},
		{name: "a caster appears under lamp 2", under: true, drawn: setSun | setSpot(2) | setSky},
		{name: "it leaves again", drawn: setSun | setSpot(2) | setSky},
		{name: "nothing changed at the end"},
	}
	run := func(everyPass bool) (*cacheScene, []ShadowStats) {
		s := newBudgetScene(t)
		s.r.noShadowCache = everyPass
		s.r.ModelMaterials = true
		m, err := s.r.BuildModel(skinnedBarDoc())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Release)
		seg := s.r.NewSegments([]core.Vec3{{X: -3, Y: 1}, {X: 3, Y: 1}})
		t.Cleanup(seg.Release)
		cube := s.r.CubeMesh()
		// A row of posts under lamp 3, one instanced draw.
		var posts []core.Mat4
		for i := 0; i < 5; i++ {
			posts = append(posts, core.Mat4Translate(core.V3(budgetLampX[3]-2+float32(i), 1, 2)).Mul(core.Mat4Scale(core.V3(0.2, 2, 0.2))))
		}
		parts := []func(){
			func() { s.field() },
			func() { s.r.DrawInstanced(cube, posts, s.red) },
			func() {
				m.Draw(s.r, core.Mat4Translate(core.V3(budgetLampX[1]+2, 0, 0)).Mul(core.Mat4Scale(core.V3(2, 2, 2))))
			},
			func() { s.slabs([MaxSpotShadows]int{}) },
		}
		var stats []ShadowStats
		for _, st := range steps {
			s.begin()
			if st.lines {
				s.r.DrawLines(seg, core.Mat4Identity(), RGBA{R: 1, G: 1, B: 1, A: 1})
			}
			// A plain draw: in the sun's pass alone.
			s.r.Draw(cube, core.Mat4Translate(core.V3(0, 0.5, 6)), RGBA{R: 0.3, G: 0.5, B: 0.8, A: 1})
			if st.far {
				s.r.DrawMaterial(cube, core.Mat4Translate(core.V3(900, 0, 900)), s.red)
			}
			for i := range parts {
				if st.reversed {
					i = len(parts) - 1 - i
				}
				parts[i]()
			}
			if st.under {
				s.r.DrawMaterial(cube, core.Mat4Translate(core.V3(budgetLampX[2]+1, 2, -1)), s.red)
			}
			s.shoot()
			stats = append(stats, s.r.ShadowStats())
		}
		return s, stats
	}
	plain, _ := run(true)
	cached, stats := run(false)
	for i, st := range steps {
		got := stats[i]
		t.Logf("%-44s %v", st.name+":", got)
		if got.Passes != shadowPasses || got.RedrawnSet != st.drawn {
			t.Errorf("%s: redrew [%s] of %d passes, want [%s] of %d", st.name, ShadowPassNames(got.RedrawnSet), got.Passes, ShadowPassNames(st.drawn), shadowPasses)
		}
		if !bytes.Equal(plain.pix[i], cached.pix[i]) {
			n, worst := pixelDiff(plain.pix[i], cached.pix[i], 0)
			t.Errorf("%s: the picture differs from every pass drawn in %d pixels (by up to %d)", st.name, n, worst)
		}
	}
	// The far caster and the new order are no change of picture either:
	// what was left out was not needed.
	for _, i := range []int{2, 5, 8} {
		if !bytes.Equal(cached.pix[i], cached.pix[1]) {
			n, worst := pixelDiff(cached.pix[i], cached.pix[1], 0)
			t.Errorf("%s: the picture differs from the frame before any of it in %d pixels (by up to %d)", steps[i].name, n, worst)
		}
	}
}
