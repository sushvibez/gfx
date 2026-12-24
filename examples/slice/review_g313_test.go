//go:build linux || windows

package main

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/render"
)

// TestReviewG313SliceMidRoute (reviewer, G3-13 round 1): the route with
// the four lamps, every tick drawn, with no limit and with a limit of 1,
// side by side to tick 300, the pictures compared every fifth tick. Under
// the limit the walker's two passes take turns, so at most its own shadows
// (the sun's or its lamp's) are a few ticks old: the pictures may differ
// only round the walker's shadows. Held: no compared picture differs in
// more than 2% of its pixels, and some differ (the limit shows).
// G313_SLICE_DUMP=dir writes the pair that differs most and a mask of
// where.
func TestReviewG313SliceMidRoute(t *testing.T) {
	long(t)
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	start := func(limit int) (*offscreen, *slice) {
		sliceLamps, shadowBudget = true, limit
		defer func() { sliceLamps, shadowBudget = false, 0 }()
		o, s, err := startWith(c, 0)
		if err != nil {
			t.Fatal(err)
		}
		return o, s
	}
	of, sf := start(0)
	ol, sl := start(1)
	read := func(o *offscreen) []byte {
		pix, err := o.dev.ReadTexture(o.q, o.target, shotW, shotH)
		if err != nil {
			t.Fatal(err)
		}
		return pix
	}
	var worstFree, worstLim, worstMask []byte
	worst, worstTick, differing, compared := 0, 0, 0, 0
	line := ""
	for sf.tick < 300 {
		sf.step()
		sl.step()
		if err := of.frame(sf); err != nil {
			t.Fatal(err)
		}
		if err := ol.frame(sl); err != nil {
			t.Fatal(err)
		}
		if sf.tick%5 != 0 {
			continue
		}
		free, lim := read(of), read(ol)
		mask := make([]byte, len(free))
		n := 0
		x0, y0, x1, y1 := shotW, shotH, -1, -1
		for i := 0; i+3 < len(free); i += 4 {
			mask[i+3] = 255
			if free[i] != lim[i] || free[i+1] != lim[i+1] || free[i+2] != lim[i+2] {
				n++
				mask[i], mask[i+1], mask[i+2] = 255, 255, 255
				x, y := i/4%shotW, i/4/shotW
				x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
			}
		}
		compared++
		if n > 0 {
			differing++
			st := ol.r3.ShadowStats()
			line += fmt.Sprintf(" %d:%d[%s]", sf.tick, n, render.ShadowPassNames(st.DeferredSet))
		}
		if n > worst {
			worst, worstTick, worstFree, worstLim, worstMask = n, sf.tick, free, lim, mask
			t.Logf("tick %d: %d pixels differ, inside x %d…%d, y %d…%d; limit 1: %v", sf.tick, n, x0, x1, y0, y1, ol.r3.ShadowStats())
		}
	}
	t.Logf("%d of %d compared pictures differ; tick:pixels[deferred]:%s", differing, compared, line)
	t.Logf("the most at tick %d: %d of %d pixels", worstTick, worst, shotW*shotH)
	if dir := os.Getenv("G313_SLICE_DUMP"); dir != "" && worst > 0 {
		for name, pix := range map[string][]byte{"slice-free.png": worstFree, "slice-limit1.png": worstLim, "slice-diff.png": worstMask} {
			f, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			png.Encode(f, &image.RGBA{Pix: pix, Stride: shotW * 4, Rect: image.Rect(0, 0, shotW, shotH)})
			f.Close()
		}
	}
	if worst*50 > shotW*shotH {
		t.Errorf("a limit of 1 changes %d of %d pixels at tick %d", worst, shotW*shotH, worstTick)
	}
	if differing == 0 {
		t.Errorf("no compared picture differs under a limit of 1: the route does not show a deferred pass")
	}
}
