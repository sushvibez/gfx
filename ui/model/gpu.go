package model

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"strings"
	"unsafe"

	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
)

// camera looks at a model without perspective, so that what is parallel stays
// so and lengths can be compared.
type camera struct {
	center     Point   // in the middle of the view, from the model's origin
	yaw, pitch float64 // where the viewer is
	scale      float64 // logical pixels to a unit
	yUp        bool
}

// axes are the directions to the right, up and to the viewer.
func (c *camera) axes() (right, up, back Point) {
	sy, cy := math.Sincos(c.yaw)
	sp, cp := math.Sincos(c.pitch)
	right, back = Point{-sy, cy, 0}, Point{cp * cy, cp * sy, sp}
	if c.yUp { // x, y, z are its z, x, y
		right, back = Point{right.Y, right.Z, right.X}, Point{back.Y, back.Z, back.X}
	}
	return right, back.cross(right), back
}

// toScreen takes a place to a view of w x h logical pixels.
func (c *camera) toScreen(p Point, w, h float32) (x, y float32) {
	r, u, _ := c.axes()
	d := p.sub(c.center)
	return w/2 + float32(d.dot(r)*c.scale), h/2 - float32(d.dot(u)*c.scale)
}

// ray is what lies under a place of the view, seen from outside b.
func (c *camera) ray(x, y, w, h float32, b box) ray {
	r, u, back := c.axes()
	at := c.center.add(r.mul(float64(x-w/2) / c.scale)).add(u.mul(-float64(y-h/2) / c.scale))
	// From in front of the model.
	out := b.center().sub(at).dot(back) + b.radius()*1.01
	return ray{at.add(back.mul(out)), back.mul(-1)}
}

const viewShader = `
struct View {
  right: vec4f, up: vec4f, back: vec4f, // each with its share of the centre
  body: vec4f, ink: vec4f, mark: vec4f,
  size: vec2f, nearer: f32, wire: f32,
  half: f32, facing: f32, pixel: f32, scale: f32,
  cut: vec4f, // what is above this plane is not drawn
}
@group(0) @binding(0) var<uniform> view: View;

fn place(p: vec3f) -> vec4f {
  return vec4f(dot(view.right.xyz, p) + view.right.w, dot(view.up.xyz, p) + view.up.w, dot(view.back.xyz, p) + view.back.w, 1.0);
}
`

const surfaceShader = `
@group(0) @binding(1) var<storage, read> verts: array<u32>;
@group(0) @binding(2) var<storage, read> tris: array<u32>;

struct Out {
  @builtin(position) pos: vec4f,
  // Not from beside the triangle, where a pixel is covered in part.
  @location(0) @interpolate(perspective, centroid) normal: vec3f,
  @location(1) at: vec3f,
  @location(2) color: vec4f,
  @location(3) corner: vec3f,
  @location(4) @interpolate(flat) facets: f32,
}

@vertex fn vs(@builtin(vertex_index) i: u32) -> Out {
  let k = tris[i] * 5u;
  let p = vec3f(bitcast<f32>(verts[k]), bitcast<f32>(verts[k + 1u]), bitcast<f32>(verts[k + 2u]));
  let n = verts[k + 3u];
  var o: Out;
  o.pos = place(p);
  o.pos.z -= view.nearer;
  o.at = p;
  o.normal = vec3f(f32(n & 1023u), f32((n >> 10u) & 1023u), f32((n >> 20u) & 1023u)) / 511.0 - 1.0;
  o.facets = f32(n >> 30u);
  o.color = unpack4x8unorm(verts[k + 4u]);
  let c = i % 3u;
  o.corner = vec3f(f32(c == 0u), f32(c == 1u), f32(c == 2u));
  return o;
}

fn shade(o: Out) -> vec3f {
  let across = cross(dpdx(o.at), dpdy(o.at));
  let toward = normalize(vec3f(view.back.xyz)) * view.facing;
  var n = normalize(o.normal);
  if (o.facets > 0.0) { n = normalize(across); }
  if (dot(n, toward) < 0.0) { n = -n; }
  let right = normalize(view.right.xyz);
  let up = normalize(view.up.xyz);
  let light = 0.42 + 0.46 * max(dot(n, normalize(toward + up * 0.55 - right * 0.4)), 0.0) + 0.14 * (dot(n, up) * 0.5 + 0.5);
  var base = view.body.rgb;
  if (o.color.a > 0.0) { base = o.color.rgb; }
  if (view.mark.a > 0.0) { base = mix(base, view.mark.rgb, view.mark.a); }
  var c = base * light;
  if (view.wire > 0.0) {
    let w = fwidth(o.corner);
    let e = o.corner / max(w, vec3f(1e-9));
    let line = 1.0 - clamp(min(e.x, min(e.y, e.z)) - 0.1, 0.0, 1.0);
    // Where triangles are smaller than pixels only a tint is left.
    let dense = clamp(1.4 - max(w.x, max(w.y, w.z)) * 2.0, 0.15, 1.0);
    c = mix(c, view.ink.rgb, line * dense * view.wire);
  }
  if (view.wire < 0.0) { // a cut: hatched, 8 pixels apart; the normal is across the lines
    let s = dot(o.at, normalize(o.normal)) * view.scale / 8.0;
    let w = max(fwidth(s), 1e-6);
    let line = clamp(1.0 - (0.5 - abs(fract(s) - 0.5)) / w, 0.0, 1.0) * clamp(2.0 - 3.0 * w, 0.0, 1.0);
    c = mix(c, view.ink.rgb, line * -view.wire);
  }
  return c;
}

fn gone(o: Out) -> bool { return dot(view.cut.xyz, o.at) + view.cut.w > 0.0; }

// Something is seen behind it.
fn glassy(o: Out) -> bool { return o.color.a > 0.0 && o.color.a < 0.998; }

// With a view.half what is seen through is left to fsGlass.
@fragment fn fs(o: Out) -> @location(0) vec4f {
  let c = shade(o);
  if (gone(o) || (view.half > 0.0 && glassy(o))) { discard; }
  return vec4f(c, 1.0);
}

// Over all that is there: view.half says how much of it.
@fragment fn fsFaint(o: Out) -> @location(0) vec4f {
  let c = shade(o);
  if (gone(o)) { discard; }
  var much = view.half;
  if (glassy(o) && view.mark.a == 0.0) { much *= o.color.a; }
  return vec4f(c, 1.0) * much;
}
`

