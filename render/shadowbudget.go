package render

import (
	"fmt"
	"unsafe"

	"github.com/sushvibez/gfx/core"
)

// A budget for the depth passes (roadmap G3-13).
//
// The shadow cache (shadowcache.go) finds, each Render, the depth passes
// whose maps would come out different from what they hold: the dirty ones.
// Without a budget all of them are drawn in that Render. SetShadowBudget(n)
// lets a Render draw n of them and puts the rest off: a pass put off keeps
// the map it has, so its shadows are those of some Renders ago, and it is
// drawn in a later Render. ShadowStats says what a Render did.
//
// Which go first: the pass that has waited longest; among passes that have
// waited equally long the sun's, then the spots' in slot order, then the
// sky map's. A pass that was just drawn starts again behind every pass
// that waits, so none is starved: with P depth passes in the frame and a
// limit of n, a dirty pass is put off in at most ceil(P/n) − 1 Renders in
// a row (ShadowStats.MaxWait) and drawn in the next. P is 6 at most (the
// sun, four spot slots, the sky map), so no map is ever more than five
// Renders behind.
//
// Four kinds of pass cannot wait. They are drawn in the Render that finds
// them, outside the limit (ShadowStats.Forced), and do not use up what the
// limit lets the others have:
//
//   - a map that holds nothing: never drawn, resized (SetShadowMapSize) or
//     declared lost (InvalidateShadows);
//   - a spot slot whose light changed (its view-projection is not the one
//     its map was drawn with). Slots are handed out in the order of the
//     frame's list, so the renderer cannot tell a lamp that moved from
//     another lamp taking the slot, and one lamp must not be shaded by
//     another's shadows;
//   - a pass the Render before did not have (a slot or the sky map coming
//     back into use): its map is of no known age;
//   - a pass that has waited MaxWait Renders and is still not among the
//     first n. That cannot happen while the frame's passes stay as many;
//     it does when they become fewer, which shortens the bound.
//
// So the limit bounds what casters cost (and the sun's and the sky map's
// volumes, which follow the camera), not a frame in which the lamps
// themselves change hands.
//
// The sun's and the sky map's passes can wait while their volumes move.
// Their maps are then read with the matrix they were drawn with, not the
// frame's: the frame block's light matrix and shadow texel, and the lights
// block's sky matrix, are written again with the held ones for that Render
// (shadowHold), and Post's shafts and rain read the same (shadowMatrices).
// The shadows stay where they belong in the world; what lags is the area
// the map covers.
//
// A held matrix lasts for the whole frame. The frame block is one buffer
// and a queue write lands before every command of the encoders submitted
// after it, so all the Renders of one Begin read one light matrix: once a
// Render has put the sun's (or the sky map's) pass off and holds its
// matrix, a later Render of the same Begin does not draw that pass either
// (shadowDecide: it is counted as deferred again, and that Render does not
// count towards its wait, which is of Renders that could have drawn it).
// The next Begin's Render decides anew. The one exception is a map
// declared lost in between (InvalidateShadows: the encoder the earlier
// Render wrote into was thrown away, so nothing reads the held map): it is
// drawn, and the frame's own matrix written back.
//
// A limit counts passes, not their cost: the sun's pass with a city in it
// and a lamp's with a chair in it are one each (ShadowStats.Draws says
// what was recorded). A renderer that serves several views under a limit
// shares that limit, and the maps, between them, and the bound above is
// on a pass, not on a view: several Renders of one Begin (the same frame
// into several targets) read the maps the first of them left, a held one
// with its held matrix in all of them, but views with a Begin each and a
// sun volume each are not promised a turn at the sun's map or the sky
// map. Where the other view's Render finds the map clean the stale view
// is put off by at most MaxWait of its own Renders
// (TestReviewG313R2TwoViewsOneStarves); where every pass is dirty in
// every Render the passes are drawn in an order that repeats, and when
// its period is a multiple of the views' cycle the map's turn falls on
// the same view every time: the other reads that view's volume (its
// shadows stay right where that volume covers them) and never its own
// (TestReviewG313R3ViewsInTurn has the cases). Views that need their own
// sun's map under a limit take a renderer each, or no limit.

// The depth passes' numbers, as the bits of ShadowStats' sets.
const (
	ShadowPassSun  = maskSun  // the sun's map
	ShadowPassSpot = maskSpot // + a spot's slot, 0 … MaxSpotShadows−1
	ShadowPassSky  = maskSky  // the sky map (rain shelter, sky occlusion)
)

