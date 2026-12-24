//go:build linux || windows

package main

// Independent review of roadmap G3-16, round 1: the slice's bake.

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

// rvOff is how far a bake is from the checked-in file, by
// TestSliceLightUpToDate's own measure: the largest difference of one
// value over the largest value of the level's bake.
func rvOff(file, bake *render.ProbeSet) (worst, top float32) {
	for vi := range bake.Volumes {
		for i := range bake.Volumes[vi].Probes {
			for f := 0; f < 6; f++ {
				for ch := 0; ch < 3; ch++ {
					a, b := file.Volumes[vi].Probes[i][f][ch], bake.Volumes[vi].Probes[i][f][ch]
					top = max(top, b)
					worst = max(worst, float32(math.Abs(float64(a-b))))
				}
			}
		}
	}
	return worst, top
}

// The checked-in bake is what -bake writes, to the byte, on this machine;
// and what TestSliceLightUpToDate would and would not notice: it holds
// every value to a hundredth of the set's LARGEST value, so a change to
// the level that moves the dark probes at the back of the room by less
// than that passes, however large it is beside what those probes hold.
// Each row bakes the level with one thing changed and says how far the
// file then is from the level, by that measure and beside the darkest
// probe it moved.
func TestReviewG316SliceUpToDateHolds(t *testing.T) {
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	level, err := readJSON[levelDoc](c, "level.json")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join("content", filepath.FromSlash(level.Light.Probes)))
	if err != nil {
		t.Fatal(err)
	}
	file, err := render.DecodeProbeSet(data)
	if err != nil {
		t.Fatal(err)
	}
	same, _, err := bakeLevel(c, level)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(same.Encode(), data) {
		w, top := rvOff(file, same)
		t.Errorf("content/light/probes.bin is not the bytes a bake of the level gives on this machine (off by %.3g of %.3g)", w, top)
	}
	for _, ch := range []struct {
		what string
		edit func(l *levelDoc)
	}{
		{"another seed (17)", func(l *levelDoc) { l.Light.Seed = 17 }},
		{"a quarter of the rays (1024)", func(l *levelDoc) { l.Light.Rays = 1024 }},
		{"a sixteenth of the rays (256)", func(l *levelDoc) { l.Light.Rays = 256 }},
		{"two bounces for three", func(l *levelDoc) { l.Light.Bounces = 2 }},
		{"one bounce for three", func(l *levelDoc) { l.Light.Bounces = 1 }},
		{"the west wall painted dark (0.7 to 0.2)", func(l *levelDoc) { l.Boxes[2].Color = [4]float32{0.2, 0.2, 0.2, 1} }},
		{"the room's floor painted red", func(l *levelDoc) { l.Boxes[1].Color = [4]float32{0.8, 0.1, 0.1, 1} }},
		{"the crate moved 3 m west", func(l *levelDoc) { l.Cells[0].Props[0].Pos[0] -= 3 }},
		{"the sun a little lower (y -1 to -0.8)", func(l *levelDoc) { l.Sun[1] = -0.8 }},
		{"the sun from the west (x -0.4 to +0.4)", func(l *levelDoc) { l.Sun[0] = 0.4 }},
		{"the roof removed", func(l *levelDoc) { l.Boxes = l.Boxes[:5] }},
	} {
		l2, err := readJSON[levelDoc](c, "level.json")
		if err != nil {
			t.Fatal(err)
		}
		ch.edit(l2)
		got, _, err := bakeLevel(c, l2)
		if err != nil {
			t.Fatal(err)
		}
		worst, top := rvOff(file, got)
		// The largest change relative to the value it changed.
		var rel float32
		for i := range got.Volumes[0].Probes {
			for f := 0; f < 6; f++ {
				a, b := file.Volumes[0].Probes[i][f][1], got.Volumes[0].Probes[i][f][1]
				if a > 1e-4 {
					rel = max(rel, float32(math.Abs(float64(a-b)))/a)
				}
			}
		}
		verdict := "NOT noticed"
		if worst > 0.01*top {
			verdict = "noticed"
		}
		t.Logf("%-42s off by %.4f of the largest value (the test's bound is 0.01): %s; the probe value it moved most moved by %.0f%% of itself", ch.what, worst/top, verdict, 100*rel)
	}
}

