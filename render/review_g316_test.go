//go:build !js

package render

// Independent review of roadmap G3-16 (baked indirect light in probe
// volumes), round 1. review_g316_off_test.go beside this file is the part
// that also runs in the tree without the ticket (7132989); the tests here
// need the ticket's code.
//
// Tests that fail here state a finding of the review (the report,
// .loop/review-G3-16-r1.md, names each); the rest hold what the review
// checked and found true.

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/particles"
)

// rvG316Set is three volumes with every probe face its own colour: A and B
// overlap (B has one probe along x; A has no fade on its +z face), C stands
// off A's corner so that their fades overlap where both weigh under 1.
func rvG316Set() *ProbeSet {
	rng := probeRNG(316)
	mk := func(v ProbeVolume) ProbeVolume {
		v.Probes = make([]Probe, v.Count())
		for i := range v.Probes {
			for f := 0; f < 6; f++ {
				for c := 0; c < 3; c++ {
					v.Probes[i][f][c] = 0.05 + 0.95*rng.float()
				}
			}
		}
		return v
	}
	return &ProbeSet{Volumes: []ProbeVolume{
		mk(ProbeVolume{Min: core.V3(-4, 0, -3), Max: core.V3(2, 3, 3), Counts: [3]int{3, 2, 4},
			FadeMin: core.V3(0.5, 0.25, 1), FadeMax: core.V3(2, 0.5, 0)}),
		mk(ProbeVolume{Min: core.V3(1, -1, -2), Max: core.V3(6, 2, 4), Counts: [3]int{1, 3, 2},
			FadeMin: core.V3(1.5, 1, 0.75), FadeMax: core.V3(1, 1, 1)}),
		mk(ProbeVolume{Min: core.V3(-9, 0.5, -9), Max: core.V3(-5.5, 2, -4.5), Counts: [3]int{2, 1, 1},
			FadeMin: core.V3(3, 3, 3), FadeMax: core.V3(3, 3, 3)}),
	}}
}

// rvBasis is a rotation that takes +y to the unit vector n, and the
// tangent it takes +x to.
func rvBasis(n core.Vec3) (core.Mat4, core.Vec3) {
	a := core.V3(1, 0, 0)
	if math32.Abs(n.X) > 0.9 {
		a = core.V3(0, 0, 1)
	}
	t := a.Sub(n.Scale(a.Dot(n))).Normalize()
	b := t.Cross(n)
	return core.Mat4{t.X, t.Y, t.Z, 0, n.X, n.Y, n.Z, 0, b.X, b.Y, b.Z, 0, 0, 0, 0, 1}, t
}

