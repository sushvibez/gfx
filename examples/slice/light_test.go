//go:build linux || windows

package main

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

// The slice's baked indirect light (roadmap G3-16): the checked-in bake is
// the level's, the slice carries it down its route, the room takes its
// light from it and the walk out through the open side has no step in it.
//
//	go test ./slice -run TestSliceLightUpToDate -update-content   (or: go run ./slice -bake)

// TestSliceLightUpToDate: content/light/probes.bin is what a bake of the
// level gives. The bake is the same to the bit for a seed on one machine;
// a processor that fuses a multiply and an add may send a ray the other
// side of an edge, so what is held is every value to a hundredth of the
// set's largest, and the volumes themselves exactly.
func TestSliceLightUpToDate(t *testing.T) {
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	level, err := readJSON[levelDoc](c, "level.json")
	if err != nil {
		t.Fatal(err)
	}
	want, st, err := bakeLevel(c, level)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join("content", filepath.FromSlash(level.Light.Probes))
	if *updateContent {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, want.Encode(), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s: %d probes, %d rays in %v", p, st.Probes, st.Rays, st.Time)
		return
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("%v (bake it: go run ./slice -bake)", err)
	}
	got, err := render.DecodeProbeSet(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Volumes) != len(want.Volumes) {
		t.Fatalf("%s holds %d volumes, the level %d (go run ./slice -bake)", p, len(got.Volumes), len(want.Volumes))
	}
	var top, worst float32
	for vi := range want.Volumes {
		g, w := got.Volumes[vi], want.Volumes[vi]
		if g.Min != w.Min || g.Max != w.Max || g.Counts != w.Counts || g.FadeMin != w.FadeMin || g.FadeMax != w.FadeMax {
			t.Fatalf("%s: volume %d is not the level's (go run ./slice -bake)", p, vi)
		}
		for i := range w.Probes {
			for f := 0; f < 6; f++ {
				for ch := 0; ch < 3; ch++ {
					a, b := g.Probes[i][f][ch], w.Probes[i][f][ch]
					top = max(top, b)
					if d := a - b; d > worst {
						worst = d
					} else if -d > worst {
						worst = -d
					}
				}
			}
		}
	}
	t.Logf("%d probes in %d volumes (%d bytes in the file, %d on the GPU), %d rays in %v; the file is off by at most %.2g of the largest value %.3f; the same bytes: %v",
		st.Probes, st.Volumes, len(data), st.Bytes, st.Rays, st.Time, worst/top, top, bytes.Equal(data, want.Encode()))
	if worst > 0.01*top {
		t.Errorf("%s is not the level's bake: off by %.3g where the largest value is %.3g (go run ./slice -bake)", p, worst, top)
	}
}

