//go:build !js

package render

import (
	"bytes"
	"testing"
	"time"

	"github.com/sushvibez/gfx/gpu"
)

// freshPostRig is a postRig on a device of its own, which the caller
// releases after the rig: nothing is in its pipeline and module caches, so
// what a Post builds can be counted (pipeBuilds).
func freshPostRig(t *testing.T, tw, th int) *postRig {
	t.Helper()
	inst, err := gpu.NewInstance(wgpuLib(t))
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := adapter.RequestDevice()
	if err != nil {
		t.Fatal(err)
	}
	g := &postRig{tw: tw, th: th, dev: dev, q: dev.Queue()}
	if g.r3, err = New3D(g.dev, g.q, gpu.FormatRGBA16Float); err != nil {
		t.Fatal(err)
	}
	g.r3.KeepDepth = true // Post reads the depth buffer
	g.target = g.dev.CreateRenderTexture(tw, th, gpu.FormatRGBA8Unorm)
	g.tview = g.target.CreateView()
	g.fs = postRigFrame()
	return g
}

// postWarmLooks are the two looks the pipeline tests draw: the default
// one, and every effect of postEffects at once.
var postWarmLooks = []struct {
	name string
	tune func(p *Post, g *postRig)
}{
	{"defaults", func(p *Post, g *postRig) { postOff(p, g); p.Settings = DefaultPostSettings() }},
	{"everything on", func(p *Post, g *postRig) {
		postOff(p, g)
		p.Settings = DefaultPostSettings()
		for _, e := range postEffects {
			e.on(p, g)
		}
	}},
}

type pipeCount struct{ modules, pipelines int64 }

func pipeCounts() pipeCount {
	return pipeCount{pipeBuilds.modules.Load(), pipeBuilds.pipelines.Load()}
}

func (a pipeCount) since(b pipeCount) pipeCount {
	return pipeCount{a.modules - b.modules, a.pipelines - b.pipelines}
}

// NewPost builds the two passes every frame runs and no more; the first
// frame of a look builds what the look uses, and no later frame builds
// anything; after Warm (and WarmTraced, for the renderer's traced terms)
// the first frame builds nothing either. The counts and times are logged:
// on a device of its own each time, so nothing comes from this package's
// caches (the driver's own shader cache is whatever the machine has).
func TestPostWarmLeavesNothingToBuild(t *testing.T) {
	long(t)
	for _, look := range postWarmLooks {
		var built [2]pipeCount // by the frames: lazy, warmed
		for wi, warm := range []bool{false, true} {
			g := freshPostRig(t, 192, 120)
			errs := gpu.ErrorCount()
			c0, t0 := pipeCounts(), time.Now()
			post, err := NewPost(g.dev, g.q, gpu.FormatRGBA8Unorm)
			if err != nil {
				t.Fatal(err)
			}
			made, took := pipeCounts().since(c0), time.Since(t0)
			if made.pipelines != 2 {
				t.Errorf("NewPost built %d pipelines, want the 2 every frame runs", made.pipelines)
			}
			t.Logf("%s: NewPost %v, %d modules and %d pipelines", look.name, took.Round(time.Millisecond), made.modules, made.pipelines)
			if warm {
				look.tune(post, g)
				c0, t0 = pipeCounts(), time.Now()
				if err := post.Warm(post.Settings, post.Atmosphere); err != nil {
					t.Fatal(err)
				}
				if err := post.WarmTraced(g.fs); err != nil {
					t.Fatal(err)
				}
				made = pipeCounts().since(c0)
				t.Logf("%s: Warm and WarmTraced %v, %d modules and %d pipelines", look.name, time.Since(t0).Round(time.Millisecond), made.modules, made.pipelines)
			}
			post.Resize(192, 120)
			start := pipeCounts()
			for f := 0; f < 6; f++ {
				look.tune(post, g)
				// As View3D does: the renderer copies the clouds' shadow.
				g.r3.SetCloudShadow(post.CloudShadow())
				c0, t0 = pipeCounts(), time.Now()
				g.frame(t, post)
				g.read(t) // the frame is drawn, not only recorded
				made = pipeCounts().since(c0)
				if f < 2 || made != (pipeCount{}) {
					t.Logf("%s (warmed: %v): frame %d %v, %d modules and %d pipelines", look.name, warm, f, time.Since(t0).Round(100*time.Microsecond), made.modules, made.pipelines)
				}
				if f > 1 && made != (pipeCount{}) {
					t.Errorf("%s: frame %d built %d modules and %d pipelines: only the first frames of a look should", look.name, f, made.modules, made.pipelines)
				}
			}
			built[wi] = pipeCounts().since(start)
			if err := post.Err(); err != nil {
				t.Error(err)
			}
			if n := gpu.ErrorCount(); n != errs {
				t.Errorf("%s: %d GPU errors", look.name, n-errs)
			}
			g.detach()
			post.Release()
			g.release()
			g.dev.Release()
		}
		if built[0].pipelines == 0 {
			t.Errorf("%s: the frames of a Post that was not warmed built no pipeline: nothing was tested", look.name)
		}
		if built[1] != (pipeCount{}) {
			t.Errorf("%s: after Warm the frames built %d modules and %d pipelines, want none", look.name, built[1].modules, built[1].pipelines)
		}
	}
}

