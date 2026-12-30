//go:build js

package gpu

import (
	"fmt"
	"syscall/js"
)

// Browser WebGPU backend: the same public API as the native backend, mapped
// onto navigator.gpu via syscall/js. Command recording is sync JS calls;
// only adapter/device acquisition awaits promises (DESIGN.md §5, §8).

// SetPresentOverride is accepted for API parity; the browser owns canvas
// presentation timing, so there is no present mode to force.
func SetPresentOverride(mode string) {}

// TextureFormat is a WebGPU canvas/texture format ("bgra8unorm", ...).
// Opaque to callers; obtained from Surface.PreferredFormat.
type TextureFormat string

// Color is a render-pass clear color (linear, 0..1).
type Color struct{ R, G, B, A float64 }

// awaitPromise blocks the calling goroutine until the promise settles.
// Safe on js/wasm as long as the caller is not the JS event loop itself —
// which is true for code running under app.Window.EachFrame or main.
func awaitPromise(p js.Value) (js.Value, error) {
	done := make(chan struct{})
	var result js.Value
	var rejected js.Value
	ok := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			result = args[0]
		}
		close(done)
		return nil
	})
	fail := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			rejected = args[0]
		} else {
			rejected = js.ValueOf("promise rejected")
		}
		close(done)
		return nil
	})
	defer ok.Release()
	defer fail.Release()
	p.Call("then", ok, fail)
	<-done
	if rejected.Truthy() {
		msg := rejected
		if m := rejected.Get("message"); m.Truthy() {
			msg = m
		}
		return js.Value{}, fmt.Errorf("gpu: %s", msg.String())
	}
	return result, nil
}

// Instance is the WebGPU entry point (navigator.gpu).
type Instance struct{ gpu js.Value }

// NewInstance returns the browser's WebGPU instance. libPaths is ignored on
// web (there is no native library).
func NewInstance(libPaths ...string) (*Instance, error) {
	nav := js.Global().Get("navigator")
	if !nav.Truthy() || !nav.Get("gpu").Truthy() {
		return nil, fmt.Errorf("gpu: WebGPU not available in this browser")
	}
	return &Instance{gpu: nav.Get("gpu")}, nil
}

func (i *Instance) Release() {}

// CreateSurfaceCanvas wraps a <canvas> element in a surface.
func (i *Instance) CreateSurfaceCanvas(canvas js.Value) (*Surface, error) {
	ctx := canvas.Call("getContext", "webgpu")
	if !ctx.Truthy() {
		return nil, fmt.Errorf("gpu: canvas.getContext(\"webgpu\") failed")
	}
	return &Surface{gpu: i.gpu, canvas: canvas, ctx: ctx}, nil
}

// RequestAdapter picks an adapter. The compatible surface is implicit in
// the browser (the canvas context), so the argument is unused here.
func (i *Instance) RequestAdapter(_ *Surface) (*Adapter, error) {
	v, err := awaitPromise(i.gpu.Call("requestAdapter"))
	if err != nil {
		return nil, err
	}
	if !v.Truthy() {
		return nil, fmt.Errorf("gpu: requestAdapter returned null (WebGPU disabled?)")
	}
	return &Adapter{v: v}, nil
}

// Adapter is a browser GPUAdapter.
type Adapter struct{ v js.Value }

func (a *Adapter) Release() {}

// Name returns whatever identity the browser exposes (GPUAdapterInfo).
func (a *Adapter) Name() string {
	info := a.v.Get("info")
	if !info.Truthy() {
		return "browser webgpu adapter"
	}
	desc := info.Get("description").String()
	vendor := info.Get("vendor").String()
	if desc == "" {
		desc = info.Get("architecture").String()
	}
	return fmt.Sprintf("%s (%s, webgpu)", desc, vendor)
}

// RequestDevice creates the logical device and wires uncaptured GPU errors
// to the console.
func (a *Adapter) RequestDevice() (*Device, error) {
	// Ask for the adapter's own buffer-size limits (WebGPU's defaults are
	// 256 MB / 128 MB; browsers allow far more), like the native backend.
	lim := Limits{MaxBufferSize: MaxBufferSize, MaxStorageBindingSize: MaxStorageBindingSize}
	desc := js.Global().Get("Object").New()
	if al := a.v.Get("limits"); al.Truthy() {
		req := js.Global().Get("Object").New()
		if v := al.Get("maxBufferSize"); v.Truthy() {
			lim.MaxBufferSize = int64(v.Float())
			req.Set("maxBufferSize", v)
		}
		if v := al.Get("maxStorageBufferBindingSize"); v.Truthy() {
			lim.MaxStorageBindingSize = int64(v.Float())
			req.Set("maxStorageBufferBindingSize", v)
		}
		desc.Set("requiredLimits", req)
	}
	// Timestamp queries (GPU pass timing) where the adapter has them:
	// asked for, never required.
	stamps := a.wantTimestamps()
	if stamps {
		desc.Set("requiredFeatures", []any{featureTimestampQuery})
	}
	v, err := awaitPromise(a.v.Call("requestDevice", desc))
	if err != nil {
		// A browser that refuses the raised limits still gives the defaults.
		stamps = false
		lim = Limits{MaxBufferSize: MaxBufferSize, MaxStorageBindingSize: MaxStorageBindingSize}
		if v, err = awaitPromise(a.v.Call("requestDevice")); err != nil {
			return nil, err
		}
	}
	onErr := js.FuncOf(func(_ js.Value, args []js.Value) any {
		js.Global().Get("console").Call("error", "gpu: uncaptured error:", args[0].Get("error"))
		return nil
	})
	v.Call("addEventListener", "uncapturederror", onErr) // intentionally never released
	return &Device{v: v, limits: lim, mem: &memAccount{}, timestamps: stamps && v.Get("features").Call("has", featureTimestampQuery).Bool()}, nil
}