// The shader is ProbeSet.Light everywhere, not only on the strip
// TestProbeWalkGPU reads: slabs through the three volumes of rvG316Set at
// nine orientations (square to each axis both ways, and turned), drawn
// from straight above each, every pixel against the CPU reading at the
// pixel's own world point. A pixel is one of: outside every volume, inside
// one, in one's fade, in two that add to less than the whole, in two that
// add to more.
func TestReviewG316ShaderIsLight(t *testing.T) {
	const w, h = 240, 240
	const half = 12 // metres from the picture's middle to its edge
	set := rvG316Set()
	if err := set.Check(); err != nil {
		t.Fatal(err)
	}
	v := newProbeView(t, w, h)
	fs := DefaultFrameSettings()
	fs.Tonemap, fs.Exposure = TonemapHDR, 1
	fs.Ambient = RGBA{R: 0.30, G: 0.36, B: 0.45, A: 1}
	fs.Sun = RGBA{R: 1e-6, G: 1e-6, B: 1e-6, A: 1}
	v.r3.SetFrameSettings(fs)
	outdoor := [3]float32{0.30, 0.36, 0.45}
	albedo := [3]float32{0.5, 0.6, 0.7}
	errs := gpu.ErrorCount()
	type plane struct {
		name string
		c, n core.Vec3
	}
	planes := []plane{
		{"floor at A's bottom face", core.V3(0, -0.01, 0), core.V3(0, 1, 0)},
		{"level at y 1.5", core.V3(0, 1.5, 0), core.V3(0, 1, 0)},
		{"level in A's top fade", core.V3(0, 3.2, 0), core.V3(0, 1, 0)},
		{"a ceiling at y 1", core.V3(0, 1, 0), core.V3(0, -1, 0)},
		{"a wall facing +x at x 0.5", core.V3(0.5, 1, 0), core.V3(1, 0, 0)},
		{"a wall facing -z at z 0.3", core.V3(0, 1, 0.3), core.V3(0, 0, -1)},
		{"turned (1,2,3)", core.V3(0, 1, 0), core.V3(1, 2, 3).Normalize()},
		{"turned (-2,-1,2) through C's corner", core.V3(-5, 1, -4), core.V3(-2, -1, 2).Normalize()},
		{"nearly level (n.x² under the face minimum)", core.V3(0, 1.2, 0), core.V3(0.03, 1, 0).Normalize()},
	}
	kinds := []string{"outside", "inside one", "one fade", "two under 1", "two or more over 1"}
	count := make([]int, len(kinds))
	worst := make([]float64, len(kinds))
	bad := 0
	for _, pl := range planes {
		rot, tan := rvBasis(pl.n)
		scene := []TraceInstance{{Model: core.Mat4Translate(pl.c).Mul(rot).Mul(core.Mat4Scale(core.V3(60, 0.02, 60))), Color: albedo}}
		eye := pl.c.Add(pl.n.Scale(30))
		vp := core.Mat4Ortho(-half, half, -half, half, 1, 60).Mul(core.Mat4LookAt(eye, pl.c, tan))
		inv, ok := vp.Inverse()
		if !ok {
			t.Fatal("no inverse")
		}
		if err := v.r3.SetProbes(nil); err != nil {
			t.Fatal(err)
		}
		v.draw(scene, vp, core.V3(-0.3, -1, -0.4), eye)
		without := v.read()
		if err := v.r3.SetProbes(set); err != nil {
			t.Fatal(err)
		}
		v.draw(scene, vp, core.V3(-0.3, -1, -0.4), eye)
		with := v.read()
		var planeWorst float64
		for py := 0; py < h; py++ {
			for px := 0; px < w; px++ {
				p4 := inv.MulVec4(core.V4((float32(px)+0.5)/w*2-1, 1-(float32(py)+0.5)/h*2, 0.5, 1))
				p := core.V3(p4.X/p4.W, p4.Y/p4.W, p4.Z/p4.W)
				p = p.Sub(pl.n.Scale(pl.n.Dot(p.Sub(pl.c)) - 0.01)) // onto the slab's top face
				// A's +z face has no fade: a millimetre, which no pixel is held to.
				if math32.Abs(p.Z-3.0005) < 0.003 {
					continue
				}
				nIn, nFade := 0, 0
				var total float32
				for i := range set.Volumes {
					wv := set.Volumes[i].Weight(p)
					total += wv
					if wv >= 1 {
						nIn++
					} else if wv > 0 {
						nFade++
					}
				}
				kind := 0
				switch {
				case nIn+nFade == 0:
				case nIn == 1 && nFade == 0:
					kind = 1
				case nIn == 0 && nFade == 1:
					kind = 2
				case total < 1:
					kind = 3
				default:
					kind = 4
				}
				want := set.Light(p, pl.n, outdoor)
				i := (py*w + px) * 3
				for c := 0; c < 3; c++ {
					if o := without[i+c] / float64(albedo[c]); math.Abs(o-float64(outdoor[c])) > 0.002*float64(outdoor[c]) {
						t.Fatalf("%s: without probes the pixel (%d, %d) holds %.5f of the ambient light %.5f", pl.name, px, py, o, outdoor[c])
					}
					got, wc := with[i+c]/float64(albedo[c]), float64(want[c])
					e := math.Abs(got-wc) / wc
					worst[kind] = max(worst[kind], e)
					planeWorst = max(planeWorst, e)
					if math.Abs(got-wc) > 0.003*wc+1e-4 {
						if bad < 12 {
							t.Errorf("%s: at %v (%s) channel %d the shader gives %.5f, ProbeSet.Light %.5f", pl.name, p, kinds[kind], c, got, wc)
						}
						bad++
					}
				}
				count[kind]++
			}
		}
		t.Logf("%-46s worst %.3f%%", pl.name, 100*planeWorst)
	}
	for k := range kinds {
		t.Logf("%-20s %7d pixels, the shader off ProbeSet.Light by at most %.3f%%", kinds[k], count[k], 100*worst[k])
		if count[k] < 500 {
			t.Errorf("only %d pixels were %s: the planes do not cover the case", count[k], kinds[k])
		}
	}
	if bad > 0 {
		t.Errorf("%d pixel channels are off", bad)
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// Off is off, for every kind of material draw: with a set given and taken
// away, with an empty set, and with a volume a kilometre off, each of the
// three pictures (HDR with motion vectors, HDR, LDR) is the bytes of the
// picture drawn with no probe ever set; and with a volume over the scene
// every kind of draw changes (so each variant reads the probes).
func TestReviewG316OffVariants(t *testing.T) {
	long(t) // fifteen pictures, each on a renderer of its own
	never, vps := rvG316Pictures(t, nil)
	cover := &ProbeSet{Volumes: []ProbeVolume{{Min: core.V3(-8, -2, -8), Max: core.V3(8, 6, 8), Counts: [3]int{2, 2, 2}, Probes: make([]Probe, 8)}}}
	for i := range cover.Volumes[0].Probes {
		for f := 0; f < 6; f++ {
			cover.Volumes[0].Probes[i][f] = [3]float32{1.5, 0.02, 0.9}
		}
	}
	far := &ProbeSet{Volumes: append([]ProbeVolume(nil), cover.Volumes...)}
	far.Volumes[0].Min.X += 1000
	far.Volumes[0].Max.X += 1000
	set := func(s *ProbeSet, when string) func(way, at string, r *Renderer3D) {
		return func(way, at string, r *Renderer3D) {
			if at == when {
				if err := r.SetProbes(s); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	on, _ := rvG316Pictures(t, set(cover, "first"))
	gone, _ := rvG316Pictures(t, func(way, at string, r *Renderer3D) {
		if at == "first" {
			set(cover, "first")(way, at, r)
		} else {
			set(nil, "read")(way, at, r)
		}
	})
	empty, _ := rvG316Pictures(t, set(&ProbeSet{}, "first"))
	away, _ := rvG316Pictures(t, set(far, "first"))
	late, _ := rvG316Pictures(t, set(cover, "read")) // given after a frame was drawn without
	for _, way := range []string{"hdr-vel", "hdr", "ldr"} {
		for what, p := range map[string][]byte{"a set given and taken away": gone[way], "an empty set": empty[way], "a volume a kilometre away": away[way]} {
			if !bytes.Equal(p, never[way]) {
				t.Errorf("%s, %s: the picture is not the one drawn with no probes ever set", way, what)
			}
		}
		if !bytes.Equal(late[way], on[way]) {
			t.Errorf("%s: a set given after the first frame draws another picture than one given before it", way)
		}
		bpp := len(never[way]) / (velW * velH)
		places := append([]struct {
			name string
			at   core.Vec3
		}{{"the skinned bar", core.V3(0.3, 0.5, -0.3)}, {"the faded skinned bar", core.V3(-0.7, 0.5, 0.6)}}, rvG316Places...)
		for _, pl := range places {
			u, vv := velUV(vps[way], pl.at)
			x, y := int(u*velW), int(vv*velH)
			if x < 2 || y < 2 || x >= velW-2 || y >= velH-2 {
				t.Fatalf("%s is not in the picture", pl.name)
			}
			changed := false
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					i := ((y+dy)*velW + x + dx) * bpp
					if !bytes.Equal(never[way][i:i+bpp], on[way][i:i+bpp]) {
						changed = true
					}
				}
			}
			if !changed {
				t.Errorf("%s: %s is drawn the same with a probe volume over it", way, pl.name)
			}
		}
	}
}

// The probes' buffer: what a renderer holds for them, when it is replaced
// and that it goes with the renderer. And SetProbes between Begin and
// Render: the frame drawn is the one of a renderer that had the set all
// along.
func TestReviewG316SetProbesLifecycle(t *testing.T) {
	dev, q := headlessDevice(t)
	errs := gpu.ErrorCount()
	before := dev.AllocatedBytes()
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			r3.Release()
		}
	}()
	base := dev.AllocatedBytes()
	big := &ProbeSet{Volumes: []ProbeVolume{{Min: core.V3(-8, -2, -8), Max: core.V3(8, 6, 8), Counts: [3]int{16, 16, 16}, Probes: make([]Probe, 4096)}}}
	small := probeWalkSet(3, [3]float32{0.1, 0.1, 0.1})
	if err := r3.SetProbes(small); err != nil {
		t.Fatal(err)
	}
	withSmall := dev.AllocatedBytes()
	if err := r3.SetProbes(big); err != nil {
		t.Fatal(err)
	}
	withBig := dev.AllocatedBytes()
	if st := r3.ProbeStats(); st != (ProbeStats{Volumes: 1, Probes: 4096, Bytes: 393904}) || big.Bytes() != 393904 {
		t.Errorf("a full set: the renderer holds %+v, the set says %d bytes; the docs say 393,904", st, big.Bytes())
	}
	for i := 0; i < 20; i++ {
		if err := r3.SetProbes(big); err != nil {
			t.Fatal(err)
		}
		if err := r3.SetProbes(small); err != nil {
			t.Fatal(err)
		}
	}
	again := dev.AllocatedBytes()
	if err := r3.SetProbes(nil); err != nil {
		t.Fatal(err)
	}
	afterNil := dev.AllocatedBytes()
	t.Logf("device bytes: %d before the renderer, %d with it (%d of them for no probes); %+d with 48 probes, %+d with 4096; after 20 more sets %+d; after SetProbes(nil) %+d against the renderer alone (ProbeStats %+v)",
		before, base, probeHeadBytes+96, withSmall-base, withBig-base, again-withBig, afterNil-base, r3.ProbeStats())
	if again != withBig {
		t.Errorf("setting the same sets again moved the device's bytes by %d", again-withBig)
	}
	if got, want := withBig-base, int64(393904-(probeHeadBytes+96)); got != want {
		t.Errorf("a full set took %d bytes more than no probes, want %d", got, want)
	}
	// Between Begin and Render.
	target, view, dview, release := drawTargets(dev, 96, 96)
	targetsReleased := false
	defer func() {
		if !targetsReleased {
			release()
		}
	}()
	m := &Material{Color: RGBA{R: 0.6, G: 0.6, B: 0.6, A: 1}, Roughness: 1}
	defer m.Release()
	eye := core.V3(3, 4, 6)
	vp := core.Mat4Perspective(0.9, 1, 0.1, 100).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	lit := &ProbeSet{Volumes: []ProbeVolume{{Min: core.V3(-8, -2, -8), Max: core.V3(8, 6, 8), Counts: [3]int{16, 16, 16}, Probes: make([]Probe, 4096)}}}
	for i := range lit.Volumes[0].Probes {
		for f := 0; f < 6; f++ {
			lit.Volumes[0].Probes[i][f] = [3]float32{0.9, 0.1, 0.4}
		}
	}
	shot := func(r *Renderer3D, mid func()) []byte {
		r.Begin(vp, core.V3(-0.3, -1, -0.4), eye)
		r.DrawMaterial(r.CubeMesh(), core.Mat4Scale(core.V3(6, 0.2, 6)), m)
		r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(0, 0.6, 0)), m)
		if mid != nil {
			mid()
		}
		enc := dev.CreateCommandEncoder()
		if err := r.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		q.Submit(enc.Finish())
		pix, err := dev.ReadTexture(q, target, 96, 96)
		if err != nil {
			t.Fatal(err)
		}
		return append([]byte(nil), pix...)
	}
	// A second renderer that has the set from the start is the reference.
	ref3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	if err := ref3.SetProbes(lit); err != nil {
		t.Fatal(err)
	}
	want := shot(ref3, nil)
	ref3.Release()
	// A fresh renderer, whose buffer must grow (and its bind groups be made
	// again) inside the frame.
	mid3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	plain := shot(mid3, nil)
	got := shot(mid3, func() {
		if err := mid3.SetProbes(lit); err != nil {
			t.Fatal(err)
		}
	})
	if bytes.Equal(plain, want) {
		t.Fatal("the probes change nothing in this picture")
	}
	if !bytes.Equal(got, want) {
		t.Errorf("SetProbes between Begin and Render: the frame is not the set's (it equals the picture without probes: %v)", bytes.Equal(got, plain))
	}
	mid3.Release()
	r3.Release()
	released = true
	release()
	targetsReleased = true
	if after := dev.AllocatedBytes(); after != before {
		t.Errorf("after Release the device holds %d bytes more than before the renderer", after-before)
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// The reference tracer's mean in 16-bit floats (the commit: it "loses light
// past about a hundred frames"): the room's floor in shade and its sunlit
// floor after 48, 256 and 1024 frames. Logged; the one thing held is that
// at 48 frames, where TestProbeAgainstPathTracer reads it, two runs of the
// tracer started apart agree (its noise is the pixel's and the frame's
// number, not the clock's).
func TestReviewG316PathTracerMean(t *testing.T) {
	long(t) // 1072 frames of the tracer
	const w, h = 320, 240
	scene, _, bake := probeTestRoom()
	v := newProbeView(t, w, h)
	v.r3.SetTraceScene(scene)
	proj, view, _ := probeRoomCamera(w, h)
	vp := proj.Mul(view)
	shown := v.dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	sview := shown.CreateView()
	defer func() { sview.Release(); shown.Release() }()
	run := func(frames []int) map[int][2]float64 {
		pt, err := NewPathTracer(v.dev, v.q, gpu.FormatRGBA8Unorm)
		if err != nil {
			t.Fatal(err)
		}
		defer pt.Release()
		pt.Projection, pt.View = proj, view
		pt.SunDir, pt.Sun = bake.SunDir, bake.Sun
		pt.SkyTop, pt.SkyHorizon = bake.SkyTop, bake.SkyHorizon
		pt.Bounces = bake.Bounces + 1
		out := map[int][2]float64{}
		for i := 1; i <= frames[len(frames)-1]; i++ {
			enc := v.dev.CreateCommandEncoder()
			pt.Render(enc, v.r3, sview, w, h)
			v.q.Submit(enc.Finish())
			for _, f := range frames {
				if f == i {
					pix, err := v.dev.ReadTexture(v.q, pt.acc[pt.cur].tex, w, h)
					if err != nil {
						t.Fatal(err)
					}
					ref := probeRadiance(t, pix, w, h)
					out[f] = [2]float64{probeLum(probePatch(t, ref, w, h, vp, probeRoomPlaces[1].at, 10, 7)), probeLum(probePatch(t, ref, w, h, vp, probeRoomPlaces[5].at, 10, 7))}
				}
			}
		}
		return out
	}
	a := run([]int{48, 256, 1024})
	b := run([]int{48})
	for _, f := range []int{48, 256, 1024} {
		t.Logf("after %4d frames: the floor in shade across the room %.5f, the sunlit floor %.5f", f, a[f][0], a[f][1])
	}
	if a[48] != b[48] {
		t.Errorf("two runs of the tracer differ at 48 frames: %v and %v", a[48], b[48])
	}
	t.Logf("the shade at 1024 frames is %.1f%% of the shade at 48, the sunlit floor %.1f%%", 100*a[1024][0]/a[48][0], 100*a[1024][1]/a[48][1])
}

// The three readings of the room beside a fourth that owes nothing to
// probes or to 16-bit floats: at each place of probeRoomPlaces that is in
// shade, one probe baked on the surface itself (2 cm off it, 65,536 rays,
// the bake's three lit surfaces) times the surface's colour is the
// radiance the reference tracer converges to at one bounce more. Logged:
// how far the tracer's 48-frame mean is from it (what its mean in 16-bit
// floats and its 15,000 paths cost), and how far the probes are.
func TestReviewG316ReferenceTruth(t *testing.T) {
	long(t) // 175 probes of 8192 rays
	const w, h = 320, 240
	scene, _, bake := probeTestRoom()
	set, _ := probeRoomBake()
	v := newProbeView(t, w, h)
	v.r3.SetTraceScene(scene)
	v.r3.SetFrameSettings(probeRoomSettings(bake))
	if err := v.r3.SetProbes(set); err != nil {
		t.Fatal(err)
	}
	proj, view, eye := probeRoomCamera(w, h)
	vp := proj.Mul(view)
	v.draw(scene, vp, bake.SunDir, eye)
	raster := v.read()
	pt, err := NewPathTracer(v.dev, v.q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer pt.Release()
	shown := v.dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	sview := shown.CreateView()
	defer func() { sview.Release(); shown.Release() }()
	pt.Projection, pt.View = proj, view
	pt.SunDir, pt.Sun = bake.SunDir, bake.Sun
	pt.SkyTop, pt.SkyHorizon = bake.SkyTop, bake.SkyHorizon
	pt.Bounces = bake.Bounces + 1
	for i := 0; i < 48; i++ {
		enc := v.dev.CreateCommandEncoder()
		pt.Render(enc, v.r3, sview, w, h)
		v.q.Submit(enc.Finish())
	}
	pix, err := v.dev.ReadTexture(v.q, pt.acc[pt.cur].tex, w, h)
	if err != nil {
		t.Fatal(err)
	}
	ref := probeRadiance(t, pix, w, h)
	truthBake := bake
	truthBake.Rays, truthBake.Seed = 8192, 99
	inv, _ := vp.Inverse()
	cpu := newTraceCPU(scene)
	var sumPT, sumProbe float64
	n := 0
	for _, pl := range probeRoomPlaces {
		if pl.direct {
			continue
		}
		nrm, albedo := core.V3(0, 1, 0), [3]float32{0.6, 0.6, 0.6}
		switch {
		case pl.at.X == -4:
			nrm = core.V3(1, 0, 0)
		case pl.at.Z == -3:
			nrm, albedo = core.V3(0, 0, 1), [3]float32{0.8, 0.08, 0.06}
		case pl.at.Y == 3:
			nrm = core.V3(0, -1, 0)
		}
		// The patch the tests read is 21 by 15 pixels, which is up to a
		// metre of floor at the room's far end: the truth is the mean of
		// the surface points under every third pixel of it (7 by 5).
		cp := vp.MulVec4(core.V4(pl.at.X, pl.at.Y, pl.at.Z, 1))
		cx, cy := int((cp.X/cp.W*0.5+0.5)*float32(w)), int((0.5-cp.Y/cp.W*0.5)*float32(h))
		var want, middle float64
		pts, other := 0, 0
		nrm0 := nrm
		_ = albedo
		for dy := -6; dy <= 6; dy += 3 {
			for dx := -9; dx <= 9; dx += 3 {
				nx, ny := (float32(cx+dx)+0.5)/w*2-1, 1-(float32(cy+dy)+0.5)/h*2
				a4, b4 := inv.MulVec4(core.V4(nx, ny, 0.1, 1)), inv.MulVec4(core.V4(nx, ny, 0.9, 1))
				a3, b3 := core.V3(a4.X/a4.W, a4.Y/a4.W, a4.Z/a4.W), core.V3(b4.X/b4.W, b4.Y/b4.W, b4.Z/b4.W)
				// What the pixel shows: the surface the eye's ray meets (a
				// patch near a corner holds pixels of two surfaces).
				rd := b3.Sub(a3).Normalize()
				th, ok := cpu.nearest(eye, rd, 0.01, 4000)
				if !ok {
					t.Fatalf("%s: a pixel of the patch shows the sky", pl.name)
				}
				hit, nrm, albedo := eye.Add(rd.Scale(th.t)), th.n, th.color
				if nrm != nrm0 {
					other++
				}
				c := hit.Add(nrm.Scale(0.02))
				one := []ProbeVolume{{Min: c.Sub(core.V3(0.001, 0.001, 0.001)), Max: c.Add(core.V3(0.001, 0.001, 0.001)), Counts: [3]int{1, 1, 1}}}
				truth, _, err := BakeProbes(scene, one, truthBake)
				if err != nil {
					t.Fatal(err)
				}
				e := truth.Volumes[0].Probes[0].Ambient(nrm)
				l := probeLum([3]float64{float64(e[0] * albedo[0]), float64(e[1] * albedo[1]), float64(e[2] * albedo[2])})
				want += l
				pts++
				if dx == 0 && dy == 0 {
					middle = l
					if hit.Sub(pl.at).Length() > 0.2 {
						t.Fatalf("%s: the patch's middle pixel is at %v on the surface, not at %v", pl.name, hit, pl.at)
					}
				}
			}
		}
		want /= float64(pts)
		a, b := probeLum(probePatch(t, raster, w, h, vp, pl.at, 10, 7)), probeLum(probePatch(t, ref, w, h, vp, pl.at, 10, 7))
		t.Logf("%-36s probes on the surface under the patch %.5f (under its middle alone %.5f; %d of its %d sampled pixels show another surface); the tracer's 48-frame mean %.5f (%+.1f%%); the room's probes %.5f (%+.1f%%)", pl.name, want, middle, other, pts, b, 100*(b-want)/want, a, 100*(a-want)/want)
		sumPT += math.Abs(b-want) / want
		sumProbe += math.Abs(a-want) / want
		n++
	}
	t.Logf("mean over the %d places in shade: the tracer is off the surface's own bake by %.1f%%, the probes by %.1f%% (the test against the tracer reports 9.0%%)", n, 100*sumPT/float64(n), 100*sumProbe/float64(n))
}

// What a probe that is not a light does on screen: the room drawn in HDR
// with one probe's faces at +Inf, and with them at NaN. Counted: the
// pixels of the target that are not finite numbers.
func TestReviewG316BadProbeOnScreen(t *testing.T) {
	const w, h = 160, 120
	scene, _, bake := probeTestRoom()
	good, _ := probeRoomBake()
	v := newProbeView(t, w, h)
	v.r3.SetTraceScene(scene)
	v.r3.SetFrameSettings(probeRoomSettings(bake))
	proj, view, eye := probeRoomCamera(w, h)
	vp := proj.Mul(view)
	for _, c := range []struct {
		what string
		val  float32
	}{{"the bake's own light (the baseline)", good.Volumes[0].Probes[good.Volumes[0].Index(2, 0, 2)][2][0]}, {"+Inf", math32.Inf(1)}, {"NaN", math32.NaN()}, {"-5", -5}} {
		set := &ProbeSet{Volumes: []ProbeVolume{good.Volumes[0]}}
		set.Volumes[0].Probes = append([]Probe(nil), good.Volumes[0].Probes...)
		i := set.Volumes[0].Index(2, 0, 2)
		for f := 0; f < 6; f++ {
			if c.val != good.Volumes[0].Probes[i][2][0] {
				set.Volumes[0].Probes[i][f] = [3]float32{c.val, c.val, c.val}
			}
		}
		err := v.r3.SetProbes(set)
		if err != nil {
			t.Logf("%s: SetProbes refuses it: %v", c.what, err)
			continue
		}
		v.draw(scene, vp, bake.SunDir, eye)
		pix, err := v.dev.ReadTexture(v.q, v.target, w, h)
		if err != nil {
			t.Fatal(err)
		}
		inf, nan, zero := 0, 0, 0
		for p := 0; p < w*h; p++ {
			x := probeHalf(pix[p*8:])
			switch {
			case math.IsNaN(x):
				nan++
			case math.IsInf(x, 0):
				inf++
			case x == 0:
				zero++
			}
		}
		t.Logf("one probe of %s, taken by SetProbes without an error: of %d pixels %d are infinite, %d NaN, %d black", c.what, w*h, inf, nan, zero)
		if inf+nan > 0 {
			t.Errorf("a probe of %s puts %d pixels that are not numbers into the HDR target", c.what, inf+nan)
		}
	}
}

// ---- the CPU side -----------------------------------------------------------

// DecodeProbeSet on hostile input: every cut of a good file, every byte of
// its head set to the values that matter, counts that multiply past the
// budget, a count of nothing, and 200,000 files with random bytes written
// over random places. It must return an error or a set Check passes, never
// panic, and never allocate for probes the file does not hold.
func TestReviewG316DecodeHostile(t *testing.T) {
	set := rvG316Set()
	good := set.Encode()
	if _, err := DecodeProbeSet(good); err != nil {
		t.Fatal(err)
	}
	try := func(what string, b []byte) (s *ProbeSet, err error) {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s: DecodeProbeSet panicked: %v", what, r)
				err = errProbeFile
			}
		}()
		return DecodeProbeSet(b)
	}
	for n := 0; n < len(good); n++ {
		if _, err := try("a file cut short", good[:n]); err == nil {
			t.Fatalf("the first %d of %d bytes were read as a probe file", n, len(good))
		}
	}
	// The head (16 bytes) and the first volume's (60), a byte at a time.
	for at := 0; at < 16+60; at++ {
		for _, val := range []byte{0, 1, 0x7f, 0x80, 0xff} {
			b := append([]byte(nil), good...)
			b[at] = val
			if s, err := try("a changed head", b); err == nil {
				if cerr := s.Check(); cerr != nil {
					t.Errorf("byte %d set to %#x: read without error, but Check says %v", at, val, cerr)
				}
			}
		}
	}
	u32 := func(b []byte, at int, v uint32) { binary.LittleEndian.PutUint32(b[at:], v) }
	head := func(vols uint32) []byte {
		b := append([]byte(probeMagic), 0, 0, 0, 0, 0, 0, 0, 0)
		u32(b, 8, probeVersion)
		u32(b, 12, vols)
		return b
	}
	vol := func(cx, cy, cz uint32) []byte {
		b := make([]byte, 60)
		for i, f := range []float32{0, 0, 0, 1, 1, 1, 0, 0, 0, 0, 0, 0} {
			u32(b, i*4, math.Float32bits(f))
		}
		u32(b, 48, cx)
		u32(b, 52, cy)
		u32(b, 56, cz)
		return b
	}
	cases := map[string][]byte{
		"4 billion volumes":                         head(0xffffffff),
		"2 billion volumes":                         head(0x80000000),
		"a volume of 4096³ probes and no payload":   append(head(1), vol(4096, 4096, 4096)...),
		"a volume of 65536×65536×1 (overflows u32)": append(head(1), vol(65536, 65536, 1)...),
		"a volume of 4096×2×1 and no payload":       append(head(1), vol(4096, 2, 1)...),
		"a volume of 0×1×1":                         append(head(1), vol(0, 1, 1)...),
		"eight volumes of 4096 and no payload":      append(head(8), vol(4096, 1, 1)...),
		"no volumes and a tail":                     append(head(0), 1, 2, 3, 4),
	}
	for what, b := range cases {
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		_, err := try(what, b)
		runtime.ReadMemStats(&m1)
		if err == nil {
			t.Errorf("%s was read as a probe file", what)
		}
		if grew := m1.TotalAlloc - m0.TotalAlloc; grew > 1<<16 {
			t.Errorf("%s: refusing it allocated %d bytes", what, grew)
		}
	}
	// Two volumes of 4096 probes, whole: over the set's budget, refused
	// after reading (bounded by the file's own size).
	two := head(2)
	for i := 0; i < 2; i++ {
		two = append(two, vol(4096, 1, 1)...)
		two = append(two, make([]byte, 4096*72)...)
	}
	if _, err := try("two full volumes", two); err == nil {
		t.Error("8192 probes in two volumes were read as a probe file")
	}
	if s, err := try("no volumes", head(0)); err != nil || len(s.Volumes) != 0 {
		t.Errorf("a file of no volumes: %v", err)
	}
	// Random damage.
	rng := probeRNG(99)
	okCount := 0
	for i := 0; i < 200000; i++ {
		b := append([]byte(nil), good...)
		for k := 1 + int(rng.next()%4); k > 0; k-- {
			at := int(rng.next() % uint64(len(b)))
			if rng.next()%3 == 0 {
				at = int(rng.next() % (16 + 60)) // the head, more often
			}
			b[at] = byte(rng.next())
		}
		if rng.next()%16 == 0 {
			b = b[:int(rng.next()%uint64(len(b)+1))]
		}
		if s, err := try("random damage", b); err == nil {
			okCount++
			if cerr := s.Check(); cerr != nil {
				t.Fatalf("a damaged file was read without error, but Check says %v", cerr)
			}
		}
	}
	t.Logf("%d of 200000 damaged files still read (damage in the payload, or in a fade or a corner that stays a box)", okCount)
}