// A Post that builds its passes when a frame first uses them draws, to the
// bit, the frames of one that had every pass built before the first
// (WarmAll, as NewPost used to), and builds none it does not use.
func TestPostLazyPipelinesSamePicture(t *testing.T) {
	run := func(tune func(p *Post, g *postRig), warm bool) ([][]byte, *gpu.RenderPipeline) {
		g := newPostRig(t, 192, 120)
		defer g.release()
		post, err := NewPost(g.dev, g.q, gpu.FormatRGBA8Unorm)
		if err != nil {
			t.Fatal(err)
		}
		defer post.Release()
		defer g.detach()
		if post.plAtmos != nil || post.plDown != nil || post.plBounce[0] != nil || post.cloud.plMarch != nil {
			t.Fatal("NewPost built an effect's pass")
		}
		errs := gpu.ErrorCount()
		if warm {
			if err := post.WarmAll(); err != nil {
				t.Fatal(err)
			}
			for name, pl := range map[string]*gpu.RenderPipeline{
				"bloom": post.plUp, "eye": post.plAdapt, "occlusion": post.plAOBlurV, "shafts": post.plVol,
				"traced shafts": post.plVolTraced, "shaft blur": post.plVolBlurV, "combine": post.plAtmos,
				"temporal": post.plTemporal, "copy": post.plCopy, "bounce": post.plBounce[0], "bounce, meshes": post.plBounce[1],
				"sheen": post.plSheen, "reflect": post.plReflect[0], "reflect, meshes": post.plReflect[1],
				"motion blur": post.motion.pl, "taa": post.taa.pl, "taa copy": post.taa.plCopy,
				"cloud march": post.cloud.plMarch, "cloud resolve": post.cloud.plResolve, "cloud shadow": post.cloud.plShadow,
			} {
				if pl == nil {
					t.Errorf("WarmAll did not build the %s pass", name)
				}
			}
		}
		post.Resize(192, 120)
		var out [][]byte
		for f := 0; f < 8; f++ {
			tune(post, g)
			g.frame(t, post)
			out = append(out, g.read(t))
		}
		if err := post.Err(); err != nil {
			t.Fatal(err)
		}
		if n := gpu.ErrorCount(); n != errs {
			t.Fatalf("%d GPU errors", n-errs)
		}
		return out, post.plBounce[0]
	}
	for _, look := range postWarmLooks {
		lazy, bounce := run(look.tune, false)
		warmed, _ := run(look.tune, true)
		if look.name == "defaults" && bounce != nil {
			t.Error("the default look built the traced bounce's pass, which it does not run")
		}
		if look.name != "defaults" && bounce == nil {
			t.Error("with everything on the traced bounce's pass was not built")
		}
		for f := range lazy {
			if !bytes.Equal(lazy[f], warmed[f]) {
				t.Errorf("%s: frame %d differs from that of a Post with every pass built up front", look.name, f)
				break
			}
		}
		if bytes.Equal(lazy[len(lazy)-1], make([]byte, len(lazy[0]))) {
			t.Errorf("%s: the picture is black: nothing was tested", look.name)
		}
	}
}