// Device is a browser GPUDevice.
type Device struct {
	v          js.Value
	limits     Limits
	timestamps bool        // created with the timestamp-query feature
	mem        *memAccount // live buffers' and textures' bytes (AllocatedBytes)
}

// Limits reports the buffer-size limits the device was created with.
func (d *Device) Limits() Limits { return d.limits }

// DualSourceBlending reports whether subpixel text's blend mode is
// available; WebGPU has no dual-source blending yet.
func (d *Device) DualSourceBlending() bool { return false }

func (d *Device) Release() {}

// OnRelease is a no-op on the web: Release is, and the browser collects
// the device's objects.
func (d *Device) OnRelease(fn func()) {}

func (d *Device) Queue() *Queue { return &Queue{d.v.Get("queue")} }

// Flush is a no-op on web: the browser submits queued writes itself.
func (q *Queue) Flush() {}

// Mark is a place in what a queue was given; on web nothing can wait for it.
type Mark struct{}

func (q *Queue) Mark() *Mark { return &Mark{} }

// WaitFor is a no-op on web, like WaitIdle.
func (d *Device) WaitFor(m *Mark) {}

// Room is how many bytes can be written now without a wait: here a write never
// waits, and it is a fair portion for a frame.
func (q *Queue) Room() int { return 32 << 20 }

func (d *Device) CreateShaderModuleWGSL(label, src string) (*ShaderModule, error) {
	m := d.v.Call("createShaderModule", map[string]any{"label": label, "code": src})
	return &ShaderModule{m}, nil
}

// ErrorCount is 0 on the web: the browser reports validation failures
// through promises rather than an uncaptured-error counter, and nothing
// here needs the recovery path the native backend offers.
func ErrorCount() uint64 { return 0 }

// CreateShaderModuleSPIRV always fails on the web: WebGPU takes WGSL only,
// and no browser accepts SPIR-V. A caller that can carry compiled shaders
// (a QML ShaderEffect's .qsb) has to fall back to whatever it draws without
// them.
func (d *Device) CreateShaderModuleSPIRV(label string, code []byte) (*ShaderModule, error) {
	return nil, fmt.Errorf("gpu: SPIR-V shader modules are native-only (WebGPU takes WGSL)")
}

// BufferUsage is a GPUBufferUsage flag set (same values as native).
type BufferUsage uint32

const (
	BufferMapRead BufferUsage = 0x01
	BufferCopySrc BufferUsage = 0x04
	BufferCopyDst BufferUsage = 0x08
	BufferIndex   BufferUsage = 0x10
	BufferVertex  BufferUsage = 0x20
	BufferUniform BufferUsage = 0x40
	BufferStorage BufferUsage = 0x80
)

// VertexFormat names a vertex attribute layout (browser spelling).
type VertexFormat string

const (
	// Unorm8x4 is four bytes read as a vec4f in 0…1: a vertex colour.
	VertexUnorm8x4 VertexFormat = "unorm8x4"
	// Uint16x4 is the skinning joint-index format (four bone indices per
	// vertex, read as vec4<u32> in WGSL).
	VertexUint16x4  VertexFormat = "uint16x4"
	VertexFloat32x2 VertexFormat = "float32x2"
	VertexFloat32x3 VertexFormat = "float32x3"
	VertexFloat32x4 VertexFormat = "float32x4"
)

// FormatRGBA8Unorm is the offscreen/readback-friendly texture format.
const FormatRGBA8Unorm TextureFormat = "rgba8unorm"

// FormatBGRA8Unorm is the format most native surfaces prefer.
const FormatBGRA8Unorm TextureFormat = "bgra8unorm"

// FormatR8Unorm is one byte a texel — see the native side.
const FormatR8Unorm TextureFormat = "r8unorm"

// FormatRGBA16Float: see the native backend.
const FormatRGBA16Float TextureFormat = "rgba16float"

// VertexAttr describes one vertex attribute within a buffer layout.
type VertexAttr struct {
	Format   VertexFormat
	Offset   int
	Location int
}

// VertexLayout describes one vertex buffer's stride and attributes.
type VertexLayout struct {
	Stride int
	Attrs  []VertexAttr
	// StepMode advances the buffer per vertex (the default) or per
	// instance, for a layout whose records describe a whole primitive
	// rather than a corner of one.
	StepMode VertexStepMode
}

// RenderPipelineDesc is the pipeline shape the 2D renderer needs: triangle
// list, optional vertex buffers, optional standard alpha blending, no
// depth, single color target.
type RenderPipelineDesc struct {
	Shader *ShaderModule
	// FragmentShader: see the native backend. WebGPU takes a module per
	// stage too, so this maps straight through.
	FragmentShader *ShaderModule
	VertexEntry    string
	FragmentEntry  string
	Format         TextureFormat
	VertexLayouts  []VertexLayout
	AlphaBlend     bool
	DualSrcBlend   bool       // dual-source (subpixel text); not supported on WebGPU/js yet
	Blend          *BlendDesc // an explicit blend equation; wins over AlphaBlend
	DepthTest      bool       // Depth32Float attachment, less-compare, write
	DepthNoWrite   bool       // with DepthTest: test against the depth buffer but leave it as it is (particles, overlays)
	CullBack       bool
	Samples        int // MSAA sample count (0/1 = none); must match the pass target
	// Lines draws the index list as line segments (pairs) instead of
	// triangles: 1px lines for grids, axes and edge overlays.
	Lines bool
	// NoColorTarget runs the fragment stage with zero colour attachments:
	// a depth-only pass (shadow map) whose fragment shader only discards
	// (cut-out leaves, glyphs). FragmentEntry must then return nothing.
	NoColorTarget bool
	// ExtraFormats are the colour targets after the first, unblended: see
	// the native backend.
	ExtraFormats []TextureFormat
	// ExtraKeep leaves the extra targets as they are (a write mask of
	// none): see the native backend.
	ExtraKeep bool
}

