package render

import "github.com/sushvibez/gfx/render/wgsl"

// WGSL for the material pass (DESIGN.md §9). The legacy PBR shader in
// renderer3d.go is untouched — DrawMaterial/DrawInstanced run through this
// second pipeline family instead, so existing examples keep their exact
// pixels while material draws get normal maps, ARM packing, triplanar
// projection, stochastic hex tiling, punctual lights, fog and tone mapping.
//
// The two shaders share one Frame block (frameWGSL) and one shadow map, so
// a scene may mix both kinds of draw in a single pass.

// frameWGSL is the per-frame uniform block, shared by both 3D shaders. The
// first four members are the original layout; everything after is the
// environment added with FrameSettings, which the legacy shader simply
// ignores (a storage binding may be larger than the struct that reads it,
// and the prefix is identical).
const frameWGSL = `
struct Frame {
    view_proj : mat4x4f,
    light_vp : mat4x4f,
    light_dir : vec4f,   // xyz normalized sun direction, w sun intensity
    cam_pos : vec4f,     // xyz the eye, w the noise's frame (0: held still)
    ambient : vec4f,     // rgb ambient radiance, w exposure
    fog_color : vec4f,   // rgb fog colour, w density
    fog_params : vec4f,  // x height, y height density, z aerial perspective, w enabled
    sky_top : vec4f,     // rgb, w how far ambient light follows the sky (SkyAmbient)
    sky_horizon : vec4f,
    misc : vec4f,        // x tonemap mode, y light count
    sun : vec4f,         // rgb the sun's radiance (colour times energy)
    env : vec4f,         // x sky reflection strength, y time in seconds
    view : vec4f,        // x, y the render target's size in pixels (0: not told), z snow (0…1), w SkyLightSide (the share of SkyLight a vertical face takes)
    rt : vec4f,          // x what is traced (1 the sun's shadow + 2 the lights'), y traced occlusion's strength, z its reach, w the sun jitter's half-angle
    sky_light : vec4f,   // rgb the sky's light on an upward face (SkyLight), w SkyOcclusion
    sky_occl : vec4f,    // x SkyOcclusion's reach in metres, y SunSpecular (the sun's specular gain), z GroundReflection, w GroundRadiance (a share of SkyHorizon)
    sheen : vec4f,       // x SkySheen (the sun's glow in a rough reflection, times the sun), y its asymmetry g, z SkySheenReach in metres, w 1: sheen_tex holds SkySheenTrace's visibility
    cloud : vec4f,       // the clouds' ground shadow map (cloud_tex): xy the x and z of its corner, z its side in metres, w how dark a full shadow is (0: none)
    cloud_sun : vec4f,   // xy how far toward the sun a metre of height moves a point's place in the map, z the ground's y; w the point and spot lights: 0 none, 1 by cluster, 2 by cluster and the heat view
    glow : vec4f,        // x GlowSkyLight (the low sky round the sun's diffuse light on faces turned to it, times the sun), y SkyView, z SkyViewReach in metres, w the sky map's depth range in metres
}
`

// canopyTransmitDefault is the share of the sunlight a leaf passes on to
// the shaded side of a canopy (Material.Canopy) when its material's
// CanopyTransmit is unset.
const canopyTransmitDefault = 0.2