// TestSliceLightWalk: down the route from the back of the room out into
// the yard, the indirect light on the ground under the viewer has no step
// in it. The light there is ProbeSet.Light, the shader's own arithmetic in
// Go (render's TestProbeWalkGPU holds the two together), read every tick.
// Documented (docs/3d.md, "Baked indirect light"): across a face that
// fades over F metres the light moves by no more than 1.5/F of the
// difference between the volume's light and the frame's a metre; the
// level's open side fades over 3 m, so half the difference a metre.
func TestSliceLightWalk(t *testing.T) {
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	level, err := readJSON[levelDoc](c, "level.json")
	if err != nil {
		t.Fatal(err)
	}
	route, err := readJSON[routeDoc](c, "route.json")
	if err != nil {
		t.Fatal(err)
	}
	data, err := c.read(level.Light.Probes)
	if err != nil {
		t.Fatal(err)
	}
	set, err := render.DecodeProbeSet(data)
	if err != nil {
		t.Fatal(err)
	}
	fs := render.DefaultFrameSettings()
	outdoor := [3]float32{fs.Ambient.R, fs.Ambient.G, fs.Ambient.B}
	lum := func(c [3]float32) float64 {
		return 0.2126*float64(c[0]) + 0.7152*float64(c[1]) + 0.0722*float64(c[2])
	}
	up := core.V3(0, 1, 0)
	// walk is the light's luminance under the viewer at each tick of the
	// way out, the steepest change a metre, and where.
	vol := set.Volumes[0]
	fade := float64(vol.FadeMax.X)
	edge := float64(vol.Max.X)
	type walked struct {
		lum, xs []float64
		// The steepest change a metre inside the volume and across its
		// fade, where each is, and the largest change in one tick.
		in, inAt, across, acrossAt, tick float64
	}
	walk := func(set *render.ProbeSet) walked {
		var w walked
		for tick := 0; tick <= 600; tick++ {
			x, z, _ := route.at(tick)
			w.xs = append(w.xs, x)
			w.lum = append(w.lum, lum(set.Light(core.V3(float32(x), 0, float32(z)), up, outdoor)))
			if tick == 0 {
				continue
			}
			step := math.Abs(w.lum[tick] - w.lum[tick-1])
			w.tick = max(w.tick, step)
			if d := step / (x - w.xs[tick-1]); x <= edge && d > w.in {
				w.in, w.inAt = d, x
			} else if x > edge && d > w.across {
				w.across, w.acrossAt = d, x
			}
		}
		return w
	}
	w := walk(set)
	// What bounds the two. Inside, the light runs straight between
	// neighbouring probes: no metre moves it by more than the largest
	// difference between two neighbours along the way over their spacing
	// (the viewer walks along x; the ground is under the lowest probes,
	// whose light holds below them, and between two rows of them in z).
	// Across the fade the volume's light is what it is at its face, and
	// its weight moves by no more than 1.5/F a metre.
	var lattice float64
	spacing := float64(vol.Max.X-vol.Min.X) / float64(vol.Counts[0])
	for k := 0; k < vol.Counts[2]; k++ {
		for i := 0; i+1 < vol.Counts[0]; i++ {
			a, b := vol.Probes[vol.Index(i, 0, k)].Ambient(up), vol.Probes[vol.Index(i+1, 0, k)].Ambient(up)
			lattice = max(lattice, math.Abs(lum(a)-lum(b))/spacing)
		}
	}
	door := lum(vol.Ambient(core.V3(vol.Max.X, 0, 0), up))
	diff := math.Abs(door - lum(outdoor))
	back, out := w.lum[0], w.lum[len(w.lum)-1]
	for i, x := range w.xs {
		// Past the fade the light is the frame's own, to the bit.
		if x > edge+fade && w.lum[i] != lum(outdoor) {
			t.Fatalf("at x=%.2f, past the fade, the light is %.5f, not the frame's %.5f", x, w.lum[i], lum(outdoor))
		}
	}
	t.Logf("the ground's indirect light on the way out: %.4f at the back of the room (x=%.1f), %.4f at the open side (x=%.1f), %.4f in the yard, which is the frame's ambient (%.4f)",
		back, w.xs[0], door, edge, out, lum(outdoor))
	t.Logf("the steepest metre in the room: %.4f at x=%.2f (the probes' bound %.4f); across the %.0f m fade: %.4f at x=%.2f, %.3f of the difference %.4f (bound %.3f)",
		w.in, w.inAt, lattice, fade, w.across, w.acrossAt, w.across/diff, diff, 1.5/fade)
	// Indoors the light is the bake's, not the frame's constant.
	if math.Abs(back-lum(outdoor)) < 0.1*lum(outdoor) {
		t.Errorf("at the back of the room the light is %.4f, the frame's ambient %.4f: the probes add nothing", back, lum(outdoor))
	}
	// No step: neither inside nor across the fade does a metre move the
	// light by more than its bound.
	if w.in > lattice*1.001+1e-6 {
		t.Errorf("in the room the steepest metre moves the light by %.5f, over the probes' bound %.5f", w.in, lattice)
	}
	if w.across > 1.5/fade*diff*1.001+1e-6 {
		t.Errorf("across the fade the steepest metre moves the light by %.5f, over the bound %.5f", w.across, 1.5/fade*diff)
	}
	tick := w.tick
	// What the fade is for: the same volume ending at its face moves the
	// light the whole difference within one tick.
	hard := &render.ProbeSet{Volumes: []render.ProbeVolume{vol}}
	hard.Volumes[0].FadeMax.X = 0
	hardTick := walk(hard).tick
	t.Logf("one tick (63 mm) moves the light by at most %.5f; with no fade on the open side, %.5f", tick, hardTick)
	if hardTick < 10*tick {
		t.Errorf("without the fade a tick moves the light by %.5f, with it %.5f: the fade does nothing here", hardTick, tick)
	}
}

