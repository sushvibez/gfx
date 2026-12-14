package render

import (
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// The sky sheen's visibility (FrameSettings.SkySheenTrace), as a pass of
// its own: at half the resolution each way, each pixel finds its surface
// and normal from the depth buffer, mirrors the view ray about the normal,
// and marches the depth buffer from the surface toward the glow (between
// the mirrored ray and the sun, where the sheen comes from), on a few rays
// spread across the lobe. A ray that passes behind something on screen
// (a deck overhead, a row of crowns toward the sun) by no more than a
// thickness (1 m and 15 % of the distance marched) is blocked; the share
// of rays that get through is written for the material shader, which
// multiplies the sheen by it the next frame (the bounce pass's pattern:
// a frame late, which a still or slowly moving camera does not show).
//
// The sky map and the sun's shadow cannot answer this: the one is a
// height field that does not see under a deck, the other says where the
// sun is hidden, not the sky round it, and both only at a point. A step of
// the march is also tested against the sun's shadow map the same way (in
// what that map holds by less than the thickness, or the gap to the next
// step when that is longer), which sees what stands off screen or behind
// what the camera sees, so long as it is in the map's area.

// sheenUniforms mirrors the WGSL SheenU block.
type sheenUniforms struct {
	VP      core.Mat4 // world to clip space
	InvVP   core.Mat4 // clip space to world
	Cam     core.Vec4 // xyz eye
	SunDir  core.Vec4 // xyz toward the sun
	P       core.Vec4 // x reach in metres, y the noise's frame, z the bias toward the sun, w the sun map's depth per metre (0: no map)
	LightVP core.Mat4 // world to the sun's shadow map
}

// SHEEN_STEPS and SHEEN_RAYS bound the march (every WGSL loop has a fixed
// bound: an unbounded one can hang an integrated GPU).
const postSheenWGSL = `
const SHEEN_STEPS = 12;
const SHEEN_RAYS = 9;
struct SheenU { vp : mat4x4f, inv_vp : mat4x4f, cam : vec4f, sun_dir : vec4f, p : vec4f, light_vp : mat4x4f }
@group(0) @binding(0) var depth : texture_depth_2d;
@group(0) @binding(1) var<uniform> S : SheenU;
@group(0) @binding(2) var sun_map : texture_depth_2d;
// Whether q is inside something as the sun's shadow map sees it: behind
// the surface nearest the sun there by less than thick metres.
fn sheen_in_sun_map(q : vec3f, thick : f32) -> bool {
    if (S.p.w <= 0.0) { return false; }
    let sc = S.light_vp * vec4f(q, 1.0);
    let uv = vec2f(sc.x * 0.5 + 0.5, -sc.y * 0.5 + 0.5);
    if (any(uv < vec2f(0.0)) || any(uv > vec2f(1.0)) || sc.z >= 1.0 || sc.z <= 0.0) { return false; }
    let dims = vec2i(textureDimensions(sun_map));
    let z = textureLoad(sun_map, clamp(vec2i(uv * vec2f(dims)), vec2i(0), dims - 1), 0);
    let behind = (sc.z - z) / S.p.w;
    return behind > 0.25 && behind < thick;
}
fn sheen_world(t : vec2i, dims : vec2f) -> vec3f {
    let uv = (vec2f(t) + 0.5) / dims;
    let w = S.inv_vp * vec4f(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, textureLoad(depth, t, 0), 1.0);
    return w.xyz / w.w;
}
fn sheen_rand(p : vec2i, k : u32) -> f32 {
    var x = u32(p.x) * 1973u + u32(p.y) * 9277u + k * 26699u + u32(S.p.y) * 7919u;
    x = (x ^ (x >> 15u)) * 2246822519u;
    x = (x ^ (x >> 13u)) * 3266489917u;
    x = x ^ (x >> 16u);
    return f32(x) / 4294967296.0;
}
// Whether a ray from start along dir passes behind something on screen
// within reach metres: 1 open, 0 blocked.
fn sheen_ray(start : vec3f, dir : vec3f, reach : f32, jit : f32, dims : vec2f) -> f32 {
    let dmax = vec2i(dims) - 1;
    for (var k = 0; k < SHEEN_STEPS; k++) {
        // Steps closer together near the surface, where the occluders that
        // matter most stand.
        let f = (f32(k) + jit) / f32(SHEEN_STEPS);
        let t = reach * f * f + 0.15;
        let q = start + dir * t;
        // Behind a surface by no more than a thickness that grows with
        // the step (so a thing far in front of the ray's path, standing
        // across it on screen only, does not block it).
        let thick = 1.0 + 0.15 * t;
        // Inside something the sun's map holds (what stands off screen,
        // or behind what the camera sees). The ray crosses a solid from
        // its shaded face to its sunlit one, and only the last stretch
        // behind the sunlit face counts, so that stretch is at least the
        // gap to the next step: a long reach (a block tens of metres off)
        // is not stepped over.
        let gap = reach * (2.0 * (f32(k) + jit) + 1.0) / f32(SHEEN_STEPS * SHEEN_STEPS);
        if (sheen_in_sun_map(q, max(thick, gap))) { return 0.0; }
        let c = S.vp * vec4f(q, 1.0);
        if (c.w <= 0.0) { continue; }
        let ndc = c.xyz / c.w;
        let uv = vec2f(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
        if (any(uv < vec2f(0.0)) || any(uv > vec2f(1.0)) || ndc.z >= 1.0) { continue; }
        let tq = clamp(vec2i(uv * dims), vec2i(0), dmax);
        let d = textureLoad(depth, tq, 0);
        if (d >= 0.99999) { continue; } // the sky there
        let s = sheen_world(tq, dims);
        let dq = distance(q, S.cam.xyz);
        let ds = distance(s, S.cam.xyz);
        // On screen the thickness is thinner: seen from below at a grazing
        // angle, a point just over a deck is far behind its face.
        if (ds < dq - 0.1 && ds > dq - (0.5 + 0.05 * t)) { return 0.0; }
    }
    return 1.0;
}
@fragment fn fs(in : VOut) -> @location(0) vec4f {
    let dims = vec2f(textureDimensions(depth));
    let dmax = vec2i(dims) - 1;
    let px = vec2i(in.pos.xy);
    let t = min(px * 2, dmax);
    if (textureLoad(depth, t, 0) >= 0.99999) {
        return vec4f(1.0);
    }
    let p = sheen_world(t, dims);
    let px0 = sheen_world(clamp(t - vec2i(1, 0), vec2i(0), dmax), dims);
    let px1 = sheen_world(clamp(t + vec2i(1, 0), vec2i(0), dmax), dims);
    let py0 = sheen_world(clamp(t - vec2i(0, 1), vec2i(0), dmax), dims);
    let py1 = sheen_world(clamp(t + vec2i(0, 1), vec2i(0), dmax), dims);
    var dx = px1 - p;
    if (length(px0 - p) < length(dx)) { dx = p - px0; }
    var dy = py1 - p;
    if (length(py0 - p) < length(dy)) { dy = p - py0; }
    var n = normalize(cross(dy, dx));
    let v = normalize(p - S.cam.xyz);
    if (dot(n, v) > 0.0) { n = -n; }
    let l = normalize(S.sun_dir.xyz);
    let r = reflect(v, n);
    // Where the glow comes from: between the mirrored ray (0) and the sun
    // (1), at SkySheenTraceBias, kept above the horizon. The glow is tens
    // of degrees wide, so nine rays spread over a 3 x 3 fan about 20
    // degrees apart, up, down and to either side: what covers more of that
    // part of the sky (a deck close overhead) hides more of the sheen than
    // what covers a little of it (a pole, a deck further off).
    let reach = S.p.x;
    let start = p + n * 0.08;
    var d0 = normalize(mix(r, l, S.p.z));
    d0 = normalize(vec3f(d0.x, max(d0.y, 0.02), d0.z));
    var side = cross(d0, vec3f(0.0, 1.0, 0.0));
    if (dot(side, side) < 1e-6) { side = vec3f(1.0, 0.0, 0.0); }
    side = normalize(side);
    let up = normalize(cross(side, d0));
    var open = 0.0;
    for (var i = 0; i < SHEEN_RAYS; i++) {
        let a = vec2f(f32(i % 3) - 1.0, f32(i / 3) - 1.0) * 0.35;
        var d = normalize(d0 + side * a.x + up * a.y);
        d = normalize(vec3f(d.x, max(d.y, 0.02), d.z));
        open += sheen_ray(start, d, reach, sheen_rand(px, u32(i) + 1u), dims);
    }
    return vec4f(vec3f(open / f32(SHEEN_RAYS)), 1.0);
}
`

// sheenPipeline is the sheen's visibility pass, built on first use: nil if
// it cannot be.
func (p *Post) sheenPipeline() *gpu.RenderPipeline {
	return p.pipe(&p.plSheen, "post-sheen", postSheenWGSL, "fs", gpu.FormatRGBA8Unorm)
}

// sheenTarget makes sure the half-resolution sheen target exists (the
// first frame that runs the pass at a size makes it).
func (p *Post) sheenTarget() {
	if p.sheen.tex != nil {
		return
	}
	p.sheen = p.target(max(p.w/2, 1), max(p.h/2, 1), gpu.FormatRGBA8Unorm)
	if p.sheenUni == nil {
		p.sheenUni = p.device.CreateBuffer(gpu.BufferUniform|gpu.BufferCopyDst, int(unsafe.Sizeof(sheenUniforms{})))
	}
	p.sheenDirty, p.sheenDrawn = true, false
}

// SheenView is the sheen pass's result, for the renderer to read the next
// frame (Renderer3D.SetSheenVisibility; View3D connects the two). Nil
// before the first Resize, and until the pass has drawn once.
func (p *Post) SheenView() *gpu.TextureView {
	if !p.sheenDrawn {
		return nil
	}
	return p.sheen.view
}

// sheenRender marches this frame's surfaces toward the glow, when the
// renderer asked for it (UseShadow).
func (p *Post) sheenRender(enc *gpu.CommandEncoder) {
	vp := p.Projection.Mul(p.View)
	inv, ok := vp.Inverse()
	if p.sheenReach <= 0 || !ok || p.Projection[0] == 0 || p.sheenPipeline() == nil {
		return
	}
	sunMap := p.shadowView
	perMetre := float32(0)
	if sunMap != nil {
		// The map's depth per metre along the light: the length of the
		// matrix's z row (an orthographic projection).
		m := p.lightVP
		perMetre = core.V3(m[2], m[6], m[10]).Length()
	} else {
		sunMap = p.depthView // bound, not read
	}
	p.sheenTarget()
	if sunMap != p.sheenMap {
		p.sheenMap, p.sheenDirty = sunMap, true
	}
	if p.sheenDirty {
		p.sheenDirty = false
		if p.bgSheen != nil {
			p.bgSheen.Release()
		}
		l := p.plSheen.BindGroupLayout(0)
		p.bgSheen = p.device.CreateBindGroup(l,
			gpu.BindGroupEntry{Binding: 0, TextureView: p.depthView},
			gpu.BindGroupEntry{Binding: 1, Buffer: p.sheenUni},
			gpu.BindGroupEntry{Binding: 2, TextureView: sunMap},
		)
		l.Release()
	}
	viewInv, _ := p.View.Inverse()
	sd := p.sheenSun
	if p.sheenTemporal {
		p.sframe = p.sframe%64 + 1
	}
	u := sheenUniforms{
		VP:      vp,
		InvVP:   inv,
		Cam:     core.V4(viewInv[12], viewInv[13], viewInv[14], 1),
		SunDir:  core.V4(sd.X, sd.Y, sd.Z, 0),
		P:       core.V4(p.sheenReach, float32(p.sframe), p.sheenBias, perMetre),
		LightVP: p.lightVP,
	}
	p.queue.WriteBuffer(p.sheenUni, 0, unsafe.Slice((*byte)(unsafe.Pointer(&u)), unsafe.Sizeof(u)))
	rp := enc.BeginRenderPass(p.sheen.view, gpu.Color{R: 1, G: 1, B: 1, A: 1})
	rp.SetPipeline(p.plSheen)
	rp.SetBindGroup(0, p.bgSheen)
	rp.Draw(3, 1, 0, 0)
	rp.End()
	p.sheenDrawn = true
}

func (p *Post) sheenReleaseTargets() {
	if p.bgSheen != nil {
		p.bgSheen.Release()
		p.bgSheen = nil
	}
	p.sheen.release()
	p.sheenDrawn = false
}

func (p *Post) sheenRelease() {
	if p.plSheen != nil {
		p.plSheen.Release()
		p.plSheen = nil
	}
	if p.sheenUni != nil {
		p.sheenUni.Release()
		p.sheenUni = nil
	}
}
