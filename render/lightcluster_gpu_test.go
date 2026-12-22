//go:build !js

package render

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// clusterStage is a small lit scene on a real device, drawn again and
// again with different lights, cameras and cluster grids: a 40 m floor
// with its top at y = 0, three blocks standing on it and a slab hanging
// 4 m up over the origin.
type clusterStage struct {
	t      *testing.T
	dev    *gpu.Device
	q      *gpu.Queue
	r3     *Renderer3D
	w, h   int
	target *gpu.Texture
	view   *gpu.TextureView
	depth  *gpu.Texture
	dview  *gpu.TextureView
	bare   bool // the floor alone
}

func newClusterStage(t *testing.T, w, h int) *clusterStage {
	return newClusterStageWith(t, w, h, shaderMaterial)
}

// newClusterStageWith is a stage whose renderer draws materials with this
// source in place of the material shader's.
func newClusterStageWith(t *testing.T, w, h int, src string) *clusterStage {
	t.Helper()
	dev, q := headlessDevice(t)
	keep := shaderMaterial
	shaderMaterial = src
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	shaderMaterial = keep
	if err != nil {
		t.Fatal(err)
	}
	fs := DefaultFrameSettings()
	fs.Tonemap = 0
	fs.Sun = RGBA{R: 1e-4, G: 1e-4, B: 1e-4, A: 1} // next to no sun: the lamps alone
	fs.Ambient = RGBA{R: 0.01, G: 0.01, B: 0.01, A: 1}
	r3.SetFrameSettings(fs)
	s := &clusterStage{t: t, dev: dev, q: q, r3: r3, w: w, h: h}
	s.target = dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	s.view = s.target.CreateView()
	s.depth = dev.CreateDepthTexture(w, h)
	s.dview = s.depth.CreateView()
	t.Cleanup(func() {
		s.dview.Release()
		s.depth.Release()
		s.view.Release()
		s.target.Release()
		r3.Release()
	})
	return s
}

// shot draws the scene under the given lights and grid, and returns the
// picture and what the assignment did.
func (s *clusterStage) shot(cfg LightClusterConfig, points []PointLight, spots []SpotLight, vp core.Mat4, eye core.Vec3) ([]byte, LightStats) {
	s.t.Helper()
	r3 := s.r3
	r3.SetLightClusters(cfg)
	r3.SetPointLights(points)
	r3.SetSpotLights(spots)
	r3.Begin(vp, core.V3(0, -1, 0), eye)
	grey := &Material{Color: RGBA{R: 0.8, G: 0.8, B: 0.8, A: 1}, Roughness: 1}
	gloss := &Material{Color: RGBA{R: 0.7, G: 0.5, B: 0.3, A: 1}, Roughness: 0.35, Metallic: 0.6}
	box := func(at, size core.Vec3, m *Material) {
		r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(at).Mul(core.Mat4Scale(size)), m)
	}
	box(core.V3(0, -0.5, 0), core.V3(40, 1, 40), grey)
	if !s.bare {
		box(core.V3(-5, 1, -3), core.V3(2, 2, 2), grey)
		box(core.V3(4, 1.5, -6), core.V3(2, 3, 2), gloss)
		box(core.V3(7, 0.5, 3), core.V3(3, 1, 1), gloss)
		box(core.V3(0, 4, 0), core.V3(4, 0.2, 4), grey)
	}
	enc := s.dev.CreateCommandEncoder()
	if err := r3.Render(enc, s.view, s.dview, gpu.Color{A: 1}); err != nil {
		s.t.Fatal(err)
	}
	s.q.Submit(enc.Finish())
	pix, err := s.dev.ReadTexture(s.q, s.target, s.w, s.h)
	if err != nil {
		s.t.Fatal(err)
	}
	return pix, r3.LightStats()
}

// lumOf is the brightness (0…255) of the pixel a world point is drawn at.
func (s *clusterStage) lumOf(pix []byte, vp core.Mat4, p core.Vec3) float64 {
	c := vp.MulVec4(core.V4(p.X, p.Y, p.Z, 1))
	return lumAt(pix, s.w, int((c.X/c.W*0.5+0.5)*float32(s.w)), int((0.5-c.Y/c.W*0.5)*float32(s.h)))
}

