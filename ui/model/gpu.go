package model

import (
	"encoding/binary"
	"fmt"
	"math"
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

const shader = `
struct View {
  right: vec4f, up: vec4f, back: vec4f, // each with its share of the centre
  body: vec4f, ink: vec4f, mark: vec4f,
  size: vec2f, nearer: f32, wire: f32,
  half: f32, facing: f32, p0: f32, p1: f32,
}
@group(0) @binding(0) var<uniform> view: View;
@group(0) @binding(1) var<storage, read> verts: array<u32>;
@group(0) @binding(2) var<storage, read> tris: array<u32>;

fn place(p: vec3f) -> vec4f {
  return vec4f(dot(view.right.xyz, p) + view.right.w, dot(view.up.xyz, p) + view.up.w, dot(view.back.xyz, p) + view.back.w, 1.0);
}

struct Out {
  @builtin(position) pos: vec4f,
  @location(0) normal: vec3f,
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

@fragment fn fs(o: Out) -> @location(0) vec4f {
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
  return vec4f(c, 1.0);
}

struct LineOut { @builtin(position) pos: vec4f, @location(0) q: vec2f, @location(1) @interpolate(flat) n: f32 }

@vertex fn lineVs(@builtin(vertex_index) i: u32, @location(0) a: vec3f, @location(1) b: vec3f) -> LineOut {
  let c = vec2f(f32((0x1Au >> i) & 1u), f32((0x34u >> i) & 1u));
  let p = place(a);
  let q = place(b);
  let d = (q.xy - p.xy) * view.size * 0.5;
  let n = length(d);
  var u = vec2f(1.0, 0.0);
  if (n > 1e-6) { u = d / n; }
  let w = view.half + 1.0;
  var o: LineOut;
  o.q = vec2f(mix(-w, n + w, c.x), mix(-w, w, c.y));
  let at = p.xy * view.size * 0.5 + u * o.q.x + vec2f(-u.y, u.x) * o.q.y;
  o.n = n;
  o.pos = vec4f(at / (view.size * 0.5), mix(p.z, q.z, c.x) - view.nearer, 1.0);
  return o;
}

@fragment fn lineFs(o: LineOut) -> @location(0) vec4f {
  let d = length(o.q - vec2f(clamp(o.q.x, 0.0, o.n), 0.0));
  let cover = clamp(0.5 + view.half - d, 0.0, 1.0) * view.ink.a;
  if (cover <= 0.0) { discard; }
  return vec4f(view.ink.rgb * cover, cover);
}
`

const (
	texFormat = gpu.FormatRGBA8Unorm
	viewSize  = 128
	bufLines  = 1 << 20 // of one buffer
)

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

	batches []gpuBatch
	lines   []*gpu.Buffer
	sending *scene // of which they are a part so far
	sel     marks
	hover   marks

	// The view for the model, its edges, and what is selected and hovered:
	// faces and edges.
	views [6]*gpu.Buffer
	binds [6]*gpu.BindGroup // of the lines' pipeline

	w, h  int
	tex   *gpu.Texture
	texV  *gpu.TextureView
	depth *gpu.Texture
	depV  *gpu.TextureView
	img   *render.Image
	draws int // pictures drawn, for tests
}

const (
	viewBody = iota
	viewEdges
	viewSel
	viewSelEdges
	viewHover
	viewHoverEdges
)