// What is seen through goes over the finished picture, where nothing stands in
// front of it: with a view.half below 0 the sides that face away, else the others.
const glassShader = `
@fragment fn fsGlass(o: Out, @builtin(front_facing) front: bool) -> @location(0) vec4f {
  let c = shade(o);
  let cell = vec2i(o.pos.xy);
  var seen = 0.0;
  for (var i = 0; i < own; i++) {
    if (o.pos.z - 1e-6 <= tap(cell, i)) { seen += 1.0 / f32(own); }
  }
  if (gone(o) || !glassy(o) || front == (view.half < 0.0) || seen == 0.0) { discard; }
  return vec4f(c, 1.0) * max(o.color.a, 0.7 * view.mark.a) * seen;
}
`

const lineShader = `
struct LineOut {
  @builtin(position) pos: vec4f,
  @location(0) q: vec2f,
  @location(1) @interpolate(flat) n: f32,
  @location(2) @interpolate(flat) ink: f32,
  @location(3) @interpolate(flat) a: vec3f, // the ends: pixels, and the depth
  @location(4) @interpolate(flat) b: vec3f,
  @location(5) @interpolate(flat) over: vec2f, // how far the ends are above the cut
}

@vertex fn lineVs(@builtin(vertex_index) i: u32, @location(0) a: vec3f, @location(1) bRoom: vec4f) -> LineOut {
  let c = vec2f(f32((0x1Au >> i) & 1u), f32((0x34u >> i) & 1u));
  let p = place(a);
  let q = place(bRoom.xyz);
  let d = (q.xy - p.xy) * view.size * 0.5;
  let n = length(d);
  var u = vec2f(1.0, 0.0);
  if (n > 1e-6) { u = d / n; }
  let w = view.half + 1.0;
  var o: LineOut;
  o.q = vec2f(mix(-w, n + w, c.x), mix(-w, w, c.y));
  let at = p.xy * view.size * 0.5 + u * o.q.x + vec2f(-u.y, u.x) * o.q.y;
  o.n = n;
  o.a = vec3f((p.xy * vec2f(0.5, -0.5) + 0.5) * view.size, p.z);
  o.b = vec3f((q.xy * vec2f(0.5, -0.5) + 0.5) * view.size, q.z);
  // Where edges are closer together than a few pixels they would cover the
  // surface, so they fade.
  o.ink = view.ink.a;
  if (view.scale > 0.0) { o.ink *= smoothstep(4.0, 16.0, bRoom.w * view.scale); }
  o.pos = vec4f(at / (view.size * 0.5), 0.5, 1.0);
  o.over = vec2f(dot(view.cut.xyz, a), dot(view.cut.xyz, bRoom.xyz)) + view.cut.w;
  if (o.ink < 0.01 || min(o.over.x, o.over.y) > 0.0) { o.pos = vec4f(2.0, 2.0, 0.5, 1.0); }
  return o;
}

// The depths are read in cells of four: a, b beside it, c across, and d. What
// lies on one flat surface tells how that goes on.
struct Cell {
  first: vec2i,
  depths: vec4f,
  slope: vec2f,
  surface: f32, // where the line's middle is
  off: f32,     // what that may be wrong by
  whole: bool,  // no border goes through it
}

fn shows(at: vec2f, z: f32) -> f32 {
  var cells: array<Cell, 4>;
  let size = vec2i(view.size);
  for (var j = 0; j < 4; j++) {
    var c: Cell;
    c.first = vec2i(floor(at - 0.5)) + cellFirst + cellStep * vec2i(j & 1, j >> 1);
    if (all(c.first >= vec2i(0)) && all(c.first + cellStep <= size)) {
      let d = vec4f(tap(c.first, 0), tap(c.first, 1), tap(c.first, 2), tap(c.first, 3));
      c.depths = d;
      c.slope = (d.y - d.x) * alongB / dot(alongB, alongB) + (d.z - d.x) * alongC / dot(alongC, alongC);
      c.surface = dot(d, vec4f(0.25)) + dot(c.slope, at - vec2f(c.first) - cellMiddle);
      let bent = abs(d.x + d.w - d.y - d.z);
      c.whole = bent < 0.25 * view.pixel;
      // A corner of a triangle may be 1/256 of a pixel off, and a round
      // surface falls away from its tangent.
      c.off = view.nearer + length(c.slope) / 128.0 + 4.0 * bent;
    } else {
      c.first = vec2i(-9);
    }
    cells[j] = c;
  }
  // The edge shows if some of the surface around its middle does not lie in
  // front of it there. On its own faces' border that is half and more, so less
  // than a third is the rim of something in front, and fades.
  var seen = 0.0;
  var near = 0.0;
  for (var j = 0; j < 4; j++) {
    if (cells[j].first.x < 0) { continue; }
    for (var i = 0; i < 4; i++) {
      let away = vec2f(cells[j].first) + cellMiddle + (f32(i & 1) - 0.5) * alongB + (f32(i >> 1) - 0.5) * alongC - at;
      if (dot(away, away) > reach * reach) { continue; }
      near += 1.0;
      let d = cells[j].depths[i];
      var surface = d + view.nearer;
      if (cells[j].whole) {
        surface = cells[j].surface + cells[j].off;
      } else { // it may belong to a surface beside
        for (var k = 0; k < 4; k++) {
          if (cells[k].whole && abs(cells[k].surface + dot(cells[k].slope, away) - d) <= cells[k].off) {
            surface = cells[k].surface + cells[k].off;
            break;
          }
        }
      }
      if (surface >= z) { seen += 1.0; }
    }
  }
  if (near == 0.0) { return 1.0; } // outside the picture
  return min(3.0 * seen / near, 1.0);
}

// An edge is seen or hidden as a whole across its width: what counts is the
// surface at its middle, for beside it a steep one is far nearer or farther.
@fragment fn lineFs(o: LineOut) -> @location(0) vec4f {
  let x = clamp(o.q.x, 0.0, o.n);
  var cover = clamp(0.5 + view.half - length(o.q - vec2f(x, 0.0)), 0.0, 1.0) * o.ink;
  let t = x / max(o.n, 1e-6);
  if (cover <= 0.0 || mix(o.over.x, o.over.y, t) > 0.0) { discard; }
  let at = mix(o.a, o.b, t);
  cover *= shows(at.xy, at.z);
  if (cover <= 0.0) { discard; }
  return vec4f(view.ink.rgb * cover, cover);
}
`

