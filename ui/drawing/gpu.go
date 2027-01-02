package drawing

import (
	"encoding/binary"
	"fmt"
	"math"
	"unsafe"

	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
)

// camera is what part of a drawing is seen.
type camera struct {
	center Point
	scale  float64 // logical pixels to a unit
}

// toScreen takes a place to a view of w x h logical pixels; toWorld is the
// way back.
func (c *camera) toScreen(p Point, w, h float32) (x, y float32) {
	return w/2 + float32((p.X-c.center.X)*c.scale), h/2 - float32((p.Y-c.center.Y)*c.scale)
}

func (c *camera) toWorld(x, y, w, h float32) Point {
	return Point{c.center.X + float64(x-w/2)/c.scale, c.center.Y - float64(y-h/2)/c.scale}
}

func (c *camera) seen(w, h float32) Box {
	dx, dy := float64(w)/2/c.scale, float64(h)/2/c.scale
	return Box{c.center.X - dx, c.center.Y - dy, c.center.X + dx, c.center.Y + dy}
}

// Every form is a quad, and the fragment shader works out how far it is from
// the line: arcs stay round at any size. q runs right and down in pixels.
const shader = `
struct View { scale: f32, half: f32, offset: vec2f, size: vec2f, dot: f32, pad: f32 }
@group(0) @binding(0) var<uniform> view: View;
@group(0) @binding(1) var<uniform> colors: array<vec4f, 1024>;
@group(0) @binding(2) var<uniform> dashes: array<vec4f, 512>;

struct Out {
  @builtin(position) pos: vec4f,
  @location(0) q: vec2f,
  @location(1) @interpolate(flat) a: vec4f,
  @location(2) @interpolate(flat) b: vec4f,
  @location(3) @interpolate(flat) color: vec4f,
}

@vertex fn vs(@builtin(vertex_index) i: u32, @location(0) a: vec4f, @location(1) b: vec4f) -> Out {
  let c = vec2f(f32((0x1Au >> i) & 1u), f32((0x34u >> i) & 1u));
  let kind = u32(b.w) & 3u;
  let k = view.scale;
  var o: Out;
  var p: vec2f;
  o.color = colors[min(u32(b.z), 1023u)];
  let start = a.xy * vec2f(k, -k) + view.offset;
  if (kind == 3u) {
    // Between two heights a.x and a.y, from a.z to a.w at the first one and
    // from b.x to b.y at the other. Its sides are a pixel farther out, and q is
    // how far a place is from each of them.
    let high = max((a.y - a.x) * k, 1e-6);
    let l = mix(a.z, b.x, c.y) * k;
    let r = mix(a.w, b.y, c.y) * k;
    let sl = length(vec2f((b.x - a.z) * k / high, 1.0));
    let sr = length(vec2f((b.y - a.w) * k / high, 1.0));
    let x = mix(l - min(sl, 16.0), r + min(sr, 16.0), c.x);
    o.q = vec2f((x - l) / sl, (r - x) / sr);
    p = vec2f(x + view.offset.x, view.offset.y - mix(a.x, a.y, c.y) * k);
    o.a = vec4f(0.0);
  } else if (kind == 2u) {
    let r = a.z * k;
    o.q = (c * 2.0 - 1.0) * (r + view.half + 1.0);
    p = start + o.q;
    o.a = vec4f(r, a.w, b.x, 0.0);
  } else {
    let w = select(view.half, view.dot, kind == 1u);
    let d = (a.zw - a.xy) * vec2f(k, -k);
    let n = length(d);
    var u = vec2f(1.0, 0.0);
    if (n > 1e-6) { u = d / n; }
    // From here on along the line and across it.
    o.q = vec2f(mix(-w - 1.0, n + w + 1.0, c.x), mix(-w - 1.0, w + 1.0, c.y));
    p = start + u * o.q.x + vec2f(-u.y, u.x) * o.q.y;
    o.a = vec4f(n, w, 0.0, 0.0);
  }
  o.b = vec4f(b.y, 0.0, 0.0, b.w);
  o.pos = vec4f(p.x / view.size.x * 2.0 - 1.0, 1.0 - p.y / view.size.y * 2.0, 0.0, 1.0);
  return o;
}

// dashed is how much of a place s along a line is on a dash.
fn dashed(which: u32, s: f32) -> f32 {
  if (which == 0u) { return 1.0; }
  var total = 0.0;
  for (var i = 0u; i < 8u; i++) { total += abs(dashes[which * 2u + (i >> 2u)][i & 3u]); }
  let k = view.scale;
  if (total * k < 5.0) { return 0.6; }
  let m = s - floor(s / total) * total;
  var at = 0.0;
  var on = 0.0;
  for (var i = 0u; i < 8u; i++) {
    let l = dashes[which * 2u + (i >> 2u)][i & 3u];
    if (l > 0.0) {
      // A dot is short, and is given at least a pixel and a half.
      let more = max(1.5 / k - l, 0.0) * 0.5;
      on = max(on, clamp(0.5 + min(m - at + more, at + l + more - m) * k, 0.0, 1.0));
    }
    at += abs(l);
  }
  return on;
}

@fragment fn fs(o: Out) -> @location(0) vec4f {
  let bits = u32(o.b.w);
  if ((bits & 3u) == 3u) {
    let on = clamp(min(0.5 + o.q.x, 1.0) + min(0.5 + o.q.y, 1.0) - 1.0, 0.0, 1.0);
    let alpha = o.color.a * on * select(1.0, 0.3, (bits >> 2u) == 1u);
    return vec4f(o.color.rgb * alpha, alpha);
  }
  var cover = 0.0;
  var s = o.b.x;
  if ((bits & 3u) == 2u) {
    let r = o.a.x;
    var turn = atan2(-o.q.y, o.q.x) - o.a.y;
    turn -= floor(turn / 6.283185307) * 6.283185307;
    var d = abs(length(o.q) - r);
    if (turn > o.a.z && o.a.z < 6.2831) {
      let a = vec2f(cos(o.a.y), -sin(o.a.y)) * r;
      let b = vec2f(cos(o.a.y + o.a.z), -sin(o.a.y + o.a.z)) * r;
      d = min(distance(o.q, a), distance(o.q, b));
      turn = select(o.a.z, 0.0, distance(o.q, a) < distance(o.q, b));
    }
    cover = clamp(0.5 + view.half - d, 0.0, 1.0);
    s += turn * r / view.scale;
  } else {
    let t = clamp(o.q.x, 0.0, o.a.x);
    cover = clamp(0.5 + o.a.y - length(o.q - vec2f(t, 0.0)), 0.0, 1.0);
    s += t / view.scale;
  }
  if (cover <= 0.0) { discard; }
  let alpha = o.color.a * cover * dashed(bits >> 2u, s);
  return vec4f(o.color.rgb * alpha, alpha);
}
`