// pixDiff compares two pictures: the largest difference of a channel, how
// many pixels differ by more than tol, and the first picture's mean
// brightness.
func pixDiff(a, b []byte, tol int) (worst, over int, mean float64) {
	sum := 0
	for i := 0; i+3 < len(a); i += 4 {
		d := 0
		for c := 0; c < 3; c++ {
			x := int(a[i+c]) - int(b[i+c])
			if x < 0 {
				x = -x
			}
			d = max(d, x)
			sum += int(a[i+c])
		}
		worst = max(worst, d)
		if d > tol {
			over++
		}
	}
	return worst, over, float64(sum) / float64(len(a)/4*3)
}

func lampWhite(e float32) RGBA { return RGBA{R: e, G: e, B: e, A: 1} }

// smallLights is twelve lights of every kind over the stage: point lights
// (one with Godot's decay), spots, and one spot that casts a shadow
// through the slab.
func smallLights() ([]PointLight, []SpotLight) {
	points := []PointLight{
		{Pos: core.V3(-6, 2, 2), Color: RGBA{R: 1, G: 0.5, B: 0.3, A: 1}, Energy: 14, Range: 7},
		{Pos: core.V3(6, 1.5, 1), Color: RGBA{R: 0.3, G: 0.6, B: 1, A: 1}, Energy: 12, Range: 6},
		{Pos: core.V3(2, 1, 6), Color: lampWhite(1), Energy: 9, Range: 5},
		{Pos: core.V3(-3, 3, -7), Color: RGBA{R: 0.4, G: 1, B: 0.5, A: 1}, Energy: 20, Range: 9},
		{Pos: core.V3(9, 2, -8), Color: lampWhite(1), Energy: 3, Range: 8, Decay: 1},
		{Pos: core.V3(-10, 1, 8), Color: RGBA{R: 1, G: 1, B: 0.4, A: 1}, Energy: 10, Range: 4},
		{Pos: core.V3(3, 0.5, -2), Color: RGBA{R: 1, G: 0.3, B: 0.8, A: 1}, Energy: 5, Range: 3},
	}
	spots := []SpotLight{
		{Pos: core.V3(0, 10, 0), Dir: core.V3(0, -1, 0), Color: lampWhite(1), Energy: 90, Range: 30, Angle: 0.9, Shadow: true},
		{Pos: core.V3(-8, 5, -4), Dir: core.V3(0.4, -1, 0.2), Color: RGBA{R: 1, G: 0.8, B: 0.5, A: 1}, Energy: 40, Range: 12, Angle: 0.5},
		{Pos: core.V3(8, 6, 6), Dir: core.V3(-0.3, -1, -0.5), Color: RGBA{R: 0.5, G: 0.8, B: 1, A: 1}, Energy: 50, Range: 14, Angle: 0.35, AngleAttenuation: 0.6},
		{Pos: core.V3(-2, 2, 9), Dir: core.V3(0, -0.3, -1), Color: lampWhite(1), Energy: 30, Range: 10, Angle: 0.7},
		{Pos: core.V3(12, 3, -2), Dir: core.V3(-1, -0.5, 0), Color: RGBA{R: 1, G: 0.4, B: 0.4, A: 1}, Energy: 35, Range: 9, Angle: 1.2},
	}
	return points, spots
}