func newPainter(dev *gpu.Device, r2 *render.Renderer2D) (*painter, error) {
	m, err := dev.CreateShaderModuleWGSL("model", shader)
	if err != nil {
		return nil, fmt.Errorf("model: shader: %w", err)
	}
	defer m.Release()
	r := &painter{dev: dev, q: r2.Queue(), r2: r2}
	r.tri, err = dev.CreateRenderPipeline(&gpu.RenderPipelineDesc{Shader: m, VertexEntry: "vs", FragmentEntry: "fs", Format: texFormat, DepthTest: true})
	if err != nil {
		return nil, fmt.Errorf("model: pipeline: %w", err)
	}
	one := gpu.BlendComponent{Op: gpu.BlendAdd, Src: gpu.BlendOne, Dst: gpu.BlendOneMinusSrcAlpha}
	r.line, err = dev.CreateRenderPipeline(&gpu.RenderPipelineDesc{Shader: m, VertexEntry: "lineVs", FragmentEntry: "lineFs", Format: texFormat, DepthTest: true, DepthNoWrite: true,
		Blend: &gpu.BlendDesc{Color: one, Alpha: one},
		VertexLayouts: []gpu.VertexLayout{{Stride: 4 * lineWords, StepMode: gpu.StepInstance, Attrs: []gpu.VertexAttr{
			{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0}, {Format: gpu.VertexFloat32x3, Offset: 12, Location: 1}}}}})
	if err != nil {
		r.tri.Release()
		return nil, fmt.Errorf("model: pipeline: %w", err)
	}
	l := r.line.BindGroupLayout(0)
	defer l.Release()
	for i := range r.views {
		r.views[i] = dev.CreateBuffer(gpu.BufferUniform|gpu.BufferCopyDst, viewSize)
		r.binds[i] = dev.CreateBindGroup(l, gpu.BindGroupEntry{Binding: 0, Buffer: r.views[i]})
	}
	return r, nil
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
	l := r.tri.BindGroupLayout(0)
	defer l.Release()
	return r.dev.CreateBindGroup(l, gpu.BindGroupEntry{Binding: 0, Buffer: r.views[view]}, gpu.BindGroupEntry{Binding: 1, Buffer: b.verts}, gpu.BindGroupEntry{Binding: 2, Buffer: b.tris})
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
				lines = appendLine(lines, pts[k-1], pts[k])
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
func (r *painter) resize(w, h int) bool {
	w, h = min(max(w, 1), 8192), min(max(h, 1), 8192)
	if w == r.w && h == r.h {
		return false
	}
	if r.tex != nil {
		r.dropTexture()
		r.dev.WaitIdle() // the old ones go before the new ones come
	}
	r.w, r.h = w, h
	r.tex = r.dev.CreateTexture2D(w, h, texFormat, gpu.TextureRenderAttachment|gpu.TextureBinding|gpu.TextureCopySrc)
	r.texV = r.tex.CreateView()
	r.depth = r.dev.CreateDepthTexture(w, h)
	r.depV = r.depth.CreateView()
	r.img = r.r2.ImageFromView(r.texV, w, h)
	return true
}

func (r *painter) dropTexture() {
	if r.img != nil {
		r.img.Release()
		r.texV.Release()
		r.tex.Release()
		r.depV.Release()
		r.depth.Release()
	}
	r.img, r.texV, r.tex, r.depV, r.depth, r.w, r.h = nil, nil, nil, nil, nil, 0, 0
}

func (r *painter) release() {
	r.dropScene()
	r.dropTexture()
	for i := range r.views {
		r.binds[i].Release()
		r.views[i].Release()
	}
	r.tri.Release()
	r.line.Release()
	*r = painter{}
}

// look is how a scene is drawn.
type look struct {
	ground, body, ink, accent ui.RGBA
	edges, wire               bool
}

func (r *painter) put(b *gpu.Buffer, v ...float32) {
	out := make([]byte, 0, viewSize)
	for _, x := range v {
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(x))
	}
	r.q.WriteBuffer(b, 0, out[:viewSize])
}

// draw draws the parts that show. k is physical pixels to a logical one.
func (r *painter) draw(enc *gpu.CommandEncoder, s *scene, c camera, k float64, shows []bool, l look) {
	r.draws++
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
	set := func(view int, ink, mark ui.RGBA, nearer, wire, half float64) {
		v := append(append(append(append([]float32{}, head...), color(l.body)...), color(ink)...), color(mark)...)
		r.put(r.views[view], append(v, float32(r.w), float32(r.h), float32(nearer), float32(wire), float32(half*k), -1, 0, 0)...)
	}
	none := ui.RGBA{}
	wire := 0.0
	if l.wire {
		wire = 0.75
	}
	mark := func(a float32) ui.RGBA { return ui.RGBA{R: l.accent.R, G: l.accent.G, B: l.accent.B, A: a} }
	set(viewBody, l.ink, none, 0, wire, 0)
	set(viewEdges, l.ink, none, 1.5*pixel, 0, 0.55)
	set(viewSel, l.ink, mark(0.62), 0.5*pixel, wire, 0)
	set(viewSelEdges, mark(1), none, 3*pixel, 0, 1.6)
	set(viewHover, l.ink, mark(0.28), 0.6*pixel, wire, 0)
	set(viewHoverEdges, mark(1), none, 3*pixel, 0, 1.2)

	pass := enc.BeginRenderPassDepth(r.texV, r.depV, gpu.Color{R: float64(l.ground.R), G: float64(l.ground.G), B: float64(l.ground.B), A: 1})
	defer pass.End()
	pass.SetPipeline(r.tri)
	at := -1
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
		if !shows[i] || count == 0 {
			continue
		}
		if p.batch != at || p.first != from+n {
			flush()
			if p.batch != at {
				at = p.batch
				pass.SetBindGroup(0, r.batches[at].bind)
			}
			from = p.first
		}
		n += count
	}
	flush()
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
	pass.SetPipeline(r.line)
	if l.edges {
		pass.SetBindGroup(0, r.binds[viewEdges])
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
		from, n = 0, 0
		for i := range s.parts {
			if p := &s.parts[i]; shows[i] && p.lines > 0 {
				if p.line != from+n {
					some(from, n)
					from, n = p.line, 0
				}
				n += p.lines
			}
		}
		some(from, n)
	}
	for i, m := range []*marks{&r.sel, &r.hover} {
		if m.nLines > 0 {
			pass.SetBindGroup(0, r.binds[viewSelEdges+2*i])
			pass.SetVertexBuffer(0, m.lines)
			pass.Draw(6, m.nLines, 0, 0)
		}
	}
}