// The lines' shader reads the depths of a picture with four samples to a pixel,
// whose places WebGPU lays down, or of one with one: then a cell is four pixels.
const (
	fourSamples = `
@group(0) @binding(1) var depths: texture_depth_multisampled_2d;
const cellFirst = vec2i(0);
const cellStep = vec2i(1);
const alongB = vec2f(0.5, 0.25);
const alongC = vec2f(-0.25, 0.5);
const cellMiddle = vec2f(0.5);
const reach = 0.75;
const own = 4; // of a cell's depths are the pixel's
fn tap(cell: vec2i, i: i32) -> f32 { return textureLoad(depths, cell, i); }
`
	oneSample = `
@group(0) @binding(1) var depths: texture_depth_2d;
const cellFirst = vec2i(-1);
const cellStep = vec2i(2);
const alongB = vec2f(1.0, 0.0);
const alongC = vec2f(0.0, 1.0);
const cellMiddle = vec2f(1.0);
const reach = 1.2;
const own = 1;
fn tap(cell: vec2i, i: i32) -> f32 { return textureLoad(depths, cell + vec2i(i & 1, i >> 1), 0); }
`
)

const (
	texFormat = gpu.FormatRGBA8Unorm
	viewSize  = 144
	bufLines  = 1 << 20 // of one buffer
)

// smoothPixels is how large a picture may be to have four samples to a pixel,
// which take 32 bytes for each while it is drawn, 160 MB at the most, and time.
// One larger than that, as on a whole 4K screen, has one sample.
var smoothPixels = 5 << 20

type gpuBatch struct {
	verts, tris *gpu.Buffer
	bind        *gpu.BindGroup
}

func (b *gpuBatch) release() {
	if b.bind != nil {
		b.bind.Release()
		b.verts.Release()
		b.tris.Release()
	}
	*b = gpuBatch{}
}

// marks are what is drawn over the model: the faces and edges that are
// selected or under the pointer.
type marks struct {
	mesh   gpuBatch
	n      int
	lines  *gpu.Buffer
	nLines int
	parts  []int // whole ones
}

// painter draws a scene into a texture.
type painter struct {
	dev  *gpu.Device
	q    *gpu.Queue
	r2   *render.Renderer2D
	tri  *gpu.RenderPipeline
	line *gpu.RenderPipeline
	thin *gpu.RenderPipeline // for what is seen through something, made when it is needed
	pane *gpu.RenderPipeline // for what something is seen through, likewise and for so many samples
	grid groundPaint
	// What the pane has painted.
	coats []coat

	batches []gpuBatch
	lines   []*gpu.Buffer
	sending *scene // of which they are a part so far
	sel     marks
	hover   marks
	caps    marks // what closes the parts at a cut
	capRuns []capRun

	// The view for the model, its edges, and what is selected and hovered:
	// faces and edges.
	views [numViews]*gpu.Buffer
	binds [numViews]*gpu.BindGroup // of the lines' pipeline, while there is a depth

	w, h  int
	tex   *gpu.Texture
	texV  *gpu.TextureView
	img   *render.Image
	draws int // pictures drawn, for tests

	// What a picture is made in, given back by rest.
	samples int // to a pixel: 4 or 1
	many    *gpu.Texture
	manyV   *gpu.TextureView
	depth   *gpu.Texture
	depV    *gpu.TextureView
}

