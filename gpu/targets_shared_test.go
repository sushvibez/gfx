package gpu

import (
	"encoding/binary"
	"testing"
)

const targetsWGSL = `
@vertex fn vs(@builtin(vertex_index) i : u32) -> @builtin(position) vec4f {
    // A triangle over the left of the target.
    var p = array<vec2f, 3>(vec2f(-1.0, -1.0), vec2f(0.0, -1.0), vec2f(-1.0, 3.0));
    return vec4f(p[i], 0.5, 1.0);
}
struct Out { @location(0) color : vec4f, @location(1) pair : vec4f }
@fragment fn fs() -> Out {
    var o : Out;
    o.color = vec4f(1.0, 0.5, 0.0, 1.0);
    o.pair = vec4f(-0.25, 3.0, 9.0, 9.0);
    return o;
}`

// targetsPass draws into two colour targets and a depth target in one
// pass (BeginRenderPassTargets, RenderPipelineDesc.ExtraFormats): an
// RGBA8 picture and an RG16Float pair. Where the triangle lands both hold
// what the fragment stage wrote; elsewhere each holds its own clear value;
// a second pass that loads keeps both.
func targetsPass(t *testing.T, dev *Device, q *Queue) {
	t.Helper()
	const w, h = 16, 8
	mod, err := dev.CreateShaderModuleWGSL("targets", targetsWGSL)
	if err != nil {
		t.Fatal(err)
	}
	defer mod.Release()
	pl, err := dev.CreateRenderPipeline(&RenderPipelineDesc{Shader: mod, VertexEntry: "vs", FragmentEntry: "fs",
		Format: FormatRGBA8Unorm, DepthTest: true, ExtraFormats: []TextureFormat{FormatRG16Float}})
	if err != nil {
		t.Fatal(err)
	}
	defer pl.Release()
	color := dev.CreateRenderTexture(w, h, FormatRGBA8Unorm)
	defer color.Release()
	pair := dev.CreateTexture2D(w, h, FormatRG16Float, TextureRenderAttachment|TextureCopySrc|TextureBinding)
	defer pair.Release()
	depth := dev.CreateDepthTexture(w, h)
	defer depth.Release()
	cv, pv, dv := color.CreateView(), pair.CreateView(), depth.CreateView()
	defer cv.Release()
	defer pv.Release()
	defer dv.Release()
	if BytesPerTexel(FormatRG16Float) != 4 || FormatName(FormatRG16Float) != "rg16float" {
		t.Fatalf("RG16Float: %d bytes a texel, named %q", BytesPerTexel(FormatRG16Float), FormatName(FormatRG16Float))
	}

	enc := dev.CreateCommandEncoder()
	rp := enc.BeginRenderPassTargets([]PassColor{{View: cv, Clear: Color{B: 1, A: 1}}, {View: pv, Clear: Color{R: 100, G: -2}}},
		&PassDepth{View: dv, Store: true})
	rp.SetPipeline(pl)
	rp.Draw(3, 1, 0, 0)
	rp.End()
	// Again over what is there: nothing drawn, both kept.
	enc.BeginRenderPassTargets([]PassColor{{View: cv, Load: true}, {View: pv, Load: true}}, &PassDepth{View: dv, Load: true}).End()
	q.Submit(enc.Finish())

	cpix, err := dev.ReadTexture(q, color, w, h)
	if err != nil {
		t.Fatal(err)
	}
	ppix, err := dev.ReadTexture(q, pair, w, h)
	if err != nil {
		t.Fatal(err)
	}
	if len(cpix) != w*h*4 || len(ppix) != w*h*4 {
		t.Fatalf("read back %d and %d bytes, want %d each", len(cpix), len(ppix), w*h*4)
	}
	at := func(x, y int) (c [4]byte, p [2]uint16) {
		i := (y*w + x) * 4
		copy(c[:], cpix[i:i+4])
		return c, [2]uint16{binary.LittleEndian.Uint16(ppix[i:]), binary.LittleEndian.Uint16(ppix[i+2:])}
	}
	// Half floats: -0.25 = 0xB400, 3 = 0x4200, 100 = 0x5640, -2 = 0xC000.
	if c, p := at(2, h/2); c != [4]byte{255, 128, 0, 255} || p != [2]uint16{0xB400, 0x4200} {
		t.Errorf("inside the triangle: colour %v, pair %#x; want [255 128 0 255], [0xb400 0x4200]", c, p)
	}
	if c, p := at(w-2, h/2); c != [4]byte{0, 0, 255, 255} || p != [2]uint16{0x5640, 0xC000} {
		t.Errorf("outside it: colour %v, pair %#x; want the clear values [0 0 255 255], [0x5640 0xc000]", c, p)
	}

	// The same draw from a pipeline that keeps the extra target
	// (ExtraKeep): the picture is written, the pair is its clear value.
	keep, err := dev.CreateRenderPipeline(&RenderPipelineDesc{Shader: mod, VertexEntry: "vs", FragmentEntry: "fs",
		Format: FormatRGBA8Unorm, DepthTest: true, ExtraFormats: []TextureFormat{FormatRG16Float}, ExtraKeep: true})
	if err != nil {
		t.Fatal(err)
	}
	defer keep.Release()
	enc = dev.CreateCommandEncoder()
	rp = enc.BeginRenderPassTargets([]PassColor{{View: cv, Clear: Color{B: 1, A: 1}}, {View: pv, Clear: Color{R: 100, G: -2}}},
		&PassDepth{View: dv, Store: true})
	rp.SetPipeline(keep)
	rp.Draw(3, 1, 0, 0)
	rp.End()
	q.Submit(enc.Finish())
	if cpix, err = dev.ReadTexture(q, color, w, h); err != nil {
		t.Fatal(err)
	}
	if ppix, err = dev.ReadTexture(q, pair, w, h); err != nil {
		t.Fatal(err)
	}
	if c, p := at(2, h/2); c != [4]byte{255, 128, 0, 255} || p != [2]uint16{0x5640, 0xC000} {
		t.Errorf("inside the triangle, the pair kept: colour %v, pair %#x; want [255 128 0 255], [0x5640 0xc000]", c, p)
	}
}