// A probe that is not a number, or not finite, or negative: Check, the
// decoder and SetProbes are the gates a set passes on its way into the
// shader, where one such value is one pixel's NaN and, through Post's
// bloom and temporal filter, more of the picture's.
func TestReviewG316ProbeValuesNotFinite(t *testing.T) {
	for _, c := range []struct {
		what string
		val  float32
	}{{"NaN", math32.NaN()}, {"+Inf", math32.Inf(1)}, {"a negative light", -5}} {
		set := probeWalkSet(3, [3]float32{0.1, 0.1, 0.1})
		set.Volumes[0].Probes[7][2][1] = c.val
		if set.Check() == nil {
			t.Errorf("Check passes a set with a probe of %s", c.what)
		}
		if _, err := DecodeProbeSet(set.Encode()); err == nil {
			t.Errorf("DecodeProbeSet reads a file with a probe of %s", c.what)
		}
		l := set.Light(core.V3(-3, 0, -1), core.V3(0, 1, 0), [3]float32{0.3, 0.3, 0.3})
		t.Logf("%s in one probe: the light beside it is %v", c.what, l)
	}
	// The bake itself makes them from a sky that is not a number.
	vol := []ProbeVolume{{Min: core.V3(-1, 0, -1), Max: core.V3(1, 2, 1), Counts: [3]int{1, 1, 1}}}
	set, _, err := BakeProbes(nil, vol, ProbeBake{SkyTop: [3]float32{math32.NaN(), 1, 1}, SkyHorizon: [3]float32{1, 1, 1}, Rays: 16})
	if err == nil && set.Volumes[0].Probes[0][2][0] != set.Volumes[0].Probes[0][2][0] {
		t.Errorf("BakeProbes under a sky of NaN returns a set of NaN and no error; Check on it: %v", set.Check())
	}
}

// The fade's bound, away from the one face TestProbeWalkStep walks
// through: at an edge and a corner of the box (two and three fades
// multiplied), with a different fade on each face. What is held is what
// the docs say: no more than 1.5/F of the difference a metre, F the
// shortest of the fades the point is in.
func TestReviewG316FadeCorners(t *testing.T) {
	indoor, outdoor := [3]float32{1, 1, 1}, [3]float32{0, 0, 0}
	v := ProbeVolume{Min: core.V3(-1, -1, -1), Max: core.V3(1, 1, 1), Counts: [3]int{1, 1, 1},
		FadeMin: core.V3(0.5, 2, 1), FadeMax: core.V3(2, 1, 0.5), Probes: []Probe{{indoor, indoor, indoor, indoor, indoor, indoor}}}
	set := &ProbeSet{Volumes: []ProbeVolume{v}}
	const d = 0.004
	var worstFace, worstEdge, worstCorner float64
	var atEdge, atCorner core.Vec3
	up := core.V3(0, 1, 0)
	for x := float32(-1.6); x <= 3.1; x += 0.05 {
		for y := float32(-3.1); y <= 2.1; y += 0.05 {
			for z := float32(-2.1); z <= 1.6; z += 0.05 {
				p := core.V3(x, y, z)
				outs := 0
				f := float32(1e9)
				if x < -1 {
					outs, f = outs+1, min(f, 0.5)
				}
				if x > 1 {
					outs, f = outs+1, min(f, 2)
				}
				if y < -1 {
					outs, f = outs+1, min(f, 2)
				}
				if y > 1 {
					outs, f = outs+1, min(f, 1)
				}
				if z < -1 {
					outs, f = outs+1, min(f, 1)
				}
				if z > 1 {
					outs, f = outs+1, min(f, 0.5)
				}
				if outs == 0 {
					continue
				}
				// The gradient's length, by central differences.
				g := func(e core.Vec3) float64 {
					a, b := set.Light(p.Add(e), up, outdoor), set.Light(p.Sub(e), up, outdoor)
					return float64(a[0]-b[0]) / (2 * d)
				}
				gx, gy, gz := g(core.V3(d, 0, 0)), g(core.V3(0, d, 0)), g(core.V3(0, 0, d))
				rel := math.Sqrt(gx*gx+gy*gy+gz*gz) / (1.5 / float64(f))
				switch outs {
				case 1:
					worstFace = max(worstFace, rel)
				case 2:
					if rel > worstEdge {
						worstEdge, atEdge = rel, p
					}
				default:
					if rel > worstCorner {
						worstCorner, atCorner = rel, p
					}
				}
			}
		}
	}
	t.Logf("the steepest metre over 1.5/F (F the shortest fade the point is in): past one face %.3f, past an edge %.3f (at %v), past a corner %.3f (at %v)", worstFace, worstEdge, atEdge, worstCorner, atCorner)
	if worstFace > 1.03 || worstEdge > 1.03 || worstCorner > 1.03 {
		t.Errorf("the light moves faster than 1.5/F of the difference a metre: %.3f past a face, %.3f past an edge, %.3f past a corner", worstFace, worstEdge, worstCorner)
	}
}