const (
	viewBody = iota
	viewEdges
	viewSel
	viewSelEdges
	viewHover
	viewHoverEdges
	viewPale
	viewBare
	viewXray
	viewBehind // the far sides of what is seen through
	viewCap
	viewCapEdges
	viewCapSel
	numViews
)

func newPainter(dev *gpu.Device, r2 *render.Renderer2D) (*painter, error) {
	r := &painter{dev: dev, q: r2.Queue(), r2: r2}
	if err := r.sample(4); err != nil {
		return nil, err
	}
	for i := range r.views {
		r.views[i] = dev.CreateBuffer(gpu.BufferUniform|gpu.BufferCopyDst, viewSize)
	}
	return r, nil
}

// sample makes the pipelines for so many samples to a pixel.
func (r *painter) sample(n int) error {
	if r.samples == n {
		return nil
	}
	r.rest()
	m, err := r.dev.CreateShaderModuleWGSL("model", viewShader+surfaceShader)
	if err != nil {
		return fmt.Errorf("model: shader: %w", err)
	}
	defer m.Release()
	depths := oneSample
	if n > 1 {
		depths = fourSamples
	}
	lm, err := r.dev.CreateShaderModuleWGSL("model edges", viewShader+depths+lineShader)
	if err != nil {
		return fmt.Errorf("model: shader: %w", err)
	}
	defer lm.Release()
	tri, err := r.dev.CreateRenderPipeline(&gpu.RenderPipelineDesc{Shader: m, VertexEntry: "vs", FragmentEntry: "fs", Format: texFormat, DepthTest: true, Samples: n})
	if err != nil {
		return fmt.Errorf("model: pipeline: %w", err)
	}
	one := gpu.BlendComponent{Op: gpu.BlendAdd, Src: gpu.BlendOne, Dst: gpu.BlendOneMinusSrcAlpha}
	line, err := r.dev.CreateRenderPipeline(&gpu.RenderPipelineDesc{Shader: lm, VertexEntry: "lineVs", FragmentEntry: "lineFs", Format: texFormat,
		Blend: &gpu.BlendDesc{Color: one, Alpha: one},
		VertexLayouts: []gpu.VertexLayout{{Stride: 4 * lineWords, StepMode: gpu.StepInstance, Attrs: []gpu.VertexAttr{
			{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0}, {Format: gpu.VertexFloat32x4, Offset: 12, Location: 1}}}}})
	if err != nil {
		tri.Release()
		return fmt.Errorf("model: pipeline: %w", err)
	}
	if err := r.grid.pipeline(r.dev, depths); err != nil {
		tri.Release()
		line.Release()
		return err
	}
	if r.tri != nil {
		r.tri.Release()
		r.line.Release()
	}
	r.tri, r.line, r.samples = tri, line, n
	if r.pane != nil {
		r.pane.Release()
		r.pane = nil
	}
	// Each pipeline wants bind groups of its own.
	again := func(b *gpuBatch, view int) {
		if b.bind != nil {
			b.bind.Release()
			b.bind = r.bindTo(b, view)
		}
	}
	for i := range r.batches {
		again(&r.batches[i], viewBody)
	}
	again(&r.sel.mesh, viewSel)
	again(&r.hover.mesh, viewHover)
	again(&r.caps.mesh, viewCap)
	return nil
}

// faint is the pipeline that draws over the finished picture, without depths.
func (r *painter) faint() *gpu.RenderPipeline {
	if r.thin != nil {
		return r.thin
	}
	m, err := r.dev.CreateShaderModuleWGSL("model", viewShader+surfaceShader)
	if err != nil {
		return nil
	}
	defer m.Release()
	one := gpu.BlendComponent{Op: gpu.BlendAdd, Src: gpu.BlendOne, Dst: gpu.BlendOneMinusSrcAlpha}
	if r.thin, err = r.dev.CreateRenderPipeline(&gpu.RenderPipelineDesc{Shader: m, VertexEntry: "vs", FragmentEntry: "fsFaint", Format: texFormat,
		Blend: &gpu.BlendDesc{Color: one, Alpha: one}}); err != nil {
		r.thin = nil
	}
	return r.thin
}

// glass is the pipeline for what is seen through. It reads the depths.
func (r *painter) glass() *gpu.RenderPipeline {
	if r.pane != nil {
		return r.pane
	}
	depths := oneSample
	if r.samples > 1 {
		depths = fourSamples
	}
	m, err := r.dev.CreateShaderModuleWGSL("model glass", viewShader+surfaceShader+strings.Replace(depths, "@binding(1)", "@binding(3)", 1)+glassShader)
	if err != nil {
		return nil
	}
	defer m.Release()
	one := gpu.BlendComponent{Op: gpu.BlendAdd, Src: gpu.BlendOne, Dst: gpu.BlendOneMinusSrcAlpha}
	if r.pane, err = r.dev.CreateRenderPipeline(&gpu.RenderPipelineDesc{Shader: m, VertexEntry: "vs", FragmentEntry: "fsGlass", Format: texFormat,
		Blend: &gpu.BlendDesc{Color: one, Alpha: one}}); err != nil {
		r.pane = nil
	}
	return r.pane
}