// One WGSL source is compiled once on a device: the skinned material
// variants are pipelines of the module the static ones compiled, and a
// second renderer compiles nothing. WarmMaterials builds every skinned
// variant before a draw needs it. (Long; modulesSharedOnDevice is its
// short, in TestPostWarmDefaultLook.)
func TestShaderModulesCompileOnce(t *testing.T) {
	long(t)
	g := freshPostRig(t, 16, 16)
	defer g.dev.Release()
	defer g.release()
	skinned := []MaterialVariant{{Skinned: true}, {Skinned: true, DoubleSided: true}, {Skinned: true, Blend: true}, {Skinned: true, Blend: true, DoubleSided: true}}
	c0 := pipeCounts()
	if err := g.r3.WarmMaterials(skinned...); err != nil {
		t.Fatal(err)
	}
	made := pipeCounts().since(c0)
	// The four skinned material pipelines and their shadow pipeline, and the
	// base pass's two; of modules only the two skinned shadow sources (the
	// material and base shaders were compiled with the renderer).
	if made.pipelines != 7 || made.modules != 2 {
		t.Errorf("warming the skinned variants built %d pipelines from %d new modules, want 7 from 2", made.pipelines, made.modules)
	}
	if warm, onPath := g.r3.PipelineCounts(); warm != 5 || onPath != 0 {
		t.Errorf("PipelineCounts: %d warmed, %d on the render path, want 5 and 0", warm, onPath)
	}
	c0 = pipeCounts()
	if err := g.r3.WarmMaterials(skinned...); err != nil {
		t.Fatal(err)
	}
	if made := pipeCounts().since(c0); made != (pipeCount{}) {
		t.Errorf("warming again built %d modules and %d pipelines", made.modules, made.pipelines)
	}
	r2, err := New3D(g.dev, g.q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Release()
	if err := r2.WarmMaterials(skinned...); err != nil {
		t.Fatal(err)
	}
	if made := pipeCounts().since(c0); made.modules != 0 {
		t.Errorf("a second renderer of the device compiled %d shader modules, want none", made.modules)
	}
	// Post's passes with two entry points are one module each.
	post, err := NewPost(g.dev, g.q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer post.Release()
	c0 = pipeCounts()
	if err := post.WarmAll(); err != nil {
		t.Fatal(err)
	}
	made = pipeCounts().since(c0)
	t.Logf("WarmAll: %d modules, %d pipelines", made.modules, made.pipelines)
	if made.modules >= made.pipelines {
		t.Errorf("WarmAll compiled %d modules for %d pipelines: the two-entry sources were compiled twice", made.modules, made.pipelines)
	}
}

// modulesSharedOnDevice is the short of TestShaderModulesCompileOnce,
// which is long (four skinned variants, WarmAll): the module cache
// (shaderModule) from both of its sides, on the device of a rig that has
// one renderer and one Post, warmed for the default look, which built
// warmed. TestPostWarmDefaultLook calls it, because a device of its own
// with nothing in its caches is most of what such a test costs (2 s of
// 2.5) and that test has one.
//
// A second renderer of the device compiles no module, nor do skinned
// variants on it that the first has warmed; the default look's passes with
// two entry points are one module each, so Warm compiled fewer modules
// than it built pipelines; and a second Post of the device builds nothing
// at all. With shaderModuleLocked made to miss its cache the first two
// fail (7 modules for the second renderer, 7 for Warm's 7 pipelines); the
// third is the pipeline cache's, which is asked first. The long test holds
// the exact counts, WarmMaterials' pipelines and WarmAll.
func modulesSharedOnDevice(t *testing.T, g *postRig, warmed pipeCount) {
	t.Helper()
	skinned := []MaterialVariant{{Skinned: true}, {Skinned: true, Blend: true}}
	c0 := pipeCounts()
	if err := g.r3.WarmMaterials(skinned...); err != nil {
		t.Fatal(err)
	}
	first := pipeCounts().since(c0)
	if first.modules == 0 || first.pipelines == 0 {
		t.Errorf("warming two skinned variants compiled %d modules and built %d pipelines: nothing is tested", first.modules, first.pipelines)
	}
	c0 = pipeCounts()
	r2, err := New3D(g.dev, g.q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Release()
	if err := r2.WarmMaterials(skinned...); err != nil {
		t.Fatal(err)
	}
	if made := pipeCounts().since(c0); made.modules != 0 {
		t.Errorf("a second renderer of the device compiled %d shader modules, want none", made.modules)
	}
	if warmed.modules >= warmed.pipelines {
		t.Errorf("Warm compiled %d modules for %d pipelines, want fewer modules than pipelines: the default look has passes with two entry points, and each is one source", warmed.modules, warmed.pipelines)
	}
	post2, err := NewPost(g.dev, g.q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer post2.Release()
	c0 = pipeCounts()
	if err := post2.Warm(post2.Settings, post2.Atmosphere); err != nil {
		t.Fatal(err)
	}
	if made := pipeCounts().since(c0); made != (pipeCount{}) {
		t.Errorf("a second Post of the device compiled %d modules and built %d pipelines, want none", made.modules, made.pipelines)
	}
}

// The short of TestPostWarmLeavesNothingToBuild, which is long (four
// devices, both looks): one device of its own and the default look, whose
// frames after Warm build nothing. That is as much of Warm as the default
// look uses: the bloom chain, the eye and ambient occlusion, two of Warm's
// nine branches, and none of WarmTraced's, since the rig's frame has no
// traced term (with the motion pass taken out of Warm, or the sheen out of
// WarmTraced, this still passes). The other branches are the long test's.
//
// It also holds the shader-module cache, on its device: modulesSharedOnDevice.
func TestPostWarmDefaultLook(t *testing.T) {
	look := postWarmLooks[0]
	g := freshPostRig(t, 192, 120)
	errs := gpu.ErrorCount()
	post, err := NewPost(g.dev, g.q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	look.tune(post, g)
	c0 := pipeCounts()
	if err := post.Warm(post.Settings, post.Atmosphere); err != nil {
		t.Fatal(err)
	}
	if err := post.WarmTraced(g.fs); err != nil {
		t.Fatal(err)
	}
	warmed := pipeCounts().since(c0)
	if warmed.pipelines == 0 {
		t.Error("Warm and WarmTraced built no pipeline: nothing was tested")
	}
	post.Resize(192, 120)
	c0 = pipeCounts()
	for f := 0; f < 3; f++ {
		look.tune(post, g)
		g.r3.SetCloudShadow(post.CloudShadow())
		g.frame(t, post)
		g.read(t)
	}
	made := pipeCounts().since(c0)
	t.Logf("%s: Warm and WarmTraced built %d modules and %d pipelines, three frames after them %d and %d", look.name, warmed.modules, warmed.pipelines, made.modules, made.pipelines)
	if made != (pipeCount{}) {
		t.Errorf("%s: after Warm the frames built %d modules and %d pipelines, want none", look.name, made.modules, made.pipelines)
	}
	if err := post.Err(); err != nil {
		t.Error(err)
	}
	modulesSharedOnDevice(t, g, warmed)
	if n := gpu.ErrorCount(); n != errs {
		t.Errorf("%s: %d GPU errors", look.name, n-errs)
	}
	g.detach()
	post.Release()
	g.release()
	g.dev.Release()
}
