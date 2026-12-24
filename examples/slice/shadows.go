//go:build linux || windows

package main

import (
	"fmt"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

// Lamps and the shadow budget (roadmap G3-13, -lamps and -shadow-budget).
//
// With -lamps the slice hangs four shadow-casting spot lights: one beside
// the walker and one beside each prop, under the roof indoors and a little
// higher in the yard. With the sun that is five depth passes a frame. The
// walker never stands quite still, so the passes that hold it (the sun's
// and its own lamp's) are dirty every tick; the other lamps' maps change
// only when a prop streams in or out. -shadow-budget N lets a frame redraw
// N of the dirty passes (render.Renderer3D.SetShadowBudget), and -check
// prints what the route's frames did (render.ShadowStats).

// sliceLamps hangs the lamps in every slice the program makes, and
// shadowBudget is the limit every renderer it makes is given (0: none).
var (
	sliceLamps   bool
	shadowBudget int
)

// lampLights is the level's lamps: beside the walker, then beside each
// prop in the level's order, as many as there are shadow maps for.
func lampLights(level *levelDoc) []render.SpotLight {
	lamp := func(x, z float32, indoors bool) render.SpotLight {
		y := float32(4)
		if indoors {
			y = 3 // under the roof
		}
		return render.SpotLight{Pos: core.V3(x+0.8, y, z-0.6), Dir: core.V3(0, -1, 0),
			Color: render.RGBA{R: 1, G: 0.9, B: 0.75, A: 1}, Energy: 14, Range: 9, Angle: 0.95, Shadow: true}
	}
	w := level.Walker.Pos
	lamps := []render.SpotLight{lamp(w[0], w[2], true)}
	for _, cell := range level.Cells {
		for _, p := range cell.Props {
			if len(lamps) < render.MaxSpotShadows {
				lamps = append(lamps, lamp(p.Pos[0], p.Pos[2], cell.Name == "interior"))
			}
		}
	}
	return lamps
}

// shadowTally sums the frames' ShadowStats.
type shadowTally struct {
	frames, passes                    int
	redrawn, reused, deferred, forced int
	draws, drawsLeft                  int
	oldest, maxWait, limit            int
	overLimit                         int // frames that drew more than the limit, forced ones aside
	by                                [render.ShadowPassSky + 1]int
}

func (t *shadowTally) add(st render.ShadowStats) {
	t.frames++
	t.passes = max(t.passes, st.Passes)
	t.redrawn, t.reused, t.deferred, t.forced = t.redrawn+st.Redrawn, t.reused+st.Reused, t.deferred+st.Deferred, t.forced+st.Forced
	t.draws, t.drawsLeft = t.draws+st.Draws, t.drawsLeft+st.DrawsLeft
	t.oldest, t.maxWait, t.limit = max(t.oldest, st.OldestDeferred), max(t.maxWait, st.MaxWait), st.Limit
	if st.Limit > 0 && st.Redrawn-st.Forced > st.Limit {
		t.overLimit++
	}
	for p := range t.by {
		if st.RedrawnSet&(1<<p) != 0 {
			t.by[p]++
		}
	}
}

func (t *shadowTally) String() string {
	limit := "no limit"
	if t.limit > 0 {
		limit = fmt.Sprintf("limit %d a frame, longest wait %d frames of at most %d", t.limit, t.oldest, t.maxWait)
	}
	lamps := ""
	for p := render.ShadowPassSpot; p < render.ShadowPassSky; p++ {
		lamps += fmt.Sprintf(" %d", t.by[p])
	}
	all := max(t.redrawn+t.reused+t.deferred, 1)
	return fmt.Sprintf("shadows: %d frames of up to %d depth passes, %s: %d redrawn (%d forced), %d reused (%.0f%%), %d deferred; by pass: sun %d, lamps%s; depth draws %d of %d",
		t.frames, t.passes, limit, t.redrawn, t.forced, t.reused, 100*float64(t.reused)/float64(all), t.deferred,
		t.by[render.ShadowPassSun], lamps, t.draws, t.draws+t.drawsLeft)
}