const texFormat = gpu.FormatRGBA8Unorm

// painter draws a scene into a texture.
type painter struct {
	dev  *gpu.Device
	q    *gpu.Queue
	r2   *render.Renderer2D
	pipe *gpu.RenderPipeline

	bufs   []*gpu.Buffer // of the scene's prims
	extra  *gpu.Buffer   // over the scene
	extraN int

	view, viewOver, colors, dashes *gpu.Buffer
	bind, bindOver                 *gpu.BindGroup

	w, h  int
	tex   *gpu.Texture
	texV  *gpu.TextureView
	img   *render.Image
	draws int // pictures drawn, for tests
}

// bufPrims is how many forms go into one buffer: 32 MB.
const bufPrims = 1 << 20

func newPainter(dev *gpu.Device, r2 *render.Renderer2D) (*painter, error) {
	m, err := dev.CreateShaderModuleWGSL("drawing", shader)
	if err != nil {
		return nil, fmt.Errorf("drawing: shader: %w", err)
	}
	defer m.Release()
	r := &painter{dev: dev, q: r2.Queue(), r2: r2}
	one := gpu.BlendComponent{Op: gpu.BlendAdd, Src: gpu.BlendOne, Dst: gpu.BlendOneMinusSrcAlpha}
	r.pipe, err = dev.CreateRenderPipeline(&gpu.RenderPipelineDesc{Shader: m, VertexEntry: "vs", FragmentEntry: "fs", Format: texFormat,
		Blend: &gpu.BlendDesc{Color: one, Alpha: one},
		VertexLayouts: []gpu.VertexLayout{{Stride: primSize, StepMode: gpu.StepInstance, Attrs: []gpu.VertexAttr{
			{Format: gpu.VertexFloat32x4, Offset: 0, Location: 0}, {Format: gpu.VertexFloat32x4, Offset: 16, Location: 1}}}}})
	if err != nil {
		return nil, fmt.Errorf("drawing: pipeline: %w", err)
	}
	const uniform = gpu.BufferUniform | gpu.BufferCopyDst
	r.view, r.viewOver = dev.CreateBuffer(uniform, 32), dev.CreateBuffer(uniform, 32)
	r.colors, r.dashes = dev.CreateBuffer(uniform, maxStyles*16), dev.CreateBuffer(uniform, 2*maxDashes*16)
	l := r.pipe.BindGroupLayout(0)
	defer l.Release()
	group := func(view *gpu.Buffer) *gpu.BindGroup {
		return dev.CreateBindGroup(l, gpu.BindGroupEntry{Binding: 0, Buffer: view}, gpu.BindGroupEntry{Binding: 1, Buffer: r.colors}, gpu.BindGroupEntry{Binding: 2, Buffer: r.dashes})
	}
	r.bind, r.bindOver = group(r.view), group(r.viewOver)
	return r, nil
}

func (r *painter) upload(l []prim) *gpu.Buffer {
	data := unsafe.Slice((*byte)(unsafe.Pointer(&l[0])), len(l)*primSize)
	b := r.dev.CreateBuffer(gpu.BufferVertex|gpu.BufferCopyDst, len(data))
	const piece = 8 << 20
	for at := 0; at < len(data); at += piece {
		r.q.WriteBuffer(b, at, data[at:min(at+piece, len(data))])
	}
	return b
}