// targets makes what a picture is drawn in, if it is not there.
func (r *painter) targets() {
	if r.depth != nil {
		return
	}
	if r.samples > 1 {
		r.many = r.dev.CreateMSAATexture(r.w, r.h, texFormat, r.samples)
		r.manyV = r.many.CreateView()
		r.depth = r.dev.CreateMSAADepthTexture(r.w, r.h, r.samples)
	} else {
		r.depth = r.dev.CreateTexture2D(r.w, r.h, gpu.FormatDepth32Float, gpu.TextureRenderAttachment|gpu.TextureBinding)
	}
	r.depV = r.depth.CreateView()
	l := r.line.BindGroupLayout(0)
	defer l.Release()
	for i := range r.binds {
		r.binds[i] = r.dev.CreateBindGroup(l, gpu.BindGroupEntry{Binding: 0, Buffer: r.views[i]}, gpu.BindGroupEntry{Binding: 1, TextureView: r.depV})
	}
	r.grid.bindTo(r.dev, r.views[viewBody], r.depV)
}

// rest gives back what only drawing needs. The picture stays.
func (r *painter) rest() {
	if r.depth != nil {
		for i := range r.binds {
			r.binds[i].Release()
			r.binds[i] = nil
		}
		r.grid.unbind()
		r.depV.Release()
		r.depth.Release()
	}
	if r.many != nil {
		r.manyV.Release()
		r.many.Release()
	}
	r.many, r.manyV, r.depth, r.depV = nil, nil, nil, nil
}

func (r *painter) upload(usage gpu.BufferUsage, p unsafe.Pointer, words int) *gpu.Buffer {
	data := unsafe.Slice((*byte)(p), 4*words)
	b := r.dev.CreateBuffer(usage|gpu.BufferCopyDst, len(data))
	const piece = 8 << 20
	for at := 0; at < len(data); at += piece {
		r.q.WriteBuffer(b, at, data[at:min(at+piece, len(data))])
	}
	return b
}

func (r *painter) batch(b batch, view int) (out gpuBatch, err error) {
	if 4*max(len(b.verts), len(b.tris)) > gpu.MaxStorageBindingSize {
		return out, ErrMany
	}
	out.verts = r.upload(gpu.BufferStorage, unsafe.Pointer(&b.verts[0]), len(b.verts))
	out.tris = r.upload(gpu.BufferStorage, unsafe.Pointer(&b.tris[0]), len(b.tris))
	out.bind = r.bindTo(&out, view)
	return out, nil
}

func (r *painter) bindTo(b *gpuBatch, view int) *gpu.BindGroup {
	return r.bindFor(r.tri, b, r.views[view])
}

func (r *painter) bindFor(pl *gpu.RenderPipeline, b *gpuBatch, view *gpu.Buffer) *gpu.BindGroup {
	l := pl.BindGroupLayout(0)
	defer l.Release()
	return r.dev.CreateBindGroup(l, gpu.BindGroupEntry{Binding: 0, Buffer: view}, gpu.BindGroupEntry{Binding: 1, Buffer: b.verts}, gpu.BindGroupEntry{Binding: 2, Buffer: b.tris})
}

// send uploads a portion of a scene's forms, for all of a large one would hold
// the window up. With the last it reports true and the scene forgets them. Until
// then nothing can be drawn.
func (r *painter) send(s *scene) (done bool, err error) {
	if r.sending != s {
		r.dropScene()
		r.sending = s
	}
	const portion = 16 << 20 // bytes
	sent := 0
	full := func(words int) bool {
		sent += 4 * words
		return sent > portion && sent > 4*words
	}
	for _, b := range s.batches[len(r.batches):] {
		if full(len(b.verts) + len(b.tris)) {
			return false, nil
		}
		g, err := r.batch(b, viewBody)
		if err != nil {
			return false, err
		}
		r.batches = append(r.batches, g)
	}
	for at := len(r.lines) * bufLines * lineWords; at < len(s.lines); {
		n := min(len(s.lines)-at, bufLines*lineWords)
		if full(n) {
			return false, nil
		}
		r.lines = append(r.lines, r.upload(gpu.BufferVertex, unsafe.Pointer(&s.lines[at]), n))
		at += n
	}
	r.sending = nil
	s.batches, s.lines, s.sent = nil, nil, true
	return true, nil
}

func (m *marks) release() {
	m.mesh.release()
	if m.lines != nil {
		m.lines.Release()
	}
	*m = marks{}
}

func (r *painter) dropScene() {
	for i := range r.batches {
		r.batches[i].release()
	}
	for _, b := range r.lines {
		b.Release()
	}
	r.batches, r.lines, r.sending = nil, nil, nil
	r.sel.release()
	r.hover.release()
	r.caps.release()
	r.capRuns = nil
	r.dropCoats()
}