// TestSliceLightRoute: the slice loads its bake from the cooked content
// and draws with it. In the room the picture is not the one the constant
// ambient light gives; in the yard, the room behind the viewer, it is that
// one to the byte; and the route's checkpoints pass (TestSliceRoute runs
// the whole of it).
func TestSliceLightRoute(t *testing.T) {
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	o, s, err := startWith(c, 0)
	if err != nil {
		t.Fatal(err)
	}
	st := o.r3.ProbeStats()
	if s.probes == nil || st.Volumes != len(s.level.Light.Volumes) || st.Probes != s.probes.Count() || st.Probes == 0 {
		t.Fatalf("the slice's renderer holds %+v; the level has %d volumes", st, len(s.level.Light.Volumes))
	}
	t.Logf("the slice's baked light: %d probes in %d volume, %d bytes on the GPU", st.Probes, st.Volumes, st.Bytes)
	shot := func(tick int, probes *render.ProbeSet) []byte {
		if err := o.r3.SetProbes(probes); err != nil {
			t.Fatal(err)
		}
		pix, err := frameAt(o, s, tick)
		if err != nil {
			t.Fatal(err)
		}
		return append([]byte(nil), pix...)
	}
	// mean is a picture's mean byte, and differ how far two are apart on
	// average.
	differ := func(a, b []byte) (d float64) {
		for i := range a {
			d += math.Abs(float64(a[i]) - float64(b[i]))
		}
		return d / float64(len(a))
	}
	// The room (tick 30, looking east down it), then the yard (tick 300:
	// 9 m past the open side, the room behind).
	roomOn, roomOff := shot(30, s.probes), shot(30, nil)
	yardOn, yardOff := shot(300, s.probes), shot(300, nil)
	d := differ(roomOn, roomOff)
	t.Logf("in the room the picture with the bake is %.2f levels of 255 from the one without, on average; in the yard %.2f", d, differ(yardOn, yardOff))
	if d < 1 {
		t.Errorf("in the room the bake moves the picture by %.3f levels on average: the probes light nothing", d)
	}
	if !bytes.Equal(yardOn, yardOff) {
		t.Errorf("in the yard, the room behind, the bake changes the picture (by %.3f levels on average)", differ(yardOn, yardOff))
	}
	for _, cp := range s.route.Checkpoints {
		if cp.Tick < s.tick {
			continue
		}
		if err := o.r3.SetProbes(s.probes); err != nil {
			t.Fatal(err)
		}
		for s.tick < cp.Tick {
			s.step()
			if err := o.frame(s); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.checkpoint(cp); err != nil {
			t.Error(err)
		}
	}
	if warm, onPath := o.r3.PipelineCounts(); warm == 0 || onPath != 0 {
		t.Errorf("pipelines: %d warmed, %d built on the render path", warm, onPath)
	}
}

// TestSliceLightModels: the things standing in the room take its baked
// light as its walls do. The crate (a prop) and the walker (a skinned
// character) are models, which the renderer draws down its plain path
// unless told otherwise, and that path reads no probes: the slice sends
// them down the material pipelines when the level has a bake
// (Renderer3D.ModelMaterials). Read at the pixels: from the open side,
// looking west into the room, the crate's top and the walker are darker
// with the bake than under the frame's constant ambient light, as the
// wall behind them is; in the yard, the room behind the viewer, the lamp
// post and the second crate are the same to the byte with the bake and
// without.
func TestSliceLightModels(t *testing.T) {
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	o, s, err := startWith(c, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !o.r3.ModelMaterials {
		t.Error("the level has baked light and the slice's models are on the plain path, which reads no probes")
	}
	shot := func(tick int, probes *render.ProbeSet) []byte {
		if err := o.r3.SetProbes(probes); err != nil {
			t.Fatal(err)
		}
		pix, err := frameAt(o, s, tick)
		if err != nil {
			t.Fatal(err)
		}
		return append([]byte(nil), pix...)
	}
	// The yard first (tick 300: the viewer 9 m past the open side looking
	// east, the lamp post and the second crate ahead, the room behind):
	// outside every volume, models included.
	yardOn, yardOff := shot(300, s.probes), shot(300, nil)
	if !bytes.Equal(yardOn, yardOff) {
		t.Error("in the yard, the room behind, the bake changes the picture")
	}
	ready := 0
	for _, p := range s.props {
		if _, ok := s.propModel(p); ok && p.cell == "exterior" {
			ready++
		}
	}
	if ready != 2 {
		t.Fatalf("%d of the yard's two props are drawn at tick %d: the yard's picture holds no models to compare", ready, s.tick)
	}
	// Tick 1100: the viewer at x 4.9 on the way back, looking west.
	with, without := shot(1100, s.probes), shot(1100, nil)
	vp, _ := s.camera(shotW, shotH)
	lum := func(pix []byte, at core.Vec3) float64 {
		cp := vp.MulVec4(core.V4(at.X, at.Y, at.Z, 1))
		x, y := int((cp.X/cp.W*0.5+0.5)*shotW), int((0.5-cp.Y/cp.W*0.5)*shotH)
		if cp.W <= 0 || x < 1 || y < 1 || x >= shotW-1 || y >= shotH-1 {
			t.Fatalf("the point %v is not in the picture", at)
		}
		var sum float64
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				i := ((y+dy)*shotW + x + dx) * 4
				sum += (0.2126*float64(pix[i]) + 0.7152*float64(pix[i+1]) + 0.0722*float64(pix[i+2])) / 9
			}
		}
		return sum
	}
	wp := s.level.Walker.Pos
	crate := s.level.Cells[0].Props[0]
	for _, pl := range []struct {
		name string
		at   core.Vec3
	}{
		{"the west wall (a level box)", core.V3(-6, 1.6, 0)},
		{"the crate's top (a prop)", core.V3(crate.Pos[0], crate.Pos[1]+0.5*crate.Scale[1], crate.Pos[2])},
		{"the walker, 1 m up (a skinned model)", core.V3(wp[0], wp[1]+1, wp[2])},
	} {
		a, b := lum(without, pl.at), lum(with, pl.at)
		t.Logf("%-38s %.1f of 255 under the frame's ambient light, %.1f with the bake", pl.name, a, b)
		// In the room's shade the bake holds 0.005 to 0.025 where the
		// frame's ambient term is 0.055: everything there is darker by a
		// fifth at the very least.
		if !(b < 0.8*a) {
			t.Errorf("%s reads %.1f with the bake and %.1f without: it does not take the room's baked light", pl.name, b, a)
		}
	}
	if warm, onPath := o.r3.PipelineCounts(); warm == 0 || onPath != 0 {
		t.Errorf("pipelines: %d warmed, %d built on the render path", warm, onPath)
	}
}