func floats(v ...float32) []byte {
	out := make([]byte, 0, 4*len(v))
	for _, x := range v {
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(x))
	}
	return out
}

// setScene uploads a scene's forms and forgets them there.
func (r *painter) setScene(s *scene) {
	r.dropScene()
	for l := s.prims; len(l) > 0; {
		n := min(len(l), bufPrims)
		r.bufs = append(r.bufs, r.upload(l[:n]))
		l = l[n:]
	}
	s.prims = nil
	v := make([]float32, 2*maxDashes*4)
	for i, p := range s.dashes {
		for j, x := range p {
			if x == 0 {
				x = 1e-9 // a dot
			}
			v[8*i+j] = float32(x)
		}
	}
	r.q.WriteBuffer(r.dashes, 0, floats(v...))
}

func (r *painter) dropScene() {
	for _, b := range r.bufs {
		b.Release()
	}
	r.bufs = nil
	r.setExtra(nil)
}

// setExtra is what is drawn over the scene.
func (r *painter) setExtra(l []prim) {
	if r.extra != nil {
		r.extra.Release()
		r.extra = nil
	}
	if r.extraN = len(l); len(l) > 0 {
		r.extra = r.upload(l)
	}
}

func (r *painter) setColors(c []ui.RGBA) {
	v := make([]float32, 0, 4*len(c))
	for _, c := range c {
		v = append(v, c.R, c.G, c.B, c.A)
	}
	r.q.WriteBuffer(r.colors, 0, floats(v...))
}

// resize reports whether the picture is a new one.
func (r *painter) resize(w, h int) bool {
	w, h = min(max(w, 1), 8192), min(max(h, 1), 8192)
	if w == r.w && h == r.h {
		return false
	}
	r.dropTexture()
	r.w, r.h = w, h
	r.tex = r.dev.CreateTexture2D(w, h, texFormat, gpu.TextureRenderAttachment|gpu.TextureBinding|gpu.TextureCopySrc)
	r.texV = r.tex.CreateView()
	r.img = r.r2.ImageFromView(r.texV, w, h)
	return true
}

func (r *painter) dropTexture() {
	if r.img != nil {
		r.img.Release()
		r.texV.Release()
		r.tex.Release()
	}
	r.img, r.texV, r.tex, r.w, r.h = nil, nil, nil, 0, 0
}

func (r *painter) release() {
	r.dropScene()
	r.dropTexture()
	r.bind.Release()
	r.bindOver.Release()
	for _, b := range []*gpu.Buffer{r.view, r.viewOver, r.colors, r.dashes} {
		b.Release()
	}
	r.pipe.Release()
	*r = painter{}
}

// draw draws the layers that show. k is physical pixels to a logical one.
func (r *painter) draw(enc *gpu.CommandEncoder, s *scene, c camera, k float64, shows []bool, ground ui.RGBA) {
	r.draws++
	scale := c.scale * k
	put := func(b *gpu.Buffer, half, dot float64) {
		r.q.WriteBuffer(b, 0, floats(float32(scale), float32(half*k), float32(float64(r.w)/2-(c.center.X-s.origin.X)*scale),
			float32(float64(r.h)/2+(c.center.Y-s.origin.Y)*scale), float32(r.w), float32(r.h), float32(dot*k), 0))
	}
	put(r.view, 0.6, 2)
	put(r.viewOver, 1.3, 3.5)
	seen := c.seen(float32(float64(r.w)/k), float32(float64(r.h)/k))
	pass := enc.BeginRenderPass(r.texV, gpu.Color{R: float64(ground.R), G: float64(ground.G), B: float64(ground.B), A: 1})
	pass.SetPipeline(r.pipe)
	pass.SetBindGroup(0, r.bind)
	set := -1
	draw := func(from, to int) {
		for from < to {
			b := from / bufPrims
			end := min(to, (b+1)*bufPrims)
			if b != set {
				set = b
				pass.SetVertexBuffer(0, r.bufs[b])
			}
			pass.Draw(6, end-from, 0, from-b*bufPrims)
			from = end
		}
	}
	from, to := 0, 0
	reach := 3 / c.scale
	see := func(c *chunk) {
		if c.box.apart(seen) > reach {
			return
		}
		if c.pf != to {
			draw(from, to)
			from = c.pf
		}
		to = c.pt
	}
	for i := range s.fills {
		if f := &s.fills[i]; shows[f.layer] {
			see(&f.chunk)
		}
	}
	for i := range s.layers {
		if !shows[i] {
			continue
		}
		for j := range s.layers[i].chunks {
			see(&s.layers[i].chunks[j])
		}
	}
	draw(from, to)
	if r.extra != nil {
		pass.SetBindGroup(0, r.bindOver)
		pass.SetVertexBuffer(0, r.extra)
		pass.Draw(6, r.extraN, 0, 0)
	}
	pass.End()
}