// mark sets what is drawn over the model.
func (r *painter) mark(m *marks, s *scene, view int, refs []ref) {
	m.release()
	var b batch
	var lines []float32
	for _, x := range refs {
		p := &s.m.Parts[x.part]
		if x.edge >= 0 {
			pts := p.Edges[x.edge].Points
			for k := 1; k < len(pts); k++ {
				lines = appendLine(lines, pts[k-1], pts[k], 0)
			}
			continue
		}
		if x.face < 0 { // drawn from the model's own buffers
			m.parts = append(m.parts, int(x.part))
			continue
		}
		l := p.Triangles[p.Faces[x.face].From:p.Faces[x.face].To]
		// A face takes its own points only, however large the part is.
		own := map[uint32]uint32{}
		q := Part{Color: p.Color}
		if q.Color.A > 0 { // what is marked is not seen through
			q.Color.A = 1
		}
		for _, t := range l {
			for _, k := range t {
				i, ok := own[k]
				if !ok {
					i = uint32(len(b.verts)/vertexWords + len(q.Points))
					own[k] = i
					q.Points = append(q.Points, p.Points[k])
					if p.Normals != nil {
						q.Normals = append(q.Normals, p.Normals[k])
					}
					if p.Colors != nil {
						q.Colors = append(q.Colors, p.Colors[k])
					}
				}
				b.tris = append(b.tris, i)
			}
		}
		b.verts = appendVerts(b.verts, &q)
	}
	if len(b.tris) > 0 {
		if g, err := r.batch(b, view); err == nil {
			m.mesh, m.n = g, len(b.tris)
		}
	}
	if len(lines) > 0 {
		m.lines, m.nLines = r.upload(gpu.BufferVertex, unsafe.Pointer(&lines[0]), len(lines)), len(lines)/lineWords
	}
}

// resize reports whether the picture is a new one.
func (r *painter) resize(w, h int) (bool, error) {
	w, h = min(max(w, 1), 8192), min(max(h, 1), 8192)
	if w == r.w && h == r.h {
		return false, nil
	}
	if r.tex != nil {
		r.dropTexture()
		r.dev.WaitIdle() // the old ones go before the new ones come
	}
	samples := 4
	if w*h > smoothPixels {
		samples = 1
	}
	if err := r.sample(samples); err != nil {
		return false, err
	}
	r.w, r.h = w, h
	r.tex = r.dev.CreateTexture2D(w, h, texFormat, gpu.TextureRenderAttachment|gpu.TextureBinding|gpu.TextureCopySrc)
	r.texV = r.tex.CreateView()
	r.img = r.r2.ImageFromView(r.texV, w, h)
	return true, nil
}

func (r *painter) dropTexture() {
	r.rest()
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
	for i := range r.views {
		r.views[i].Release()
	}
	r.tri.Release()
	r.line.Release()
	if r.thin != nil {
		r.thin.Release()
	}
	if r.pane != nil {
		r.pane.Release()
	}
	r.grid.release()
	*r = painter{}
}

// drawXray draws the surfaces faintly, each over the other.
func (r *painter) drawXray(pass *gpu.RenderPass, s *scene, shows []bool) (done func()) {
	pl := r.faint()
	if pl == nil {
		return func() {}
	}
	var binds []*gpu.BindGroup
	pass.SetPipeline(pl)
	at, from, n := -1, 0, 0
	flush := func() {
		if n > 0 {
			pass.Draw(3*n, 1, 3*from, 0)
		}
		n = 0
	}
	for i := range s.parts {
		count, p := len(s.m.Parts[i].Triangles), &s.parts[i]
		if !shows[i] || count == 0 {
			continue
		}
		if p.batch != at || p.first != from+n {
			flush()
			from = p.first
		}
		if p.batch != at {
			at = p.batch
			g := r.bindFor(pl, &r.batches[at], r.views[viewXray])
			binds = append(binds, g)
			pass.SetBindGroup(0, g)
		}
		n += count
	}
	flush()
	return func() {
		for _, g := range binds {
			g.Release()
		}
	}
}

// drawGlass draws what is seen through, the farthest part first, and of each the
// far sides before the near ones.
func (r *painter) drawGlass(pass *gpu.RenderPass, s *scene, c camera, shows, pale []bool) (done func()) {
	pl := r.glass()
	if pl == nil {
		return func() {}
	}
	type key struct{ batch, view int }
	binds := map[key]*gpu.BindGroup{}
	pass.SetPipeline(pl)
	l := pl.BindGroupLayout(0)
	defer l.Release()
	draw := func(part, view int) {
		p := &s.parts[part]
		k := key{p.batch, view}
		if binds[k] == nil {
			b := &r.batches[p.batch]
			binds[k] = r.dev.CreateBindGroup(l, gpu.BindGroupEntry{Binding: 0, Buffer: r.views[view]}, gpu.BindGroupEntry{Binding: 1, Buffer: b.verts},
				gpu.BindGroupEntry{Binding: 2, Buffer: b.tris}, gpu.BindGroupEntry{Binding: 3, TextureView: r.depV})
		}
		pass.SetBindGroup(0, binds[k])
		pass.Draw(3*len(s.m.Parts[part].Triangles), 1, 3*p.first, 0)
	}
	_, _, back := c.axes()
	order := slices.Clone(s.glass)
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Compare(s.parts[a].box.center().dot(back), s.parts[b].box.center().dot(back))
	})
	for _, i := range order {
		if !shows[i] || len(s.m.Parts[i].Triangles) == 0 {
			continue
		}
		if pale != nil && pale[i] {
			draw(i, viewPale)
			continue
		}
		draw(i, viewBehind)
		draw(i, viewBody)
		if slices.Contains(r.sel.parts, i) {
			draw(i, viewSel)
		}
		if slices.Contains(r.hover.parts, i) {
			draw(i, viewHover)
		}
	}
	return func() {
		for _, g := range binds {
			g.Release()
		}
	}
}

