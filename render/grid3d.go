package render

import (
	"math"
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// Grid3D is a ruled plane without an edge, for DrawGrid: fine lines whose
// spacing follows the zoom in steps of 1, 2 and 5, with every tenth stronger,
// and the plane's two axes. The lines are worked out for each pixel, so they
// are smooth and one pixel wide everywhere, and fade where they would come too
// close together: far away, and where the plane is seen at a flat angle.
type Grid3D struct {
	// Origin is where the axes cross; U and V, of length 1 and square to each
	// other, are their directions.
	Origin, U, V core.Vec3
	// Pixel is the size of a pixel where the camera looks. It chooses the
	// spacing, which is counted in Unit (1 for 0).
	Pixel, Unit float32
	// Center is where the grid is clearest, and Reach how far from there it
	// has faded away: in perspective take the eye and a little less than the
	// far plane's distance, in a parallel projection what the camera looks at.
	Center core.Vec3
	Reach  float32
	// Width is that of a line in pixels of the target, 1 for 0. Axes are a
	// little wider.
	Width float32
	// Line and Strong are the colours of the lines, AxisU and AxisV those of
	// the axes. What has an alpha of 0 is left out.
	Line, Strong, AxisU, AxisV RGBA
}

// maxGrids is how many of a frame are drawn; more are left out.
const maxGrids = 8

// gridMinPixels is the least distance between fine lines, in Pixels. The
// next step takes over from 1.3 times that, and is 2 to 2.5 times as wide.
const gridMinPixels = 14

// spacing is that of the fine and of the strong lines.
type spacing struct{ fine, strong float64 }

// gridSteps are the spacing at a size of a pixel, the one that takes over from
// it when the camera moves away, how far it has done so (0 to 1), and the
// power of ten that they are counted in.
func gridSteps(pixel, unit float64) (now, next spacing, share, decade float64) {
	least := gridMinPixels * pixel
	decade = unit * math.Pow(10, math.Floor(math.Log10(least/unit)))
	steps := [...]spacing{{1, 10}, {2, 10}, {5, 50}, {10, 100}, {20, 100}}
	i := 0
	for i < 3 && steps[i].fine*decade < least*(1-1e-9) {
		i++
	}
	scale := func(s spacing) spacing { return spacing{s.fine * decade, s.strong * decade} }
	now, next = scale(steps[i]), scale(steps[i+1])
	t := min(max((1.3-now.fine/least)/0.3, 0), 1)
	return now, next, t * t * (3 - 2*t), decade
}

// Step is the spacing of the fine lines that show, for a label.
func (g Grid3D) Step() float32 {
	if !(g.Pixel > 0) {
		return 0
	}
	now, next, share, _ := gridSteps(float64(g.Pixel), g.unit())
	if share > 0.5 {
		return float32(next.fine)
	}
	return float32(now.fine)
}

func (g Grid3D) unit() float64 {
	if g.Unit > 0 {
		return float64(g.Unit)
	}
	return 1
}

// gridRec is a grid as the shader reads it.
type gridRec struct {
	origin, u, v, center       core.Vec4 // origin: near the centre, on whole lines; center: w is Reach
	steps                      core.Vec4 // fine, strong, and those of the next step
	misc                       core.Vec4 // the next step's share, the lines' width, where the axes are
	quad                       core.Vec4 // the drawn part's middle, half its side, and a pixel's size where the camera looks
	line, strong, axisU, axisV RGBA
}

func (g *Grid3D) record() gridRec {
	now, next, share, decade := gridSteps(float64(g.Pixel), g.unit())
	// Coordinates count from a crossing of strong lines near the centre: from
	// far away a float32 would be too coarse for them.
	base := 1000 * decade
	along := func(axis core.Vec3) float64 {
		d := g.Center.Sub(g.Origin)
		c := float64(d.X)*float64(axis.X) + float64(d.Y)*float64(axis.Y) + float64(d.Z)*float64(axis.Z)
		return math.Round(c/base) * base
	}
	a, b := along(g.U), along(g.V)
	at := g.Origin.Add(g.U.Scale(float32(a))).Add(g.V.Scale(float32(b)))
	width := g.Width
	if width <= 0 {
		width = 1
	}
	middle := g.Center.Sub(at)
	v4 := func(p core.Vec3, w float32) core.Vec4 { return core.V4(p.X, p.Y, p.Z, w) }
	return gridRec{
		origin: v4(at, 0), u: v4(g.U, 0), v: v4(g.V, 0), center: v4(g.Center, g.Reach),
		steps: core.V4(float32(now.fine), float32(now.strong), float32(next.fine), float32(next.strong)),
		misc:  core.V4(float32(share), width, float32(-a), float32(-b)),
		quad:  core.V4(middle.Dot(g.U), middle.Dot(g.V), g.Reach, g.Pixel/width),
		line:  g.Line, strong: g.Strong, axisU: g.AxisU, axisV: g.AxisV,
	}
}

// Bytes are the grid as Grid3DShader reads it, for a renderer of its own.
func (g Grid3D) Bytes() []byte {
	r := g.record()
	return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(&r)), unsafe.Sizeof(r))...)
}