// BlendFactor is a GPUBlendFactor: what a colour-target blend multiplies
// the source or destination by.
type BlendFactor string

const (
	BlendZero             BlendFactor = "zero"
	BlendOne              BlendFactor = "one"
	BlendSrc              BlendFactor = "src"
	BlendOneMinusSrc      BlendFactor = "one-minus-src"
	BlendSrcAlpha         BlendFactor = "src-alpha"
	BlendOneMinusSrcAlpha BlendFactor = "one-minus-src-alpha"
	BlendDst              BlendFactor = "dst"
	BlendOneMinusDst      BlendFactor = "one-minus-dst"
	BlendDstAlpha         BlendFactor = "dst-alpha"
	BlendOneMinusDstAlpha BlendFactor = "one-minus-dst-alpha"
)

// BlendOp is a GPUBlendOperation: how the two weighted terms combine.
type BlendOp string

const (
	BlendAdd         BlendOp = "add"
	BlendSubtract    BlendOp = "subtract"
	BlendRevSubtract BlendOp = "reverse-subtract"
	BlendMin         BlendOp = "min"
	BlendMax         BlendOp = "max"
)

// BlendComponent is one channel group's blend equation.
type BlendComponent struct {
	Op       BlendOp
	Src, Dst BlendFactor
}

// BlendDesc is a colour target's full blend state. Pass it on a pipeline
// to get an equation other than the standard alpha blend — the separable
// blend modes (multiply, screen, darken, lighten) are exactly this.
type BlendDesc struct {
	Color, Alpha BlendComponent
}

// FormatDepth32Float is the depth texture format 3D passes use.
const FormatDepth32Float TextureFormat = "depth32float"

func (d *Device) CreateRenderPipeline(rp *RenderPipelineDesc) (*RenderPipeline, error) {
	target := map[string]any{"format": string(rp.Format)}
	if b := rp.Blend; b != nil {
		comp := func(c BlendComponent) map[string]any {
			return map[string]any{
				"operation": string(c.Op),
				"srcFactor": string(c.Src),
				"dstFactor": string(c.Dst),
			}
		}
		target["blend"] = map[string]any{"color": comp(b.Color), "alpha": comp(b.Alpha)}
	} else if rp.AlphaBlend {
		target["blend"] = map[string]any{
			"color": map[string]any{"operation": "add", "srcFactor": "src-alpha", "dstFactor": "one-minus-src-alpha"},
			"alpha": map[string]any{"operation": "add", "srcFactor": "one", "dstFactor": "one-minus-src-alpha"},
		}
	}
	vertex := map[string]any{
		"module":     rp.Shader.v,
		"entryPoint": rp.VertexEntry,
	}
	if len(rp.VertexLayouts) > 0 {
		buffers := make([]any, len(rp.VertexLayouts))
		for i, vl := range rp.VertexLayouts {
			attrs := make([]any, len(vl.Attrs))
			for j, a := range vl.Attrs {
				attrs[j] = map[string]any{
					"format":         string(a.Format),
					"offset":         a.Offset,
					"shaderLocation": a.Location,
				}
			}
			b := map[string]any{"arrayStride": vl.Stride, "attributes": attrs}
			if vl.StepMode == StepInstance {
				b["stepMode"] = "instance"
			}
			buffers[i] = b
		}
		vertex["buffers"] = buffers
	}
	primitive := map[string]any{"topology": "triangle-list"}
	if rp.Lines {
		primitive["topology"] = "line-list"
	}
	if rp.CullBack {
		primitive["cullMode"] = "back"
	}
	desc := map[string]any{
		"layout":    "auto",
		"vertex":    vertex,
		"primitive": primitive,
	}
	// Empty FragmentEntry = depth-only pipeline (shadow passes).
	if rp.FragmentEntry != "" {
		fragMod := rp.Shader
		if rp.FragmentShader != nil {
			fragMod = rp.FragmentShader
		}
		targets := []any{target}
		for i := 0; i < len(rp.ExtraFormats) && i < MaxPassColors-1; i++ {
			extra := map[string]any{"format": string(rp.ExtraFormats[i])}
			if rp.ExtraKeep {
				extra["writeMask"] = 0
			}
			targets = append(targets, extra)
		}
		if rp.NoColorTarget {
			targets = []any{}
		}
		desc["fragment"] = map[string]any{
			"module":     fragMod.v,
			"entryPoint": rp.FragmentEntry,
			"targets":    targets,
		}
	}
	if rp.DepthTest {
		desc["depthStencil"] = map[string]any{
			"format":            string(FormatDepth32Float),
			"depthWriteEnabled": !rp.DepthNoWrite,
			"depthCompare":      "less",
		}
	}
	if rp.Samples > 1 {
		desc["multisample"] = map[string]any{"count": rp.Samples}
	}
	p := d.v.Call("createRenderPipeline", desc)
	return &RenderPipeline{p}, nil
}

// CreateMSAATexture allocates a multisampled render attachment for use with
// BeginRenderPassResolve. samples must match the pipelines drawn into it.
func (d *Device) CreateMSAATexture(width, height int, format TextureFormat, samples int) *Texture {
	return d.multisampled(width, height, format, samples, 0x10) // RENDER_ATTACHMENT
}