var shaderMaterial = frameWGSL + traceWGSL + probeWGSL + wgsl.Hash + wgsl.Noise + wgsl.Light + wgsl.Shadow + wgsl.Wet + `
// One instance of a material draw: where it stands, and which material
// constants it is shaded with. 64 bytes; an instanced draw writes one per
// instance and its material once (matInst, Renderer3D.drawInstanced).
struct MInst {
    r0 : vec4f,       // the rows of the affine model matrix: its bottom row is (0, 0, 0, 1)
    r1 : vec4f,
    r2 : vec4f,
    mat : u32,        // its material's record in mats
    palette : u32,    // a skinned draw's first matrix in the frame's joint palettes
    tint : u32,       // reserved, 0
    user : u32,       // reserved, 0
}
// A material's constants, once per material a frame draws with (matRec).
struct MMat {
    color : vec4f,
    p0 : vec4f,   // metallic, roughness, normal scale, uv scale
    p1 : vec4f,   // flags, emission, alpha, roughness channel
    p2 : vec4f,   // x hex-tiling rotation scale; splat: y cos(slope threshold), z softness, w jitter
    p3 : vec4f,   // splat: the steep layer's colour
    p4 : vec4f,   // splat: metallic, roughness, normal scale, jitter noise frequency (per metre)
    p5 : vec4f,   // macro: strength, noise frequency (per metre); z alpha cutoff (0: none); w canopy
    p6 : vec4f,   // x the sun's specular gain (Material.SunSpecular, 1 when unset), y GlowSky, z CanopyTransmit (0.2 when unset); w unused
    p7 : vec4f,   // the UV transform (Material.UVTransform, read under F_UV_TRANSFORM): xy its first column, zw its second
    p8 : vec4f,   // xy the UV transform's third column (the offset)
}
struct Light {
    pos_range : vec4f,  // xyz position, w range
    color : vec4f,      // rgb colour * energy, w kind (0 point, 1 spot)
    dir_cos : vec4f,    // xyz cone axis, w cos(outer half angle)
    params : vec4f,     // x cos(inner half angle), y shadow slot + 1, z shadow texel size per metre, w PointLight.Decay
}
// items is the frame's first 16 lights, which the particles, the rain and
// the haze loop over; all is every light the frame keeps, those 16 first,
// which the clusters' lists index and this shader reads.
struct Lights { items : array<Light, 16>, spot_vp : array<mat4x4f, 4>, rain_vp : mat4x4f, all : array<Light> }

@group(0) @binding(0) var<storage, read> frame : Frame;
@group(0) @binding(1) var<storage, read> insts : array<MInst>;
@group(0) @binding(2) var shadow_samp : sampler_comparison;
@group(0) @binding(3) var shadow_tex : texture_depth_2d;
@group(0) @binding(4) var<storage, read> lights : Lights;
@group(0) @binding(5) var spot_tex0 : texture_depth_2d;
@group(0) @binding(6) var spot_tex1 : texture_depth_2d;
@group(0) @binding(7) var spot_tex2 : texture_depth_2d;
@group(0) @binding(8) var spot_tex3 : texture_depth_2d;
@group(0) @binding(9) var sky_tex : texture_depth_2d;
@group(0) @binding(12) var bounce_tex : texture_2d<f32>;
@group(0) @binding(14) var sheen_tex : texture_2d<f32>;
@group(0) @binding(15) var cloud_tex : texture_2d<f32>;
@group(0) @binding(16) var<storage, read> mats : array<MMat>;
// The lights by cluster (lightcluster.go, which names a point's cluster the
// same way): after the head, data holds a word per cluster (in its low 22
// bits where its list starts among the lists, in the next 9 the list's
// length, and the top bit set when the cluster dropped lights), then the
// lists (from place.x): indices into lights.all.
struct Clusters {
    grid : vec4u,    // x, y tiles across and down, z slices by distance, w the longest list a cluster has
    place : vec4u,   // x the first word of the lists in data
    depth : vec4f,   // x the distance the slices start at, y slices / ln(far / near)
    data : array<u32>,
}
@group(0) @binding(19) var<storage, read> clusters : Clusters;
// No list is read past this, whatever the buffer says (clusterListMax).
const CLUSTER_LIST_MAX = 256u;
const CLUSTER_OVERFLOW = 0x80000000u;
const CLUSTER_OFFSET = 0x3fffffu;

// The cluster a world point on screen is in: its word in data.
fn cluster_cell(world : vec3f) -> u32 {
    let clip = frame.view_proj * vec4f(world, 1.0);
    let g = vec3f(clusters.grid.xyz);
    let t = clamp(floor((clip.xy / max(clip.w, 1e-9) * 0.5 + 0.5) * g.xy), vec2f(0.0), g.xy - 1.0);
    let dist = max(distance(world, frame.cam_pos.xyz), clusters.depth.x);
    let s = clamp(floor(log(dist / clusters.depth.x) * clusters.depth.y), 0.0, g.z - 1.0);
    let c = (u32(s) * clusters.grid.y + u32(t.y)) * clusters.grid.x + u32(t.x);
    return clusters.data[c];
}
// The heat view's colour for a list of n lights of at most limit
// (clusterHeat in lightcluster_test.go is its twin).
fn cluster_heat(n : u32, limit : u32, over : bool) -> vec3f {
    if (over) { return vec3f(1.0); }
    if (n == 0u) { return vec3f(0.0); }
    let t = 3.0 * f32(n) / f32(max(limit, 1u));
    return vec3f(clamp(t - 1.0, 0.0, 1.0), clamp(t, 0.0, 1.0) * clamp(3.0 - t, 0.0, 1.0), clamp(1.0 - t, 0.0, 1.0));
}

// An instance's model matrix, from its three rows.
fn inst_model(i : MInst) -> mat4x4f {
    return mat4x4f(vec4f(i.r0.x, i.r1.x, i.r2.x, 0.0), vec4f(i.r0.y, i.r1.y, i.r2.y, 0.0),
                   vec4f(i.r0.z, i.r1.z, i.r2.z, 0.0), vec4f(i.r0.w, i.r1.w, i.r2.w, 1.0));
}

@group(1) @binding(0) var samp : sampler;
@group(1) @binding(1) var albedo_tex : texture_2d<f32>;
@group(1) @binding(2) var normal_tex : texture_2d<f32>;
@group(1) @binding(3) var arm_tex : texture_2d<f32>;
@group(1) @binding(4) var emis_tex : texture_2d<f32>;
@group(1) @binding(5) var splat_albedo_tex : texture_2d<f32>;
@group(1) @binding(6) var splat_normal_tex : texture_2d<f32>;
@group(1) @binding(7) var splat_arm_tex : texture_2d<f32>;

const PI = 3.14159265;
const F_TRIPLANAR = 1u;
const F_ANTITILE = 2u;
const F_UNLIT = 4u;
const F_NORMAL = 8u;
const F_ARM = 16u;
const F_ROUGH = 32u;
const F_EMISSIVE = 64u;
const F_WATER = 128u;
const F_SPLAT = 256u;
const F_SPLAT_NORMAL = 512u;
const F_SPLAT_ARM = 1024u;
const F_MACRO = 2048u;
// F_SEA is 4096u (seaWGSL). F_SAMPLE_ALL is the tests' switch: it reads the
// ARM maps whether or not the material binds one, as the shader once did.
const F_SAMPLE_ALL = 8192u;
// F_UV_TRANSFORM: the material moves the mesh's UVs by the 3x2 matrix in
// p7 and p8 before its maps are read (glTF's KHR_texture_transform).
const F_UV_TRANSFORM = 16384u;
` + seaWGSL + `
struct VSOut {
    @builtin(position) pos : vec4f,
    @location(0) world : vec3f,
    @location(1) normal : vec3f,
    @location(2) uv : vec2f,
    @location(3) tangent : vec4f,
    @location(4) @interpolate(flat) mat_id : u32,
    @location(5) tint : vec3f,
}

struct FSIn {
    @builtin(position) pos : vec4f,
    @builtin(front_facing) front : bool,
    @location(0) world : vec3f,
    @location(1) normal : vec3f,
    @location(2) uv : vec2f,
    @location(3) tangent : vec4f,
    @location(4) @interpolate(flat) mat_id : u32,
    @location(5) tint : vec3f,
}

// A vertex's colour (Vertex3D.Color) as the linear tint it stands for: the
// bytes hold the square root, so the darks keep their steps, and all four
// zero is a vertex that was given none, which is white.
// The mesh's UV as the material's maps read it: moved by the material's UV
// transform when it has one, and bit for bit the mesh's when it has none.
fn material_uv(uv : vec2f, d : MMat, on : bool) -> vec2f {
    return select(uv, d.p7.xy * uv.x + d.p7.zw * uv.y + d.p8.xy, on);
}

fn vertex_tint(c : vec4f) -> vec3f {
    if (c.a == 0.0) { return vec3f(1.0); }
    return c.rgb * c.rgb;
}

@vertex
fn vs(@location(0) pos : vec3f, @location(1) normal : vec3f, @location(2) uv : vec2f,
      @location(3) tangent : vec4f, @location(6) color : vec4f,
      @builtin(instance_index) iid : u32) -> VSOut {
    let mid = insts[iid].mat;
    let m = inst_model(insts[iid]);
    var world = m * vec4f(pos, 1.0);
    var out : VSOut;
    let sea = (u32(mats[mid].p1.x) & F_SEA) != 0u;
    let flat = world.xz;
    if (sea) {
        world = vec4f(world.xyz + sea_sum(flat + mats[mid].p3.xy, uv.x, mats[mid]).d, 1.0);
    }
    out.pos = frame.view_proj * world;
    out.world = world.xyz;
    // Uniform-scale assumption, as in the base renderer.
    out.normal = (m * vec4f(normal, 0.0)).xyz;
    out.uv = select(uv, flat, sea); // a sea's pixels must know where they were in calm
    out.tangent = vec4f((m * vec4f(tangent.xyz, 0.0)).xyz, tangent.w);
    out.mat_id = mid;
    out.tint = vertex_tint(color);
    return out;
}

@vertex
fn vs_shadow(@location(0) pos : vec3f, @location(1) normal : vec3f, @location(2) uv : vec2f,
             @location(3) tangent : vec4f, @builtin(instance_index) iid : u32) -> @builtin(position) vec4f {
    // (The sea casts no shadow: the depth passes leave its draws out,
    // matItem.noCast, so this stage reads no material.)
    return frame.light_vp * (inst_model(insts[iid]) * vec4f(pos, 1.0));
}

// The shadow of a masked material (foliage, grates: an alpha cutoff over
// a base colour with holes): the depth pass runs a fragment stage that
// reads the base colour's alpha the way fs does and discards the holes,
// so light comes through a crown's gaps. Only draws that can have holes
// take this pipeline (matItem.mask); the rest stay depth-only.
struct ShadowMaskOut {
    @builtin(position) pos : vec4f,
    @location(0) world : vec3f,
    @location(1) normal : vec3f,
    @location(2) uv : vec2f,
    @location(3) @interpolate(flat) mat_id : u32,
}

@vertex
fn vs_shadow_mask(@location(0) pos : vec3f, @location(1) normal : vec3f, @location(2) uv : vec2f,
                  @builtin(instance_index) iid : u32) -> ShadowMaskOut {
    var out : ShadowMaskOut;
    let m = inst_model(insts[iid]);
    let world = m * vec4f(pos, 1.0);
    out.pos = frame.light_vp * world; // never a sea: a masked caster is not one (matItem.mask)
    out.world = world.xyz;
    out.normal = (m * vec4f(normal, 0.0)).xyz;
    out.uv = uv;
    out.mat_id = insts[iid].mat;
    return out;
}

@fragment
fn fs_shadow_mask(in : ShadowMaskOut) {
    let d = mats[in.mat_id];
    let flags = u32(d.p1.x);
    let uvs = d.p0.w;
    let uv = material_uv(in.uv, d, (flags & F_UV_TRANSFORM) != 0u) * uvs;
    let wp = in.world * uvs;
    let anti = (flags & F_ANTITILE) != 0u;
    // The map's finest level, not the one the shadow texel's footprint
    // would pick: a mip averages small holes into an alpha above the
    // cutoff, and a crown would cast a solid shadow. Read at full
    // resolution each shadow texel is a point sample of the leaves, so on
    // average the map lets through its share of holes, and the shadow's
    // filter spreads them into a dapple.
    let z2 = vec2f(0.0);
    let z3 = vec3f(0.0);
    var a : f32;
    if ((flags & F_TRIPLANAR) != 0u) {
        a = tri_sample(albedo_tex, wp, z3, z3, tri_weights(normalize(in.normal)), anti, d.p2.x).a;
    } else {
        a = tex_sample(albedo_tex, uv, z2, z2, anti, d.p2.x).a;
    }
    if (d.p1.z >= 1.0 && d.color.a * d.p1.z * a < d.p5.z) {
        discard;
    }
}

// Interleaved gradient noise (Jimenez): a per-pixel rotation for the
// shadow kernels, so undersampling shows as fine noise, not bands.
// With a temporal filter behind it (frame.cam_pos.w > 0) the pattern moves
// each frame, so successive frames sample differently and average out.
fn sh_ign(p : vec2f) -> f32 {
    return ign(p + 5.588238 * frame.cam_pos.w);
}
// A random number for a traced ray: with a temporal filter behind it, white
// noise that is new every frame (a lattice pattern would show as a
// cross-hatch until the filter had seen enough frames; this shows as fine
// grain); without one, the still dither pattern.
fn tr_rand(p : vec2f, k : f32) -> f32 {
    if (frame.cam_pos.w <= 0.0) {
        return sh_ign(p + vec2f(k * 17.0, k * 5.0));
    }
    var x = u32(p.x) * 1973u + u32(p.y) * 9277u + u32(k) * 26699u + u32(frame.cam_pos.w) * 7919u;
    x = (x ^ (x >> 15u)) * 2246822519u;
    x = (x ^ (x >> 13u)) * 3266489917u;
    x = x ^ (x >> 16u);
    return f32(x) / 4294967296.0;
}

fn spot_cmp(slot : i32, uv : vec2f, z : f32) -> f32 {
    switch slot {
        case 0 { return textureSampleCompareLevel(spot_tex0, shadow_samp, uv, z); }
        case 1 { return textureSampleCompareLevel(spot_tex1, shadow_samp, uv, z); }
        case 2 { return textureSampleCompareLevel(spot_tex2, shadow_samp, uv, z); }
        default { return textureSampleCompareLevel(spot_tex3, shadow_samp, uv, z); }
    }
}

// A spot light's shadow: its own perspective map, the receiver pushed
// along its normal by a couple of that map's texels at its distance, and a
// small rotated disc of taps.
fn spot_shadow(li : Light, world : vec3f, n : vec3f, dist : f32, frag : vec2f) -> f32 {
    let slot = i32(li.params.y) - 1;
    let texel = li.params.z * dist;
    let sc = lights.spot_vp[slot] * vec4f(world + n * texel * 2.0, 1.0);
    if (sc.w <= 0.0) {
        return 1.0;
    }
    let p = sc.xyz / sc.w;
    let uv = vec2f(p.x * 0.5 + 0.5, -p.y * 0.5 + 0.5);
    if (any(uv < vec2f(0.0)) || any(uv > vec2f(1.0))) {
        return 1.0;
    }
    let phi = sh_ign(frag) * 6.2831853;
    let radius = 2.5 / f32(textureDimensions(spot_tex0).x);
    var lit = 0.0;
    for (var i = 0; i < 8; i++) {
        lit += spot_cmp(slot, uv + vogel(i, 8, phi) * radius, p.z - 0.00002);
    }
    return lit / 8.0;
}

// How open to the sky a point is (1 = nothing over it): the sky map is a
// depth map looking straight down, tested a hand above the surface with
// four taps so a roof's edge is soft. Without a map everything is open.
fn sky_open(world : vec3f) -> f32 {
    if (lights.rain_vp[3][3] == 0.0) {
        return 1.0;
    }
    let sc = lights.rain_vp * vec4f(world + vec3f(0.0, 0.3, 0.0), 1.0);
    let uv = vec2f(sc.x * 0.5 + 0.5, -sc.y * 0.5 + 0.5);
    if (any(uv < vec2f(0.0)) || any(uv > vec2f(1.0))) {
        return 1.0;
    }
    let o = 1.0 / f32(textureDimensions(sky_tex).x);
    var open = 0.0;
    open += textureSampleCompareLevel(sky_tex, shadow_samp, uv + vec2f(-o, -o), sc.z - 0.0006);
    open += textureSampleCompareLevel(sky_tex, shadow_samp, uv + vec2f(o, -o), sc.z - 0.0006);
    open += textureSampleCompareLevel(sky_tex, shadow_samp, uv + vec2f(-o, o), sc.z - 0.0006);
    open += textureSampleCompareLevel(sky_tex, shadow_samp, uv + vec2f(o, o), sc.z - 0.0006);
    return open * 0.25;
}
// How open to the sky a point is (0…1), read off the sky map on a ring of
// SkyOcclusionReach round it (and its centre), the ring moved out along a
// wall's normal so the wall is not its own roof; 1 where the map is not
// drawn for SkyOcclusion or does not reach.
fn sky_open_ring(world : vec3f, n : vec3f, reach : f32, lift : f32) -> f32 {
    if (frame.sky_light.w <= 0.0 || lights.rain_vp[3][3] == 0.0) {
        return 1.0;
    }
    let c = world + vec3f(n.x, 0.0, n.z) * reach + vec3f(0.0, lift, 0.0);
    let sc0 = lights.rain_vp * vec4f(c, 1.0);
    let uv0 = vec2f(sc0.x * 0.5 + 0.5, -sc0.y * 0.5 + 0.5);
    // The map's units per metre across (an orthographic view: uv moves
    // linearly with x and z, so one step east and one south).
    let ex = (lights.rain_vp * vec4f(c + vec3f(reach, 0.0, 0.0), 1.0)).xy - sc0.xy;
    let ez = (lights.rain_vp * vec4f(c + vec3f(0.0, 0.0, reach), 1.0)).xy - sc0.xy;
    var open = 0.0;
    for (var k = 0; k < 9; k++) {
        var o = vec2f(0.0);
        if (k > 0) {
            let a = f32(k) * 0.7853982;
            let d = ex * cos(a) + ez * sin(a);
            o = vec2f(d.x * 0.5, -d.y * 0.5);
        }
        let uv = uv0 + o;
        if (any(uv < vec2f(0.0)) || any(uv > vec2f(1.0))) {
            open += 1.0;
        } else {
            open += textureSampleCompareLevel(sky_tex, shadow_samp, uv, sc0.z - 0.0006);
        }
    }
    return open / 9.0;
}
// The share of the sky a point sees past what stands round it
// (FrameSettings.SkyView): 24 rays (eight directions at elevations of 15,
// 45 and 75 degrees) marched over the sky map out to SkyViewReach on five
// steps closer together near the point, each weighted by the light it
// brings a face turned along n (its cosine to n, times its band's share of
// the dome). A step blocks where it is below what the map holds; when the
// point itself has a roof over it, only where it is within a few metres of
// that surface (a slab), since the map cannot see what is open beneath a
// deck. Mixed by SkyView from 1 (off) to the factor itself.
fn sky_view(world : vec3f, n : vec3f) -> f32 {
    let k = frame.glow.y;
    if (k <= 0.0 || lights.rain_vp[3][3] == 0.0) {
        return 1.0;
    }
    let reach = frame.glow.z;
    let span = frame.glow.w;
    let dims = vec2i(textureDimensions(sky_tex));
    let start = world + n * 0.3 + vec3f(0.0, 0.1, 0.0);
    let s0 = lights.rain_vp * vec4f(start, 1.0);
    let uv0 = vec2f(s0.x * 0.5 + 0.5, -s0.y * 0.5 + 0.5);
    var roofed = false;
    if (all(uv0 >= vec2f(0.0)) && all(uv0 <= vec2f(1.0))) {
        let z0 = textureLoad(sky_tex, clamp(vec2i(uv0 * vec2f(dims)), vec2i(0), dims - 1), 0);
        roofed = (s0.z - z0) * span > 0.3;
    }
    var open = 0.0;
    var total = 0.0;
    for (var e = 0; e < 3; e++) {
        let el = (f32(e) + 0.5) * 0.5235988;
        let ce = cos(el);
        let se = sin(el);
        for (var a = 0; a < 8; a++) {
            let az = (f32(a) + 0.5 * f32(e)) * 0.7853982;
            let d = vec3f(ce * cos(az), se, ce * sin(az));
            let w = max(dot(n, d), 0.0) * ce;
            if (w <= 0.0) {
                continue;
            }
            total += w;
            let sd = (lights.rain_vp * vec4f(d, 0.0)).xyz;
            var vis = 1.0;
            for (var j = 0; j < 5; j++) {
                let f = (f32(j) + 1.0) / 5.0;
                let sc = s0.xyz + sd * (reach * f * f);
                let uv = vec2f(sc.x * 0.5 + 0.5, -sc.y * 0.5 + 0.5);
                if (any(uv < vec2f(0.0)) || any(uv > vec2f(1.0))) {
                    break;
                }
                let z = textureLoad(sky_tex, clamp(vec2i(uv * vec2f(dims)), vec2i(0), dims - 1), 0);
                let behind = (sc.z - z) * span;
                if (behind > 0.15 && (!roofed || behind < 3.0)) {
                    vis = 0.0;
                    break;
                }
            }
            open += w * vis;
        }
    }
    if (total <= 0.0) {
        return 1.0;
    }
    return mix(1.0, open / total, k);
}
// The skylight on a surface facing n (FrameSettings.SkyLight): the share of
// the sky a plane facing n sees ((1 + n.y) / 2 for SkyLightSide 0.5), less what a roof takes
// (SkyOcclusion of what the ring finds covered), so the shade fades out
// past a roof's edge.
fn sky_light(open : f32, shaded : vec3f) -> vec3f {
    let s = frame.sky_light;
    if (s.r + s.g + s.b <= 0.0) {
        return vec3f(0.0);
    }
    let seen = 1.0 - s.w * (1.0 - open);
    // The share a face takes by how far it turns up: all of it facing up,
    // SkyLightSide (frame.view.w) facing sideways, none facing down.
    let side = frame.view.w;
    let ny = clamp(shaded.y, -1.0, 1.0);
    let share = select(side * (1.0 + ny), side + (1.0 - side) * ny, ny >= 0.0);
    return s.rgb * share * seen;
}
// Whether the low sky toward the sun is open from p (FrameSettings.
// SkySheenReach): four steps along dir out to reach metres, each open while
// it passes above everything the sky map holds there. The map is a height
// field (it cannot see under a deck), so the reach stays short: a crown or
// a wall standing near the point hides the glow, a roof further off does
// not. ring (the sky map's ring round the point) where reach is 0.
fn sheen_open(p : vec3f, dir : vec3f, ring : f32) -> f32 {
    let reach = frame.sheen.z;
    if (reach <= 0.0) {
        return ring;
    }
    if (frame.sky_light.w <= 0.0 || lights.rain_vp[3][3] == 0.0) {
        return 1.0;
    }
    var open = 1.0;
    for (var k = 0; k < 4; k++) {
        let q = p + dir * (reach * (f32(k) + 1.0) * 0.25) + vec3f(0.0, 0.05, 0.0);
        let sc = lights.rain_vp * vec4f(q, 1.0);
        let uv = vec2f(sc.x * 0.5 + 0.5, -sc.y * 0.5 + 0.5);
        if (all(uv >= vec2f(0.0)) && all(uv <= vec2f(1.0))) {
            open = min(open, textureSampleCompareLevel(sky_tex, shadow_samp, uv, sc.z - 0.0006));
        }
    }
    return open;
}
// The share of the glow round the sun the sheen's trace found open at a
// pixel (FrameSettings.SkySheenTrace; Post's pass, last frame), averaged
// over four smooth taps (16 of its texels) to lose the march's per-pixel
// grain; 1 when the trace is off.
fn sheen_vis(px : vec2f) -> f32 {
    if (frame.sheen.w <= 0.0 || frame.view.x <= 0.0) {
        return 1.0;
    }
    let suv = px / frame.view.xy;
    let st = 1.5 / vec2f(textureDimensions(sheen_tex));
    var vis = 0.0;
    for (var k = 0; k < 4; k++) {
        let o = vec2f(select(-1.0, 1.0, (k & 1) != 0), select(-1.0, 1.0, (k & 2) != 0)) * st;
        vis += textureSampleLevel(sheen_tex, samp, suv + o, 0.0).r;
    }
    return vis * 0.25;
}
// The Henyey-Greenstein phase function (per steradian).
fn hg_sr(mu : f32, g : f32) -> f32 {
    let d = 1.0 + g * g - 2.0 * g * mu;
    return (1.0 - g * g) / (12.566371 * pow(max(d, 1e-4), 1.5));
}
// The sun's shadow. Hard (one hardware-filtered tap) by default; with
// FrameSettings.SunSoftness it is PCSS (Fernando 2005): a blocker search
// finds how far the occluders are, and the filter widens with that
// distance, so a shadow is crisp where it touches and soft far from what
// casts it. The receiver is pushed along its normal by a texel or two
// instead of a slope bias from screen derivatives (which a branchy
// fragment stage may not take).
// What the clouds leave of the sunlight at a point: the ground shadow map
// read where the point's ray to the sun started from the ground. It fades
// out toward the map's edge.
fn cloud_shadow(world : vec3f) -> f32 {
    if (frame.cloud.w <= 0.0) { return 1.0; }
    let g = world.xz - frame.cloud_sun.xy * max(world.y - frame.cloud_sun.z, 0.0);
    let uv = (g - frame.cloud.xy) / frame.cloud.z;
    let e = max(abs(uv.x - 0.5), abs(uv.y - 0.5));
    if (e >= 0.5) { return 1.0; }
    let t = textureSampleLevel(cloud_tex, samp, uv, 0.0).r;
    return mix(1.0, t, frame.cloud.w * (1.0 - smoothstep(0.42, 0.5, e)));
}
fn shadow_factor(world : vec3f, n : vec3f, n_dot_l : f32, frag : vec2f) -> f32 {
    if ((u32(frame.rt.x) & 1u) != 0u) {
        // Traced: one ray toward the sun, from just off the surface. With a
        // soft sun the ray goes to a point of its disc chosen per pixel.
        if (n_dot_l <= 0.0) { return 0.0; }
        var l = normalize(-frame.light_dir.xyz);
        if (frame.rt.w > 0.0) {
            let side = normalize(cross(l, select(vec3f(0.0, 1.0, 0.0), vec3f(1.0, 0.0, 0.0), abs(l.y) > 0.9)));
            let o = vogel(i32(tr_rand(frag, 1.0) * 16.0), 16, tr_rand(frag, 2.0) * 6.2831853) * frame.rt.w;
            l = normalize(l + side * o.x + cross(l, side) * o.y);
        }
        return select(1.0, 0.0, trace_any(world + n * 0.03, l, 0.01, 2000.0));
    }
    let soft = frame.misc.z;
    let texel_w = frame.misc.w;
    let wp = world + n * texel_w * (1.2 + 2.0 * (1.0 - n_dot_l)) * select(0.0, 1.0, soft > 0.0);
    let sc = frame.light_vp * vec4f(wp, 1.0);
    let uv = vec2f(sc.x * 0.5 + 0.5, -sc.y * 0.5 + 0.5);
    if (any(uv < vec2f(0.0)) || any(uv > vec2f(1.0))) {
        return 1.0;
    }
    let bias = clamp(0.002 * (1.0 - n_dot_l) + 0.0006, 0.0005, 0.004);
    if (soft <= 0.0) {
        return textureSampleCompareLevel(shadow_tex, shadow_samp, uv, sc.z - bias);
    }
    let dims = vec2f(textureDimensions(shadow_tex));
    let zr = sc.z - 0.0008;
    // Receiver-plane bias (wgsl.Shadow), never following a plane steeper
    // than 0.004 of the map per texel; a texel of that slope as bias
    // besides: the map stores one depth per texel, and a tap can sit
    // anywhere inside it.
    let dz = pcss_plane(frame.light_vp, n, 0.004 * dims.x);
    let zb = zr - (abs(dz.x) + abs(dz.y)) * 0.9 / dims.x;
    let phi = sh_ign(frag) * 6.2831853;
    // Blocker search: the average depth of what stands between here and the sun.
    let search = clamp(soft * 0.08, 2.0 / dims.x, 0.02);
    let blk = pcss_blockers(shadow_tex, uv, zb, dz, phi, search, 8, dims);
    if (blk.y < 0.5) {
        return 1.0;
    }
    // Deep in the umbra (every tap blocked) there is no edge to filter.
    let border = pcss_border(uv);
    if (blk.y > 7.5) {
        return 1.0 - border;
    }
    // Penumbra: wider the further the blockers are.
    let pen = clamp((zr - blk.x / blk.y) * soft, 1.25 / dims.x, search);
    let lit = pcss_filter(shadow_tex, shadow_samp, uv, zb, dz, phi + 1.7, pen, 12);
    // Fade to lit at the map's edge, so its border never shows.
    return mix(1.0, lit, border);
}

// ---- stochastic hex tiling (Heitz & Neyret / Mikkelsen) --------------------
//
// A tiled texture repeats visibly because every cell is the same stamp. The
// fix: lay a triangular lattice over the UV plane, take the three lattice
// vertices around the shading point, sample the texture once per vertex
// with that cell's own random offset AND rotation, and blend the three by
// sharpened barycentric weights. A plain weighted average would wash the
// result out (three independent samples average toward the mean, halving
// contrast), so the blend is variance preserving: deviations from the
// texture mean are summed and renormalised by sqrt(sum w^2). The mean comes
// free from the top of the mip chain, which is why material textures are
// uploaded mipmapped.

struct HexCell {
    w : vec3f,
    c1 : vec2f,
    c2 : vec2f,
    c3 : vec2f,
}

fn hex_grid(uv : vec2f) -> HexCell {
    let s = mat2x2f(1.0, 0.0, -0.57735027, 1.15470054) * (uv * 3.4641016);
    let base = floor(s);
    var t = vec3f(fract(s), 0.0);
    t.z = 1.0 - t.x - t.y;
    var o : HexCell;
    if (t.z > 0.0) {
        o.w = vec3f(t.z, t.y, t.x);
        o.c1 = base;
        o.c2 = base + vec2f(0.0, 1.0);
        o.c3 = base + vec2f(1.0, 0.0);
    } else {
        o.w = vec3f(-t.z, 1.0 - t.y, 1.0 - t.x);
        o.c1 = base + vec2f(1.0, 1.0);
        o.c2 = base + vec2f(1.0, 0.0);
        o.c3 = base + vec2f(0.0, 1.0);
    }
    return o;
}

fn hash22(p : vec2f) -> vec2f {
    let q = vec2f(dot(p, vec2f(127.1, 311.7)), dot(p, vec2f(269.5, 183.3)));
    return fract(sin(q) * 43758.5453);
}

fn hex_sample(t : texture_2d<f32>, uv : vec2f, dx : vec2f, dy : vec2f, rot_scale : f32) -> vec4f {
    let cell = hex_grid(uv);
    // The last mip level is the texture average — the blend's mean.
    let mean = textureSampleLevel(t, samp, uv, 32.0);
    var w = pow(max(cell.w, vec3f(0.0)), vec3f(7.0));
    w = w / max(w.x + w.y + w.z, 1e-6);
    var cells = array<vec2f, 3>(cell.c1, cell.c2, cell.c3);
    var ws = array<f32, 3>(w.x, w.y, w.z);
    var acc = vec4f(0.0);
    var wsq = 0.0;
    for (var i = 0; i < 3; i = i + 1) {
        let h = hash22(cells[i]);
        let ang = h.x * 6.2831853 * rot_scale;
        let cs = cos(ang);
        let sn = sin(ang);
        let rot = mat2x2f(cs, sn, -sn, cs);
        let ruv = rot * (uv - cells[i]) + cells[i] + h;
        let c = textureSampleGrad(t, samp, ruv, rot * dx, rot * dy);
        acc = acc + (c - mean) * ws[i];
        wsq = wsq + ws[i] * ws[i];
    }
    return mean + acc / sqrt(max(wsq, 1e-6));
}

fn tex_sample(t : texture_2d<f32>, uv : vec2f, dx : vec2f, dy : vec2f, anti : bool, rot_scale : f32) -> vec4f {
    if (anti) {
        return hex_sample(t, uv, dx, dy, rot_scale);
    }
    return textureSampleGrad(t, samp, uv, dx, dy);
}

// Triplanar: project the map down the three axes and blend by |n|^4, so a
// face perpendicular to an axis takes that plane almost exclusively and
// only the diagonals cross-fade.
const TRI_MIN = 0.004;
fn tri_weights(n : vec3f) -> vec3f {
    var w = abs(n);
    w = w * w;
    w = w * w;
    w = w / max(w.x + w.y + w.z, 1e-6);
    // Drop what is below the sampling threshold and renormalise, so skipping
    // a plane takes nothing from the sum.
    w = w * step(vec3f(TRI_MIN), w);
    return w / max(w.x + w.y + w.z, 1e-6);
}

fn tri_sample(t : texture_2d<f32>, p : vec3f, dpx : vec3f, dpy : vec3f, w : vec3f, anti : bool, rs : f32) -> vec4f {
    // A plane that contributes nothing is not sampled: a face square to an
    // axis (most of a built world) reads one projection, not three.
    var c = vec4f(0.0);
    if (w.x > TRI_MIN) { c += tex_sample(t, p.zy, dpx.zy, dpy.zy, anti, rs) * w.x; }
    if (w.y > TRI_MIN) { c += tex_sample(t, p.xz, dpx.xz, dpy.xz, anti, rs) * w.y; }
    if (w.z > TRI_MIN) { c += tex_sample(t, p.xy, dpx.xy, dpy.xy, anti, rs) * w.z; }
    return c;
}

// Whiteout blend of three tangent-space normal samples into world space.
fn tri_normal(t : texture_2d<f32>, p : vec3f, dpx : vec3f, dpy : vec3f, w : vec3f, n : vec3f, anti : bool, rs : f32, scale : f32) -> vec3f {
    var tx = vec3f(0.0, 0.0, 1.0);
    var ty = vec3f(0.0, 0.0, 1.0);
    var tz = vec3f(0.0, 0.0, 1.0);
    if (w.x > TRI_MIN) { tx = tex_sample(t, p.zy, dpx.zy, dpy.zy, anti, rs).xyz * 2.0 - 1.0; }
    if (w.y > TRI_MIN) { ty = tex_sample(t, p.xz, dpx.xz, dpy.xz, anti, rs).xyz * 2.0 - 1.0; }
    if (w.z > TRI_MIN) { tz = tex_sample(t, p.xy, dpx.xy, dpy.xy, anti, rs).xyz * 2.0 - 1.0; }
    tx = vec3f(tx.xy * scale, tx.z);
    ty = vec3f(ty.xy * scale, ty.z);
    tz = vec3f(tz.xy * scale, tz.z);
    let nx = vec3f(tx.xy + n.zy, abs(tx.z) * n.x).zyx;
    let ny = vec3f(ty.xy + n.xz, abs(ty.z) * n.y).xzy;
    let nz = vec3f(tz.xy + n.xy, abs(tz.z) * n.z).xyz;
    return normalize(nx * w.x + ny * w.y + nz * w.z);
}

// uv_normal reads a tangent-space normal map at uv and takes it to world
// space: by the mesh's tangents, or a derivative frame when it has none.
fn uv_normal(t : texture_2d<f32>, uv : vec2f, duvx : vec2f, duvy : vec2f, anti : bool, rs : f32, scale : f32,
             n : vec3f, tangent : vec4f, dwx : vec3f, dwy : vec3f) -> vec3f {
    var tn = tex_sample(t, uv, duvx, duvy, anti, rs).xyz * 2.0 - 1.0;
    tn = vec3f(tn.xy * scale, tn.z);
    var tbn : mat3x3f;
    if (length(tangent.xyz) > 1e-4) {
        let tt = normalize(tangent.xyz - n * dot(n, tangent.xyz));
        let b = cross(n, tt) * select(-1.0, 1.0, tangent.w >= 0.0);
        tbn = mat3x3f(tt, b, n);
    } else {
        tbn = cotangent_frame(n, dwx, dwy, duvx, duvy);
    }
    return normalize(tbn * tn);
}

// splat_weight is how much of the flat layer a surface keeps (1) against
// the steep one (0): a smoothstep of the normal's up component across the
// threshold's cosine, the threshold moved by a two-octave value noise over
// the ground (in place of the blue-noise texture the reference reads) so
// the seam breaks up at about the noise's cell size.
fn splat_weight(up : f32, world : vec3f, cos_thresh : f32, soft : f32, jitter : f32, freq : f32) -> f32 {
    let q = world.xz * freq;
    let jn = 0.65 * vnoise(vec3f(q, 0.37), NOISE_PERIOD) + 0.35 * vnoise(vec3f(q * 4.3, 1.91), NOISE_PERIOD);
    let th = cos_thresh + (jn - 0.5) * jitter;
    return smoothstep(th - soft, th + soft, up);
}

// Macro variation (Material.Macro): the second albedo sample's scale, and
// how much of the strength reaches roughness.
const MACRO_SECOND = 0.213;
const MACRO_ROUGH = 0.4;
// macro_noise is a slow variation over the surface in -1…1: two octaves
// of value noise over world space at freq cells per metre (3D, so a wall
// or ceiling varies as a floor does, with no projection to choose),
// stretched so most of the surface uses most of the range (smoothed value
// noise stays near its middle).
fn macro_noise(world : vec3f, freq : f32) -> f32 {
    let q = world * freq;
    let m = 0.65 * vnoise(q + vec3f(0.0, 17.3, 0.0), NOISE_PERIOD) + 0.35 * vnoise(q * 3.1 + vec3f(5.7, 0.0, 2.9), NOISE_PERIOD);
    return clamp((m - 0.5) * 2.6, -1.0, 1.0);
}

// Cotangent frame from screen-space derivatives — the fallback when a mesh
// carries no tangents (a UV-less primitive, procedural geometry).
fn cotangent_frame(n : vec3f, dpx : vec3f, dpy : vec3f, duvx : vec2f, duvy : vec2f) -> mat3x3f {
    let p2 = cross(dpy, n);
    let p1 = cross(n, dpx);
    let t = p2 * duvx.x + p1 * duvy.x;
    let b = p2 * duvx.y + p1 * duvy.y;
    let inv = inverseSqrt(max(max(dot(t, t), dot(b, b)), 1e-12));
    return mat3x3f(t * inv, b * inv, n);
}

// ---- shading ---------------------------------------------------------------

fn brdf(n : vec3f, v : vec3f, l : vec3f, albedo : vec3f, metallic : f32, roughness : f32) -> vec3f {
    return brdf_spec(n, v, l, albedo, metallic, roughness, 1.0);
}
// brdf with the specular lobe scaled by spec_gain (FrameSettings.SunSpecular
// for the sun).
fn brdf_spec(n : vec3f, v : vec3f, l : vec3f, albedo : vec3f, metallic : f32, roughness : f32, spec_gain : f32) -> vec3f {
    let h = normalize(l + v);
    let ndl = max(dot(n, l), 0.0);
    let ndv = max(dot(n, v), 1e-4);
    let ndh = max(dot(n, h), 0.0);
    let hdv = max(dot(h, v), 0.0);
    let a = roughness * roughness;
    let ndf = ggx_dpi(ndh, a * a) / PI;
    let g = smith_schlick(ndv, ndl, (roughness + 1.0) * (roughness + 1.0) / 8.0);
    let f0 = mix(vec3f(0.04), albedo, metallic);
    let f = fresnel_schlick(f0, vec3f(1.0), hdv);
    let spec = ndf * g * f / (4.0 * ndv * ndl + 1e-4);
    let kd = (vec3f(1.0) - f) * (1.0 - metallic);
    return (kd * albedo / PI + spec * spec_gain) * ndl;
}

fn sky_color(dir : vec3f) -> vec3f {
    let t = pow(clamp(dir.y, 0.0, 1.0), 0.5);
    return mix(frame.sky_horizon.rgb, frame.sky_top.rgb, t);
}

// The environment a mirror direction sees: the sky's gradient with the
// sun's glow in it above the horizon, the dim ground below.
fn sky_env(dir : vec3f, to_sun : vec3f) -> vec3f {
    var c = sky_color(dir);
    c = c + frame.sun.rgb * 0.10 * pow(max(dot(dir, to_sun), 0.0), 10.0);
    return mix(frame.sky_horizon.rgb * 0.25, c, smoothstep(-0.15, 0.05, dir.y));
}

// The ambient light on a surface facing n. FrameSettings.Ambient alone is the
// same from every side; as sky_top.w rises it keeps that strength, averaged
// over all directions, and takes the sky's shape and colour: the sky from
// above, the horizon from the side (warmer toward the sun), and from below
// what the sunlit ground sends back.
fn ambient_light(n : vec3f, to_sun : vec3f) -> vec3f {
    let k = frame.sky_top.w;
    if (k <= 0.0) {
        return frame.ambient.rgb;
    }
    let lum = vec3f(0.2126, 0.7152, 0.0722);
    let above = frame.sky_top.rgb * 0.55 + frame.sky_horizon.rgb * 0.45;
    let side = frame.sky_top.rgb * 0.2 + frame.sky_horizon.rgb * 0.45;
    let sun_up = max(to_sun.y, 0.0);
    let below = (frame.sun.rgb * sun_up + above) * vec3f(0.22, 0.20, 0.17);
    let glow = frame.sun.rgb * 0.05;
    var e = mix(side, select(below, above, n.y > 0.0), n.y * n.y);
    e = e + glow * (0.5 + 0.5 * dot(n, to_sun));
    let mean = (above + below + 4.0 * side) / 6.0 + glow * 0.5;
    let shaped = e * dot(frame.ambient.rgb, lum) / max(dot(mean, lum), 1e-5);
    return mix(frame.ambient.rgb, shaped, k);
}

// Exponential height fog: density falls off with world height, the optical
// depth is taken at the midpoint of the view ray, and the fog colour may be
// blended toward the sky gradient (aerial perspective).
fn apply_fog(c : vec3f, world : vec3f) -> vec3f {
    if (frame.fog_params.w < 0.5) {
        return c;
    }
    let to = world - frame.cam_pos.xyz;
    let dist = length(to);
    let mid = (world.y + frame.cam_pos.y) * 0.5 - frame.fog_params.x;
    let hf = exp(-clamp(mid * frame.fog_params.y, -20.0, 20.0));
    let f = 1.0 - exp(-dist * frame.fog_color.w * hf);
    let dir = normalize(to + vec3f(0.0, 1e-6, 0.0));
    let fc = mix(frame.fog_color.rgb, sky_color(dir), clamp(frame.fog_params.z, 0.0, 1.0));
    return mix(c, fc, clamp(f, 0.0, 1.0));
}

fn uncharted2(x : vec3f) -> vec3f {
    let A = 0.15; let B = 0.50; let C = 0.10;
    let D = 0.20; let E = 0.02; let F = 0.30;
    return ((x * (A * x + C * B) + D * E) / (x * (A * x + B) + D * F)) - E / F;
}

fn tonemap(c : vec3f) -> vec3f {
    let mode = u32(frame.misc.x);
    if (mode == 1u) {
        return clamp(uncharted2(c * 2.0) / uncharted2(vec3f(11.2)), vec3f(0.0), vec3f(1.0));
    }
    if (mode == 2u) {
        // ACES filmic approximation (Narkowicz).
        let a = 2.51; let b = 0.03; let cc = 2.43; let d = 0.59; let e = 0.14;
        return clamp((c * (a * c + b)) / (c * (cc * c + d) + e), vec3f(0.0), vec3f(1.0));
    }
    return clamp(c, vec3f(0.0), vec3f(1.0));
}

@fragment
fn fs(in : FSIn) -> @location(0) vec4f {
    let d = mats[in.mat_id];
    let flags = u32(d.p1.x);
    let anti = (flags & F_ANTITILE) != 0u;
    let rot_scale = d.p2.x;
    let uvs = d.p0.w;

    // Derivatives must be taken in uniform control flow, so everything the
    // sampling paths need is computed up front and passed down explicitly
    // (all texture reads below are Grad/Level).
    let uv_moved = (flags & F_UV_TRANSFORM) != 0u;
    let uv = material_uv(in.uv, d, uv_moved) * uvs;
    // The mesh's tangents follow its own UVs: under a UV transform the
    // normal maps take the derivative frame of the UVs they are read with.
    let tangent = select(in.tangent, vec4f(0.0), uv_moved);
    let duvx = dpdx(uv);
    let duvy = dpdy(uv);
    let wp = in.world * uvs;
    let dpx = dpdx(wp);
    let dpy = dpdy(wp);
    let dwx = dpdx(in.world);
    let dwy = dpdy(in.world);

    var n = normalize(in.normal);
    if (!in.front) {
        n = -n;
    }
    let tw = tri_weights(n);
    let triplanar = (flags & F_TRIPLANAR) != 0u;

    // The ARM map is read only when the material binds one (a packed ARM or
    // a roughness map): without either flag nothing below looks at it, and
    // the unit factors stand. The reads are Grad/Level, so the branch is no
    // matter to derivative uniformity.
    let need_arm = (flags & (F_ARM | F_ROUGH | F_SAMPLE_ALL)) != 0u;
    var texel : vec4f;
    var arm = vec4f(1.0);
    var emis : vec4f;
    var shaded_n = n;
    if (triplanar) {
        texel = tri_sample(albedo_tex, wp, dpx, dpy, tw, anti, rot_scale);
        if (need_arm) {
            arm = tri_sample(arm_tex, wp, dpx, dpy, tw, anti, rot_scale);
        }
        if ((flags & F_EMISSIVE) != 0u) {
            emis = tri_sample(emis_tex, wp, dpx, dpy, tw, anti, rot_scale);
        }
        if ((flags & F_NORMAL) != 0u) {
            shaded_n = tri_normal(normal_tex, wp, dpx, dpy, tw, n, anti, rot_scale, d.p0.z);
        }
    } else {
        texel = tex_sample(albedo_tex, uv, duvx, duvy, anti, rot_scale);
        if (need_arm) {
            arm = tex_sample(arm_tex, uv, duvx, duvy, anti, rot_scale);
        }
        if ((flags & F_EMISSIVE) != 0u) {
            emis = tex_sample(emis_tex, uv, duvx, duvy, anti, rot_scale);
        }
        if ((flags & F_NORMAL) != 0u) {
            shaded_n = uv_normal(normal_tex, uv, duvx, duvy, anti, rot_scale, d.p0.z, n, tangent, dwx, dwy);
        }
    }

    // Splat: a second texture set (the steep layer: rock under grass)
    // sampled the same way, and the blend weight from the surface's
    // slope — 1 keeps this material, 0 takes the steep layer — over a
    // threshold broken by a noise so the seam wanders instead of following
    // the triangles.
    var splat_t = 1.0;
    var s_texel = vec4f(1.0);
    var s_arm = vec4f(1.0);
    var s_n = n;
    if ((flags & F_SPLAT) != 0u) {
        // The layer's ARM likewise: only F_SPLAT_ARM reads it.
        let need_s_arm = (flags & (F_SPLAT_ARM | F_SAMPLE_ALL)) != 0u;
        if (triplanar) {
            s_texel = tri_sample(splat_albedo_tex, wp, dpx, dpy, tw, anti, rot_scale);
            if (need_s_arm) {
                s_arm = tri_sample(splat_arm_tex, wp, dpx, dpy, tw, anti, rot_scale);
            }
            if ((flags & F_SPLAT_NORMAL) != 0u) {
                s_n = tri_normal(splat_normal_tex, wp, dpx, dpy, tw, n, anti, rot_scale, d.p4.z);
            }
        } else {
            s_texel = tex_sample(splat_albedo_tex, uv, duvx, duvy, anti, rot_scale);
            if (need_s_arm) {
                s_arm = tex_sample(splat_arm_tex, uv, duvx, duvy, anti, rot_scale);
            }
            if ((flags & F_SPLAT_NORMAL) != 0u) {
                s_n = uv_normal(splat_normal_tex, uv, duvx, duvy, anti, rot_scale, d.p4.z, n, tangent, dwx, dwy);
            }
        }
        splat_t = splat_weight(n.y, in.world, d.p2.y, d.p2.z, d.p2.w, d.p4.w);
        shaded_n = normalize(mix(s_n, shaded_n, splat_t));
    }

    // Water: the normal is two layers of the wave map, scrolling across each
    // other in the horizontal plane, so the surface moves and never repeats
    // the same crest twice.
    var sea : SeaShade;
    var foam = 0.0;
    if ((flags & F_SEA) != 0u) {
        let q = in.uv;
        let out = q.y * select(1.0, -1.0, d.p5.y < 0.0);
        if (abs(q.y) < sea_hull(q.x, d) - 0.6 ||
            (d.p5.x > 0.0 && out > 0.0 && (d.p5.y == 0.0 || out < abs(d.p5.y)) && abs(q.x - d.p4.z) < d.p5.x)) {
            discard; // inside the hull, or cut away
        }
        let fp = max(length(duvx), length(duvy)) / uvs;
        sea = sea_shade(q, fp, in.world, d);
        // The finest ripples from the map, gone where a pixel holds many.
        let t = frame.env.y;
        let r = (q + d.p3.xy) * uvs;
        let w1 = textureSampleGrad(normal_tex, samp, r + vec2f(0.021, 0.013) * t, duvx, duvy).xyz * 2.0 - 1.0;
        let w2 = textureSampleGrad(normal_tex, samp, r.yx * 2.7 + vec2f(-0.017, 0.031) * t, duvy * 2.7, duvx * 2.7).xyz * 2.0 - 1.0;
        shaded_n = normalize(sea.n + vec3f(w1.x + w2.x * 0.5, 0.0, w1.y + w2.y * 0.5) * d.p0.z);
        // Foam: the texture shows where there is enough of it, at two sizes
        // so that it does not repeat.
        let f1 = textureSampleGrad(albedo_tex, samp, r * 0.9, duvx * 0.9, duvy * 0.9).r;
        let f2 = textureSampleGrad(albedo_tex, samp, r.yx * 0.23 + 0.4, duvy * 0.23, duvx * 0.23).r;
        let lace = f1 * 0.6 + f2 * 0.4;
        foam = clamp(smoothstep(1.0 - sea.foam, 1.35 - sea.foam, lace + 0.12) * min(sea.foam * 1.6, 1.0), 0.0, 1.0);
        texel = vec4f(1.0);
    } else if ((flags & F_WATER) != 0u) {
        let t = frame.env.y;
        let q = in.world.xz * uvs;
        let gx = dwx.xz * uvs;
        let gy = dwy.xz * uvs;
        let w1 = textureSampleGrad(normal_tex, samp, q + vec2f(0.021, 0.013) * t, gx, gy).xyz * 2.0 - 1.0;
        let w2 = textureSampleGrad(normal_tex, samp, q * 2.3 + vec2f(-0.017, 0.031) * t, gx * 2.3, gy * 2.3).xyz * 2.0 - 1.0;
        let w = (w1.xy + w2.xy * 0.6) * d.p0.z;
        shaded_n = normalize(vec3f(w.x, 1.0, w.y));
    }

    let alpha = d.color.a * d.p1.z * texel.a;
    if (d.p1.z >= 1.0 && alpha < d.p5.z) {
        discard; // alpha mask for opaque materials (foliage, grates; glTF MASK)
    }

    if ((flags & F_UNLIT) != 0u) {
        if (u32(frame.misc.x) == 3u) {
            // HDR: an unlit surface is a light source — its colour as linear
            // radiance, times Emission (so lamps and signs can bloom).
            let e = select(1.0, d.p1.y, d.p1.y > 0.0);
            return vec4f(pow(max(d.color.rgb * texel.rgb, vec3f(0.0)), vec3f(2.2)) * in.tint * e, alpha);
        }
        return vec4f(d.color.rgb * texel.rgb * in.tint, alpha);
    }

    // Macro, first half: the same albedo map sampled again at about a
    // fifth of the scale (an odd ratio, so the two lattices never line up)
    // and mixed in, so a tile's features no longer recur at one period.
    let macro_on = (flags & F_MACRO) != 0u;
    if (macro_on) {
        let k = MACRO_SECOND;
        var big : vec4f;
        if (triplanar) {
            big = tri_sample(albedo_tex, wp * k, dpx * k, dpy * k, tw, anti, rot_scale);
        } else {
            big = tex_sample(albedo_tex, uv * k, duvx * k, duvy * k, anti, rot_scale);
        }
        texel = vec4f(mix(texel.rgb, big.rgb, d.p5.x), texel.a);
    }

    // Base colour maps are sRGB-encoded; shade in linear space.
    var albedo = d.color.rgb * in.tint * pow(max(texel.rgb, vec3f(0.0)), vec3f(2.2));
    if ((flags & F_SPLAT) != 0u) {
        albedo = mix(d.p3.rgb * pow(max(s_texel.rgb, vec3f(0.0)), vec3f(2.2)), albedo, splat_t);
    }
    // Macro, second half: slow light and dark over the surface.
    var macro_v = 0.0;
    if (macro_on) {
        macro_v = macro_noise(in.world, d.p5.y);
        albedo *= 1.0 + d.p5.x * macro_v;
    }

    var ao = 1.0;
    var rough_tex = 1.0;
    var metal_tex = 1.0;
    if ((flags & F_ARM) != 0u) {
        ao = arm.r;
        rough_tex = arm.g;
        metal_tex = arm.b;
    } else if ((flags & F_ROUGH) != 0u) {
        let ch = u32(d.p1.w);
        rough_tex = select(select(arm.r, arm.g, ch == 1u), arm.b, ch == 2u);
    }
    var metallic = clamp(d.p0.x * metal_tex, 0.0, 1.0);
    var roughness = clamp(d.p0.y * rough_tex, 0.05, 1.0);
    if ((flags & F_SPLAT) != 0u) {
        var s_ao = 1.0;
        var s_rough = 1.0;
        var s_metal = 1.0;
        if ((flags & F_SPLAT_ARM) != 0u) {
            s_ao = s_arm.r;
            s_rough = s_arm.g;
            s_metal = s_arm.b;
        }
        ao = mix(s_ao, ao, splat_t);
        metallic = mix(clamp(d.p4.x * s_metal, 0.0, 1.0), metallic, splat_t);
        roughness = mix(clamp(d.p4.y * s_rough, 0.05, 1.0), roughness, splat_t);
    }
    if (macro_on) {
        // Darker patches a little rougher (grime), lighter a little smoother.
        roughness = clamp(roughness * (1.0 - MACRO_ROUGH * d.p5.x * macro_v), 0.05, 1.0);
    }
    if ((flags & F_SEA) != 0u) {
        // Waves too small to see make it rougher; foam is white and dull.
        roughness = clamp(sqrt(roughness * roughness + sea.rough * 1.2), 0.05, 0.7);
        albedo = mix(albedo, vec3f(0.78, 0.82, 0.84), foam);
        roughness = mix(roughness, 0.85, foam);
    }
    // Traced occlusion: three short rays into the hemisphere over the
    // surface (cosine-weighted, turned per pixel); the ambient light dims by
    // the share of them that something stops.
    if (frame.rt.y > 0.0) {
        var open = 0.0;
        // One ray when a temporal filter will average the frames, else three.
        let rays = select(3, 1, frame.cam_pos.w > 0.0);
        for (var k = 0; k < rays; k++) {
            let a = tr_rand(in.pos.xy, f32(k) * 2.0 + 3.0) * 6.2831853;
            let z = tr_rand(in.pos.xy, f32(k) * 2.0 + 4.0) * 2.0 - 1.0;
            let rr = sqrt(max(1.0 - z * z, 0.0));
            let dir = normalize(n + vec3f(rr * cos(a), rr * sin(a), z) * 0.98);
            open += select(1.0, 0.0, trace_any(in.world + n * 0.03, dir, 0.01, frame.rt.z));
        }
        ao = ao * mix(1.0, open / f32(rays), frame.rt.y);
    }

    // Wet (wgsl.Wet, graded as PTG grades its ground): water in the
    // pores darkens and saturates what is damp (less on metal), and a film
    // glosses it over (more on what faces up); puddles stand on level
    // ground where a broad noise gathers the water: smooth, dark, flat
    // mirrors with a soaked rim and a damp halo round them, ringed by the
    // drops when it rains. ripples tells Post to bend this pixel's mirror
    // image (the sea, and puddles in the rain).
    var ripples = (flags & F_WATER) != 0u;
    var wet = frame.env.w;
    if (wet > 0.0 && (flags & F_WATER) == 0u) {
        wet = wet * sky_open(in.world); // under a roof it is dry
    }
    if (wet > 0.0 && (flags & F_WATER) == 0u) {
        let up = clamp(n.y, 0.0, 1.0);
        let fp = max(length(dwx), length(dwy)); // a pixel's size on the surface
        // At twice the ground's scale (puddles of a few metres on a yard's
        // paving, as PTG's on a roof or a street).
        let pud = puddle_level(in.world * 2.0, fp * 2.0, 1.0 - up, 0.8, 0.0, wet) * smoothstep(0.92, 0.99, up);
        let film = max(wet * (0.5 + 0.5 * up), pud.y * wet);
        albedo = wet_tone(albedo, mix(0.85, 0.1, metallic), film * (0.75 + 0.25 * pud.z));
        albedo = mix(albedo, albedo * vec3f(0.6, 0.58, 0.55), pud.x);
        roughness = mix(mix(roughness, max(roughness * 0.4, 0.1), film), 0.04, pud.x);
        metallic = mix(metallic, 0.0, pud.x);
        shaded_n = normalize(mix(shaded_n, n, pud.x));
        let rain = frame.sun.w;
        if (rain > 0.0 && pud.x > 0.0) {
            let rings = rain_rings(in.world.xz, frame.env.y, fp, min(rain, 1.0)) * pud.x;
            shaded_n = normalize(shaded_n - vec3f(rings.x, 0.0, rings.y) * 0.4);
            ripples = pud.x > 0.5;
        }
    }

    let v = normalize(frame.cam_pos.xyz - in.world);
    let l = normalize(-frame.light_dir.xyz);
    let ndl = max(dot(shaded_n, l), 0.0);
    let sun = max(frame.sun.rgb, vec3f(0.0));
    let cloud_lit = cloud_shadow(in.world); // what the clouds leave of the sun here
    var lo = brdf_spec(shaded_n, v, l, albedo, metallic, roughness, frame.sky_occl.y * d.p6.x) * sun * (shadow_factor(in.world, shaded_n, ndl, in.pos.xy) * cloud_lit);
    if (d.p5.w > 0.0) {
        // A mass of leaves: only the sunward ones are lit, and seen toward
        // the sun the shaded ones glow with what comes through them
        // (Material.Canopy).
        let vl = dot(v, l);
        lo = lo * mix(1.0, 0.5 + 0.5 * vl, d.p5.w);
        lo = lo + d.p5.w * d.p6.z * albedo / PI * sun * max(-dot(shaded_n, l), 0.0) * (0.5 - 0.5 * vl);
    }

    // The point and spot lights that reach here: those on the list of this
    // pixel's cluster, in the frame's order. A frame without lights says so
    // in frame.cloud_sun.w, and its pixels compute and read nothing of this.
    var cell = 0u;
    if (frame.cloud_sun.w > 0.5) {
        cell = cluster_cell(in.world);
        let first = clusters.place.x + (cell & CLUSTER_OFFSET);
        let count = min((cell >> 22u) & 0x1ffu, min(clusters.grid.w, CLUSTER_LIST_MAX));
        for (var k = 0u; k < count; k = k + 1u) {
            let i = clusters.data[first + k]; // the light's number in the frame
            let li = lights.all[i];
            let dv = li.pos_range.xyz - in.world;
            let dist = length(dv);
            if (dist >= li.pos_range.w) {
                continue;
            }
            let ld = dv / max(dist, 1e-4);
            // Godot-style windowed inverse-square: a smooth cutoff at Range
            // multiplying a bounded 1/(1+d^2) falloff.
            var att = light_window(dist * dist, li.pos_range.w * li.pos_range.w, 0.0);
            if (li.params.w > 0.0) {
                // PointLight.Decay: Godot's omni falloff, window · d^−decay, at
                // π times the energy (Godot's light scale, so brdf's 1/π cancels).
                let q = dist * dist / (li.pos_range.w * li.pos_range.w);
                let w = max(1.0 - q * q, 0.0);
                att = w * w * pow(max(dist, 1e-4), -li.params.w) * PI;
            }
            if (li.color.w > 0.5) {
                let cd = dot(-ld, li.dir_cos.xyz);
                att = att * smoothstep(li.dir_cos.w, li.params.x, cd);
            }
            if (att <= 0.0) {
                continue;
            }
            if ((u32(frame.rt.x) & 2u) != 0u) {
                // Traced: a ray to the light, for any light that reaches here
                // and faces the surface. With a temporal filter behind it the
                // ray goes to a point of a small disc at the light, so the
                // shadow's edge is soft.
                // (A light too faint here to show against the ambient light is not
                // worth a ray: it stays unshadowed.)
                let faint = 0.001 + 0.03 * max(frame.ambient.r, max(frame.ambient.g, frame.ambient.b));
                if (dot(shaded_n, ld) > 0.0 && att * max(li.color.r, max(li.color.g, li.color.b)) > faint) {
                    var to = dv;
                    if (frame.cam_pos.w > 0.0) {
                        let side = normalize(cross(ld, select(vec3f(0.0, 1.0, 0.0), vec3f(1.0, 0.0, 0.0), abs(ld.y) > 0.9)));
                        let o = vogel(i32(tr_rand(in.pos.xy, f32(i) * 2.0 + 20.0) * 16.0), 16, tr_rand(in.pos.xy, f32(i) * 2.0 + 21.0) * 6.2831853) * 0.15;
                        to = dv + side * o.x + cross(ld, side) * o.y;
                    }
                    let tl = length(to);
                    if (trace_any(in.world + n * 0.03, to / tl, 0.01, tl - 0.05)) {
                        continue;
                    }
                }
            } else if (li.params.y > 0.5) {
                att = att * spot_shadow(li, in.world, shaded_n, dist, in.pos.xy);
            }
            lo = lo + brdf(shaded_n, v, ld, albedo, metallic, roughness) * li.color.rgb * att;
        }
    }

    var open = 1.0;
    if (frame.sky_light.r + frame.sky_light.g + frame.sky_light.b > 0.0 || frame.sheen.x > 0.0) {
        open = sky_open_ring(in.world, n, frame.sky_occl.x, 0.5);
    }
    var amb = ambient_light(shaded_n, l) + sky_light(open, shaded_n) * sky_view(in.world, n);
    if (probes.head.x > 0u) {
        // Baked indirect light (Renderer3D.SetProbes): inside a probe volume
        // it stands in for the frame's ambient term, and fades into it
        // past the volume's faces.
        amb = probe_light(in.world, shaded_n, amb);
    }
    var c = albedo * amb * ao + lo;
    // GlowSkyLight: a hazy sky is far brighter low round the sun than
    // overhead, so a wall or a hedge turned toward the sun's azimuth takes
    // more of the sky's light than the even half sky_light gives it, in
    // shade too. A cosine to the sun's horizontal direction, on the
    // vertical part of the face only (the ground's share is in SkyLight),
    // hidden by what the sheen's trace found in the way.
    if (frame.glow.x > 0.0 && d.p6.y > 0.0 && dot(l.xz, l.xz) > 1e-6) {
        let gh = normalize(vec3f(l.x, 0.0, l.z));
        let facing = max(dot(shaded_n, gh), 0.0) * (1.0 - abs(clamp(shaded_n.y, -1.0, 1.0)));
        if (facing > 0.0) {
            c = c + albedo * max(frame.sun.rgb, vec3f(0.0)) * (frame.glow.x * d.p6.y * (1.0 - metallic) * facing * ao * sheen_vis(in.pos.xy));
        }
    }
    // One bounce: the light Post's bounce pass traced for this place on
    // screen last frame (a quarter of the resolution, read smoothly), times
    // this surface's colour. A bake holds that bounce already (the sun's
    // and the sky's light off what the trace scene holds, and the bounces
    // after it), so where the indirect light is baked this is not added a
    // second time: it comes in across a volume's fade as the bake goes out.
    if ((u32(frame.rt.x) & 4u) != 0u && frame.view.x > 0.0) {
        var unbaked = 1.0;
        if (probes.head.x > 0u) { unbaked = 1.0 - probe_share(in.world); }
        c = c + albedo * textureSampleLevel(bounce_tex, samp, in.pos.xy / frame.view.xy, 0.0).rgb * ((1.0 - metallic) * unbaked);
    }
    if ((flags & F_SEA) != 0u) {
        // Light that has come through the water: most through a crest with
        // the sun behind it.
        let through = pow(max(dot(v, normalize(vec3f(-l.x, 0.15, -l.z))), 0.0), 3.0) * clamp(sea.crest + 0.35, 0.0, 1.0);
        let teal = vec3f(0.02, 0.20, 0.19);
        c = c + teal * (sun * (cloud_lit * (0.05 + 0.5 * through) * max(l.y, 0.0)) + frame.ambient.rgb * 0.15) * d.p1.y * (1.0 - foam);
    }
    var mirror = 0.0; // how much of a sharp reflection this pixel shows
    // The sky reflected: what the surface mirrors of the environment, by
    // Fresnel (strong at grazing angles and on metal), sharp when glossy
    // and smeared toward the sky's average when rough, dimmed in crevices.
    if (frame.env.x > 0.0) {
        let nv = max(dot(shaded_n, v), 0.0);
        let f0 = mix(vec3f(0.04), albedo, metallic);
        let fres = fresnel_schlick(f0, max(vec3f(1.0 - roughness), f0), nv);
        let r = reflect(-v, shaded_n);
        let blur = roughness * roughness;
        var avg = (frame.sky_top.rgb + frame.sky_horizon.rgb * 2.0) * (1.0 / 3.0) * 0.8;
        // GroundReflection: a rough face mirrors the hemisphere it faces,
        // the ground's share (sky_env below the horizon) growing as it
        // turns down.
        let gr = frame.sky_occl.z;
        if (gr > 0.0) {
            let up = 0.5 + 0.5 * clamp(shaded_n.y, -1.0, 1.0);
            avg = mix(avg, mix(frame.sky_horizon.rgb * frame.sky_occl.w, avg, up), gr);
        }
        // SkySheen: the bright sky round the sun stays in a rough
        // reflection as a broad lobe toward the sun (the sky's average
        // alone loses it), so shaded ground at a grazing angle shines
        // toward the sun. Not the sun's own specular: the sun's shadow
        // does not take it; a roof overhead does (the sky map's ring), or
        // with SkySheenReach what stands near the point toward the glow.
        if (frame.sheen.x > 0.0) {
            let toward = normalize(r + l); // between the mirror direction and the sun: where the sheen comes from
            var seen = sheen_open(in.world, toward, open);
            if (frame.sheen.w > 0.0 && frame.view.x > 0.0) {
                seen = seen * sheen_vis(in.pos.xy);
            }
            // A face turned from the sun cannot see the low sky round it.
            let facing = smoothstep(-0.3, 0.3, dot(shaded_n, l));
            let glow = sun * (frame.sheen.x * hg_sr(dot(r, l), frame.sheen.y) * seen * facing * smoothstep(-0.05, 0.05, r.y));
            avg = avg + glow;
        }
        let env_c = mix(sky_env(r, l), avg, clamp(blur * 1.6, 0.0, 1.0));
        c = c + env_c * fres * ao * frame.env.x * (1.0 - 0.5 * blur);
        mirror = dot(fres, vec3f(1.0 / 3.0)) * ao * frame.env.x * (1.0 - 0.5 * blur) * (1.0 - clamp(blur * 1.6, 0.0, 1.0));
    }
    if ((flags & F_EMISSIVE) != 0u) {
        c = c + pow(max(emis.rgb, vec3f(0.0)), vec3f(2.2)) * d.p1.y;
    } else if (d.p1.y > 0.0 && (flags & F_SEA) == 0u) {
        c = c + albedo * d.p1.y;
    }
    if (frame.cloud_sun.w > 1.5) {
        // LightClusterConfig.Heat: how full this pixel's list is.
        return vec4f(cluster_heat((cell >> 22u) & 0x1ffu, clusters.grid.w, (cell & CLUSTER_OVERFLOW) != 0u), 1.0);
    }
    c = apply_fog(c, in.world);
    if (u32(frame.misc.x) == 3u) {
        // HDR: linear radiance out, for render.Post to expose, tone map and encode.
        // With scene reflections on, an opaque pixel's alpha says how mirror-like
        // it is (1 = not at all), for Post to trace.
        var a = alpha;
        if (frame.env.z > 0.0 && alpha >= 0.999) {
            a = 1.0 - clamp(mirror * frame.env.z, 0.0, 0.98);
            if (ripples) { a = -a; } // a negative alpha: a mirror that ripples
        }
        return vec4f(max(c * frame.ambient.w, vec3f(0.0)), a);
    }
    c = tonemap(c * frame.ambient.w);
    c = pow(max(c, vec3f(0.0)), vec3f(1.0 / 2.2));
    return vec4f(c, alpha);
}` + skinCommonWGSL + `
// Skinned twin of vs (GPU skinning, gpuskin.go): the joint palette deforms
// position, normal AND tangent in mesh space, then the per-draw model
// matrix places the result. Everything downstream — normal mapping,
// triplanar, lights, fog — is the shared fragment stage.
@vertex
fn vs_skin(@location(0) pos : vec3f, @location(1) normal : vec3f, @location(2) uv : vec2f,
           @location(3) tangent : vec4f,
           @location(4) joints : vec4<u32>, @location(5) weights : vec4f,
           @location(6) color : vec4f,
           @builtin(instance_index) iid : u32) -> VSOut {
    let s = skin_matrix(` + matSkinBase + `, joints, weights);
    let m = inst_model(insts[iid]);
    let world = m * vec4f((s * vec4f(pos, 1.0)).xyz, 1.0);
    var out : VSOut;
    out.pos = frame.view_proj * world;
    out.world = world.xyz;
    out.normal = (m * vec4f(skin_dir((s * vec4f(normal, 0.0)).xyz), 0.0)).xyz;
    out.uv = uv;
    out.tangent = vec4f((m * vec4f(skin_dir((s * vec4f(tangent.xyz, 0.0)).xyz), 0.0)).xyz, tangent.w);
    out.mat_id = insts[iid].mat;
    out.tint = vertex_tint(color);
    return out;
}`