// Where two volumes' fades meet. The docs' bound is "1.5/F of the
// difference between the volume's light and the frame's": what the light
// does across two fades at once, and whether it is continuous where a
// weight reaches zero, where the weights add to exactly the whole and
// where they add to little.
func TestReviewG316OverlapSteps(t *testing.T) {
	mk := func(lo, hi core.Vec3, fade float32, light [3]float32) ProbeVolume {
		return ProbeVolume{Min: lo, Max: hi, Counts: [3]int{1, 1, 1}, FadeMin: core.V3(fade, fade, fade), FadeMax: core.V3(fade, fade, fade),
			Probes: []Probe{{light, light, light, light, light, light}}}
	}
	up := core.V3(0, 1, 0)
	outdoor := [3]float32{0.5, 0.5, 0.5}
	// Two rooms 1 m apart, a bright one and a dark one, each fading over 2 m:
	// between them both fades are under way, in opposite directions.
	const fade = 2
	a := mk(core.V3(-10, 0, -2), core.V3(0, 3, 2), fade, [3]float32{1, 1, 1})
	b := mk(core.V3(1, 0, -2), core.V3(11, 3, 2), fade, [3]float32{0, 0, 0})
	set := &ProbeSet{Volumes: []ProbeVolume{a, b}}
	const dx = 0.001
	var worst, jump float64
	var at float32
	prev := set.Light(core.V3(-3, 1, 0), up, outdoor)
	for x := float32(-3) + dx; x < 4; x += dx {
		l := set.Light(core.V3(x, 1, 0), up, outdoor)
		step := math.Abs(float64(l[0]-prev[0])) / dx
		if step > worst {
			worst, at = step, x
		}
		jump = max(jump, math.Abs(float64(l[0]-prev[0])))
		prev = l
	}
	// The docs' bound: the difference between a volume's light and the
	// frame's is 0.5 for each of the two here.
	bound := 1.5 / fade * 0.5
	t.Logf("between two volumes whose fades overlap: the steepest metre moves the light by %.4f at x %.3f; 1.5/F of a volume's difference from the frame's light is %.4f, of the two volumes' difference from each other %.4f; the largest step in a millimetre is %.5f",
		worst, at, bound, 1.5/fade*1.0, jump)
	if jump > 3*1.5/fade*dx {
		t.Errorf("a millimetre moves the light by %.5f: a step", jump)
	}
	// Reworded in the fix round (the review: "should be reworded or dropped
	// once the docs are fixed"). As written by the reviewer this held the
	// docs' sentence "no more than 1.5/F of the difference between the
	// volume's light and the frame's", with
	//
	//	if worst > bound*1.03 { t.Errorf(...) }
	//
	// and failed at 1.14 of it: the sentence is not true where two fades
	// overlap. docs/3d.md and ProbeVolume's comment now say what is: one
	// volume's fade alone keeps that bound; where the fades of several
	// overlap the light moves by no more than the sum of their 1.5/F times
	// the largest difference between the lights that meet there (the
	// volumes' and the frame's); and they give this case as the example,
	// 0.4265 a metre, 1.14 of what one fade alone allows. Held here: that
	// figure, from both sides (so that the sentence stays a measurement),
	// and the corrected bound. TestProbeOverlapBound holds the bound on
	// sets made at random.
	if r := worst / bound; r < 1.13 || r > 1.15 {
		t.Errorf("where two fades overlap the light moves %.4f a metre, %.3f times 1.5/F of a volume's difference from the frame's (%.4f); the docs say 0.4265 and 1.14", worst, r, bound)
	}
	if sum := (1.5/fade + 1.5/fade) * 1.0; worst > sum*1.001 {
		t.Errorf("where two fades overlap the light moves %.4f a metre, over the documented bound: the sum of the two volumes' 1.5/F times the largest difference between the lights meeting there, %.4f", worst, sum)
	}
	// Continuity in the whole of a messy set: rvG316Set along lines through
	// its overlaps, a tenth of a millimetre a step. The steepest fade there
	// is 0.25 m (a millimetre at A's +z face, which the lines stay off).
	set = rvG316Set()
	var worstJump float64
	var where core.Vec3
	lines := [][2]core.Vec3{
		{core.V3(-12, 1, -1), core.V3(9, 1, 1)}, {core.V3(-12, 0.2, -11), core.V3(8, 2.5, 2.9)}, {core.V3(1.5, -3, 0), core.V3(1.5, 4, 0.5)},
		{core.V3(-6, 1, -8), core.V3(-3, 1.5, -2)}, {core.V3(-4.6, 4, -3.9), core.V3(-3.9, -0.4, -2.9)}, {core.V3(0, 1, -5), core.V3(4, 1.2, 2.9)},
	}
	for _, ln := range lines {
		n := int(ln[1].Sub(ln[0]).Length() / 0.0001)
		var prev [3]float32
		for i := 0; i <= n; i++ {
			p := ln[0].Add(ln[1].Sub(ln[0]).Scale(float32(i) / float32(n)))
			l := set.Light(p, up, outdoor)
			if i > 0 {
				for c := 0; c < 3; c++ {
					if j := math.Abs(float64(l[c] - prev[c])); j > worstJump {
						worstJump, where = j, p
					}
				}
			}
			prev = l
		}
	}
	t.Logf("rvG316Set along six lines: the largest step in 0.1 mm is %.6f (at %v); 1.5/0.25 of the whole range of light (1) in 0.1 mm would be 0.0006", worstJump, where)
	if worstJump > 0.0015 {
		t.Errorf("a tenth of a millimetre moves the light by %.5f at %v: a step", worstJump, where)
	}
}

// Inside a volume the docs bound the light's slope by "the difference
// between two neighbouring probes over their spacing". Along an axis that
// is so; across a cell's diagonal the slope is the two axes' together.
func TestReviewG316LatticeDiagonal(t *testing.T) {
	v := ProbeVolume{Min: core.V3(0, 0, 0), Max: core.V3(4, 2, 4), Counts: [3]int{2, 1, 2}, Probes: make([]Probe, 4)}
	for k := 0; k < 2; k++ {
		for i := 0; i < 2; i++ {
			l := float32(i + k)
			v.Probes[v.Index(i, 0, k)][2] = [3]float32{l, l, l}
		}
	}
	up := core.V3(0, 1, 0)
	const spacing = 2.0
	axis := 1 / spacing // every pair of neighbours along x or z differs by 1
	a, b := v.Ambient(core.V3(1.5, 1, 1.5), up), v.Ambient(core.V3(2.5, 1, 2.5), up)
	diag := float64(b[0]-a[0]) / math.Sqrt2
	t.Logf("neighbours along an axis differ by %.3f a metre; along the cell's diagonal the light moves %.3f a metre (%.2f times)", axis, diag, diag/axis)
	// Reworded in the fix round (the review: "should be reworded or dropped
	// once the docs are fixed"). As written by the reviewer this held the
	// docs' sentence "inside, by no more than the difference between two
	// neighbouring probes over their spacing" in every direction, with
	//
	//	if diag > axis*1.001 { t.Errorf(...) }
	//
	// and failed: 0.707 against 0.5. docs/3d.md and ProbeVolume.Ambient's
	// comment now say that the bound is along an axis, and that between
	// the axes the three slopes add as a box's sides add to its diagonal:
	// up to √2 times one axis's across a cell's face (this case, which the
	// docs quote) and √3 through a cell. Held here: the axis's bound along
	// each axis, the figure across the face from both sides, and the
	// corrected bound. TestProbeLatticeSlope holds the bound on lattices
	// made at random, and the √3.
	ax, az := v.Ambient(core.V3(2.5, 1, 1.5), up), v.Ambient(core.V3(1.5, 1, 2.5), up)
	if sx, sz := float64(ax[0]-a[0]), float64(az[0]-a[0]); sx > axis*1.001 || sz > axis*1.001 {
		t.Errorf("along x the light moves %.3f a metre and along z %.3f, more than the %.3f two neighbouring probes differ by over their spacing", sx, sz, axis)
	}
	if r := diag / axis; math.Abs(r-math.Sqrt2) > 0.01 {
		t.Errorf("across a cell's face the light moves %.3f a metre, %.3f times the axis's %.3f; the docs say 0.707 and √2", diag, r, axis)
	}
	if diag > axis*math.Sqrt2*1.001 {
		t.Errorf("across a cell's face the light moves %.3f a metre, over the documented bound: √2 times the %.3f of an axis", diag, axis)
	}
}

// The estimator, against a case with a closed form and not against another
// tracer: a probe 1 m over a plain of albedo 0.5 under a sun of 3 at 30° from
// overhead and a black sky. The plain's radiance is albedo·sun·cos/π
// everywhere, so with one bounce the probe's face looking down holds
// exactly that (in Ambient's units a full hemisphere of radiance L is L),
// the four looking sideways half of it, the one looking up nothing.
func TestReviewG316EstimatorClosedForm(t *testing.T) {
	plain := []TraceInstance{{Model: core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(3000, 1, 3000))), Color: [3]float32{0.5, 0.5, 0.5}}}
	vol := []ProbeVolume{{Min: core.V3(-1, 0, -1), Max: core.V3(1, 2, 1), Counts: [3]int{1, 1, 1}}}
	sunDir := core.V3(-0.5, -0.8660254, 0)
	bake := ProbeBake{SunDir: sunDir, Sun: [3]float32{3, 3, 3}, Bounces: 1, Rays: 16384, Seed: 5}
	set, _, err := BakeProbes(plain, vol, bake)
	if err != nil {
		t.Fatal(err)
	}
	p := set.Volumes[0].Probes[0]
	l := 0.5 * 3 * 0.8660254 / math.Pi // the plain's radiance
	near := func(what string, got float32, want, tol float64) {
		t.Helper()
		if math.Abs(float64(got)-want) > tol {
			t.Errorf("%s: %.5f, want %.5f", what, got, want)
		}
	}
	t.Logf("black sky, one bounce: +x %.4f -x %.4f up %.4f down %.4f +z %.4f -z %.4f; the plain's radiance %.4f", p[0][0], p[1][0], p[2][0], p[3][0], p[4][0], p[5][0], l)
	near("down", p[3][0], l, 0.01*l)
	near("up", p[2][0], 0, 1e-6)
	for _, f := range []int{0, 1, 4, 5} {
		near("sideways", p[f][0], l/2, 0.02*l)
	}
	// Two bounces change nothing on an open plain (it cannot see itself).
	bake.Bounces = 2
	set2, _, _ := BakeProbes(plain, vol, bake)
	near("down, two bounces", set2.Volumes[0].Probes[0][3][0], l, 0.01*l)
	// An even sky of 0.2: up takes it whole; the plain, lit by it as well,
	// sends back albedo·0.2 more.
	bake.SkyTop, bake.SkyHorizon = [3]float32{0.2, 0.2, 0.2}, [3]float32{0.2, 0.2, 0.2}
	set3, _, _ := BakeProbes(plain, vol, bake)
	q := set3.Volumes[0].Probes[0]
	t.Logf("even sky of 0.2, two bounces: up %.4f down %.4f sideways %.4f", q[2][0], q[3][0], q[0][0])
	near("up under the sky", q[2][0], 0.2, 0.004)
	near("down under the sky", q[3][0], l+0.5*0.2, 0.012*(l+0.1))
	near("sideways under the sky", q[0][0], (l+0.5*0.2)/2+0.1, 0.02*l)
}