// CreateMSAADepthTexture allocates a multisampled Depth32Float attachment
// that shaders can read. See the native backend.
func (d *Device) CreateMSAADepthTexture(width, height, samples int) *Texture {
	return d.multisampled(width, height, FormatDepth32Float, samples, 0x10|0x04) // RENDER_ATTACHMENT | TEXTURE_BINDING
}

func (d *Device) multisampled(width, height int, format TextureFormat, samples, usage int) *Texture {
	if samples < 1 {
		samples = 1
	}
	v := d.v.Call("createTexture", map[string]any{
		"size":        []any{width, height},
		"format":      string(format),
		"usage":       usage,
		"sampleCount": samples,
	})
	return d.newTexture(v, width, height, 1, 1, samples, format)
}

// CreateDepthTexture allocates a Depth32Float render attachment.
func (d *Device) CreateDepthTexture(width, height int) *Texture {
	return d.CreateTexture2D(width, height, FormatDepth32Float, TextureRenderAttachment)
}

// CreateShadowMap allocates a depth texture that shaders can sample
// (shadow mapping).
func (d *Device) CreateShadowMap(size int) *Texture {
	return d.CreateTexture2D(size, size, FormatDepth32Float, TextureRenderAttachment|TextureBinding)
}

// CreateComparisonSampler returns a linear-filtered less-equal comparison
// sampler for shadow lookups (hardware 2x2 PCF).
func (d *Device) CreateComparisonSampler() *Sampler {
	v := d.v.Call("createSampler", map[string]any{
		"addressModeU": "clamp-to-edge",
		"addressModeV": "clamp-to-edge",
		"magFilter":    "linear",
		"minFilter":    "linear",
		"compare":      "less-equal",
	})
	return &Sampler{v}
}

// BeginShadowPass starts a depth-only pass writing into a shadow map
// (cleared to 1, stored for later sampling).
func (e *CommandEncoder) BeginShadowPass(depth *TextureView) *RenderPass {
	pass := e.v.Call("beginRenderPass", e.stamp(map[string]any{
		"colorAttachments": []any{},
		"depthStencilAttachment": map[string]any{
			"view":            depth.v,
			"depthLoadOp":     "clear",
			"depthStoreOp":    "store",
			"depthClearValue": 1,
		},
	}))
	return &RenderPass{pass}
}

// SetIndexBuffer binds a uint32 index buffer.
func (r *RenderPass) SetIndexBuffer(b *Buffer) {
	r.v.Call("setIndexBuffer", b.v, "uint32")
}

// DrawIndexed draws using the bound index buffer.
func (r *RenderPass) DrawIndexed(indexCount, instanceCount int) {
	countDraw()
	r.v.Call("drawIndexed", indexCount, instanceCount, 0, 0, 0)
}

// DrawIndexedInstanced draws with an explicit first instance, so shaders
// can index per-draw data with instance_index.
func (r *RenderPass) DrawIndexedInstanced(indexCount, instanceCount, firstInstance int) {
	countDraw()
	r.v.Call("drawIndexed", indexCount, instanceCount, 0, 0, firstInstance)
}

// DrawIndexedBase draws indexCount indices starting at firstIndex of the
// bound index buffer, each added to baseVertex before it reads the vertex
// buffer: many meshes packed into one vertex and one index buffer draw
// one after another with no buffer set between them.
func (r *RenderPass) DrawIndexedBase(indexCount, instanceCount, firstIndex, baseVertex, firstInstance int) {
	countDraw()
	r.v.Call("drawIndexed", indexCount, instanceCount, firstIndex, baseVertex, firstInstance)
}

// BeginRenderPassDepth starts a pass with a color attachment (cleared to
// clear) and a depth attachment (cleared to 1.0).
func (e *CommandEncoder) BeginRenderPassDepth(view, depth *TextureView, clear Color) *RenderPass {
	pass := e.v.Call("beginRenderPass", e.stamp(map[string]any{
		"colorAttachments": []any{map[string]any{
			"view":    view.v,
			"loadOp":  "clear",
			"storeOp": "store",
			"clearValue": map[string]any{
				"r": clear.R, "g": clear.G, "b": clear.B, "a": clear.A,
			},
		}},
		"depthStencilAttachment": map[string]any{
			"view":            depth.v,
			"depthLoadOp":     "clear",
			"depthStoreOp":    "discard",
			"depthClearValue": 1,
		},
	}))
	return &RenderPass{pass}
}

// BeginRenderPassDepthStore is BeginRenderPassDepth keeping the depth
// buffer after the pass, for passes that read it (ambient occlusion,
// volumetric light): the depth texture needs TextureBinding.
func (e *CommandEncoder) BeginRenderPassDepthStore(view, depth *TextureView, clear Color) *RenderPass {
	pass := e.v.Call("beginRenderPass", e.stamp(map[string]any{
		"colorAttachments": []any{map[string]any{
			"view":    view.v,
			"loadOp":  "clear",
			"storeOp": "store",
			"clearValue": map[string]any{
				"r": clear.R, "g": clear.G, "b": clear.B, "a": clear.A,
			},
		}},
		"depthStencilAttachment": map[string]any{
			"view":            depth.v,
			"depthLoadOp":     "clear",
			"depthStoreOp":    "store",
			"depthClearValue": 1,
		},
	}))
	return &RenderPass{pass}
}

// BeginRenderPassDepthKeep starts a pass that keeps whatever colour is
// already in the target and still clears the depth buffer — what a split
// screen needs, since each pane has its own camera and so its own depth,
// while the panes already drawn must survive.
func (e *CommandEncoder) BeginRenderPassDepthKeep(view, depth *TextureView) *RenderPass {
	pass := e.v.Call("beginRenderPass", e.stamp(map[string]any{
		"colorAttachments": []any{map[string]any{
			"view":    view.v,
			"loadOp":  "load",
			"storeOp": "store",
		}},
		"depthStencilAttachment": map[string]any{
			"view":            depth.v,
			"depthLoadOp":     "clear",
			"depthStoreOp":    "discard",
			"depthClearValue": 1,
		},
	}))
	return &RenderPass{pass}
}