// plainLoopShader is the material shader with its light loop put back as
// it was before the lights were clustered: every pixel loops over the 16
// lights of the frame's plain block (lights.items), and reads neither the
// clusters' lists nor the lights they index. The renderer does not use it;
// it is what the clustered picture is held to.
func plainLoopShader(t testing.TB) string {
	t.Helper()
	const from, to = "    var cell = 0u;\n    if (frame.cloud_sun.w > 0.5) {\n", "    var open = 1.0;\n"
	a := strings.Index(shaderMaterial, from)
	if a < 0 || strings.Count(shaderMaterial, from) != 1 {
		t.Fatalf("the material shader does not hold %q once: plainLoopShader must follow the change", from)
	}
	b := strings.Index(shaderMaterial[a:], to)
	if b < 0 {
		t.Fatalf("the material shader does not hold %q after its light loop", to)
	}
	return shaderMaterial[:a] + `    var cell = 0u; // the heat view's, which keeps the clusters bound
    let count = u32(frame.misc.y);
    for (var i = 0u; i < count; i = i + 1u) {
        let li = lights.items[i];
        let dv = li.pos_range.xyz - in.world;
        let dist = length(dv);
        if (dist >= li.pos_range.w) {
            continue;
        }
        let ld = dv / max(dist, 1e-4);
        var att = light_window(dist * dist, li.pos_range.w * li.pos_range.w, 0.0);
        if (li.params.w > 0.0) {
            let q = dist * dist / (li.pos_range.w * li.pos_range.w);
            let w = max(1.0 - q * q, 0.0);
            att = w * w * pow(max(dist, 1e-4), -li.params.w) * PI;
        }
        if (li.color.w > 0.5) {
            let cd = dot(-ld, li.dir_cos.xyz);
            att = att * smoothstep(li.dir_cos.w, li.params.x, cd);
        }
        if (att <= 0.0) {
            continue;
        }
        if ((u32(frame.rt.x) & 2u) != 0u) {
            let faint = 0.001 + 0.03 * max(frame.ambient.r, max(frame.ambient.g, frame.ambient.b));
            if (dot(shaded_n, ld) > 0.0 && att * max(li.color.r, max(li.color.g, li.color.b)) > faint) {
                var to = dv;
                if (frame.cam_pos.w > 0.0) {
                    let side = normalize(cross(ld, select(vec3f(0.0, 1.0, 0.0), vec3f(1.0, 0.0, 0.0), abs(ld.y) > 0.9)));
                    let o = vogel(i32(tr_rand(in.pos.xy, f32(i) * 2.0 + 20.0) * 16.0), 16, tr_rand(in.pos.xy, f32(i) * 2.0 + 21.0) * 6.2831853) * 0.15;
                    to = dv + side * o.x + cross(ld, side) * o.y;
                }
                let tl = length(to);
                if (trace_any(in.world + n * 0.03, to / tl, 0.01, tl - 0.05)) {
                    continue;
                }
            }
        } else if (li.params.y > 0.5) {
            att = att * spot_shadow(li, in.world, shaded_n, dist, in.pos.xy);
        }
        lo = lo + brdf(shaded_n, v, ld, albedo, metallic, roughness) * li.color.rgb * att;
    }

` + shaderMaterial[a+b:]
}

