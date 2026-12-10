//go:build !js

package render

import (
	"testing"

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