// BeginRenderPassOver starts a pass over what is already there: the colour
// and the depth are both kept. See the native backend.
func (e *CommandEncoder) BeginRenderPassOver(view, depth *TextureView) *RenderPass {
	pass := e.v.Call("beginRenderPass", e.stamp(map[string]any{
		"colorAttachments": []any{map[string]any{
			"view":    view.v,
			"loadOp":  "load",
			"storeOp": "store",
		}},
		"depthStencilAttachment": map[string]any{
			"view":         depth.v,
			"depthLoadOp":  "load",
			"depthStoreOp": "store",
		},
	}))
	return &RenderPass{pass}
}

// Buffer is GPU-resident memory.
type Buffer struct {
	v    js.Value
	size int
	acct *memEntry // counted in its device's AllocatedBytes
	amap bufferMap // MapReadAsync's state (timestamps_js.go)
}

func (b *Buffer) Release() {
	b.forgetMap()
	b.acct.release()
	b.acct = nil
	b.v.Call("destroy")
}

// Size returns the buffer's capacity in bytes.
func (b *Buffer) Size() int { return b.size }

// CreateBuffer allocates a GPU buffer of size bytes.
func (d *Device) CreateBuffer(usage BufferUsage, size int) *Buffer {
	v := d.v.Call("createBuffer", map[string]any{"size": size, "usage": int(usage)})
	return &Buffer{v: v, size: size, acct: d.mem.buffer(size)}
}

// CreateRenderTexture allocates a 2D texture usable as a render target and
// copy source.
func (d *Device) CreateRenderTexture(width, height int, format TextureFormat) *Texture {
	v := d.v.Call("createTexture", map[string]any{
		"size":   []any{width, height},
		"format": string(format),
		"usage":  0x10 | 0x01, // RENDER_ATTACHMENT | COPY_SRC
	})
	return d.newTexture(v, width, height, 1, 1, 1, format)
}

func (d *Device) CreateCommandEncoder() *CommandEncoder {
	openEncoders++
	return &CommandEncoder{v: d.v.Call("createCommandEncoder")}
}

type ShaderModule struct{ v js.Value }

func (m *ShaderModule) Release() {}

type RenderPipeline struct{ v js.Value }

func (p *RenderPipeline) Release() {}

// Share is the same pipeline: the browser collects it (Release is a no-op).
func (p *RenderPipeline) Share() *RenderPipeline { return p }

// Surface is a canvas's WebGPU context.
type Surface struct {
	gpu    js.Value
	canvas js.Value
	ctx    js.Value

	// For frame capture (readback_js.go): the configured device and
	// format, and the texture acquired this frame (nil once presented).
	dev    *Device
	format TextureFormat
	cur    *Texture
}

func (s *Surface) Release() { s.ctx.Call("unconfigure") }

// SetTransparent is accepted for API parity; canvas compositing already
// honors alpha ("premultiplied" is the WebGPU canvas default we configure).
func (s *Surface) SetTransparent(_ *Adapter) {}

func (s *Surface) PreferredFormat(_ *Adapter) TextureFormat {
	return TextureFormat(s.gpu.Call("getPreferredCanvasFormat").String())
}

// Configure sizes the canvas backing store and configures the context.
func (s *Surface) Configure(d *Device, width, height int, format TextureFormat) {
	s.canvas.Set("width", width)
	s.canvas.Set("height", height)
	s.ctx.Call("configure", map[string]any{
		"device":    d.v,
		"format":    string(format),
		"alphaMode": "opaque",
		"usage":     0x10 | 0x01, // RENDER_ATTACHMENT | COPY_SRC (frame capture)
	})
	s.dev, s.format = d, format
	installCapture()
}

// CurrentTexture acquires this frame's texture. In the browser this cannot
// go stale the way a native swap chain can, so ok is always true.
func (s *Surface) CurrentTexture() (*Texture, bool) {
	// Not owned: the canvas's texture is the browser's to destroy.
	s.cur = &Texture{v: s.ctx.Call("getCurrentTexture"), bpt: 4}
	return s.cur, true
}

// Present hands the frame to the browser, which composites the canvas when
// the frame returns to the event loop. It first answers any pending
// gfx.captureFrame() requests from this frame's texture.
func (s *Surface) Present() {
	if len(captureQueue) > 0 && s.cur != nil && s.dev != nil {
		s.captureFrame()
	}
	s.cur = nil
}

type Texture struct {
	v js.Value
	// bpt is the texture's bytes per texel — see the native side.
	bpt int
	// acct is what the texture counts in its device's AllocatedBytes,
	// given back once on Release.
	acct *memEntry
	// owned is set for a texture this package created (newTexture) and
	// cleared by Release; the canvas's current texture is never owned.
	owned bool
}

// Release gives the texture's bytes back to the device's count and
// destroys the texture, so its memory is freed now and not when the
// JavaScript wrapper happens to be collected (a resize of the post stack
// otherwise leaves every old full-size target alive for a while).
//
// Unlike the native backend, where a view or a recorded command keeps the
// texture alive, the browser fails the submit of a command buffer that
// uses a destroyed texture. So the destroy waits while a command encoder
// is open (see doomed): a frame may release a target it has drawn
// into before it submits. What cannot be kept is a view used in a frame
// recorded after its texture was released: release the two together, as
// the framework does everywhere.
func (t *Texture) Release() {
	t.acct.release()
	t.acct = nil
	if !t.owned {
		return
	}
	t.owned = false
	if openEncoders == 0 {
		t.v.Call("destroy")
		return
	}
	doomed = append(doomed, doomedTexture{t.v, submits})
}

