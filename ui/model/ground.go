package model

import (
	"fmt"
	"math"
	"strconv"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/theme"
)

// The ground is a grid under the model, at its lowest point, with lines at
// whole steps of the file's own coordinates.

// gridSwitch is the name under which the user's choice is kept.
const gridSwitch = "model.grid"

const groundShader = `
@group(0) @binding(2) var<uniform> ground: Grid;

struct GroundOut {
  @builtin(position) pos: vec4f,
  @location(0) p: vec2f,
  @location(1) away: vec3f,
  @location(2) z: f32,
}

@vertex fn groundVs(@builtin(vertex_index) i: u32) -> GroundOut {
  var o: GroundOut;
  o.p = grid_corner(ground, i);
  let world = grid_place(ground, o.p);
  let at = place(world);
  // The ground goes on in front of and behind the depths that are the model's.
  o.pos = vec4f(at.xy, 0.5, 1.0);
  o.z = at.z;
  o.away = world - ground.center.xyz;
  return o;
}

@fragment fn groundFs(o: GroundOut) -> @location(0) vec4f {
  let dx = dpdx(o.p);
  let dy = dpdy(o.p);
  // A surface that lies on the ground covers it, whatever its places are
  // rounded by and wherever in the pixel its depth was taken.
  let slack = fwidth(o.z) * 0.75 + view.pixel * 0.5 + 1e-5;
  var c = grid_color(ground, o.p, dx, dy, o.away);
  var free = 0.0;
  for (var i = 0; i < own; i++) {
    let d = tap(vec2i(o.pos.xy), i);
    if (d >= 1.0 || d > o.z + slack) { free += 1.0; }
  }
  c.a *= free / f32(own);
  if (c.a < 0.002) { discard; }
  return vec4f(c.rgb * c.a, c.a);
}
`

// groundPaint draws it.
type groundPaint struct {
	pl   *gpu.RenderPipeline
	buf  *gpu.Buffer
	bind *gpu.BindGroup // while there is a depth
}

// pipeline makes the one that reads such depths.
func (g *groundPaint) pipeline(dev *gpu.Device, depths string) error {
	m, err := dev.CreateShaderModuleWGSL("model ground", viewShader+depths+render.Grid3DShader+groundShader)
	if err != nil {
		return fmt.Errorf("model: shader: %w", err)
	}
	defer m.Release()
	one := gpu.BlendComponent{Op: gpu.BlendAdd, Src: gpu.BlendOne, Dst: gpu.BlendOneMinusSrcAlpha}
	pl, err := dev.CreateRenderPipeline(&gpu.RenderPipelineDesc{Shader: m, VertexEntry: "groundVs", FragmentEntry: "groundFs", Format: texFormat,
		Blend: &gpu.BlendDesc{Color: one, Alpha: one}})
	if err != nil {
		return fmt.Errorf("model: pipeline: %w", err)
	}
	if g.pl != nil {
		g.pl.Release()
	}
	g.pl = pl
	if g.buf == nil {
		g.buf = dev.CreateBuffer(gpu.BufferUniform|gpu.BufferCopyDst, render.Grid3DSize)
	}
	return nil
}

func (g *groundPaint) bindTo(dev *gpu.Device, view *gpu.Buffer, depths *gpu.TextureView) {
	l := g.pl.BindGroupLayout(0)
	defer l.Release()
	g.bind = dev.CreateBindGroup(l, gpu.BindGroupEntry{Binding: 0, Buffer: view}, gpu.BindGroupEntry{Binding: 1, TextureView: depths}, gpu.BindGroupEntry{Binding: 2, Buffer: g.buf})
}

func (g *groundPaint) unbind() {
	if g.bind != nil {
		g.bind.Release()
		g.bind = nil
	}
}

func (g *groundPaint) release() {
	g.unbind()
	if g.pl != nil {
		g.pl.Release()
		g.buf.Release()
	}
	*g = groundPaint{}
}

// ground is the grid for a view of w x h logical pixels with k physical ones to
// each, nil where there is nothing to stand on it.
func (v *view) ground(k float64) *render.Grid3D {
	b := v.room()
	if b.empty() || !v.s.Switch(gridSwitch, true) || !(v.cam.scale > 0) {
		return nil
	}
	c := v.cam
	pixel := 1 / c.scale
	// The lines count from the file's own origin, which may be far away: from
	// a crossing of strong lines near the middle of the view they are precise.
	coarse := 1000 * math.Pow(10, math.Ceil(math.Log10(pixel)))
	o := v.scene.m.Origin
	near := func(center, origin float64) float64 { return center - math.Remainder(center+origin, coarse) }
	at, u, w := Point{near(c.center.X, o.X), near(c.center.Y, o.Y), b.lo.Z}, core.V3(1, 0, 0), core.V3(0, 1, 0)
	if c.yUp {
		at, u, w = Point{near(c.center.X, o.X), b.lo.Y, near(c.center.Z, o.Z)}, core.V3(0, 0, 1), core.V3(1, 0, 0)
	}
	v3 := func(p Point) core.Vec3 { return core.V3(float32(p.X), float32(p.Y), float32(p.Z)) }
	fine, strong := theme.GridLines(v.colors.Panel, v.colors.Text)
	return &render.Grid3D{Origin: v3(at), U: u, V: w, Pixel: float32(pixel), Center: v3(c.center),
		Reach: float32(20 * (float64(v.w+v.h)*pixel + c.center.sub(b.center()).len() + b.radius())), Width: float32(k), Line: fine, Strong: strong}
}

func (v *view) toggleGrid() {
	v.s.SetSwitch(gridSwitch, !v.s.Switch(gridSwitch, true))
	v.touch()
}

// groundText names the distance between the fine lines, "" where there are none
// or the file's unit is not known.
func (v *view) groundText() string {
	if v.scene == nil || v.unitName() == "" {
		return ""
	}
	g := v.ground(1)
	if g == nil {
		return ""
	}
	step := float64(g.Step())
	// It is 1, 2 or 5 times a power of ten; the rest is a float32's rounding.
	digits := max(0, -int(math.Floor(math.Log10(step*1.0001))))
	return "Grid " + strconv.FormatFloat(step, 'f', digits, 64) + " " + v.unitName()
}

func (v *view) drawGroundText(r *render.Renderer2D, f *render.Font, rect ui.Rect) {
	if s := v.groundText(); s != "" && v.w >= 200 && v.h >= 160 {
		tw, th := r.MeasureTextSize(f, s, 11)
		back := v.colors.Panel
		back.A = 0.75
		r.FillRoundRect(rect.X+rect.W-tw-17, rect.Y+rect.H-th-10, tw+10, th+4, 3, back)
		r.DrawTextSize(f, rect.X+rect.W-tw-12, rect.Y+rect.H-th-8, s, v.colors.Muted, 11)
	}
}