// look is how a scene is drawn.
type look struct {
	ground, body, ink, accent ui.RGBA
	bare                      ui.RGBA // of lines without a surface
	edges, wire, xray         bool
	cut                       [4]float32     // see cut.plane
	grid                      *render.Grid3D // nil for none
}

func (r *painter) put(b *gpu.Buffer, v ...float32) {
	out := make([]byte, 0, viewSize)
	for _, x := range v {
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(x))
	}
	r.q.WriteBuffer(b, 0, out[:viewSize])
}

// draw draws the parts that show; pale may be nil. k is physical pixels to a
// logical one.
func (r *painter) draw(enc *gpu.CommandEncoder, s *scene, c camera, k float64, shows, pale []bool, l look) {
	r.draws++
	r.targets()
	right, up, back := c.axes()
	x, y := 2*c.scale*k/float64(r.w), 2*c.scale*k/float64(r.h)
	// The depth is measured from the model's middle, so that it is as fine as
	// it can be wherever the view is.
	deep := s.box.radius()*2.02 + 10/(c.scale*k)
	row := func(d Point, k, plus float64) []float32 {
		return []float32{float32(d.X * k), float32(d.Y * k), float32(d.Z * k), float32(plus)}
	}
	head := append(append(row(right, x, -c.center.dot(right)*x), row(up, y, -c.center.dot(up)*y)...), row(back, -1/deep, 0.5+s.box.center().dot(back)/deep)...)
	color := func(c ui.RGBA) []float32 { return []float32{c.R, c.G, c.B, c.A} }
	pixel := 1 / (c.scale * k * deep) // in depth
	setTo := func(b *gpu.Buffer, ink, mark ui.RGBA, nearer, wire, half, scale float64) {
		v := append(append(append(append([]float32{}, head...), color(l.body)...), color(ink)...), color(mark)...)
		v = append(v, float32(r.w), float32(r.h), float32(nearer), float32(wire), float32(half*k), -1, float32(pixel), float32(scale))
		r.put(b, append(v, l.cut[:]...)...)
	}
	set := func(view int, ink, mark ui.RGBA, nearer, wire, half, scale float64) {
		setTo(r.views[view], ink, mark, nearer, wire, half, scale)
	}
	none := ui.RGBA{}
	wire := 0.0
	if l.wire {
		wire = 0.75
	}
	mark := func(a float32) ui.RGBA { return ui.RGBA{R: l.accent.R, G: l.accent.G, B: l.accent.B, A: a} }
	// What is marked lies on the same triangles, so a few of the smallest
	// steps in depth put it in front, and nothing thin is passed through.
	const step = 2e-6
	// An edge may lie this far behind its surface, for its places are rounded
	// and a file's edges are not quite on its faces: a pixel, or 0.05 mm in a
	// metre, for behind a plate it has to be hidden however far away that is.
	off := max(min(pixel, 2.5e-5), 3*step)
	set(viewBody, l.ink, none, 0, wire, 1, 0)
	set(viewBehind, l.ink, none, 0, wire, -1, 0)
	line := l.ink
	if l.xray { // little is left of the surfaces: it has to be seen on the ground
		line = l.bare
	}
	set(viewEdges, line, none, off, 0, 0.55, c.scale)
	set(viewBare, l.bare, none, off, 0, 0.7, c.scale)
	set(viewSel, l.ink, mark(0.62), step, wire, 1, 0)
	set(viewSelEdges, mark(1), none, off, 0, 1.6, 0)
	set(viewHover, l.ink, mark(0.28), 2*step, wire, 1, 0)
	set(viewHoverEdges, mark(1), none, off, 0, 1.2, 0)
	set(viewPale, l.ink, ui.RGBA{R: l.body.R, G: l.body.G, B: l.body.B, A: 0.72}, 0, wire, 1, 0)
	set(viewXray, l.ink, none, 0, wire, 0.11/k, 0)
	if r.caps.n > 0 { // they lie in the plane itself
		plane := l.cut
		l.cut = [4]float32{}
		set(viewCap, l.ink, none, 0, -0.55, 0, c.scale)
		set(viewCapSel, l.ink, mark(0.62), step, -0.55, 0, c.scale)
		set(viewCapEdges, l.ink, none, off, 0, 0.7, 0)
		l.cut = plane
	}

	rims, thin := false, false
	for i := range r.coats {
		c := &r.coats[i]
		full, some := c.p.Color, c.p.Color
		full.A, some.A = 1, throughRim
		setTo(c.views[0], l.ink, full, step/2, wire, 0, 0)
		setTo(c.views[1], full, none, off, 0, float64(c.p.Rim)/2, 0)
		setTo(c.views[2], l.ink, full, 0, 0, throughFill/k, 0)
		setTo(c.views[3], some, none, 2, 0, float64(c.p.Rim)/2, 0)
		rims, thin = rims || c.nLines > 0, thin || c.p.Through && c.p.Fill
	}

	target := gpu.PassColor{View: r.texV, Clear: gpu.Color{R: float64(l.ground.R), G: float64(l.ground.G), B: float64(l.ground.B), A: 1}}
	if r.samples > 1 {
		target.View, target.Resolve = r.manyV, r.texV
	}
	pass := enc.BeginRenderPassTargets([]gpu.PassColor{target}, &gpu.PassDepth{View: r.depV, Store: true})
	pass.SetPipeline(r.tri)
	at, faint := -1, false
	var paler map[int]*gpu.BindGroup // by batch
	defer func() {
		for _, g := range paler {
			g.Release()
		}
	}()
	// Parts beside each other are drawn at once.
	from, n := 0, 0
	flush := func() {
		if n > 0 {
			pass.Draw(3*n, 1, 3*from, 0)
		}
		n = 0
	}
	for i := range s.parts {
		p := &s.parts[i]
		count := len(s.m.Parts[i].Triangles)
		if !shows[i] || count == 0 || l.xray {
			continue
		}
		dim := pale != nil && pale[i]
		if p.batch != at || p.first != from+n || dim != faint {
			flush()
			if p.batch != at || dim != faint {
				at, faint = p.batch, dim
				g := r.batches[at].bind
				if dim {
					if paler[at] == nil {
						if paler == nil {
							paler = map[int]*gpu.BindGroup{}
						}
						paler[at] = r.bindTo(&r.batches[at], viewPale)
					}
					g = paler[at]
				}
				pass.SetBindGroup(0, g)
			}
			from = p.first
		}
		n += count
	}
	flush()
	if r.caps.n > 0 {
		pass.SetBindGroup(0, r.caps.mesh.bind)
		pass.Draw(r.caps.n, 1, 0, 0)
		var g *gpu.BindGroup
		for _, x := range r.capRuns {
			if x.n > 0 && slices.Contains(r.sel.parts, x.part) {
				if g == nil {
					g = r.bindTo(&r.caps.mesh, viewCapSel)
					defer g.Release()
				}
				pass.SetBindGroup(0, g)
				pass.Draw(x.n, 1, x.from, 0)
			}
		}
	}
	defer r.drawFills(pass, s, shows, r.tri, 0, false)()
	for i, m := range []*marks{&r.sel, &r.hover} {
		for _, j := range m.parts {
			p := &s.parts[j]
			if n := len(s.m.Parts[j].Triangles); n > 0 && shows[j] {
				g := r.bindTo(&r.batches[p.batch], viewSel+2*i)
				pass.SetBindGroup(0, g)
				pass.Draw(3*n, 1, 3*p.first, 0)
				defer g.Release()
			}
		}
		if m.n > 0 {
			pass.SetBindGroup(0, m.mesh.bind)
			pass.Draw(m.n, 1, 0, 0)
		}
	}
	pass.End()
	glass := len(s.glass) > 0 && !l.xray
	if !l.edges && l.grid == nil && r.sel.nLines+r.hover.nLines+r.caps.nLines == 0 && !rims && !thin && !glass && !l.xray {
		return
	}
	// The ground and the edges are smooth by themselves, and look at the depths.
	pass = enc.BeginRenderPassLoad(r.texV)
	defer pass.End()
	if l.xray {
		defer r.drawXray(pass, s, shows)()
	}
	if thin {
		if pl := r.faint(); pl != nil {
			defer r.drawFills(pass, s, shows, pl, 2, true)()
		}
	}
	if l.grid != nil {
		r.q.WriteBuffer(r.grid.buf, 0, l.grid.Bytes())
		pass.SetPipeline(r.grid.pl)
		pass.SetBindGroup(0, r.grid.bind)
		pass.Draw(6, 1, 0, 0)
	}
	if glass {
		defer r.drawGlass(pass, s, c, shows, pale)()
	}
	pass.SetPipeline(r.line)
	if l.edges {
		at = -1
		some := func(from, n int) {
			for n > 0 {
				b := from / bufLines
				if b != at {
					at = b
					pass.SetVertexBuffer(0, r.lines[b])
				}
				k := min(n, (b+1)*bufLines-from)
				pass.Draw(6, k, 0, from-b*bufLines)
				from, n = from+k, n-k
			}
		}
		// Lines without a surface behind them are seen on the ground.
		for _, bare := range []bool{false, true} {
			view := viewEdges
			if bare {
				view = viewBare
			}
			pass.SetBindGroup(0, r.binds[view])
			from, n = 0, 0
			for i := range s.parts {
				if p := &s.parts[i]; shows[i] && p.lines > 0 && bare == (len(s.m.Parts[i].Triangles) == 0) {
					if p.line != from+n {
						some(from, n)
						from, n = p.line, 0
					}
					n += p.lines
				}
			}
			some(from, n)
		}
	}
	if r.caps.nLines > 0 {
		pass.SetBindGroup(0, r.binds[viewCapEdges])
		pass.SetVertexBuffer(0, r.caps.lines)
		pass.Draw(6, r.caps.nLines, 0, 0)
	}
	if rims {
		defer r.drawRims(pass)()
		pass.SetPipeline(r.line)
	}
	for i, m := range []*marks{&r.sel, &r.hover} {
		if m.nLines > 0 {
			pass.SetBindGroup(0, r.binds[viewSelEdges+2*i])
			pass.SetVertexBuffer(0, m.lines)
			pass.Draw(6, m.nLines, 0, 0)
		}
	}
}