// Textures released while a command encoder was open, which may use them:
// they are destroyed after the Submit that leaves no encoder open. All of
// this is package state, not per device: the browser backend runs on one
// goroutine, and counting the encoders of every device together only makes
// the wait longer.
var (
	openEncoders int             // encoders created and not yet submitted
	submits      int             // Submit calls so far
	doomed       []doomedTexture // released, waiting for the open encoders
)

type doomedTexture struct {
	v  js.Value
	at int // submits when it was released
}

// doomedMaxAge is how many submits a released texture waits for the open
// encoders before it is given up to the garbage collector instead. An
// encoder that is created and never submitted keeps openEncoders above
// zero for good; without the bound every texture released after it would
// be held here, alive, for ever.
const doomedMaxAge = 16

// destroyDoomed runs after a Submit.
func destroyDoomed() {
	if len(doomed) == 0 {
		return
	}
	if openEncoders == 0 {
		for i := range doomed {
			doomed[i].v.Call("destroy")
			doomed[i] = doomedTexture{}
		}
		doomed = doomed[:0]
		return
	}
	// Still waiting: let go of the ones that have waited too long (they
	// are in release order, so those are at the front).
	n := 0
	for n < len(doomed) && submits-doomed[n].at >= doomedMaxAge {
		n++
	}
	if n > 0 {
		m := copy(doomed, doomed[n:])
		clear(doomed[m:])
		doomed = doomed[:m]
	}
}

// newTexture wraps a created texture and counts its memory.
func (d *Device) newTexture(v js.Value, width, height, layers, mips, samples int, format TextureFormat) *Texture {
	return &Texture{v: v, bpt: BytesPerTexel(format), acct: d.mem.texture(width, height, layers, mips, samples, format), owned: true}
}

func (t *Texture) CreateView() *TextureView {
	return &TextureView{t.v.Call("createView")}
}

type TextureView struct{ v js.Value }

func (v *TextureView) Release() {}

// ComputePipeline is a compiled compute shader entry point.
type ComputePipeline struct{ v js.Value }

func (p *ComputePipeline) Release() {}

// BindGroupLayout returns the pipeline's auto-derived layout for a group.
func (p *ComputePipeline) BindGroupLayout(index int) *BindGroupLayout {
	return &BindGroupLayout{p.v.Call("getBindGroupLayout", index)}
}

// CreateComputePipeline compiles a compute pipeline from a WGSL module's
// entry point, with an auto-derived layout.
func (d *Device) CreateComputePipeline(m *ShaderModule, entry string) (*ComputePipeline, error) {
	p := d.v.Call("createComputePipeline", map[string]any{
		"layout":  "auto",
		"compute": map[string]any{"module": m.v, "entryPoint": entry},
	})
	return &ComputePipeline{p}, nil
}

// ComputePass records compute work.
type ComputePass struct{ v js.Value }

func (c *ComputePass) SetPipeline(p *ComputePipeline) { c.v.Call("setPipeline", p.v) }

func (c *ComputePass) SetBindGroup(index int, g *BindGroup) {
	c.v.Call("setBindGroup", index, g.v)
}

// Dispatch launches x*y*z workgroups.
func (c *ComputePass) Dispatch(x, y, z int) { c.v.Call("dispatchWorkgroups", x, y, z) }

// End closes the pass encoder.
func (c *ComputePass) End() { c.v.Call("end") }

type CommandEncoder struct {
	v js.Value
	// note is where the buffer's Submit stores noteVal (NoteSubmit).
	note    *uint64
	noteVal uint64
	// ts is the ring timing this encoder's passes (timestamps.go), and
	// tsSlot the results its copy went to, told when the buffer is submitted.
	ts     *TimestampRing
	tsGen  uint32
	tsSlot *tsSlot
}

// BeginComputePass starts recording compute commands.
func (e *CommandEncoder) BeginComputePass() *ComputePass {
	if e.timing() != nil {
		return &ComputePass{e.v.Call("beginComputePass", e.stamp(map[string]any{}))}
	}
	return &ComputePass{e.v.Call("beginComputePass")}
}

// BeginRenderPass starts a single-target pass that clears view to clear and
// stores the result.
func (e *CommandEncoder) BeginRenderPass(view *TextureView, clear Color) *RenderPass {
	pass := e.v.Call("beginRenderPass", e.stamp(map[string]any{
		"colorAttachments": []any{map[string]any{
			"view":    view.v,
			"loadOp":  "clear",
			"storeOp": "store",
			"clearValue": map[string]any{
				"r": clear.R, "g": clear.G, "b": clear.B, "a": clear.A,
			},
		}},
	}))
	return &RenderPass{pass}
}

// BeginRenderPassResolve starts a pass that renders into the multisampled
// msaaView and resolves the result into view (MSAA anti-aliasing).
func (e *CommandEncoder) BeginRenderPassResolve(msaaView, view *TextureView, clear Color) *RenderPass {
	pass := e.v.Call("beginRenderPass", e.stamp(map[string]any{
		"colorAttachments": []any{map[string]any{
			"view":          msaaView.v,
			"resolveTarget": view.v,
			"loadOp":        "clear",
			"storeOp":       "discard", // only the resolved output is kept
			"clearValue": map[string]any{
				"r": clear.R, "g": clear.G, "b": clear.B, "a": clear.A,
			},
		}},
	}))
	return &RenderPass{pass}
}

