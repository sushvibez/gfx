package render

// The depth at the output size, for Post.AfterLight while temporal
// anti-aliasing reconstructs an output size (Post.SetOutputSize): what the
// hook draws over the lit picture is tested against the depth, and a pass's
// colour and depth targets must be one size. A pass of its own writes each
// output pixel the depth of the scene pixel whose sample lies nearest it
// (the one the resolve takes its picture from). It runs only in a frame
// that has a hook to call.

import (
	"github.com/sushvibez/gfx/gpu"
)

type postOutputDepth struct {
	tex    postTex
	mod    *gpu.ShaderModule
	pl     *gpu.RenderPipeline
	bg     *gpu.BindGroup
	failed bool
}

// outputDepth records the pass and returns the depth at the output size;
// nil if the pass cannot be built (Err says why).
func (p *Post) outputDepth(enc *gpu.CommandEncoder) *gpu.TextureView {
	o := &p.outDepth
	if o.failed || !p.outputDepthPipeline() {
		return nil
	}
	if o.tex.tex == nil {
		t := p.device.CreateTexture2D(p.ow, p.oh, gpu.FormatDepth32Float, gpu.TextureRenderAttachment|gpu.TextureBinding)
		o.tex = postTex{tex: t, view: t.CreateView(), w: p.ow, h: p.oh}
	}
	if o.bg == nil {
		o.bg = p.group(o.pl, gpu.BindGroupEntry{Binding: 0, TextureView: p.depthView}, gpu.BindGroupEntry{Binding: 1, Buffer: p.uni})
	}
	// The pass needs a colour target of its size: the display-space
	// picture, which the tone curve writes whole later in the frame.
	rp := enc.BeginRenderPassDepthStore(p.ldr.view, o.tex.view, gpu.Color{})
	rp.SetPipeline(o.pl)
	rp.SetBindGroup(0, o.bg)
	rp.Draw(3, 1, 0, 0)
	rp.End()
	return o.tex.view
}

// outputDepthPipeline makes sure the pass is built (on first use).
func (p *Post) outputDepthPipeline() bool {
	o := &p.outDepth
	if o.pl != nil {
		return true
	}
	if o.failed {
		return false
	}
	fail := func(err error) bool {
		o.failed = true
		if p.err == nil {
			p.err = err
		}
		return false
	}
	mod, err := p.device.CreateShaderModuleWGSL("post-output-depth", postCommonWGSL+postOutputDepthWGSL)
	if err != nil {
		return fail(err)
	}
	pl, err := p.device.CreateRenderPipeline(&gpu.RenderPipelineDesc{
		Shader: mod, VertexEntry: "vs", FragmentEntry: "fs", Format: gpu.FormatRGBA8Unorm, DepthTest: true,
	})
	if err != nil {
		mod.Release()
		return fail(err)
	}
	o.mod, o.pl = mod, pl
	return true
}

// outputDepthUnbind drops the group that names the scene's depth.
func (p *Post) outputDepthUnbind() {
	if p.outDepth.bg != nil {
		p.outDepth.bg.Release()
		p.outDepth.bg = nil
	}
}

// outputDepthRelease frees the target (the output size changed).
func (p *Post) outputDepthRelease() {
	p.outputDepthUnbind()
	p.outDepth.tex.release()
}

// outputDepthFree frees the pass too.
func (p *Post) outputDepthFree() {
	p.outputDepthRelease()
	o := &p.outDepth
	if o.pl != nil {
		o.pl.Release()
		o.pl = nil
	}
	if o.mod != nil {
		o.mod.Release()
		o.mod = nil
	}
}

// postOutputDepthWGSL: the depth of the scene pixel whose sample lies
// nearest the output pixel (the scene pixel at uv saw the point at uv less
// the jitter). The sky, at 1, fails the pass's less-than test and stays
// the cleared 1.
const postOutputDepthWGSL = `
@group(0) @binding(0) var depth : texture_depth_2d;
@group(0) @binding(1) var<uniform> U : PostU;
struct DOut { @location(0) color : vec4f, @builtin(frag_depth) depth : f32 };
@fragment fn fs(in : VOut) -> DOut {
    let dims = vec2f(textureDimensions(depth));
    let jit = vec2f(U.jit.x, -U.jit.y) * 0.5;
    let c = clamp(vec2i(floor((in.uv + jit) * dims)), vec2i(0), vec2i(dims) - 1);
    var o : DOut;
    o.color = vec4f(0.0);
    o.depth = textureLoad(depth, c, 0);
    return o;
}
`