// ShadowStats is what one Render did with its depth passes
// (Renderer3D.ShadowStats). Passes = Reused + Redrawn + Deferred.
type ShadowStats struct {
	// Passes is how many depth passes the frame has: the sun's, one for
	// each spot slot in use, the sky map's.
	Passes int
	// Reused were left out: their maps hold what the frame would draw.
	Reused int
	// Redrawn were drawn.
	Redrawn int
	// Deferred were dirty and put off by the limit: their maps hold an
	// older picture. (Also the sun's or the sky map's pass when an earlier
	// Render of the same Begin put it off and holds its matrix: it stays
	// put off for the frame.)
	Deferred int
	// Forced is how many of Redrawn could not wait and were drawn outside
	// the limit (see SetShadowBudget), so Redrawn − Forced ≤ Limit.
	Forced int
	// Limit is the budget in force (0: none).
	Limit int
	// OldestDeferred is how many Renders, this one included, have put the
	// longest-waiting deferred pass off since its map was last drawn (0:
	// none waits). A Render that found that map clean in between neither
	// counts nor clears the count (two views on one renderer: the map is
	// clean for one and stale for the other). A Render that keeps a pass
	// put off because an earlier Render of its Begin holds the map is not
	// counted: it could not have drawn it. The count never exceeds
	// MaxWait, but for such a kept Render after the limit was raised or
	// taken away in mid-Begin, whose MaxWait is the new limit's.
	OldestDeferred int
	// MaxWait is the most Renders that can put a pass off before it is
	// drawn, under Limit with this many Passes: ceil(Passes/Limit) − 1 (0
	// without a limit).
	MaxWait int
	// Draws is how many draw calls the redrawn passes recorded, and
	// DrawsLeft how many the reused and deferred ones would have.
	Draws, DrawsLeft int
	// RedrawnSet, DeferredSet and ForcedSet say which: bit ShadowPassSun,
	// ShadowPassSpot + slot, ShadowPassSky.
	RedrawnSet, DeferredSet, ForcedSet uint8
}

// String is the stats on one line, the sets as letters: S the sun's pass,
// 0…3 the spot slots', K the sky map's.
func (s ShadowStats) String() string {
	limit := "no limit"
	if s.Limit > 0 {
		limit = fmt.Sprintf("limit %d, wait %d of at most %d", s.Limit, s.OldestDeferred, s.MaxWait)
	}
	return fmt.Sprintf("%d depth passes: %d redrawn [%s] (%d forced [%s], %d draws), %d reused, %d deferred [%s] (%d draws left); %s",
		s.Passes, s.Redrawn, ShadowPassNames(s.RedrawnSet), s.Forced, ShadowPassNames(s.ForcedSet), s.Draws,
		s.Reused, s.Deferred, ShadowPassNames(s.DeferredSet), s.DrawsLeft, limit)
}

// ShadowPassNames spells a set of depth passes (ShadowStats.RedrawnSet and
// the like) as letters: S the sun's, 0…3 the spot slots', K the sky map's.
func ShadowPassNames(set uint8) string {
	var b [shadowPasses]byte
	n := 0
	for p := 0; p < shadowPasses; p++ {
		if set&(1<<p) == 0 {
			continue
		}
		switch {
		case p == maskSun:
			b[n] = 'S'
		case p == maskSky:
			b[n] = 'K'
		default:
			b[n] = byte('0' + p - maskSpot)
		}
		n++
	}
	return string(b[:n])
}

// shadowBudget is the limit and what it keeps between Renders.
type shadowBudget struct {
	limit int    // passes a Render may redraw (0: all that are dirty)
	frame uint64 // counts the Renders
	// For each pass: the Render that last had it, how many Renders in a
	// row it has been put off, whether this Render put it off, and the
	// light's matrix its map was drawn with.
	seen [shadowPasses]uint64
	age  [shadowPasses]int
	held [shadowPasses]bool
	vp   [shadowPasses]core.Mat4
	// radius is the sun's volume's as its map was drawn.
	radius float32
	// What shadowHold wrote over the frame's own matrices, and in which
	// frame (the palettes' stamp: Begin takes a new one and writes the
	// blocks whole). While sunHeld or skyHeld is set, a pass recorded in
	// this frame reads that map with the held matrix, and shadowDecide
	// keeps the map as it is.
	patched          uint64
	sunHeld, skyHeld bool
	stats            ShadowStats
	// noHold (tests only) reads a deferred map with the frame's own
	// matrix: the picture the hold is there to prevent.
	noHold bool
}