// The slice with and without its bake, in numbers: the picture's bytes at
// named places, looking west into the room from the yard on the route's
// way back, and the indirect light ProbeSet.Light gives there. Also the
// sides of the fade past the open east face: the volume's light fades over
// 3 m along x there, but over 0.1 m across z (the side faces' fade, set
// for the walls that end at x = 6).
func TestReviewG316SliceNumbers(t *testing.T) {
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	o, s, err := startWith(c, 0)
	if err != nil {
		t.Fatal(err)
	}
	fs := render.DefaultFrameSettings()
	outdoor := [3]float32{fs.Ambient.R, fs.Ambient.G, fs.Ambient.B}
	lum := func(c [3]float32) float32 { return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2] }
	type place struct {
		name string
		at   core.Vec3
		n    core.Vec3
	}
	places := []place{
		{"the west wall, middle", core.V3(-6, 1.6, 0), core.V3(1, 0, 0)},
		{"the floor at the back", core.V3(-4.5, 0, 0.8), core.V3(0, 1, 0)},
		{"the floor mid-room", core.V3(0, 0, 0.8), core.V3(0, 1, 0)},
		{"the north wall, mid-room", core.V3(0, 1.6, -4), core.V3(0, 0, 1)},
		{"the floor 1 m inside the open side", core.V3(5, 0, 2.5), core.V3(0, 1, 0)},
		{"the yard 1.5 m out (in the fade)", core.V3(7.5, 0, 2.5), core.V3(0, 1, 0)},
		{"the yard 1 m out, 5 cm inside the side fade", core.V3(7, 0, 3.95), core.V3(0, 1, 0)},
		{"the yard 1 m out, 15 cm past it", core.V3(7, 0, 4.15), core.V3(0, 1, 0)},
		{"the yard, 6 m off to the side", core.V3(9, 0, 7), core.V3(0, 1, 0)},
		{"the crate's top (a prop, a model)", core.V3(2, 1, -2.5), core.V3(0, 1, 0)},
		{"the crate's east face", core.V3(2.5, 0.5, -2.5), core.V3(1, 0, 0)},
		{"the walker (a skinned model), 1 m up", core.V3(-2, 1, 1), core.V3(1, 0, 0)},
		{"the seam of the west wall and the roof", core.V3(-6, 3.2, 0), core.V3(1, 0, 0)},
	}
	for _, tick := range []int{1010, 1100} {
		with, err := frameAt(o, s, tick)
		if err != nil {
			t.Fatal(err)
		}
		with = append([]byte(nil), with...)
		if err := o.r3.SetProbes(nil); err != nil {
			t.Fatal(err)
		}
		without, err := frameAt(o, s, tick)
		if err != nil {
			t.Fatal(err)
		}
		without = append([]byte(nil), without...)
		if err := o.r3.SetProbes(s.probes); err != nil {
			t.Fatal(err)
		}
		vp, eye := s.camera(shotW, shotH)
		t.Logf("tick %d: the viewer at x %.1f looking west", tick, eye.X)
		for _, pl := range places {
			cp := vp.MulVec4(core.V4(pl.at.X, pl.at.Y, pl.at.Z, 1))
			x, y := int((cp.X/cp.W*0.5+0.5)*shotW), int((0.5-cp.Y/cp.W*0.5)*shotH)
			if cp.W <= 0 || x < 2 || y < 2 || x >= shotW-2 || y >= shotH-2 {
				continue
			}
			mean := func(pix []byte) string {
				var sum [3]float64
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						i := ((y+dy)*shotW + x + dx) * 4
						for k := 0; k < 3; k++ {
							sum[k] += float64(pix[i+k]) / 9
						}
					}
				}
				return fmt.Sprintf("%5.1f %5.1f %5.1f", sum[0], sum[1], sum[2])
			}
			l := s.probes.Light(pl.at, pl.n, outdoor)
			t.Logf("  %-44s pixel (%3d,%3d): without the bake %s, with it %s (of 255); indirect light %.4f against the frame's %.4f", pl.name, x, y, mean(without), mean(with), lum(l), lum(outdoor))
		}
	}
	// The side of the fade, on the CPU reading: along z at x = 7 (1 m past
	// the open face) the light goes from the fade's value to the frame's in
	// the side face's 0.1 m.
	up := core.V3(0, 1, 0)
	in, edge, out := lum(s.probes.Light(core.V3(7, 0, 3.9), up, outdoor)), lum(s.probes.Light(core.V3(7, 0, 4.05), up, outdoor)), lum(s.probes.Light(core.V3(7, 0, 4.11), up, outdoor))
	alongX := math.Abs(float64(lum(s.probes.Light(core.V3(7.05, 0, 2), up, outdoor))-lum(s.probes.Light(core.V3(6.95, 0, 2), up, outdoor)))) / 0.1
	t.Logf("the yard's ground 1 m past the open side: indirect light %.4f at z 3.9, %.4f at z 4.05, %.4f at z 4.11 (the frame's %.4f): %.4f a metre across the side of the fade, where the walk along x moves it %.4f a metre",
		in, edge, out, lum(outdoor), math.Abs(float64(out-in))/0.21, alongX)
	// And on a wall-facing surface (the crate-sized side faces see the
	// sunlit yard): the difference the fade's side carries is larger there.
	side := core.V3(0, 0, 1)
	t.Logf("the same for a face looking south (+z) at y 1: %.4f inside the fade's side, %.4f past it", lum(s.probes.Light(core.V3(7, 1, 3.9), side, outdoor)), lum(s.probes.Light(core.V3(7, 1, 4.11), side, outdoor)))
}