// On small scenes the clustered picture is the plain loop's: every pixel,
// from an overview, from inside a light's range, with the lights at the
// edges of the screen, through an orthographic camera and on a coarse and
// a fine grid. The plain loop is the shader's loop as it was before the
// clusters (plainLoopShader), in a renderer of its own; the one cluster of
// LightClusterConfig.Plain is held to it too.
func TestClusteredLightsMatchPlainLoop(t *testing.T) {
	const w, h = 320, 200
	s := newClusterStage(t, w, h)
	ref := newClusterStageWith(t, w, h, plainLoopShader(t))
	points, spots := smallLights()
	persp := func(eye, at core.Vec3) core.Mat4 {
		return core.Mat4Perspective(0.9, float32(w)/h, 0.2, 200).Mul(core.Mat4LookAt(eye, at, core.V3(0, 1, 0)))
	}
	views := []struct {
		name string
		vp   core.Mat4
		eye  core.Vec3
	}{
		{"overview", persp(core.V3(0, 9, 16), core.V3(0, 0, 0)), core.V3(0, 9, 16)},
		// 0.6 m from the first point light, whose range is 7 m.
		{"inside a light", persp(core.V3(-6, 2, 2.6), core.V3(-5, 1, -3)), core.V3(-6, 2, 2.6)},
		// Turned so the lit ground runs off the left and the bottom edge.
		{"lights at the edges", persp(core.V3(6, 3, 12), core.V3(16, 1, 2)), core.V3(6, 3, 12)},
		{"low and long", persp(core.V3(-18, 0.6, 0), core.V3(0, 0.5, 0)), core.V3(-18, 0.6, 0)},
		{"orthographic", core.Mat4Ortho(-16, 16, -10, 10, 0.5, 100).Mul(core.Mat4LookAt(core.V3(0, 30, 0.01), core.V3(0, 0, 0), core.V3(0, 1, 0))), core.V3(0, 30, 0.01)},
	}
	grids := []LightClusterConfig{
		{}, // the default: 16×9×24
		{TilesX: 3, TilesY: 2, Slices: 4},
		{TilesX: 40, TilesY: 25, Slices: 48, Near: 0.5, Far: 60},
		{Plain: true},
	}
	for _, v := range views {
		plain, _ := ref.shot(LightClusterConfig{}, points, spots, v.vp, v.eye)
		for _, g := range grids {
			got, st := s.shot(g, points, spots, v.vp, v.eye)
			worst, over, mean := pixDiff(plain, got, 1)
			cfg := s.r3.LightClusters()
			t.Logf("%s, grid %dx%dx%d: worst channel difference %d, %d pixels past 1, mean brightness %.1f; %+v",
				v.name, cfg.TilesX, cfg.TilesY, cfg.Slices, worst, over, mean, st)
			if mean < 4 {
				t.Errorf("%s: the picture is dark (mean %.1f): the lights light nothing", v.name, mean)
			}
			if worst > 2 || over > 0 {
				t.Errorf("%s: the clustered picture differs from the plain loop's: worst %d, %d pixels past 1", v.name, worst, over)
			}
			if st.Clusters != cfg.Clusters() || st.Submitted != 12 || st.Overflowed != 0 || st.Dropped != 0 {
				t.Errorf("%s: stats %+v", v.name, st)
			}
			if g.Plain && (st.Clusters != 1 || st.Assignments != 12) {
				t.Errorf("%s: the plain grid's stats are %+v, want one cluster of 12", v.name, st)
			}
			if g == (LightClusterConfig{}) && st.Assignments >= 12*st.Clusters/4 {
				t.Errorf("%s: %d assignments in %d clusters: the lists cull nothing", v.name, st.Assignments, st.Clusters)
			}
		}
	}
}

// A scene holds more lights than the old cap of 16: the fortieth light
// lights its ground with clusters, and does not with the plain loop.
func TestClusteredLightBeyondOldCap(t *testing.T) {
	const w, h = 320, 200
	s := newClusterStage(t, w, h)
	s.bare = true
	var points []PointLight
	for i := 0; i < 39; i++ {
		// A row of small lamps along the back.
		points = append(points, PointLight{Pos: core.V3(-15+float32(i)*0.75, 1, -9), Color: lampWhite(1), Energy: 4, Range: 3})
	}
	last := core.V3(8, 0, 6) // the ground under the fortieth
	points = append(points, PointLight{Pos: last.Add(core.V3(0, 2, 0)), Color: lampWhite(1), Energy: 12, Range: 6})
	eye := core.V3(0, 9, 16)
	vp := core.Mat4Perspective(0.9, float32(w)/h, 0.2, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))

	plain, pst := s.shot(LightClusterConfig{Plain: true}, points, nil, vp, eye)
	got, st := s.shot(LightClusterConfig{}, points, nil, vp, eye)
	dark, lit := s.lumOf(plain, vp, last), s.lumOf(got, vp, last)
	row := core.V3(-15+20*0.75, 0, -9) // under the twenty-first lamp of the row, past the cap too
	t.Logf("under light 40: %.0f with the plain loop, %.0f with clusters; under light 21: %.0f and %.0f; plain %+v; clustered %+v",
		dark, lit, s.lumOf(plain, vp, row), s.lumOf(got, vp, row), pst, st)
	if pst.Dropped != 24 || st.Dropped != 0 || st.Submitted != 40 {
		t.Errorf("dropped %d with the plain loop (want 24), %d of %d with clusters (want 0 of 40)", pst.Dropped, st.Dropped, st.Submitted)
	}
	// The floor in the ambient light alone reads about 28.
	if dark > 35 {
		t.Errorf("the plain loop lights the ground under light 40 (%.0f): the test does not test", dark)
	}
	if lit < dark+100 {
		t.Errorf("light 40 does not light its ground with clusters: %.0f, and %.0f with the plain loop", lit, dark)
	}
	if a, b := s.lumOf(plain, vp, row), s.lumOf(got, vp, row); a > 35 || b < a+60 {
		t.Errorf("light 21 does not light its ground with clusters: %.0f, and %.0f with the plain loop", b, a)
	}
	if st.MaxInCluster >= 40 || st.MaxInCluster == 0 {
		t.Errorf("the longest list holds %d of 40 lights", st.MaxInCluster)
	}
}