// SetShadowBudget limits how many depth passes (the sun's, each
// shadow-casting spot's, the sky map's) one Render may redraw: 0, the
// default, is no limit, and every map is then as the frame would draw it.
// With a limit of n the n dirty passes that have waited longest are drawn
// (the sun's first among equals, then the spots' in slot order, then the
// sky map's) and the others keep their maps, each for at most
// ceil(P/n) − 1 Renders in a row, P the frame's passes: at most five (the
// count runs from the map's last drawing, and a Render that finds the map
// clean in between does not clear it). A
// map that holds nothing, a spot slot whose light changed, a pass the
// Render before did not have and a pass that has waited that long are
// drawn at once, outside the limit. ShadowStats reports what each Render
// did.
//
// Several Renders of one Begin share what the first decided about a map it
// holds: a sun's or sky map that one of them put off and reads with the
// matrix it was drawn with is not drawn by the later ones, which read it
// the same way; the next Begin's Render decides again.
func (r *Renderer3D) SetShadowBudget(passes int) { r.sc.limit = max(passes, 0) }

// ShadowBudget is the limit SetShadowBudget set (0: none).
func (r *Renderer3D) ShadowBudget() int { return r.sc.limit }

// ShadowStats reports what the last Render did with its depth passes:
// how many it reused, redrew and put off, and under which limit.
func (r *Renderer3D) ShadowStats() ShadowStats { return r.sc.stats }

// shadowWant notes a pass of this Render: the signature and the light's
// matrix it would be drawn with, and how many draws it would record.
func (sc *shadowCache) shadowWant(pass int, sig uint64, vp *core.Mat4, draws int) {
	sc.used[pass], sc.want[pass], sc.wantVP[pass], sc.draws[pass] = true, sig, *vp, draws
}

// shadowDecide sets which of the Render's passes are drawn (sc.draw): the
// dirty ones, as many as the limit lets through and the ones that cannot
// wait.
func (r *Renderer3D) shadowDecide() {
	sc := &r.sc
	sc.frame++
	if sc.patched != r.pal.stamp {
		// The first Render of a Begin: Begin wrote the blocks whole, so they
		// hold the frame's own matrices and no pass reads a held one.
		sc.patched, sc.sunHeld, sc.skyHeld = r.pal.stamp, false, false
	}
	limit := sc.limit
	st := ShadowStats{Limit: limit}
	var waits [shadowPasses]bool
	waiting := 0
	for p := 0; p < shadowPasses; p++ {
		sc.draw[p], sc.held[p] = false, false
		if !sc.used[p] {
			sc.age[p] = 0
			continue
		}
		st.Passes++
		fresh := sc.seen[p]+1 == sc.frame // the Render before had the pass
		sc.seen[p] = sc.frame
		switch {
		case sc.valid[p] && (p == maskSun && sc.sunHeld || p == maskSky && sc.skyHeld):
			// An earlier Render of this Begin put the pass off and reads its
			// map with the matrix the map was drawn with. Drawing it now
			// would take writing the frame's own matrix back, under that
			// Render's passes if they are not submitted yet: the map and the
			// hold stay for the frame, whatever the limit says now. (Before
			// the test for a clean pass: a held matrix is never left in the
			// blocks beside a pass that is drawn or reused with the frame's.)
			sc.held[p] = true
			sc.deferred[p]++
			st.Deferred++
			st.DeferredSet |= 1 << p
			st.DrawsLeft += sc.draws[p]
			st.OldestDeferred = max(st.OldestDeferred, sc.age[p])
		case sc.valid[p] && sc.sig[p] == sc.want[p] && !r.noShadowCache:
			// The wait is not cleared here: it is counted from the map's
			// last drawing (redraw clears it). (This closes one way a view
			// went without its map, not every way: see the package comment
			// on views.) Two views that take a Begin
			// each share the sun's map, and it is clean for the one whose
			// volume it holds: were that Render to clear the wait, the
			// other view's pass would be the youngest dirty pass in every
			// Render of its own and never drawn.
			sc.skipped[p]++
			st.Reused++
			st.DrawsLeft += sc.draws[p]
		case limit <= 0 || r.noShadowCache:
			sc.redraw(r, p, &st)
		case !sc.valid[p] || !fresh || p >= maskSpot && p < maskSky && sc.vp[p] != sc.wantVP[p]:
			sc.redraw(r, p, &st)
			st.Forced++
			st.ForcedSet |= 1 << p
		default:
			waits[p] = true
			waiting++
		}
	}
	for n := 0; n < limit && waiting > 0; n++ {
		first := -1
		for p := 0; p < shadowPasses; p++ {
			if waits[p] && (first < 0 || sc.age[p] > sc.age[first]) {
				first = p
			}
		}
		waits[first] = false
		waiting--
		sc.redraw(r, first, &st)
	}
	if limit > 0 && st.Passes > 0 {
		st.MaxWait = (st.Passes+limit-1)/limit - 1
	}
	for p := 0; p < shadowPasses; p++ {
		if !waits[p] {
			continue
		}
		if sc.age[p] >= st.MaxWait {
			// It has waited as long as a pass may. The order above draws
			// such a pass by itself while the frame's passes stay as many;
			// when they have become fewer the bound is shorter than its
			// wait, and it is drawn outside the limit.
			sc.redraw(r, p, &st)
			st.Forced++
			st.ForcedSet |= 1 << p
			continue
		}
		sc.held[p] = true
		sc.age[p]++
		sc.deferred[p]++
		st.Deferred++
		st.DeferredSet |= 1 << p
		st.DrawsLeft += sc.draws[p]
		st.OldestDeferred = max(st.OldestDeferred, sc.age[p])
	}
	sc.stats = st
	r.shadowHold()
}