// The slice's own things in the room, the crate (a prop) and the walker (a
// skinned character), against the room's baked light: each must be drawn
// differently with the bake than without it, as the walls behind them
// are. (docs/3d.md: "Moving objects take the probes' light".)
func TestReviewG316SliceModelsTakeTheBake(t *testing.T) {
	needGPU(t)
	t.Run("as the slice runs", func(t *testing.T) { rvModelsTakeTheBake(t) })
	t.Run("with -lamps (the models on the material path)", func(t *testing.T) {
		sliceLamps = true
		defer func() { sliceLamps = false }()
		rvModelsTakeTheBake(t)
	})
}

func rvModelsTakeTheBake(t *testing.T) {
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	o, s, err := startWith(c, 0)
	if err != nil {
		t.Fatal(err)
	}
	const tick = 1100 // the viewer at x 4.9, looking west into the room
	with, err := frameAt(o, s, tick)
	if err != nil {
		t.Fatal(err)
	}
	with = append([]byte(nil), with...)
	if err := o.r3.SetProbes(nil); err != nil {
		t.Fatal(err)
	}
	without, err := frameAt(o, s, tick)
	if err != nil {
		t.Fatal(err)
	}
	vp, _ := s.camera(shotW, shotH)
	for _, pl := range []struct {
		name  string
		at    core.Vec3
		model bool
	}{
		{"the west wall behind them (a level box)", core.V3(-6, 1.6, 0), false},
		{"the crate's top", core.V3(2, 1, -2.5), true},
		{"the walker, 1 m up", core.V3(-2, 1, 1), true},
	} {
		cp := vp.MulVec4(core.V4(pl.at.X, pl.at.Y, pl.at.Z, 1))
		x, y := int((cp.X/cp.W*0.5+0.5)*shotW), int((0.5-cp.Y/cp.W*0.5)*shotH)
		i := (y*shotW + x) * 4
		a, b := without[i:i+3], with[i:i+3]
		t.Logf("%-40s pixel (%d,%d): without the bake %v, with it %v", pl.name, x, y, a, b)
		if bytes.Equal(a, b) {
			t.Errorf("%s is drawn the same with the bake as without it (%v): it does not take the room's baked light", pl.name, a)
		}
	}
}
