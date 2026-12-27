//go:build !js

package gpu

import (
	"strings"
	"testing"
)

// TestAllocatedBytes: the device's count follows its buffers and textures
// as they are created and released, and comes back to where it started.
func TestAllocatedBytes(t *testing.T) {
	if err := Load(libPath(t)); err != nil {
		t.Fatalf("Load: %v", err)
	}
	inst, err := NewInstance()
	if err != nil {
		t.Fatalf("NewInstance: %v", err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Skip("no GPU adapter:", err)
	}
	d, err := adapter.RequestDevice()
	if err != nil {
		t.Skip("no GPU device:", err)
	}
	base := d.AllocatedBytes()
	want := base
	check := func(what string) {
		t.Helper()
		if got := d.AllocatedBytes(); got != want {
			t.Fatalf("after %s: AllocatedBytes = %d, want %d", what, got, want)
		}
	}
	b := d.CreateBuffer(BufferVertex|BufferCopyDst, 1<<20)
	want += 1 << 20
	check("a 1 MB buffer")
	tex := d.CreateTexture2D(256, 128, FormatRGBA8Unorm, TextureBinding|TextureCopyDst)
	want += 256 * 128 * 4
	check("a 256×128 RGBA8 texture")
	mips := d.CreateTexture2DMips(8, 8, FormatRGBA8Unorm, TextureBinding|TextureCopyDst, MipLevels(8, 8))
	want += (64 + 16 + 4 + 1) * 4
	check("an 8×8 texture with its mips")
	arr := d.CreateTexture2DArray(16, 16, 3, FormatR8Unorm, TextureBinding|TextureCopyDst)
	want += 16 * 16 * 3
	check("a 3-layer array")
	msaa := d.CreateMSAATexture(32, 32, FormatRGBA8Unorm, 4)
	want += 32 * 32 * 4 * 4
	check("a 4× multisampled target")
	rt := d.CreateRenderTexture(10, 10, FormatRGBA16Float)
	want += 10 * 10 * 8
	check("an RGBA16F render texture")
	vol := d.CreateTexture3D(8, 8, 8, FormatRGBA8Unorm, TextureBinding|TextureCopyDst)
	want += 8 * 8 * 8 * 4
	check("an 8³ volume")
	errs := ErrorCount()
	d.Queue().WriteTexture3D(vol, 8, 8, 8, make([]byte, 8*8*8*4))
	vv := vol.CreateView3D()
	vv.Release()
	if n := ErrorCount(); n != errs {
		t.Fatalf("%d GPU errors writing and viewing a volume", n-errs)
	}

	// The list says what each is and who made it, the largest first.
	l := d.Allocations()
	if l[0].What != "buffer" || l[0].Bytes < 1<<20 || !strings.Contains(l[0].By, "gpu.TestAllocatedBytes:") {
		t.Fatalf("the largest allocation is %+v, want the 1 MB buffer", l[0])
	}
	var sum int64
	found := false
	for _, a := range l {
		sum += a.Bytes
		found = found || a.What == "texture 32x32 rgba8unorm 4 samples" && a.Count == 1 && a.Bytes == 32*32*4*4
	}
	if sum != want || !found {
		t.Fatalf("Allocations add up to %d, want %d:\n%+v", sum, want, l)
	}

	b.Release()
	tex.Release()
	mips.Release()
	arr.Release()
	msaa.Release()
	rt.Release()
	vol.Release()
	want = base
	check("releasing them all")
	for _, a := range d.Allocations() {
		if strings.Contains(a.By, "TestAllocatedBytes") {
			t.Fatalf("released and still listed: %+v", a)
		}
	}
}