// BeginRenderPassResolveLoad loads the multisampled attachment instead of
// clearing it (see the native version). The browser's MSAA target is only
// persistent when stored, so this pass stores it.
func (e *CommandEncoder) BeginRenderPassResolveLoad(msaaView, view *TextureView) *RenderPass {
	pass := e.v.Call("beginRenderPass", e.stamp(map[string]any{
		"colorAttachments": []any{map[string]any{
			"view":          msaaView.v,
			"resolveTarget": view.v,
			"loadOp":        "load",
			"storeOp":       "store",
		}},
	}))
	return &RenderPass{pass}
}

// BeginRenderPassLoad starts a single-target pass that LOADS the existing
// contents of view instead of clearing — for compositing a second pass (e.g.
// UI) over an earlier one (e.g. a 3D scene) in the same frame.
func (e *CommandEncoder) BeginRenderPassLoad(view *TextureView) *RenderPass {
	pass := e.v.Call("beginRenderPass", e.stamp(map[string]any{
		"colorAttachments": []any{map[string]any{
			"view":    view.v,
			"loadOp":  "load",
			"storeOp": "store",
		}},
	}))
	return &RenderPass{pass}
}

// Finish ends recording and returns the command buffer.
func (e *CommandEncoder) Finish() *CommandBuffer {
	if r := e.timing(); r != nil { // finished inside a timed frame: the frame is not timed
		r.abandon()
	}
	return &CommandBuffer{v: e.v.Call("finish"), tsSlot: e.tsSlot, note: e.note, noteVal: e.noteVal}
}

type RenderPass struct{ v js.Value }

func (r *RenderPass) SetPipeline(p *RenderPipeline) { r.v.Call("setPipeline", p.v) }

// SetVertexBuffer binds b to a vertex buffer slot for subsequent draws.
func (r *RenderPass) SetVertexBuffer(slot int, b *Buffer) {
	r.v.Call("setVertexBuffer", slot, b.v)
}

// SetBindGroup binds g at a group index for subsequent draws.
func (r *RenderPass) SetBindGroup(index int, g *BindGroup) {
	r.v.Call("setBindGroup", index, g.v)
}

// SetScissor restricts subsequent draws to a pixel rectangle, which must
// lie within the render target.
func (r *RenderPass) SetScissor(x, y, w, h int) {
	r.v.Call("setScissorRect", x, y, w, h)
}

// SetViewport maps clip space onto a pixel rectangle of the render
// target, so one pass can draw several views into one image — the split
// screen. Pair it with SetScissor: the viewport transforms, and only the
// scissor actually clips.
func (r *RenderPass) SetViewport(x, y, w, h float32) {
	r.v.Call("setViewport", x, y, w, h, 0, 1)
}

func (r *RenderPass) Draw(vertexCount, instanceCount, firstVertex, firstInstance int) {
	countDraw()
	r.v.Call("draw", vertexCount, instanceCount, firstVertex, firstInstance)
}

func (r *RenderPass) End() { r.v.Call("end") }

type CommandBuffer struct {
	v       js.Value
	tsSlot  *tsSlot // timestamps copied by this buffer (timestamps.go)
	note    *uint64 // where its Submit stores noteVal (CommandEncoder.NoteSubmit)
	noteVal uint64
}

// NoteSubmit makes the Submit of the buffer this encoder finishes store v
// in *dst (nil: nothing), so whoever recorded into the encoder can tell
// later that its commands are on their way to the GPU and that a queue
// write can no longer reach them. An encoder has one such note: a second
// call replaces the first. *dst is written by the goroutine that submits.
func (e *CommandEncoder) NoteSubmit(dst *uint64, v uint64) { e.note, e.noteVal = dst, v }

type Queue struct{ v js.Value }

func (q *Queue) Release() {}

// Submit sends command buffers to the GPU.
func (q *Queue) Submit(bufs ...*CommandBuffer) {
	countSubmit()
	arr := make([]any, len(bufs))
	for i, b := range bufs {
		arr[i] = b.v
		if b.note != nil {
			*b.note = b.noteVal
			b.note = nil
		}
		if b.tsSlot != nil {
			b.tsSlot.submitted(false)
			b.tsSlot = nil
		}
	}
	q.v.Call("submit", arr)
	submits++
	openEncoders = max(0, openEncoders-len(bufs))
	destroyDoomed()
}

// WriteBlock is WriteBuffer for a small block its caller builds on the
// spot. On the web the two are the same; natively this one copies the
// block off the caller's stack first (resources_native.go).
func (q *Queue) WriteBlock(b *Buffer, offset int, data []byte) { q.WriteBuffer(b, offset, data) }

// WriteBlockMax is the largest block WriteBlock passes on without
// allocating, natively.
const WriteBlockMax = 1024

// WriteBuffer schedules a copy of data into b at offset.
func (q *Queue) WriteBuffer(b *Buffer, offset int, data []byte) {
	countUpload(len(data))
	if len(data) == 0 {
		return
	}
	noteBufferUpload(len(data))
	// data offset and size count elements of the typed array: bytes here.
	q.v.Call("writeBuffer", b.v, offset, uploadBytes(data), 0, len(data))
}

// The bytes of a write go to the browser through a Uint8Array on the
// JavaScript side (not a view of the wasm memory, whose ArrayBuffer is
// detached whenever Go's heap grows). One array is kept and reused, grown
// to the largest write so far, so a write costs one copy into it and no
// allocation; writeBuffer and writeTexture copy what they are given before
// they return, so the next write may overwrite it. A write of more than
// uploadKeep bytes gets an array of its own, as every write used to, so
// that one large upload does not stay allocated for the life of the page.
const (
	uploadKeep = 8 << 20
	uploadMin  = 64 << 10
)