// The bake's edges: no geometry, a probe inside a solid, a set of one ray,
// more goroutines, and what a full budget would cost.
func TestReviewG316BakeEdges(t *testing.T) {
	scene, vols, bake := probeTestRoom()
	bake.Rays = 256
	// The same bytes whatever GOMAXPROCS is.
	old := runtime.GOMAXPROCS(1)
	one, _, err := BakeProbes(scene, vols, bake)
	runtime.GOMAXPROCS(old)
	if err != nil {
		t.Fatal(err)
	}
	many, st, err := BakeProbes(scene, vols, bake)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(one.Encode(), many.Encode()) {
		t.Error("the bake differs between GOMAXPROCS 1 and the machine's")
	}
	perSec := float64(st.Rays) / st.Time.Seconds()
	full := float64(MaxProbes) * 4096 * float64(st.Rays) / float64(st.Probes*bake.Rays)
	t.Logf("this machine, now (other programs running): %.2f M rays a second, %.2f rays a direction; a full set (4096 probes at 4096 rays) would be %.0f M rays, %.0f s; at 65536 rays a probe, %.0f min, with no way to stop it",
		perSec/1e6, float64(st.Rays)/float64(st.Probes*bake.Rays), full/1e6, full/perSec, full*16/perSec/60)
	// A probe inside a solid (the room's west wall is x -4.3…-4): the docs
	// say it bakes the light round the solid as if it were not there.
	in := []ProbeVolume{{Min: core.V3(-4.3, 1, -1), Max: core.V3(-4, 2, 1), Counts: [3]int{1, 1, 1}}}
	buried, _, err := BakeProbes(scene, in, bake)
	if err != nil {
		t.Fatal(err)
	}
	inside := one.Light(core.V3(-3.5, 1.5, 0), core.V3(1, 0, 0), [3]float32{})
	bp := buried.Volumes[0].Probes[0]
	t.Logf("a probe inside the west wall: facing the room (+x) %.4f, facing outdoors (-x) %.4f, up %.4f; the room's own light on that wall is %.4f", bp[0][1], bp[1][1], bp[2][1], inside[1])
	// One ray, no geometry, no light: no panic, finite numbers.
	type bakeFn func() (*ProbeSet, ProbeBakeStats, error)
	for _, c := range []struct {
		what string
		f    bakeFn
	}{
		{"one ray", func() (*ProbeSet, ProbeBakeStats, error) { b := bake; b.Rays = 1; return BakeProbes(scene, vols, b) }},
		{"no scene", func() (*ProbeSet, ProbeBakeStats, error) { return BakeProbes(nil, vols, bake) }},
		{"no light", func() (*ProbeSet, ProbeBakeStats, error) { return BakeProbes(scene, vols, ProbeBake{Rays: 8}) }},
		{"no volumes", func() (*ProbeSet, ProbeBakeStats, error) { return BakeProbes(scene, nil, bake) }},
		{"a sun of NaN", func() (*ProbeSet, ProbeBakeStats, error) {
			b := bake
			b.Sun[0] = math32.NaN()
			return BakeProbes(scene, vols, b)
		}},
		{"a shape at NaN in the scene", func() (*ProbeSet, ProbeBakeStats, error) {
			s := append([]TraceInstance(nil), scene...)
			s = append(s, TraceInstance{Model: core.Mat4Scale(core.V3(math32.NaN(), 1, 1)), Color: [3]float32{1, 1, 1}})
			return BakeProbes(s, vols, bake)
		}},
	} {
		set, _, err := c.f()
		if err != nil {
			t.Logf("%s: %v", c.what, err)
			continue
		}
		bad, n := 0, 0
		for vi := range set.Volumes {
			for _, p := range set.Volumes[vi].Probes {
				for f := range p {
					for ch := range p[f] {
						n++
						if x := p[f][ch]; x != x || x < 0 || x > 1e6 {
							bad++
						}
					}
				}
			}
		}
		t.Logf("%s: %d values, %d of them not a light", c.what, n, bad)
		if bad > 0 {
			t.Errorf("%s: the bake returns %d values that are not a light (NaN, negative or huge) and no error", c.what, bad)
		}
	}
}

// The ambient cube on a face turned between axes. The docs and
// Probe.Ambient's comment bound its error by "an eighth of the difference
// between two faces", with a sky lit from above as the example. That is
// the dome's figure, not a bound: light from one direction between two
// axes (a sunlit patch of floor seen from a ramp, a doorway seen from a
// turned wall) lights the two faces alike, so their difference is nothing,
// and the face turned to meet it squarely is given 71% of what it takes
// (58% between three axes).
func TestReviewG316AmbientCubeError(t *testing.T) {
	for _, c := range []struct {
		what string
		dir  core.Vec3
	}{{"between two axes", core.V3(1, 1, 0).Normalize()}, {"between three axes", core.V3(1, 1, 1).Normalize()}} {
		var p Probe
		// A small source of radiance 1 filling a solid angle of π/100 round
		// dir: a face turned squarely to it takes 0.01 (in Ambient's units).
		p.Add(c.dir, [3]float32{1, 1, 1}, math32.Pi/100)
		got := p.Ambient(c.dir)[0]
		const due = 0.01
		faces := max(p[0][0], p[2][0], p[4][0]) - min(p[0][0], p[2][0])
		t.Logf("a small light %s: the face turned to it is given %.5f where %.5f is due (%.0f%%); the two faces it stands between hold %.5f and %.5f, so an eighth of their difference is %.5f",
			c.what, got, due, 100*got/due, p[0][0], p[2][0], (p[0][0]-p[2][0])/8)
		// Reworded in the fix round (the review: "should be reworded or
		// dropped once the docs are fixed"). As written by the reviewer
		// this held the docs' sentence "off by up to an eighth of the
		// difference between two faces", with
		//
		//	if d := math32.Abs(got - due); d > faces/8+1e-6 && c.what == "between two axes" { t.Errorf(...) }
		//
		// and failed: the faces are alike, their difference nothing, and
		// the cube is off by 29% of the light due. docs/3d.md and
		// Probe.Ambient's comment no longer give a bound in the faces'
		// difference. They say: under a sky lit evenly from above the cube
		// is an eighth of that sky's light off at worst (the dome's
		// figure, TestProbeAmbient); a face turned squarely to a small
		// light that stands between two axes is given 71% of what is due,
		// between three 58%; and whatever the light, the error is no more
		// than 42.3% of all the light arriving at the point. Held here:
		// the two figures from both sides, that the faces the light stands
		// between do hold the same (so no bound in their difference could
		// be true), and the corrected bound. TestProbeAmbientError finds
		// the 42.3% over every pair of directions.
		want := map[string]float64{"between two axes": 1 / math.Sqrt2, "between three axes": 1 / math.Sqrt(3)}[c.what]
		if r := float64(got) / due; math.Abs(r-want) > 0.005 {
			t.Errorf("%s: the face turned to a small light is given %.1f%% of what is due; the docs say %.1f%%", c.what, 100*r, 100*want)
		}
		if faces > 1e-6 {
			t.Errorf("%s: the faces the light stands between differ by %.6f; they are to hold the same", c.what, faces)
		}
		// All the light arriving at the point is the small light's: due.
		if d := math.Abs(float64(got) - due); d > 0.4227*due {
			t.Errorf("%s: the ambient cube is off by %.5f, %.1f%% of the light arriving, over the documented 42.3%%", c.what, d, 100*d/due)
		}
	}
}

// What a pixel pays that is outside every volume but inside the box that
// holds them all (the shader's early way out is that box): eight small
// volumes at the corners of a cube round the reference room, none within
// 20 m of anything drawn. TestProbeMeasure's "far" row has one volume a
// kilometre off, which the early way out answers; a level with a probe
// volume in each of several rooms has its yard between them, inside the
// box. Measured as TestProbeMeasure measures, a frame of each way in turn:
//
//	GFX_PROBE_MEASURE=1 go test ./render -run TestReviewG316MeasureBetween -v
func TestReviewG316MeasureBetween(t *testing.T) {
	if os.Getenv("GFX_PROBE_MEASURE") == "" {
		t.Skip("set GFX_PROBE_MEASURE=1")
	}
	dev, _ := headlessDevice(t)
	if !dev.HasTimestamps() {
		t.Skip("the device has no timestamp queries")
	}
	const w, h = 1280, 720
	const warm, cycles = 10, 300
	scene, _, bake := probeTestRoom()
	set, _ := probeRoomBake()
	v := newProbeView(t, w, h)
	v.timer = NewPassTimerSized(dev, 0, 16)
	if v.timer == nil {
		t.Skip("no pass timer")
	}
	defer v.timer.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	v.r3.SetFrameSettings(fs)
	v.r3.SetShadowArea(core.V3(0, 0, 0), 20)
	proj, view, eye := probeRoomCamera(w, h)
	vp := proj.Mul(view)
	far := &ProbeSet{Volumes: append([]ProbeVolume(nil), set.Volumes...)}
	far.Volumes[0].Min.X += 1000
	far.Volumes[0].Max.X += 1000
	between := &ProbeSet{}
	for c := 0; c < 8; c++ {
		at := core.V3(float32(c&1)*80-40, float32(c>>1&1)*80-40, float32(c>>2&1)*80-40)
		between.Volumes = append(between.Volumes, ProbeVolume{Min: at.Sub(core.V3(1, 1, 1)), Max: at.Add(core.V3(1, 1, 1)), Counts: [3]int{1, 1, 1},
			FadeMin: core.V3(1, 1, 1), FadeMax: core.V3(1, 1, 1), Probes: make([]Probe, 1)})
	}
	among := &ProbeSet{Volumes: append(append([]ProbeVolume(nil), set.Volumes...), between.Volumes[:7]...)}
	if err := v.r3.SetProbes(among); err != nil { // the largest first: one buffer for all
		t.Fatal(err)
	}
	ways := []struct {
		name string
		set  *ProbeSet
	}{{"off", nil}, {"same", nil}, {"far", far}, {"between eight", between}, {"in", set}, {"in, one of eight", among}, {"between two", &ProbeSet{Volumes: between.Volumes[:1:1]}}}
	ways[6].set.Volumes = append(ways[6].set.Volumes, between.Volumes[7])
	const k = 7
	start := v.frame
	ms := make([][k]float64, warm+cycles)
	got := make([][k]bool, warm+cycles)
	take := func(frame int, label string, ns int64) {
		if f := frame - start; label == PassMain && f >= 0 && f/k < len(ms) {
			c, way := f/k, (f+f/k)%k
			ms[c][way], got[c][way] = float64(ns)/1e6, true
		}
	}
	for c := 0; c < warm+cycles; c++ {
		for slot := 0; slot < k; slot++ {
			way := ways[(slot+c)%k]
			if err := v.r3.SetProbes(way.set); err != nil {
				t.Fatal(err)
			}
			v.draw(scene, vp, bake.SunDir, eye)
			v.timer.Flush(2*time.Second, take)
		}
	}
	var ratio [k][]float64
	var abs [k][]float64
	for c := warm; c < warm+cycles; c++ {
		if got[c] != [k]bool{true, true, true, true, true, true, true} {
			continue
		}
		for i := 0; i < k; i++ {
			abs[i] = append(abs[i], ms[c][i])
			ratio[i] = append(ratio[i], ms[c][i]/ms[c][0])
		}
	}
	n := len(ratio[0])
	if n < cycles/2 {
		t.Fatalf("%d of %d cycles were timed whole", n, cycles)
	}
	for i, way := range ways {
		slices.Sort(ratio[i])
		slices.Sort(abs[i])
		t.Logf("%-17s %.3f ms at the median; over \"off\" in its own cycle ×%.3f (%.3f…%.3f, the middle 80%%)", way.name, abs[i][n/2], ratio[i][n/2], ratio[i][n/10], ratio[i][n*9/10])
	}
}

// ---- round 2 ----------------------------------------------------------------
//
// The tests below were written for the review of the fix round
// (ad366d4..5347468; the report is .loop/review-G3-16-r2.md).

type rvR2Plane struct {
	name string
	c, n core.Vec3
}