// Grid3DSize is the length of Grid3D.Bytes.
const Grid3DSize = int(unsafe.Sizeof(gridRec{}))

// Grid3DShader is WGSL without bindings: the struct Grid (Grid3D.Bytes, in a
// uniform or a storage buffer) and what draws one. The six corners of its two
// triangles are grid_corner, on the plane; grid_place is where a point of the
// plane is in the world, and grid_color what a pixel of it shows.
const Grid3DShader = `
struct Grid {
    origin : vec4f, u : vec4f, v : vec4f, center : vec4f,
    steps : vec4f, misc : vec4f, quad : vec4f,
    line : vec4f, strong : vec4f, axis_u : vec4f, axis_v : vec4f,
}

fn grid_corner(g : Grid, vi : u32) -> vec2f {
    let corner = vec2f(f32((vi == 1u) || (vi == 2u) || (vi == 4u)), f32((vi == 2u) || (vi == 4u) || (vi == 5u))) * 2.0 - 1.0;
    return g.quad.xy + corner * g.quad.z;
}

fn grid_place(g : Grid, p : vec2f) -> vec3f {
    return g.origin.xyz + g.u.xyz * p.x + g.v.xyz * p.y;
}

// The lines at whole steps, where a pixel is px wide: how much of the pixel
// they cover, less as they come closer together.
fn ruled(p : vec2f, step : f32, px : vec2f, width : f32) -> f32 {
    let off = abs(fract(p / step + 0.5) - 0.5) * step / px;
    let cover = clamp(vec2f(width * 0.5 + 0.5) - off, vec2f(0.0), vec2f(1.0));
    let c = cover * smoothstep(vec2f(4.0), vec2f(11.0), step / (px * width));
    return max(c.x, c.y);
}

// a over b, neither multiplied with its alpha.
fn over(a : vec4f, b : vec4f) -> vec4f {
    let alpha = a.a + b.a * (1.0 - a.a);
    return vec4f((a.rgb * a.a + b.rgb * b.a * (1.0 - a.a)) / max(alpha, 1e-5), alpha);
}

// The grid's colour at p, where dx and dy lead to the pixels beside it, away
// from the centre; not multiplied with its alpha.
fn grid_color(g : Grid, p : vec2f, dx : vec2f, dy : vec2f, away : vec3f) -> vec4f {
    let px = max(vec2f(length(vec2f(dx.x, dy.x)), length(vec2f(dx.y, dy.y))), vec2f(1e-12));
    let width = g.misc.y;
    let fine = mix(ruled(p, g.steps.x, px, width), ruled(p, g.steps.z, px, width), g.misc.x);
    let strong = mix(ruled(p, g.steps.y, px, width), ruled(p, g.steps.w, px, width), g.misc.x);
    var c = over(vec4f(g.strong.rgb, g.strong.a * strong), vec4f(g.line.rgb, g.line.a * fine));
    // The axis along u is where v is 0, and the other way round.
    let off = abs(p - g.misc.zw) / px;
    // A pixel's shorter side on the plane grows with the distance alone, not
    // with the angle: the axes fade by it.
    let across = abs(dx.x * dy.y - dx.y * dy.x) / max(length(vec4f(dx, dy)), 1e-12);
    let axis = clamp(vec2f(width * 0.6 + 0.5) - off, vec2f(0.0), vec2f(1.0)) * (1.0 - smoothstep(1.2, 16.0, across / g.quad.w));
    c = over(vec4f(g.axis_v.rgb, g.axis_v.a * axis.x), c);
    c = over(vec4f(g.axis_u.rgb, g.axis_u.a * axis.y), c);
    c.a *= 1.0 - smoothstep(0.3, 1.0, length(away) / g.center.w);
    return c;
}
`