var (
	uint8Array    js.Value // the Uint8Array constructor
	uploadScratch js.Value // the kept array, undefined until the first write
	uploadCap     int      // its length
)

// newUint8Array returns a new Uint8Array of n bytes.
func newUint8Array(n int) js.Value {
	if uint8Array.IsUndefined() {
		uint8Array = js.Global().Get("Uint8Array")
	}
	return uint8Array.New(n)
}

// uploadBytes copies data into a Uint8Array and returns it. The array may
// be longer than data, which starts at element 0, and is only good until
// the next call.
func uploadBytes(data []byte) js.Value {
	n := len(data)
	if n > uploadKeep {
		u8 := newUint8Array(n)
		js.CopyBytesToJS(u8, data)
		return u8
	}
	if n > uploadCap {
		c := max(uploadCap, uploadMin)
		for c < n {
			c *= 2
		}
		uploadScratch, uploadCap = newUint8Array(c), c
	}
	js.CopyBytesToJS(uploadScratch, data)
	return uploadScratch
}

// TextureUsage is a GPUTextureUsage flag set (same values as native).
type TextureUsage uint32

const (
	TextureCopySrc          TextureUsage = 0x01
	TextureCopyDst          TextureUsage = 0x02
	TextureBinding          TextureUsage = 0x04
	TextureRenderAttachment TextureUsage = 0x10
)

// CreateTexture2D allocates a 2D texture with explicit usage flags.
func (d *Device) CreateTexture2D(width, height int, format TextureFormat, usage TextureUsage) *Texture {
	v := d.v.Call("createTexture", map[string]any{
		"size":   []any{width, height},
		"format": string(format),
		"usage":  int(usage),
	})
	return d.newTexture(v, width, height, 1, 1, 1, format)
}

// WriteTexture uploads tightly packed RGBA8 pixels (width*height*4 bytes)
// into t.
func (q *Queue) WriteTexture(t *Texture, width, height int, data []byte) {
	// counted by the call it delegates to
	q.WriteTextureRows(t, width, 0, height, data)
}

// WriteTextureRows uploads a horizontal BAND of a texture; see the native
// implementation for why an atlas is uploaded a band at a time.
func (q *Queue) WriteTextureRows(t *Texture, width, y, height int, data []byte) {
	countUpload(len(data))
	if len(data) == 0 || height <= 0 {
		return
	}
	noteTextureUpload(len(data))
	q.v.Call("writeTexture",
		map[string]any{"texture": t.v, "origin": []any{0, y, 0}},
		uploadBytes(data),
		map[string]any{"bytesPerRow": width * max(1, t.bpt), "rowsPerImage": height},
		[]any{width, height})
}

// Sampler describes texture filtering and addressing.
type Sampler struct{ v js.Value }

func (s *Sampler) Release() {}

// CreateSampler returns a clamp-to-edge sampler, linear- or
// nearest-filtered.
func (d *Device) CreateSampler(linear bool) *Sampler {
	filter := "nearest"
	if linear {
		filter = "linear"
	}
	v := d.v.Call("createSampler", map[string]any{
		"addressModeU": "clamp-to-edge",
		"addressModeV": "clamp-to-edge",
		"magFilter":    filter,
		"minFilter":    filter,
	})
	return &Sampler{v}
}

// CreateSamplerRepeat is CreateSampler with wrapping (tiling) addressing —
// what world-space tiled UVs (and glTF's default wrap mode) want.
func (d *Device) CreateSamplerRepeat(linear bool) *Sampler {
	filter := "nearest"
	if linear {
		filter = "linear"
	}
	v := d.v.Call("createSampler", map[string]any{
		"addressModeU": "repeat",
		"addressModeV": "repeat",
		"addressModeW": "repeat",
		"magFilter":    filter,
		"minFilter":    filter,
	})
	return &Sampler{v}
}

// BindGroupLayout is a pipeline-derived layout ("auto" layout group).
type BindGroupLayout struct{ v js.Value }

func (l *BindGroupLayout) Release() {}

// BindGroupLayout returns the pipeline's automatically derived layout for a
// group index.
func (p *RenderPipeline) BindGroupLayout(index int) *BindGroupLayout {
	return &BindGroupLayout{p.v.Call("getBindGroupLayout", index)}
}

// BindGroupEntry binds one resource; set exactly one of Sampler,
// TextureView or Buffer.
type BindGroupEntry struct {
	Binding     int
	Sampler     *Sampler
	TextureView *TextureView
	Buffer      *Buffer
}

// BindGroup is a bound resource set.
type BindGroup struct{ v js.Value }

func (g *BindGroup) Release() { bindGroups.Add(-1) }

func (d *Device) CreateBindGroup(layout *BindGroupLayout, entries ...BindGroupEntry) *BindGroup {
	raw := make([]any, len(entries))
	for i, e := range entries {
		var resource any
		switch {
		case e.Sampler != nil:
			resource = e.Sampler.v
		case e.TextureView != nil:
			resource = e.TextureView.v
		case e.Buffer != nil:
			resource = map[string]any{"buffer": e.Buffer.v}
		}
		raw[i] = map[string]any{"binding": e.Binding, "resource": resource}
	}
	v := d.v.Call("createBindGroup", map[string]any{"layout": layout.v, "entries": raw})
	bindGroups.Add(1)
	return &BindGroup{v}
}

// Tick is a no-op on web: the browser retires GPU work between frames.
func (d *Device) Tick() {}

// Idle is always true on web, which doesn't say.
func (d *Device) Idle() bool { return true }

// WaitIdle is a no-op on web (no synchronous device wait exists).
func (d *Device) WaitIdle() {}