// A spot light past the old cap still casts its shadow: the slab darkens
// the floor under it, and only with Shadow set.
func TestClusteredSpotShadowBeyondOldCap(t *testing.T) {
	const w, h = 320, 320
	s := newClusterStage(t, w, h)
	var points []PointLight
	for i := 0; i < 20; i++ {
		points = append(points, PointLight{Pos: core.V3(-15+float32(i)*1.5, 1, -14), Color: lampWhite(1), Energy: 2, Range: 2})
	}
	eye := core.V3(0, 9, 14)
	vp := core.Mat4Perspective(0.9, 1, 0.5, 100).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	under, beside := core.V3(0, 0, 2.8), core.V3(0, 0, 6)
	spot := func(shadow bool) []SpotLight {
		return []SpotLight{{Pos: core.V3(0, 10, 0), Dir: core.V3(0, -1, 0), Color: lampWhite(1), Energy: 120, Range: 30, Angle: 0.9, Shadow: shadow}}
	}
	off, _ := s.shot(LightClusterConfig{}, points, spot(false), vp, eye)
	on, st := s.shot(LightClusterConfig{}, points, spot(true), vp, eye)
	uOff, bOff, uOn, bOn := s.lumOf(off, vp, under), s.lumOf(off, vp, beside), s.lumOf(on, vp, under), s.lumOf(on, vp, beside)
	t.Logf("light 21 of 21, a spot: under the slab %.0f without a shadow and %.0f with; beside it %.0f and %.0f; %+v", uOff, uOn, bOff, bOn, st)
	if uOff < 60 || bOff < 40 {
		t.Fatalf("the lamp does not light the floor: under %.0f, beside %.0f", uOff, bOff)
	}
	if uOn > uOff*0.25 {
		t.Errorf("the slab casts no shadow: floor under it %.0f with shadows, %.0f without", uOn, uOff)
	}
	if bOn < bOff*0.9 {
		t.Errorf("the floor beside the slab darkened: %.0f with shadows, %.0f without", bOn, bOff)
	}
	if s.r3.spotShadows != 1 {
		t.Errorf("%d spot shadow maps in use, want 1", s.r3.spotShadows)
	}
}