const gridWGSL = frameWGSL + Grid3DShader + `
@group(0) @binding(0) var<storage, read> frame : Frame;
@group(0) @binding(1) var<storage, read> grids : array<Grid>;

struct GOut {
    @builtin(position) pos : vec4f,
    @location(0) p : vec2f,
    @location(1) from_center : vec3f,
    @location(2) @interpolate(flat) id : u32,
}

@vertex
fn vs(@builtin(vertex_index) vi : u32, @builtin(instance_index) ii : u32) -> GOut {
    let g = grids[ii];
    var o : GOut;
    o.p = grid_corner(g, vi);
    let world = grid_place(g, o.p);
    o.pos = frame.view_proj * vec4f(world, 1.0);
    // A little behind its place: a face that lies in the plane covers it.
    o.pos.z += 4e-6 * o.pos.w;
    o.from_center = world - g.center.xyz;
    o.id = ii;
    return o;
}

@fragment
fn fs(in : GOut) -> @location(0) vec4f {
    let dx = dpdx(in.p);
    let dy = dpdy(in.p);
    var c = grid_color(grids[in.id], in.p, dx, dy, in.from_center);
    if (c.a < 0.002) { discard; }
    if (u32(frame.misc.x) == 3u) {
        c = vec4f(pow(c.rgb, vec3f(2.2)), c.a); // the picture is linear here
    }
    return c;
}
`

// gridPass is what grids are drawn with, made when the first one is.
type gridPass struct {
	list   []gridRec // the frame's
	pl     *gpu.RenderPipeline
	buf    *gpu.Buffer
	bind   *gpu.BindGroup
	failed bool
}

// DrawGrid queues a grid. It is drawn after what is opaque and before what is
// see-through, hidden by what stands in front of it, and it hides nothing and
// can't be picked. A view with a Post draws it over the lit picture.
func (r *Renderer3D) DrawGrid(g Grid3D) {
	if len(r.grid.list) == maxGrids || !(g.Pixel > 0) || !(g.Reach > 0) {
		return
	}
	r.grid.list = append(r.grid.list, g.record())
}

// prepareGrids uploads the frame's grids, before its passes.
func (r *Renderer3D) prepareGrids() {
	g := &r.grid
	if len(g.list) == 0 || g.failed || g.pl == nil && !r.initGrids() {
		return
	}
	r.queue.WriteBuffer(g.buf, 0, unsafe.Slice((*byte)(unsafe.Pointer(&g.list[0])), len(g.list)*int(unsafe.Sizeof(gridRec{}))))
}

func (r *Renderer3D) initGrids() bool {
	g := &r.grid
	g.failed = true
	m, err := r.device.CreateShaderModuleWGSL("renderer3d-grid", gridWGSL)
	if err != nil {
		return false
	}
	defer m.Release()
	pl, err := r.device.CreateRenderPipeline(&gpu.RenderPipelineDesc{
		Shader: m, VertexEntry: "vs", FragmentEntry: "fs",
		Format: r.format, DepthTest: true, DepthNoWrite: true,
		Blend: &gpu.BlendDesc{
			Color: gpu.BlendComponent{Op: gpu.BlendAdd, Src: gpu.BlendSrcAlpha, Dst: gpu.BlendOneMinusSrcAlpha},
			Alpha: gpu.BlendComponent{Op: gpu.BlendAdd, Src: gpu.BlendZero, Dst: gpu.BlendOne},
		},
	})
	if err != nil {
		return false
	}
	g.failed, g.pl = false, pl
	g.buf = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, maxGrids*int(unsafe.Sizeof(gridRec{})))
	l := pl.BindGroupLayout(0)
	defer l.Release()
	g.bind = r.device.CreateBindGroup(l, gpu.BindGroupEntry{Binding: 0, Buffer: r.frame}, gpu.BindGroupEntry{Binding: 1, Buffer: g.buf})
	return true
}

func (r *Renderer3D) drawGrids(pass *gpu.RenderPass) {
	if len(r.grid.list) == 0 || r.grid.pl == nil {
		return
	}
	pass.SetPipeline(r.grid.pl)
	pass.SetBindGroup(0, r.grid.bind)
	pass.Draw(6, len(r.grid.list), 0, 0)
}

func (r *Renderer3D) releaseGrids() {
	rel(r.grid.bind)
	rel(r.grid.buf)
	rel(r.grid.pl)
	r.grid = gridPass{}
}