// rvG316R2Against draws a slab through set on each plane, from straight
// above it, and holds every pixel to ProbeSet.Light at the pixel's own
// world point (as TestReviewG316ShaderIsLight does for its one set). It
// returns the worst relative difference and how many pixels it read.
func rvG316R2Against(t *testing.T, v *probeView, set *ProbeSet, planes []rvR2Plane, half float32) (worst float64, pixels int) {
	t.Helper()
	if err := set.Check(); err != nil {
		t.Fatal(err)
	}
	outdoor := [3]float32{0.30, 0.36, 0.45}
	albedo := [3]float32{0.5, 0.6, 0.7}
	fs := DefaultFrameSettings()
	fs.Tonemap, fs.Exposure = TonemapHDR, 1
	fs.Ambient = RGBA{R: outdoor[0], G: outdoor[1], B: outdoor[2], A: 1}
	fs.Sun = RGBA{R: 1e-6, G: 1e-6, B: 1e-6, A: 1}
	v.r3.SetFrameSettings(fs)
	if err := v.r3.SetProbes(set); err != nil {
		t.Fatal(err)
	}
	bad := 0
	for _, pl := range planes {
		rot, tan := rvBasis(pl.n)
		scene := []TraceInstance{{Model: core.Mat4Translate(pl.c).Mul(rot).Mul(core.Mat4Scale(core.V3(60, 0.02, 60))), Color: albedo}}
		eye := pl.c.Add(pl.n.Scale(30))
		vp := core.Mat4Ortho(-half, half, -half, half, 1, 60).Mul(core.Mat4LookAt(eye, pl.c, tan))
		inv, ok := vp.Inverse()
		if !ok {
			t.Fatal("no inverse")
		}
		v.draw(scene, vp, core.V3(-0.3, -1, -0.4), eye)
		with := v.read()
		for py := 0; py < v.h; py++ {
			for px := 0; px < v.w; px++ {
				p4 := inv.MulVec4(core.V4((float32(px)+0.5)/float32(v.w)*2-1, 1-(float32(py)+0.5)/float32(v.h)*2, 0.5, 1))
				p := core.V3(p4.X/p4.W, p4.Y/p4.W, p4.Z/p4.W)
				p = p.Sub(pl.n.Scale(pl.n.Dot(p.Sub(pl.c)) - 0.01))
				want := set.Light(p, pl.n, outdoor)
				i := (py*v.w + px) * 3
				for c := 0; c < 3; c++ {
					got, wc := with[i+c]/float64(albedo[c]), float64(want[c])
					worst = max(worst, math.Abs(got-wc)/wc)
					if math.Abs(got-wc) > 0.003*wc+1e-4 {
						if bad < 6 {
							t.Errorf("%s: at %v channel %d the shader gives %.5f, ProbeSet.Light %.5f", pl.name, p, c, got, wc)
						}
						bad++
					}
				}
				pixels++
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d pixel channels are off", bad)
	}
	return worst, pixels
}

// The record's packing (0f1046d: a volume's counts and its first probe in
// 16 bits each) at its limits: 4096 probes along each axis in turn, 16
// each way, and a set of eight volumes whose last begins at probe 4095,
// the highest a first probe can be. The shader is ProbeSet.Light in each,
// on a level plane, a wall and a turned plane.
func TestReviewG316R2PackingLimits(t *testing.T) {
	const w, h = 240, 240
	smooth := func(v ProbeVolume, seed float32) ProbeVolume {
		v.Probes = make([]Probe, v.Count())
		for i := range v.Probes {
			for f := 0; f < 6; f++ {
				for c := 0; c < 3; c++ {
					v.Probes[i][f][c] = 0.35 + 0.2*math32.Sin(float32(i)*0.013+seed+float32(f)) + 0.05*float32(c)
				}
			}
		}
		return v
	}
	box := func(counts [3]int) *ProbeSet {
		return &ProbeSet{Volumes: []ProbeVolume{smooth(ProbeVolume{Min: core.V3(-10, -10, -10), Max: core.V3(10, 10, 10), Counts: counts,
			FadeMin: core.V3(1, 1, 1), FadeMax: core.V3(1, 1, 1)}, 0.5)}}
	}
	eight := &ProbeSet{Volumes: []ProbeVolume{smooth(ProbeVolume{Min: core.V3(-10, -10, -10), Max: core.V3(10, 10, -2), Counts: [3]int{MaxProbes - 7, 1, 1},
		FadeMin: core.V3(1, 1, 1), FadeMax: core.V3(1, 1, 1)}, 0.2)}}
	for i := 0; i < 7; i++ {
		x := -10.5 + 3*float32(i)
		c := 0.2 + 0.1*float32(i)
		eight.Volumes = append(eight.Volumes, ProbeVolume{Min: core.V3(x, -10, 0), Max: core.V3(x+2, 10, 2), Counts: [3]int{1, 1, 1},
			FadeMin: core.V3(0.3, 0.3, 0.3), FadeMax: core.V3(0.3, 0.3, 0.3),
			Probes: []Probe{{{c, c, c}, {c + 0.02, c, c}, {c, c + 0.02, c}, {c, c, c + 0.02}, {c + 0.04, c, c}, {c, c + 0.04, c}}}})
	}
	if n := eight.Count(); n != MaxProbes {
		t.Fatalf("the set of eight holds %d probes", n)
	}
	planes := []rvR2Plane{
		{"level at y 0.3", core.V3(0, 0.3, 0), core.V3(0, 1, 0)},
		{"a wall facing +x at x 0.2", core.V3(0.2, 0, 0), core.V3(1, 0, 0)},
		{"a wall facing -z at z 1", core.V3(0, 0, 1), core.V3(0, 0, -1)},
		{"turned (1,2,3)", core.V3(0, 1, 0), core.V3(1, 2, 3).Normalize()},
	}
	v := newProbeView(t, w, h)
	errs := gpu.ErrorCount()
	for _, c := range []struct {
		name string
		set  *ProbeSet
	}{
		{"4096 probes along x", box([3]int{MaxProbes, 1, 1})},
		{"4096 probes along y", box([3]int{1, MaxProbes, 1})},
		{"4096 probes along z", box([3]int{1, 1, MaxProbes})},
		{"16 each way", box([3]int{16, 16, 16})},
		{"2 by 2 by 1024", box([3]int{2, 2, 1024})},
		{"eight volumes, the last one's first probe 4095", eight},
	} {
		worst, n := rvG316R2Against(t, v, c.set, planes, 12)
		t.Logf("%-48s %d pixels, the shader off ProbeSet.Light by at most %.3f%%", c.name, n, 100*worst)
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// rvG316R2Flat is a small texture of one colour that a material pass can
// read as its bounced light.
func rvG316R2Flat(t *testing.T, v *probeView, k float64) *gpu.TextureView {
	t.Helper()
	tex := v.dev.CreateTexture2D(8, 8, gpu.FormatRGBA16Float, gpu.TextureRenderAttachment|gpu.TextureBinding|gpu.TextureCopySrc)
	view := tex.CreateView()
	depth := v.dev.CreateDepthTexture(8, 8)
	dview := depth.CreateView()
	t.Cleanup(func() { dview.Release(); depth.Release(); view.Release(); tex.Release() })
	v.r3.Begin(core.Mat4Identity(), core.V3(0, -1, 0), core.V3(0, 0, 0))
	enc := v.dev.CreateCommandEncoder()
	if err := v.r3.Render(enc, view, dview, gpu.Color{R: k, G: k, B: k, A: 1}); err != nil {
		t.Fatal(err)
	}
	v.q.Submit(enc.Finish())
	pix, err := v.dev.ReadTexture(v.q, tex, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if got := probeHalf(pix[(3*8+3)*8:]); math.Abs(got-k) > 1e-3 {
		t.Fatalf("the flat texture holds %.4f, want %.4f", got, k)
	}
	return view
}

// probe_share (437a1e3) is ProbeSet.Weight, pixel by pixel. With a bounce
// texture of one colour K, a frame with FrameSettings.TracedBounce adds
// albedo·K·(1 − share) to the frame without it, so the share is read
// straight off the two pictures: through the three overlapping volumes of
// rvG316Set (inside, across fades, where two add to less than the whole
// and to more, and outside), on a level plane, a wall and a turned one.
// With no probes the bounce is whole everywhere.
func TestReviewG316R2ShareIsWeight(t *testing.T) {
	const w, h = 240, 240
	const half = 12
	const k = 0.5
	set := rvG316Set()
	v := newProbeView(t, w, h)
	flat := rvG316R2Flat(t, v, k)
	v.r3.SetRenderSize(w, h)
	v.r3.SetBounceLight(flat)
	// (The bounce is read only with a trace scene: one shape, a kilometre off.)
	v.r3.SetTraceScene([]TraceInstance{{Model: core.Mat4Translate(core.V3(0, 1000, 0)), Color: [3]float32{0.5, 0.5, 0.5}}})
	albedo := [3]float32{0.5, 0.6, 0.7}
	fs := DefaultFrameSettings()
	fs.Tonemap, fs.Exposure = TonemapHDR, 1
	fs.Ambient = RGBA{R: 0.30, G: 0.36, B: 0.45, A: 1}
	fs.Sun = RGBA{R: 1e-6, G: 1e-6, B: 1e-6, A: 1}
	errs := gpu.ErrorCount()
	planes := []rvR2Plane{
		{"level at y 1.5", core.V3(0, 1.5, 0), core.V3(0, 1, 0)},
		{"level in A's top fade", core.V3(0, 3.2, 0), core.V3(0, 1, 0)},
		{"a wall facing +x at x 0.5", core.V3(0.5, 1, 0), core.V3(1, 0, 0)},
		{"turned (-2,-1,2) through C's corner", core.V3(-5, 1, -4), core.V3(-2, -1, 2).Normalize()},
	}
	var worst, worstOff float64
	counts := map[string]int{}
	bad := 0
	for _, pl := range planes {
		rot, tan := rvBasis(pl.n)
		scene := []TraceInstance{{Model: core.Mat4Translate(pl.c).Mul(rot).Mul(core.Mat4Scale(core.V3(60, 0.02, 60))), Color: albedo}}
		eye := pl.c.Add(pl.n.Scale(30))
		vp := core.Mat4Ortho(-half, half, -half, half, 1, 60).Mul(core.Mat4LookAt(eye, pl.c, tan))
		inv, _ := vp.Inverse()
		shot := func(set *ProbeSet, bounce bool) []float64 {
			if err := v.r3.SetProbes(set); err != nil {
				t.Fatal(err)
			}
			fs.TracedBounce = bounce
			v.r3.SetFrameSettings(fs)
			v.draw(scene, vp, core.V3(-0.3, -1, -0.4), eye)
			return v.read()
		}
		plain, bounced := shot(set, false), shot(set, true)
		offPlain, offBounced := shot(nil, false), shot(nil, true)
		for py := 0; py < h; py++ {
			for px := 0; px < w; px++ {
				p4 := inv.MulVec4(core.V4((float32(px)+0.5)/w*2-1, 1-(float32(py)+0.5)/h*2, 0.5, 1))
				p := core.V3(p4.X/p4.W, p4.Y/p4.W, p4.Z/p4.W)
				p = p.Sub(pl.n.Scale(pl.n.Dot(p.Sub(pl.c)) - 0.01))
				if math32.Abs(p.Z-3.0005) < 0.003 { // A's +z face has no fade
					continue
				}
				want := 1 - float64(set.Weight(p))
				switch {
				case want == 0:
					counts["baked whole"]++
				case want == 1:
					counts["not baked"]++
				default:
					counts["across a fade"]++
				}
				i := (py*w + px) * 3
				for c := 0; c < 3; c++ {
					got := (bounced[i+c] - plain[i+c]) / (float64(albedo[c]) * k)
					worst = max(worst, math.Abs(got-want))
					if math.Abs(got-want) > 0.006 {
						if bad < 8 {
							t.Errorf("%s: at %v the bounce is added by %.4f of itself; 1 − ProbeSet.Weight is %.4f", pl.name, p, got, want)
						}
						bad++
					}
					off := (offBounced[i+c] - offPlain[i+c]) / (float64(albedo[c]) * k)
					worstOff = max(worstOff, math.Abs(off-1))
				}
			}
		}
	}
	t.Logf("pixels: %v; the share of the bounce added is 1 − ProbeSet.Weight to %.4f; with no probes it is whole to %.4f", counts, worst, worstOff)
	for _, kind := range []string{"baked whole", "not baked", "across a fade"} {
		if counts[kind] < 2000 {
			t.Errorf("only %d pixels are %s", counts[kind], kind)
		}
	}
	if bad > 0 {
		t.Errorf("%d pixel channels are off", bad)
	}
	if worstOff > 0.006 {
		t.Errorf("with no probes the bounce is added by %.4f off the whole of itself", worstOff)
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// The traced bounce's picture with no probes in play is the bytes it is
// with probes never set: after a set was given and taken away, and with a
// volume a kilometre from everything drawn (the function probe_share then
// runs and answers 0). A volume over the floor changes it. The picture
// with probes never set is also the tree's without the ticket (7132989):
// rvG316R2BounceShot runs there as it is here, and RV_G316_BOUNCE_WANT
// names a file holding the hash it gave (the report has both).
func TestReviewG316R2BounceOff(t *testing.T) {
	amb := [3]float32{0.03, 0.03, 0.03}
	vol := ProbeVolume{Min: core.V3(-3, -1, 3), Max: core.V3(3, 3, 10), Counts: [3]int{1, 1, 1},
		FadeMin: core.V3(0.1, 0.1, 2), FadeMax: core.V3(0.1, 0.1, 0.1), Probes: []Probe{{amb, amb, amb, amb, amb, amb}}}
	in := &ProbeSet{Volumes: []ProbeVolume{vol}}
	far := &ProbeSet{Volumes: []ProbeVolume{vol}}
	far.Volumes[0].Min.X += 1000
	far.Volumes[0].Max.X += 1000
	set := func(s ...*ProbeSet) func(r3 *Renderer3D) {
		return func(r3 *Renderer3D) {
			for _, x := range s {
				if err := r3.SetProbes(x); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	never := rvG316R2BounceShot(t, nil)
	hash := rvG316Hashes(map[string][]byte{"bounce": never})
	t.Logf("the traced bounce's picture, probes never set:\n%s", hash)
	if again := rvG316R2BounceShot(t, nil); !bytes.Equal(again, never) {
		t.Fatalf("the picture is not the same twice: nothing can be held to it")
	}
	if p := os.Getenv("RV_G316_BOUNCE_WANT"); p != "" {
		want, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != hash {
			t.Errorf("the tree without the ticket gave\n%s", want)
		} else {
			t.Logf("the same bytes as the tree without the ticket gave")
		}
	}
	if got := rvG316R2BounceShot(t, set(in, nil)); !bytes.Equal(got, never) {
		t.Errorf("a set given and taken away: the bounce's picture is not what it was")
	}
	if got := rvG316R2BounceShot(t, set(far)); !bytes.Equal(got, never) {
		n, most := pixelDiff(got, never, 0)
		t.Errorf("a volume a kilometre off: %d pixels of the bounce's picture differ, by up to %d", n, most)
	}
	if got := rvG316R2BounceShot(t, set(in)); bytes.Equal(got, never) {
		t.Errorf("a volume over the floor changes nothing in the bounce's picture")
	}
}

// A probe value that is finite and passes Check but is past what a pixel
// can hold: what reaches a 16-bit float target, beside what the frame's
// own Ambient of the same size puts there. No NaN in either; a value past
// 65504 over the albedo is an infinity in both.
func TestReviewG316R2HugeProbe(t *testing.T) {
	const w, h = 64, 64
	v := newProbeView(t, w, h)
	albedo := [3]float32{0.5, 0.6, 0.7}
	scene := []TraceInstance{{Model: core.Mat4Scale(core.V3(60, 0.02, 60)), Color: albedo}}
	eye := core.V3(0, 30, 0)
	vp := core.Mat4Ortho(-4, 4, -4, 4, 1, 60).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(1, 0, 0)))
	count := func() (fin, inf, nan int) {
		v.draw(scene, vp, core.V3(-0.3, -1, -0.4), eye)
		pix, err := v.dev.ReadTexture(v.q, v.target, w, h)
		if err != nil {
			t.Fatal(err)
		}
		for p := 0; p < w*h; p++ {
			switch x := probeHalf(pix[p*8:]); {
			case math.IsNaN(x):
				nan++
			case math.IsInf(x, 0):
				inf++
			default:
				fin++
			}
		}
		return
	}
	for _, x := range []float32{1e-40, 60000, 1e6, 1e30, 3e38} {
		fs := DefaultFrameSettings()
		fs.Tonemap, fs.Exposure = TonemapHDR, 1
		fs.Sun = RGBA{R: 1e-6, G: 1e-6, B: 1e-6, A: 1}
		fs.Ambient = RGBA{R: x, G: x, B: x, A: 1}
		v.r3.SetFrameSettings(fs)
		if err := v.r3.SetProbes(nil); err != nil {
			t.Fatal(err)
		}
		af, ai, an := count()
		fs.Ambient = RGBA{R: 0.1, G: 0.1, B: 0.1, A: 1}
		v.r3.SetFrameSettings(fs)
		p := Probe{{x, x, x}, {x, x, x}, {x, x, x}, {x, x, x}, {x, x, x}, {x, x, x}}
		// Two volumes over the same ground, so that their lights are added
		// before they are shared: 3e38 twice is past a float.
		set := &ProbeSet{Volumes: []ProbeVolume{
			{Min: core.V3(-2, -1, -2), Max: core.V3(2, 1, 2), Counts: [3]int{1, 1, 1}, FadeMin: core.V3(1, 1, 1), FadeMax: core.V3(1, 1, 1), Probes: []Probe{p}},
			{Min: core.V3(-1, -1, -1), Max: core.V3(3, 1, 3), Counts: [3]int{1, 1, 1}, FadeMin: core.V3(1, 1, 1), FadeMax: core.V3(1, 1, 1), Probes: []Probe{p}},
		}}
		if err := v.r3.SetProbes(set); err != nil {
			t.Logf("a probe of %g: SetProbes refuses it: %v", x, err)
			continue
		}
		pf, pi, pn := count()
		t.Logf("%-8g as the frame's Ambient: %d pixels finite, %d infinite, %d NaN; as two volumes' probes (Check passes): %d finite, %d infinite, %d NaN", x, af, ai, an, pf, pi, pn)
		if pn > 0 {
			t.Errorf("a probe of %g, which Check passes, puts %d NaN pixels in the HDR target", x, pn)
		}
		// (Past a float's largest over the number of volumes that overlap,
		// 1.7e38 for two, the volumes' lights overflow as they are added:
		// a nit of the review, logged above and not held.)
		if ai == 0 && pi > 0 && x <= 1e30 {
			t.Errorf("a probe of %g puts %d infinite pixels in the HDR target where an Ambient of %g puts none", x, pi, x)
		}
	}
}

// docs/3d.md's table "Which draws read them", row by row, under an LDR
// camera: a volume of black probes over the whole scene, and each thing
// drawn with it and without. A material draw goes dark; the plain Draw*
// family, a particle, a model on the plain path and a CPU-skinned model
// (with ModelMaterials on too) are the bytes they were; a GPU-skinned
// model goes dark when ModelMaterials is on.
func TestReviewG316R2WhichDrawsRead(t *testing.T) {
	const w, h = 320, 240
	dark := &ProbeSet{Volumes: []ProbeVolume{{Min: core.V3(-20, -5, -20), Max: core.V3(20, 20, 20), Counts: [3]int{1, 1, 1}, Probes: make([]Probe, 1)}}}
	eye, at := core.V3(0, 1.5, 7), core.V3(0, 1, 0)
	vp := core.Mat4Perspective(0.9, float32(w)/h, 0.1, 100).Mul(core.Mat4LookAt(eye, at, core.V3(0, 1, 0)))
	type place struct {
		name  string
		at    core.Vec3
		reads bool
	}
	run := func(name string, gpuSkin, modelMaterials bool, places []place) {
		defer swapGPUSkinning(gpuSkin)()
		dev, q := headlessDevice(t)
		r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Release()
		r.ModelMaterials = modelMaterials
		target, view, dview, release := drawTargets(dev, w, h)
		defer release()
		grey := &Material{Color: RGBA{R: 0.7, G: 0.7, B: 0.7, A: 1}, Roughness: 1}
		defer grey.Release()
		m, err := r.BuildModel(skinnedBarDoc())
		if err != nil {
			t.Fatal(err)
		}
		defer m.Release()
		bend(m, 0.3)
		cube := r.CubeMesh()
		col := RGBA{R: 0.7, G: 0.7, B: 0.7, A: 1}
		shot := func(set *ProbeSet) []byte {
			if err := r.SetProbes(set); err != nil {
				t.Fatal(err)
			}
			r.SetParticles([]particles.Sprite{{Pos: particles.Vec3{X: 2.5, Y: 3.2, Z: 0}, Radius: 0.5, Color: [3]float32{0.8, 0.8, 0.8}, Alpha: 1}})
			var pix []byte
			for i := 0; i < 2; i++ {
				r.Begin(vp, core.V3(-0.3, -1, -0.4), eye)
				r.DrawMaterial(cube, core.Mat4Translate(core.V3(-3, 0.5, 0)), grey)
				r.DrawPBR(cube, core.Mat4Translate(core.V3(-1.5, 0.5, 0)), col, 0, 1, nil)
				r.Draw(cube, core.Mat4Translate(core.V3(0, 0.5, 0)), col)
				r.DrawLambert(cube, core.Mat4Translate(core.V3(1.5, 0.5, 0)), col, 0.3, false)
				m.Draw(r, core.Mat4Translate(core.V3(3, 0, 0)))
				enc := dev.CreateCommandEncoder()
				if err := r.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
					t.Fatal(err)
				}
				q.Submit(enc.Finish())
			}
			pix, err = dev.ReadTexture(q, target, w, h)
			if err != nil {
				t.Fatal(err)
			}
			return append([]byte(nil), pix...)
		}
		without, with := shot(nil), shot(dark)
		for _, pl := range places {
			c := vp.MulVec4(core.V4(pl.at.X, pl.at.Y, pl.at.Z, 1))
			px, py := int((c.X/c.W*0.5+0.5)*w), int((0.5-c.Y/c.W*0.5)*h)
			differ, lit := 0, 0
			for dy := -3; dy <= 3; dy++ {
				for dx := -3; dx <= 3; dx++ {
					i := ((py+dy)*w + px + dx) * 4
					if !bytes.Equal(without[i:i+3], with[i:i+3]) {
						differ++
					}
					if without[i]+without[i+1]+without[i+2] > 0 {
						lit++
					}
				}
			}
			i := (py*w + px) * 4
			t.Logf("%-58s %-28s pixel (%3d,%3d): without probes %v, with black probes %v", name, pl.name, px, py, without[i:i+3], with[i:i+3])
			if lit < 40 {
				t.Errorf("%s: %s is not on screen at (%d,%d): only %d of 49 pixels are lit", name, pl.name, px, py, lit)
			}
			if pl.reads && differ < 40 {
				t.Errorf("%s: %s reads no probes (%d of 49 pixels differ); the docs' table says it does", name, pl.name, differ)
			}
			if !pl.reads && differ > 0 {
				t.Errorf("%s: %s reads the probes (%d of 49 pixels differ); the docs' table says it does not", name, pl.name, differ)
			}
		}
	}
	plain := []place{
		{"DrawMaterial", core.V3(-3, 0.5, 0.5), true},
		{"DrawPBR", core.V3(-1.5, 0.5, 0.5), false},
		{"Draw", core.V3(0, 0.5, 0.5), false},
		{"DrawLambert", core.V3(1.5, 0.5, 0.5), false},
		{"a particle (SetParticles)", core.V3(2.5, 3.2, 0), false},
	}
	run("LDR, ModelMaterials off, skinned on the GPU", true, false, append(plain[:5:5], place{"the model", core.V3(3, 0.5, 0.25), false}))
	run("LDR, ModelMaterials on, skinned on the GPU", true, true, append(plain[:5:5], place{"the model", core.V3(3, 0.5, 0.25), true}))
	run("LDR, ModelMaterials on, skinned on the CPU", false, true, append(plain[:5:5], place{"the model", core.V3(3, 0.5, 0.25), false}))
}

// rvGoID is the running goroutine's number.
func rvGoID() string {
	var b [64]byte
	s := b[:runtime.Stack(b[:], false)]
	s = bytes.TrimPrefix(s, []byte("goroutine "))
	if i := bytes.IndexByte(s, ' '); i > 0 {
		s = s[:i]
	}
	return string(s)
}

// ProbeBake.Progress (437a1e3): called on the goroutine that called
// BakeProbes, once a probe, counting 1 to the total in order; a bake it
// watches and never stops is the bytes of a bake without it; a bake it
// stops returns no set, also when it says stop after the last probe.
func TestReviewG316R2BakeProgress(t *testing.T) {
	scene, vols, bake := probeTestRoom()
	bake.Rays = 128
	plain, _, err := BakeProbes(scene, vols, bake)
	if err != nil {
		t.Fatal(err)
	}
	total := plain.Count()
	me := rvGoID()
	calls, order, elsewhere := 0, true, 0
	bake.Progress = func(done, of int) bool {
		calls++
		if done != calls || of != total {
			order = false
		}
		if rvGoID() != me {
			elsewhere++
		}
		return true
	}
	watched, st, err := BakeProbes(scene, vols, bake)
	if err != nil {
		t.Fatal(err)
	}
	if calls != total || !order || elsewhere != 0 {
		t.Errorf("Progress was called %d times for %d probes (in order with the total each time: %v; from another goroutine %d times)", calls, total, order, elsewhere)
	}
	if !bytes.Equal(watched.Encode(), plain.Encode()) {
		t.Errorf("a watched bake is not the bytes of an unwatched one")
	}
	if st.Probes != total {
		t.Errorf("the stats count %d probes of %d", st.Probes, total)
	}
	for _, stop := range []int{1, total / 2, total} {
		calls = 0
		bake.Progress = func(done, of int) bool { calls++; return done < stop }
		set, st, err := BakeProbes(scene, vols, bake)
		if err != ErrProbeBakeStopped || set != nil || st != (ProbeBakeStats{}) || calls != stop {
			t.Errorf("stopped after probe %d of %d: err %v, a set %v, stats %+v, %d calls", stop, total, err, set != nil, st, calls)
		}
	}
	t.Logf("%d probes: Progress called once each on the calling goroutine; stopping after the last probe (all %d baked) still returns no set", total, total)
}

// What a frame with both probes and the traced bounce pays for the second
// loop (probe_share), which the fix round did not measure: the main pass
// with a flat bounce texture, a frame of each way in turn as
// TestProbeMeasure does, each over the frame without probes of its own
// cycle and its own bounce setting.
//
//	GFX_PROBE_MEASURE=1 go test ./render -run TestReviewG316R2MeasureBounce -v
func TestReviewG316R2MeasureBounce(t *testing.T) {
	if os.Getenv("GFX_PROBE_MEASURE") == "" {
		t.Skip("set GFX_PROBE_MEASURE=1")
	}
	dev, _ := headlessDevice(t)
	if !dev.HasTimestamps() {
		t.Skip("the device has no timestamp queries")
	}
	const w, h = 1280, 720
	const warm, cycles = 10, 300
	scene, _, bake := probeTestRoom()
	set, _ := probeRoomBake()
	v := newProbeView(t, w, h)
	flat := rvG316R2Flat(t, v, 0.01)
	v.r3.SetRenderSize(w, h)
	v.r3.SetBounceLight(flat)
	// (The bounce is read only with a trace scene: one shape, a kilometre off.)
	v.r3.SetTraceScene([]TraceInstance{{Model: core.Mat4Translate(core.V3(0, 1000, 0)), Color: [3]float32{0.5, 0.5, 0.5}}})
	v.timer = NewPassTimerSized(dev, 0, 16)
	if v.timer == nil {
		t.Skip("no pass timer")
	}
	defer v.timer.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	v.r3.SetShadowArea(core.V3(0, 0, 0), 20)
	proj, view, eye := probeRoomCamera(w, h)
	vp := proj.Mul(view)
	between := &ProbeSet{}
	for c := 0; c < 8; c++ {
		at := core.V3(float32(c&1)*80-40, float32(c>>1&1)*80-40, float32(c>>2&1)*80-40)
		between.Volumes = append(between.Volumes, ProbeVolume{Min: at.Sub(core.V3(1, 1, 1)), Max: at.Add(core.V3(1, 1, 1)), Counts: [3]int{1, 1, 1},
			FadeMin: core.V3(1, 1, 1), FadeMax: core.V3(1, 1, 1), Probes: make([]Probe, 1)})
	}
	among := &ProbeSet{Volumes: append(append([]ProbeVolume(nil), set.Volumes...), between.Volumes[:7]...)}
	if err := v.r3.SetProbes(among); err != nil { // the largest first: one buffer for all
		t.Fatal(err)
	}
	ways := []struct {
		name   string
		set    *ProbeSet
		bounce bool
		over   int
	}{
		{"no bounce, no probes", nil, false, 0},
		{"no bounce, in one", set, false, 0},
		{"no bounce, in one of eight", among, false, 0},
		{"no bounce, between eight", between, false, 0},
		{"bounce, no probes", nil, true, 4},
		{"bounce, in one", set, true, 4},
		{"bounce, in one of eight", among, true, 4},
		{"bounce, between eight", between, true, 4},
	}
	const k = 8
	start := v.frame
	ms := make([][k]float64, warm+cycles)
	got := make([][k]int, warm+cycles)
	take := func(frame int, label string, ns int64) {
		if f := frame - start; label == PassMain && f >= 0 && f/k < len(ms) {
			c, way := f/k, (f+f/k)%k
			ms[c][way], got[c][way] = float64(ns)/1e6, 1
		}
	}
	for c := 0; c < warm+cycles; c++ {
		for slot := 0; slot < k; slot++ {
			way := ways[(slot+c)%k]
			if err := v.r3.SetProbes(way.set); err != nil {
				t.Fatal(err)
			}
			fs.TracedBounce = way.bounce
			v.r3.SetFrameSettings(fs)
			v.draw(scene, vp, bake.SunDir, eye)
			v.timer.Flush(2*time.Second, take)
		}
	}
	var ratio, abs [k][]float64
	for c := warm; c < warm+cycles; c++ {
		if got[c] != [k]int{1, 1, 1, 1, 1, 1, 1, 1} {
			continue
		}
		for i := 0; i < k; i++ {
			abs[i] = append(abs[i], ms[c][i])
			ratio[i] = append(ratio[i], ms[c][i]/ms[c][ways[i].over])
		}
	}
	n := len(ratio[0])
	if n < cycles/2 {
		t.Fatalf("%d of %d cycles were timed whole", n, cycles)
	}
	for i, way := range ways {
		slices.Sort(ratio[i])
		slices.Sort(abs[i])
		t.Logf("%-28s %.3f ms at the median; over %q in its own cycle ×%.3f (%.3f…%.3f, the middle 80%%)", way.name, abs[i][n/2], ways[way.over].name, ratio[i][n/2], ratio[i][n/10], ratio[i][n*9/10])
	}
}

// rvG316R2BounceShot is TestTracedBounce's scene (a sunlit red wall, a
// roofed floor at its foot) drawn through a Post with the traced bounce
// for 16 frames: the bytes of the picture. before, if set, is called on
// the renderer before the first frame. Nothing in it is the ticket's, so
// that it runs in the tree without the ticket as it is.
func rvG316R2BounceShot(t *testing.T, before func(r3 *Renderer3D)) []byte {
	t.Helper()
	const w, h = 320, 320
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	fs.Sun = RGBA{R: 2, G: 2, B: 2, A: 1}
	fs.Ambient = RGBA{R: 0.03, G: 0.03, B: 0.03, A: 1}
	fs.TracedShadows, fs.TracedBounce, fs.Temporal = true, true, true
	r3.SetFrameSettings(fs)
	r3.KeepDepth = true
	if before != nil {
		before(r3)
	}
	post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer post.Release()
	s := &post.Settings
	s.AutoExposure, s.Bloom, s.Grain, s.ChromaticAberration, s.Vignette, s.Sharpen, s.AO = 0, 0, 0, 0, 0, 0, 0
	s.FXAA = false
	s.Temporal = 0.9
	post.Resize(w, h)
	r3.SetRenderSize(w, h)
	r3.SetBounceLight(post.BounceView())
	target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	tview := target.CreateView()
	defer func() { tview.Release(); target.Release() }()
	floor := core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(60, 1, 60)))
	wall := core.Mat4Translate(core.V3(-3.5, 5, 0)).Mul(core.Mat4Scale(core.V3(1, 10, 20)))
	roof := core.Mat4Translate(core.V3(8, 6, 0)).Mul(core.Mat4Scale(core.V3(10, 0.3, 20)))
	r3.SetTraceScene([]TraceInstance{
		{Model: floor, Color: [3]float32{0.8, 0.8, 0.8}},
		{Model: wall, Color: [3]float32{0.9, 0.05, 0.05}},
		{Model: roof, Color: [3]float32{0.8, 0.8, 0.8}},
	})
	eye := core.V3(22, 9, 0)
	proj := core.Mat4Perspective(0.7, 1, 0.5, 200)
	view := core.Mat4LookAt(eye, core.V3(-1.5, 0, 0), core.V3(0, 1, 0))
	vp := proj.Mul(view)
	sun := core.V3(-1, -0.45, 0)
	post.Projection, post.View = proj, view
	post.Atmosphere = Atmosphere{SunDir: sun, Sun: [3]float32{2, 2, 2}, Ambient: [3]float32{0.03, 0.03, 0.03}}
	grey := &Material{Color: RGBA{R: 0.8, G: 0.8, B: 0.8, A: 1}, Roughness: 1}
	red := &Material{Color: RGBA{R: 0.9, G: 0.05, B: 0.05, A: 1}, Roughness: 1}
	defer grey.Release()
	defer red.Release()
	for i := 0; i < 16; i++ {
		r3.Begin(vp, sun, eye)
		r3.DrawMaterial(r3.CubeMesh(), floor, grey)
		r3.DrawMaterial(r3.CubeMesh(), wall, red)
		r3.DrawMaterial(r3.CubeMesh(), roof, grey)
		post.UseShadow(r3)
		enc := dev.CreateCommandEncoder()
		if err := r3.Render(enc, post.SceneView(), post.DepthView(), gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		post.Render(enc, tview)
		q.Submit(enc.Finish())
	}
	pix, err := dev.ReadTexture(q, target, w, h)
	if err != nil {
		t.Fatal(err)
	}
	return append([]byte(nil), pix...)
}

// SetProbes(nil) now gives the set's buffer back (437a1e3), which makes a
// new buffer and new bind groups: also between Begin and Render, where the
// frame's draws are already recorded. The frame is then the frame without
// probes to the byte, the next one too, a set given again mid-frame is
// the set's picture, and the device reports no error.
func TestReviewG316R2ShrinkMidFrame(t *testing.T) {
	const w, h = 160, 120
	scene, _, bake := probeTestRoom()
	set, _ := probeRoomBake()
	big := rvG316R2Full()
	v := newProbeView(t, w, h)
	v.r3.SetFrameSettings(probeRoomSettings(bake))
	proj, view, eye := probeRoomCamera(w, h)
	vp := proj.Mul(view)
	errs := gpu.ErrorCount()
	frame := func(mid func()) []byte {
		v.r3.Begin(vp, bake.SunDir, eye)
		for _, in := range scene {
			m := v.mats[in.Color]
			if m == nil {
				m = &Material{Color: RGBA{R: in.Color[0], G: in.Color[1], B: in.Color[2], A: 1}, Roughness: 1}
				v.mats[in.Color] = m
			}
			v.r3.DrawMaterial(v.r3.CubeMesh(), in.Model, m)
		}
		if mid != nil {
			mid()
		}
		enc := v.dev.CreateCommandEncoder()
		if err := v.r3.Render(enc, v.view, v.dview, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		v.q.Submit(enc.Finish())
		pix, err := v.dev.ReadTexture(v.q, v.target, w, h)
		if err != nil {
			t.Fatal(err)
		}
		return append([]byte(nil), pix...)
	}
	give := func(s *ProbeSet) func() {
		return func() {
			if err := v.r3.SetProbes(s); err != nil {
				t.Fatal(err)
			}
		}
	}
	never := frame(nil)
	give(set)()
	with := frame(nil)
	if bytes.Equal(with, never) {
		t.Fatal("the room's probes change nothing")
	}
	give(big)() // the buffer grows to a full set's
	frame(nil)
	bytesBig := v.dev.AllocatedBytes()
	if got := frame(give(nil)); !bytes.Equal(got, never) {
		t.Errorf("the probes taken away between Begin and Render: the frame is not the frame without probes")
	}
	if freed := bytesBig - v.dev.AllocatedBytes(); freed < 390000 {
		t.Errorf("taking the probes away gave back %d bytes of the full set's buffer", freed)
	}
	if got := frame(nil); !bytes.Equal(got, never) {
		t.Errorf("the frame after: not the frame without probes")
	}
	if got := frame(give(set)); !bytes.Equal(got, with) {
		t.Errorf("a set given between Begin and Render: the frame is not the set's")
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// rvG316R2Full is a set at the budget: MaxProbes probes of a dim light, a
// kilometre from everything.
func rvG316R2Full() *ProbeSet {
	v := ProbeVolume{Min: core.V3(1000, 0, 0), Max: core.V3(1016, 16, 16), Counts: [3]int{16, 16, 16}}
	v.Probes = make([]Probe, v.Count())
	return &ProbeSet{Volumes: []ProbeVolume{v}}
}