// A dense scene overflows by the rule: a cluster shades its first
// MaxPerCluster lights in the caller's order and no more, the frame keeps
// its first MaxLights, the stats say what was cut, and the buffer does not
// grow.
func TestClusteredLightsOverflow(t *testing.T) {
	const w, h = 320, 200
	s := newClusterStage(t, w, h)
	eye := core.V3(0, 9, 16)
	vp := core.Mat4Perspective(0.9, float32(w)/h, 0.2, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	// 64 lights in one place, so every cluster they reach wants them all:
	// the first four red, the rest green, so which are shaded shows in the
	// colour.
	var points []PointLight
	for i := 0; i < 64; i++ {
		c := RGBA{R: 0.1, G: 1, B: 0.1, A: 1}
		if i < 4 {
			c = RGBA{R: 1, G: 0.1, B: 0.1, A: 1}
		}
		points = append(points, PointLight{Pos: core.V3(7, 2, 5), Color: c, Energy: 3, Range: 9})
	}
	roomy := LightClusterConfig{MaxPerCluster: 64}
	tight := LightClusterConfig{MaxPerCluster: 4}

	all, ast := s.shot(roomy, points, nil, vp, eye)
	allBytes := 4 * len(s.r3.clusterWords)
	four, fst := s.shot(roomy, points[:4], nil, vp, eye)
	cut, cst := s.shot(tight, points, nil, vp, eye)
	cutBytes, most := 4*len(s.r3.clusterWords), s.r3.LightClusters().bufferSize()
	t.Logf("64 lights, lists of 64: %+v, %d bytes uploaded", ast, allBytes)
	t.Logf(" 4 lights, lists of 64: %+v", fst)
	t.Logf("64 lights, lists of  4: %+v, %d bytes uploaded of at most %d", cst, cutBytes, most)

	if ast.Overflowed != 0 || ast.MaxInCluster != 64 {
		t.Fatalf("lists of 64 overflowed or are not full: %+v", ast)
	}
	if cst.Overflowed == 0 || cst.MaxInCluster != 4 || cst.OverflowDropped != ast.Assignments-cst.Assignments {
		t.Errorf("lists of 4: %+v, want overflow and %d list entries dropped", cst, ast.Assignments-cst.Assignments)
	}
	if cst.Assignments > cst.Clusters*4 || cutBytes > most || most > s.r3.clusterBuf.Size() || cutBytes >= allBytes {
		t.Errorf("the cost is not bounded: %d assignments in %d clusters, %d bytes uploaded (%d with lists of 64) of at most %d, in a buffer of %d",
			cst.Assignments, cst.Clusters, cutBytes, allBytes, most, s.r3.clusterBuf.Size())
	}
	// The fallback's picture is the first four lights' (all 64 reach the
	// same clusters, so every list keeps the same four).
	if worst, over, mean := pixDiff(four, cut, 1); worst > 2 || over > 0 || mean < 2 {
		t.Errorf("the overflowed picture is not the first four lights': worst %d, %d pixels past 1, mean %.1f", worst, over, mean)
	}
	if worst, _, _ := pixDiff(all, cut, 1); worst < 40 {
		t.Errorf("dropping 60 lights changed the picture by at most %d: the test does not test", worst)
	}
	// The frame's own cap: the first 32 lights are kept.
	_, mst := s.shot(LightClusterConfig{MaxLights: 32}, points, nil, vp, eye)
	if mst.Submitted != 64 || mst.Dropped != 32 || mst.MaxInCluster != 32 {
		t.Errorf("with MaxLights 32: %+v, want 32 of 64 dropped", mst)
	}
	// The heat view shows the overflow in white where the lights are.
	heat, _ := s.shot(LightClusterConfig{MaxPerCluster: 4, Heat: true}, points, nil, vp, eye)
	c := vp.MulVec4(core.V4(7, 0, 5, 1))
	i := (int((0.5-c.Y/c.W*0.5)*h)*w + int((c.X/c.W*0.5+0.5)*w)) * 4
	if heat[i] < 250 || heat[i+1] < 250 || heat[i+2] < 250 {
		t.Errorf("the heat view under the lights is %v, want white for an overflowed cluster", heat[i:i+3])
	}
}

// The GPU reads the cluster the CPU oracle names: the heat view's colour
// at a pixel is the colour of the oracle's list for the ground point the
// pixel shows, across the picture.
func TestClusterHeatMatchesOracle(t *testing.T) {
	const w, h = 320, 200
	s := newClusterStage(t, w, h)
	s.bare = true
	rng := rand.New(rand.NewSource(11))
	var points []PointLight
	var spots []SpotLight
	for i := 0; i < 20; i++ {
		points = append(points, PointLight{Pos: core.V3(rng.Float32()*30-15, 0.5+rng.Float32()*2, rng.Float32()*30-15), Color: lampWhite(1), Energy: 4, Range: 1.5 + rng.Float32()*4})
	}
	for i := 0; i < 10; i++ {
		spots = append(spots, SpotLight{Pos: core.V3(rng.Float32()*30-15, 3+rng.Float32()*3, rng.Float32()*30-15),
			Dir: core.V3(rng.Float32()-0.5, -1, rng.Float32()-0.5), Color: lampWhite(1), Energy: 30, Range: 6 + rng.Float32()*6, Angle: 0.3 + rng.Float32()*0.6})
	}
	for _, v := range []struct {
		name string
		eye  core.Vec3
		vp   func(eye core.Vec3) core.Mat4
	}{
		{"perspective", core.V3(0, 7, 13), func(eye core.Vec3) core.Mat4 {
			return core.Mat4Perspective(0.9, float32(w)/h, 0.2, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 2), core.V3(0, 1, 0)))
		}},
		{"orthographic", core.V3(0, 30, 0.01), func(eye core.Vec3) core.Mat4 {
			return core.Mat4Ortho(-16, 16, -10, 10, 0.5, 100).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
		}},
	} {
		vp := v.vp(v.eye)
		cfg := LightClusterConfig{MaxPerCluster: 6, Heat: true}
		heat, st := s.shot(cfg, points, spots, vp, v.eye)
		// The oracle, from the same lights as packLights made them.
		var g lightClusters
		g.assign(s.r3.LightClusters(), vp, v.eye, s.r3.clusterIn)
		if g.Stats.Assignments != st.Assignments || g.Stats.Overflowed != st.Overflowed {
			t.Fatalf("%s: the oracle's assignment %+v is not the frame's %+v", v.name, g.Stats, st)
		}
		inv, ok := vp.Inverse()
		if !ok {
			t.Fatal("the camera does not invert")
		}
		// ground is the floor point a place on screen (in pixels) shows.
		ground := func(px, py float32) (core.Vec3, bool) {
			nx, ny := px/w*2-1, 1-py/h*2
			a, b := inv.MulVec4(core.V4(nx, ny, 0, 1)), inv.MulVec4(core.V4(nx, ny, 1, 1))
			p0, p1 := core.V3(a.X/a.W, a.Y/a.W, a.Z/a.W), core.V3(b.X/b.W, b.Y/b.W, b.Z/b.W)
			if p0.Y <= 0 || p1.Y >= 0 {
				return core.Vec3{}, false
			}
			p := p0.Add(p1.Sub(p0).Scale(p0.Y / (p0.Y - p1.Y)))
			return p, p.X > -19.5 && p.X < 19.5 && p.Z > -19.5 && p.Z < 19.5
		}
		checked, skipped, bad := 0, 0, 0
		seen := map[[3]byte]int{}
		for y := 1; y < h; y += 3 {
			for x := 1; x < w; x += 3 {
				p, ok := ground(float32(x)+0.5, float32(y)+0.5)
				if !ok {
					continue
				}
				c := clusterOf(g.Cfg, vp, v.eye, p)
				// A pixel a cluster boundary crosses may fall either side.
				same := c >= 0
				for _, d := range [][2]float32{{0.02, 0.02}, {0.98, 0.02}, {0.02, 0.98}, {0.98, 0.98}} {
					q, ok := ground(float32(x)+d[0], float32(y)+d[1])
					same = same && ok && clusterOf(g.Cfg, vp, v.eye, q) == c
				}
				if !same {
					skipped++
					continue
				}
				checked++
				want := clusterHeat(len(g.list(c)), g.Cfg.MaxPerCluster, g.overflowed(c))
				i := (y*w + x) * 4
				seen[[3]byte{heat[i], heat[i+1], heat[i+2]}]++
				for k := 0; k < 3; k++ {
					if d := int(heat[i+k]) - int(want[k]*255+0.5); d < -2 || d > 2 {
						bad++
						if bad <= 5 {
							t.Errorf("%s: pixel %d,%d (ground %v, cluster %d, list %v): the GPU drew %v, the oracle says %v", v.name, x, y, p, c, g.list(c), heat[i:i+3], want)
						}
						break
					}
				}
			}
		}
		t.Logf("%s: %d pixels agree with the oracle, %d disagree, %d on a cluster boundary skipped; %d list lengths seen; %+v", v.name, checked-bad, bad, skipped, len(seen), st)
		if checked < 2000 || skipped > checked/4 {
			t.Errorf("%s: only %d pixels checked, %d skipped", v.name, checked, skipped)
		}
		if len(seen) < 4 {
			t.Errorf("%s: only %d different list lengths in the picture: the test does not test", v.name, len(seen))
		}
	}
}
