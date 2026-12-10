//go:build !js

package render

import (
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// A renderer shared by views whose Posts each hand it their own cloud
// shadow map binds its own copy, so going from view to view rebuilds no
// bind groups, and the copy holds the map's texels.
func TestCloudShadowCopy(t *testing.T) {
	dev, q := headlessDevice(t)
	before := gpu.ErrorCount()
	r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	maps := [2]postTex{}
	for i := range maps {
		tx := dev.CreateTexture2D(cloudShadowSize, cloudShadowSize, gpu.FormatRGBA8Unorm, gpu.TextureRenderAttachment|gpu.TextureBinding|gpu.TextureCopyDst)
		maps[i] = postTex{tex: tx, view: tx.CreateView()}
		defer maps[i].release()
		px := make([]byte, cloudShadowSize*cloudShadowSize*4)
		for j := range px {
			px[j] = byte(60 + 100*i)
		}
		q.WriteTexture(tx, cloudShadowSize, cloudShadowSize, px)
	}
	r3.SetCloudShadow(CloudShadowMap{View: maps[0].view, Size: 16000, Strength: 0.8})
	bound, binds := r3.cloudShadowView(), r3.matBind
	if bound != r3.cloudCopy.view || bound == nil {
		t.Fatalf("binds %p, want the renderer's copy %p", bound, r3.cloudCopy.view)
	}
	for i := 0; i < 4; i++ {
		r3.SetCloudShadow(CloudShadowMap{View: maps[i&1].view, Size: 16000, Strength: 0.8})
		if r3.cloudShadowView() != bound || r3.matBind != binds {
			t.Fatalf("view %d: the bound map or the material groups changed", i&1)
		}
	}
	got, err := dev.ReadTexture(q, r3.cloudCopy.tex, cloudShadowSize, cloudShadowSize)
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != 160 || got[len(got)-4] != 160 {
		t.Fatalf("the copy holds %d…%d, want 160 (the last map's)", got[0], got[len(got)-4])
	}
	r3.SetCloudShadow(CloudShadowMap{})
	if r3.cloudShadowView() != r3.white.view {
		t.Fatal("no map should bind white")
	}
	if n := gpu.ErrorCount() - before; n != 0 {
		t.Fatalf("%d GPU errors", n)
	}
}

// cloudShadowFrames draws frames of a floor under a scattered sky, as
// View3D does, and returns how many submits SetCloudShadow made and how
// many times it was called with a map.
func cloudShadowFrames(t *testing.T, frames int) (submits, calls int) {
	t.Helper()
	const w, h = 160, 100
	dev, q := headlessDevice(t)
	before := gpu.ErrorCount()
	r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	r3.KeepDepth = true
	post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer post.Release()
	post.Resize(w, h)
	target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	tview := target.CreateView()
	defer func() { tview.Release(); target.Release() }()

	atm := cloudSky(Clouds{Coverage: 0.5, Kind: 1, Scale: 0.4})
	grey := &Material{Color: RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}, Roughness: 1}
	eye := core.V3(0, 1400, 0)
	proj := core.Mat4Perspective(1.6, float32(w)/float32(h), 10, 20000)
	view := core.Mat4LookAt(eye, core.V3(0, 0, -200), core.V3(0, 1, 0))
	floor := core.Mat4Translate(core.V3(0, -1, 0)).Mul(core.Mat4Scale(core.V3(12000, 1, 12000)))
	for i := 0; i < frames; i++ {
		post.Projection, post.View, post.Atmosphere = proj, view, atm
		m := post.CloudShadow()
		if m.View != nil {
			calls++
		}
		s := gpu.ReadCounters().Submits
		r3.SetCloudShadow(m)
		submits += int(gpu.ReadCounters().Submits - s)
		r3.Begin(proj.Mul(view), atm.SunDir, eye)
		r3.DrawMaterial(r3.CubeMesh(), floor, grey)
		post.UseShadow(r3)
		enc := dev.CreateCommandEncoder()
		if err := r3.Render(enc, post.SceneView(), post.DepthView(), gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		post.Render(enc, tview)
		q.Submit(enc.Finish())
	}
	if err := post.CloudsError(); err != nil {
		t.Fatal(err)
	}
	if n := gpu.ErrorCount(); n != before {
		t.Fatalf("%d GPU errors", n-before)
	}
	return submits, calls
}

// Post redraws its cloud shadow map every fourth frame, and the renderer
// copies it only then: 4 copies over 16 frames with a map, not 16.
func TestCloudShadowCopyFrames(t *testing.T) {
	submits, calls := cloudShadowFrames(t, 17)
	t.Logf("17 frames: SetCloudShadow got a map %d times and submitted %d copies", calls, submits)
	if calls != 16 || submits != 4 {
		t.Fatalf("SetCloudShadow got a map %d times and submitted %d copies; want 16 and 4", calls, submits)
	}
}

// The copy is made again when the map's Serial or its view changes, and
// not otherwise; a map with no Serial is copied at every call.
func TestCloudShadowCopyOnChange(t *testing.T) {
	dev, q := headlessDevice(t)
	before := gpu.ErrorCount()
	r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fill := func(tx *gpu.Texture, v byte) {
		px := make([]byte, cloudShadowSize*cloudShadowSize*4)
		for j := range px {
			px[j] = v
		}
		q.WriteTexture(tx, cloudShadowSize, cloudShadowSize, px)
	}
	maps := [2]postTex{}
	for i := range maps {
		tx := dev.CreateTexture2D(cloudShadowSize, cloudShadowSize, gpu.FormatRGBA8Unorm, gpu.TextureRenderAttachment|gpu.TextureBinding|gpu.TextureCopyDst)
		maps[i] = postTex{tex: tx, view: tx.CreateView()}
		defer maps[i].release()
		fill(tx, byte(60+100*i))
	}
	// set gives the renderer map i at a serial and returns the submits it
	// made and the copy's first texel.
	set := func(i int, serial uint64) (int, byte) {
		t.Helper()
		s := gpu.ReadCounters().Submits
		r3.SetCloudShadow(CloudShadowMap{View: maps[i].view, Size: 16000, Strength: 0.8, Serial: serial})
		n := int(gpu.ReadCounters().Submits - s)
		if r3.cloudShadowView() != r3.cloudCopy.view {
			t.Fatal("the renderer does not bind its copy")
		}
		got, err := dev.ReadTexture(q, r3.cloudCopy.tex, cloudShadowSize, cloudShadowSize)
		if err != nil {
			t.Fatal(err)
		}
		if got[0] != got[len(got)-4] {
			t.Fatalf("the copy is uneven: %d…%d", got[0], got[len(got)-4])
		}
		return n, got[0]
	}
	for _, c := range []struct {
		what    string
		refill  int // the value map 0 is rewritten with first (0: left as it is)
		m       int
		serial  uint64
		submits int
		texel   byte
	}{
		{"first use", 0, 0, 1, 1, 60},
		{"the same map again", 0, 0, 1, 0, 60},
		{"redrawn without a new serial", 200, 0, 1, 0, 60}, // not copied: the serial is what says so
		{"a new serial", 0, 0, 2, 1, 200},
		{"the same map again", 0, 0, 2, 0, 200},
		{"another view at the same serial", 0, 1, 2, 1, 160},
		{"back to the first view", 0, 0, 2, 1, 200},
		{"no serial", 90, 0, 0, 1, 90},
		{"no serial again", 120, 0, 0, 1, 120},
		{"a serial after none", 0, 0, 3, 1, 120},
		{"and again", 0, 0, 3, 0, 120},
	} {
		if c.refill != 0 {
			fill(maps[0].tex, byte(c.refill))
		}
		if n, v := set(c.m, c.serial); n != c.submits || v != c.texel {
			t.Fatalf("%s: %d submits and a copy of %d; want %d and %d", c.what, n, v, c.submits, c.texel)
		}
	}
	// No map, then the map again at the serial the copy holds: no copy.
	r3.SetCloudShadow(CloudShadowMap{})
	if r3.cloudShadowView() != r3.white.view {
		t.Fatal("no map should bind white")
	}
	if n, v := set(0, 3); n != 0 || v != 120 {
		t.Fatalf("the map again after none: %d submits and a copy of %d; want 0 and 120", n, v)
	}
	if n := gpu.ErrorCount() - before; n != 0 {
		t.Fatalf("%d GPU errors", n)
	}
}