// redraw marks pass p drawn by this Render: its map will hold what the
// frame wants.
func (sc *shadowCache) redraw(r *Renderer3D, p int, st *ShadowStats) {
	sc.draw[p] = true
	sc.sig[p], sc.vp[p], sc.valid[p] = sc.want[p], sc.wantVP[p], true
	sc.age[p] = 0
	sc.drawn[p]++
	if p == maskSun {
		sc.radius = r.shadowRadius
	}
	st.Redrawn++
	st.RedrawnSet |= 1 << p
	st.Draws += sc.draws[p]
}

// shadowHold makes the main pass read a deferred sun's or sky map with
// the matrix the map was drawn with: Begin wrote the frame's own into the
// frame and lights blocks, and where a held one differs it is written
// over that, for every Render of this Begin (shadowDecide keeps such a
// pass put off until the next). The frame's own is written back only when
// a later Render of the same Begin has to draw the pass after all, its
// map having been declared lost (the sun's depth pass reads the same
// block). The writes are WriteBlock's: a held frame allocates nothing.
func (r *Renderer3D) shadowHold() {
	sc := &r.sc
	hold := !sc.noHold && sc.held[maskSun] && (sc.vp[maskSun] != r.lastLightVP || sc.radius != r.shadowRadius)
	if hold || sc.sunHeld {
		vp, s := r.lastLightVP, r.shadowRadius
		if hold {
			vp, s = sc.vp[maskSun], sc.radius
		}
		// The members Begin derives from the volume: its matrix, and the
		// sun's softness and texel in the map's own units.
		zw := [2]float32{r.settings.SunSoftness * (4.5*s - 0.1) / (2 * s), 2 * s / float32(r.shadowSize)}
		r.queue.WriteBlock(r.frame, int(unsafe.Offsetof(frameUniforms{}.LightVP)), unsafe.Slice((*byte)(unsafe.Pointer(&vp)), unsafe.Sizeof(vp)))
		r.queue.WriteBlock(r.frame, int(unsafe.Offsetof(frameUniforms{}.Misc)+unsafe.Offsetof(core.Vec4{}.Z)), unsafe.Slice((*byte)(unsafe.Pointer(&zw)), unsafe.Sizeof(zw)))
		sc.sunHeld = hold
	}
	hold = !sc.noHold && sc.held[maskSky] && sc.vp[maskSky] != r.lastRainVP
	if hold || sc.skyHeld {
		vp := r.lastRainVP
		if hold {
			vp = sc.vp[maskSky]
		}
		r.queue.WriteBlock(r.lightBuf, int(unsafe.Offsetof(lightBlock{}.RainVP)), unsafe.Slice((*byte)(unsafe.Pointer(&vp)), unsafe.Sizeof(vp)))
		sc.skyHeld = hold
	}
}

// shadowMatrices is the matrices the sun's and the sky map's maps are to
// be read with after the last Render: the frame's own, or the ones a
// deferred pass's map was drawn with.
func (r *Renderer3D) shadowMatrices() (sun, sky core.Mat4) {
	sun, sky = r.lastLightVP, r.lastRainVP
	if r.sc.noHold {
		return sun, sky
	}
	if r.sc.held[maskSun] {
		sun = r.sc.vp[maskSun]
	}
	if r.sc.held[maskSky] {
		sky = r.sc.vp[maskSky]
	}
	return sun, sky
}

// syncShadowMatrices takes the matrices of the renderer UseShadow named
// as its last Render left them (Post.Render): UseShadow ran before that
// Render decided which maps it holds. The sky map is always that
// renderer's. The sun's matrix is taken only while the sun's map is too
// (Post.sunFrom): after UseSunShadow the map and its matrix are the
// caller's, and stay.
func (p *Post) syncShadowMatrices() {
	r := p.taa.from
	if r == nil {
		return
	}
	sun, sky := r.shadowMatrices()
	p.rainVP = sky
	if p.sunFrom == r {
		p.lightVP = sun
	}
}
