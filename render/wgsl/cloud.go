package wgsl

// CloudGeom is the cloud layer's uniforms and geometry: a shell between
// two altitudes round a planet, so clouds sink toward the horizon as they
// do in a real sky, and the part of a view ray that lies inside it. The
// host declares `CL : CloudU` (a uniform). No dependencies.
//
// The world is y up with the ground at CL.misc.y; the planet's centre is
// straight below the eye. Altitudes are worked out from differences, never
// from the planet's radius directly, so 32-bit floats hold them to well
// under a metre.
const CloudGeom = `
// ---- gfx/render/wgsl: CloudGeom ----------------------------------------
struct CloudU {
    prev_vp : mat4x4f, // last frame's view-projection, for the history
    eye : vec4f,       // xyz the eye, w its altitude over the ground
    layer : vec4f,     // x base and y top altitude, z the planet's radius, w extinction per metre of full cloud
    sun_dir : vec4f,   // xyz toward the sun, w the sunlight's gain
    sun : vec4f,       // rgb the sun's radiance
    amb_top : vec4f,   // rgb the sky's light on a cloud from above, w coverage 0…1
    amb_bot : vec4f,   // rgb the ground's light on it from below, w kind 0 stratus … 1 cumulus
    scale : vec4f,     // the repeat (m) of x the shape noise, y the detail noise, z the weather map; w detail strength
    wind : vec4f,      // xyz how far the wind has carried the noise (m), w visibility (m)
    march : vec4f,     // x view steps, y light steps, z how far clouds are drawn (m), w the frame's number
    size : vec4f,      // xy the cloud target's size, zw which texel of each 2×2 block is marched this frame
    misc : vec4f,      // x 1 when there is a history, y the ground's y, z the light march's first step (m), w how far the detail has risen (m)
    shadow : vec4f,    // the ground shadow map: xy the x and z of its corner, z its side (m)
};
struct ClSeg { t0 : f32, t1 : f32, hit : bool };
// Where a ray from altitude h0, climbing dy per unit length, is at altitude
// H over a planet of radius R: x the nearer and y the farther distance, z 1
// when it gets there at all (either may be behind the eye).
fn cl_roots(h0 : f32, dy : f32, H : f32, R : f32) -> vec3f {
    let c = (h0 - H) * (2.0 * R + h0 + H);
    let b = (R + h0) * dy;
    let disc = b * b - c;
    if (disc < 0.0) { return vec3f(0.0); }
    let s = sqrt(disc);
    let q = -(b + select(-s, s, b >= 0.0));
    var r = q;
    if (abs(q) > 1e-6) { r = c / q; }
    return vec3f(min(q, r), max(q, r), 1.0);
}
// The part of a ray from the eye that lies in the cloud layer, for a
// direction climbing dy per unit length. From below the layer the ground
// hides what lies under the horizon.
fn cl_segment(dy : f32) -> ClSeg {
    let h0 = max(CL.eye.w, 1.0);
    let R = CL.layer.z;
    let rb = cl_roots(h0, dy, CL.layer.x, R);
    let rt = cl_roots(h0, dy, CL.layer.y, R);
    var s = ClSeg(0.0, 0.0, false);
    if (h0 < CL.layer.x) {
        let rg = cl_roots(h0, dy, 0.0, R);
        if (rg.z > 0.5 && rg.y > 0.0) { return s; }
        s.t0 = rb.y;
        s.t1 = rt.y;
    } else if (h0 <= CL.layer.y) {
        s.t1 = rt.y;
        if (rb.z > 0.5 && rb.x > 0.0) { s.t1 = rb.x; }
    } else {
        if (rt.z < 0.5 || rt.x <= 0.0) { return s; }
        s.t0 = rt.x;
        s.t1 = rt.y;
        if (rb.z > 0.5 && rb.x > 0.0) { s.t1 = rb.x; }
    }
    s.hit = s.t1 > s.t0;
    return s;
}
`

// CloudVolume is the cloud itself: where there is cloud and how dense, how
// the sun and the sky light it, and the march of a view ray through it.
// Needs CloudGeom and Light. The host declares the noise it reads:
//
//	cl_shape   : texture_3d<f32>  r Perlin-Worley, gba Worley at three sizes
//	cl_detail  : texture_3d<f32>  rgb Worley at three sizes
//	cl_weather : texture_2d<f32>  r and g cover, b kind
//	cl_samp    : sampler          linear, repeating
//
// The model is the one Schneider described for Horizon Zero Dawn (a
// weather map says where clouds stand, a low-frequency volume gives them
// their shape, a high-frequency one erodes their edges) with Hillaire's
// energy-conserving integration and a sum of octaves for the light
// scattered more than once (Wrenninge). Every loop has a fixed bound.
const CloudVolume = `
// ---- gfx/render/wgsl: CloudVolume --------------------------------------
// The altitude of a point over the ground.
fn cl_alt(p : vec3f) -> f32 {
    let y = p.y - CL.misc.y;
    let d = p.xz - CL.eye.xz;
    let dd = dot(d, d);
    let ry = CL.layer.z + y;
    return y + dd / (sqrt(dd + ry * ry) + ry);
}
// v's place between lo and hi, 0…1.
fn cl_remap(v : f32, lo : f32, hi : f32) -> f32 {
    return clamp((v - lo) / max(hi - lo, 1e-4), 0.0, 1.0);
}
// How much cloud a kind has at a height in the layer (hf 0 base … 1 top):
// a stratus is a thin sheet low in it, a stratocumulus a thicker one, a
// cumulus a heap. A heap is a dome, not a slab: it reaches the height
// tall (0…1 of the layer) only in its middle and is low at its rim, it
// thickens gradually above its base, and its base stands lift above the
// layer's (each cloud's own).
fn cl_profile(hf : f32, kind : f32, tall : f32, lift : f32) -> f32 {
    let st = smoothstep(0.0, 0.07, hf) * (1.0 - smoothstep(0.12, 0.25, hf));
    let sc = smoothstep(0.0, 0.12, hf) * (1.0 - smoothstep(0.35, 0.60, hf));
    let h = (hf - lift) / max(tall, 0.05);
    let cu = smoothstep(0.0, 0.22, h) * (1.0 - smoothstep(0.45, 1.0, h));
    return mix(mix(st, sc, clamp(kind * 2.0, 0.0, 1.0)), cu, clamp(kind * 2.0 - 1.0, 0.0, 1.0));
}
// The cloud's broad shape at p (alt its altitude), 0…1: the weather map's
// cover and kind, the height profile, and the shape noise cut by them.
fn cl_base(p : vec3f, alt : f32) -> f32 {
    let hf = (alt - CL.layer.x) / (CL.layer.y - CL.layer.x);
    if (hf <= 0.0 || hf >= 1.0) { return 0.0; }
    let q = p.xz + CL.wind.xz;
    // The map twice, at two sizes: its repeat does not show.
    let w1 = textureSampleLevel(cl_weather, cl_samp, q / CL.scale.z, 0.0);
    let w2 = textureSampleLevel(cl_weather, cl_samp, q.yx / (CL.scale.z * 3.3) + vec2f(0.37, 0.61), 0.0);
    let wn = mix(w1.r, w2.g, 0.4);
    let edge = wn - (1.1 - 1.2 * CL.amb_top.w);
    let cov = clamp(edge / 0.3, 0.0, 1.0);
    if (cov <= 0.0) { return 0.0; }
    // How high this cloud heaps: more the deeper into it, and each cloud
    // differently (the map's second reading varies over many clouds).
    // The map a third time, small, heaps towers on it: a cloud is about
    // as tall as its lumps are wide.
    let w3 = textureSampleLevel(cl_weather, cl_samp, q / (CL.scale.z * 0.1925) + vec2f(0.13, 0.71), 0.0);
    let tall = mix(0.2, 1.0, pow(clamp(edge / 0.35, 0.0, 1.0), 0.6)) * mix(0.6, 1.0, w2.r)
        * mix(0.4, 1.0, smoothstep(0.3, 0.7, w3.g));
    let prof = cl_profile(hf, clamp(CL.amb_bot.w + (w1.b - 0.5) * 0.4, 0.0, 1.0), tall, 0.1 * w2.b);
    if (prof <= 0.0) { return 0.0; }
    let s = textureSampleLevel(cl_shape, cl_samp, (vec3f(p.x, alt, p.z) + CL.wind.xyz) / CL.scale.x, 0.0);
    let b = cl_remap(s.r, dot(s.gba, vec3f(0.625, 0.25, 0.125)) - 1.0, 1.0);
    // The cover cuts the noise: under a scattered sky only its lumps stand
    // (separate clouds with shapes of their own), under an overcast all of
    // it does.
    let carve = mix(0.62, 1.0, smoothstep(0.7, 1.0, CL.amb_top.w));
    return cl_remap(b * prof, 1.0 - cov * carve, 1.0) * cov;
}
// The shape with its edges eroded by the detail noise: wisps low in the
// cloud, billows toward its top. dist is how far away the point is seen
// from: far cloud keeps its smooth edge (the detail would only alias).
fn cl_erode(d : f32, p : vec3f, alt : f32, dist : f32) -> f32 {
    let fade = 1.0 - smoothstep(25000.0, 70000.0, dist);
    if (d <= 0.0 || fade <= 0.0) { return d; }
    let hf = (alt - CL.layer.x) / (CL.layer.y - CL.layer.x);
    let dp = (vec3f(p.x, alt - CL.misc.w, p.z) + CL.wind.xyz) / CL.scale.y;
    let n = textureSampleLevel(cl_detail, cl_samp, dp, 0.0).rgb;
    let f = dot(n, vec3f(0.625, 0.25, 0.125));
    let m = mix(f, 1.0 - f, clamp(hf * 5.0, 0.0, 1.0));
    // The base is eaten deepest: it hangs in wisps, not on a plane.
    let deep = mix(1.7, 1.0, smoothstep(0.0, 0.3, hf));
    return cl_remap(d, min(m * CL.scale.w * fade * deep, 0.95), 1.0);
}
// The optical depth of cloud between p and the sun: n steps, each longer
// than the last, so nearby cloud is resolved finely and the march still
// reaches deep. The first steps keep the detail (it mottles a cloud with
// light and shade).
fn cl_sun_depth(p : vec3f, n : i32) -> f32 {
    var od = 0.0;
    var s = 0.0;
    var st = CL.misc.z;
    for (var i = 0; i < 8; i++) {
        if (i >= n) { break; }
        let q = p + CL.sun_dir.xyz * (s + 0.5 * st);
        let alt = cl_alt(q);
        var d = cl_base(q, alt);
        if (i < 3) { d = cl_erode(d, q, alt, 0.0); }
        od += d * st;
        s += st;
        st *= 1.7;
    }
    return od * CL.layer.w;
}
// What is left of the sunlight at a point on the ground (its x and z)
// under the layer: 1 in the open, 0 under thick cloud. Sixteen samples of
// the broad shape along the ray to the sun.
fn cl_ground_light(xz : vec2f) -> f32 {
    let sy = CL.sun_dir.y;
    if (sy <= 0.02) { return 1.0; }
    let g = vec3f(xz.x, CL.misc.y, xz.y);
    let t0 = CL.layer.x / sy;
    let st = (CL.layer.y - CL.layer.x) / sy / 16.0;
    var od = 0.0;
    for (var i = 0; i < 16; i++) {
        let q = g + CL.sun_dir.xyz * (t0 + (f32(i) + 0.5) * st);
        od += cl_base(q, cl_alt(q));
    }
    return exp(-od * st * CL.layer.w);
}
// The distance to the cloud a ray saw, weighted by what each step showed
// (cl_march sets it; the layer's near edge when the ray met no cloud).
var<private> cl_dist : f32 = 0.0;
// March the ray ro + rd·t through the layer as far as tmax (what the scene
// has standing in it; pass a large number for open sky). jitter 0…1 slides
// the steps, for a filter over frames to average. Returns the light the
// cloud sends toward the eye in rgb and what is left of the light from
// behind it in a.
fn cl_march(ro : vec3f, rd : vec3f, tmax : f32, jitter : f32) -> vec4f {
    cl_dist = 0.0;
    let seg = cl_segment(rd.y);
    if (!seg.hit) { return vec4f(0.0, 0.0, 0.0, 1.0); }
    cl_dist = seg.t0;
    var t1 = min(seg.t1, CL.march.z);
    // Scenery nearer than the layer hides the cloud outright, which the
    // composite sees to pixel by pixel; scenery standing in the layer ends
    // the march.
    if (tmax > seg.t0) { t1 = min(t1, tmax); }
    if (t1 <= seg.t0) { return vec4f(0.0, 0.0, 0.0, 1.0); }
    let n = clamp(i32(CL.march.x), 8, 256);
    let nl = clamp(i32(CL.march.y), 1, 8);
    let min_step = (CL.layer.y - CL.layer.x) / (0.5 * f32(n));
    let mu = dot(rd, CL.sun_dir.xyz);
    // Light scattered once keeps the droplets' forward lobe; each further
    // bounce is flatter, reaches deeper and keeps most of its energy.
    var ph : array<f32, 5>;
    var g = 1.0;
    for (var k = 0; k < 5; k++) {
        ph[k] = mix(hg_phase(mu, -0.25 * g), hg_phase(mu, 0.8 * g), 0.6);
        g *= 0.5;
    }
    var T = 1.0;
    var acc = vec3f(0.0);
    var wsum = 0.0;
    var dsum = 0.0;
    var t = seg.t0 + jitter * max(min_step, seg.t0 * 0.006);
    for (var i = 0; i < 256; i++) {
        if (i >= n || t >= t1 || T < 0.01) { break; }
        // The step grows with distance: about as many samples at every
        // view angle, and no finer than a pixel can show.
        let dt = max(min_step, t * 0.006);
        let p = ro + rd * t;
        let alt = cl_alt(p);
        let base = cl_base(p, alt);
        if (base <= 0.0) { t += dt * 1.6; continue; }
        let d = cl_erode(base, p, alt, t) * (1.0 - smoothstep(0.7 * CL.march.z, CL.march.z, t));
        if (d > 0.001) {
            let hf = clamp((alt - CL.layer.x) / (CL.layer.y - CL.layer.x), 0.0, 1.0);
            let od = cl_sun_depth(p, nl);
            var s = 0.0;
            var a = 1.0;
            var b = 1.0;
            for (var k = 0; k < 5; k++) {
                s += a * ph[k] * exp(-od * b);
                a *= 0.6;
                b *= 0.3;
            }
            // The sky lights a cloud from above and the ground from below,
            // each fading toward the far side.
            let amb = 0.5 * (CL.amb_top.rgb * mix(0.3, 1.0, hf) + CL.amb_bot.rgb * mix(1.0, 0.3, hf));
            let src = CL.sun.rgb * (CL.sun_dir.w * s) + amb;
            let ts = exp(-d * CL.layer.w * dt);
            let w = T * (1.0 - ts);
            acc += w * src;
            dsum += w * t;
            wsum += w;
            T *= ts;
        }
        t += dt;
    }
    if (T < 0.01) { T = 0.0; }
    if (wsum > 0.0) { cl_dist = dsum / wsum; }
    return vec4f(acc, T);
}
`

// CloudShadow reads the clouds' ground shadow map (render.CloudShadowMap):
// what the clouds leave of the sunlight at a point. It reads the texels
// itself, so it needs no sampler and works in a vertex stage. No
// dependencies.
const CloudShadow = `
// ---- gfx/render/wgsl: CloudShadow --------------------------------------
// The sunlight left at world point p, 0…1. m is the map's place (xy the x
// and z of its corner, z its side in metres, w how dark a full shadow is;
// 0: no map) and s the sun's (xy how far toward the sun a metre of height
// moves a point's place in the map, z the ground's y). The shadow fades
// out toward the map's edge.
fn cloud_shadow_at(t : texture_2d<f32>, p : vec3f, m : vec4f, s : vec4f) -> f32 {
    if (m.w <= 0.0) { return 1.0; }
    let g = p.xz - s.xy * max(p.y - s.z, 0.0);
    let uv = (g - m.xy) / m.z;
    let e = max(abs(uv.x - 0.5), abs(uv.y - 0.5));
    if (e >= 0.5) { return 1.0; }
    let dims = vec2f(textureDimensions(t));
    let x = uv * dims - 0.5;
    let f = fract(x);
    let i0 = vec2i(floor(x));
    let hi = vec2i(dims) - 1;
    let a = textureLoad(t, clamp(i0, vec2i(0), hi), 0).r;
    let b = textureLoad(t, clamp(i0 + vec2i(1, 0), vec2i(0), hi), 0).r;
    let c = textureLoad(t, clamp(i0 + vec2i(0, 1), vec2i(0), hi), 0).r;
    let d = textureLoad(t, clamp(i0 + vec2i(1, 1), vec2i(0), hi), 0).r;
    let v = mix(mix(a, b, f.x), mix(c, d, f.x), f.y);
    return mix(1.0, v, m.w * (1.0 - smoothstep(0.42, 0.5, e)));
}
`

// CloudNoise builds the noise volumes the clouds read: tileable gradient
// (Perlin) and cellular (Worley) noise and their sums over octaves, in the
// unit cube. No dependencies.
const CloudNoise = `
// ---- gfx/render/wgsl: CloudNoise ---------------------------------------
fn cn_hash3(p : vec3f) -> vec3f {
    var q = fract(p * vec3f(0.1031, 0.1030, 0.0973));
    q += dot(q, q.yxz + 33.33);
    return fract((q.xxy + q.yxx) * q.zyx);
}
// Cellular noise in 0…1, bright at the cells' middles: freq cells across
// the unit cube, wrapping.
fn cn_worley(p : vec3f, freq : f32) -> f32 {
    let q = p * freq;
    let c = floor(q);
    let f = q - c;
    var best = 1e9;
    for (var k = 0; k < 27; k++) {
        let o = vec3f(f32(k % 3), f32((k / 3) % 3), f32(k / 9)) - 1.0;
        let cell = c + o;
        let w = cell - freq * floor(cell / freq);
        let pt = o + cn_hash3(w + vec3f(freq * 7.0)) - f;
        best = min(best, dot(pt, pt));
    }
    return 1.0 - min(sqrt(best), 1.0);
}
fn cn_worley_fbm(p : vec3f, freq : f32) -> f32 {
    return cn_worley(p, freq) * 0.625 + cn_worley(p, freq * 2.0) * 0.25 + cn_worley(p, freq * 4.0) * 0.125;
}
fn cn_grad(cell : vec3f, freq : f32) -> vec3f {
    let w = cell - freq * floor(cell / freq);
    return cn_hash3(w + vec3f(freq * 3.0 + 11.0)) * 2.0 - 1.0;
}
// Gradient noise in about −1…1, freq cells across the unit cube, wrapping.
fn cn_perlin(p : vec3f, freq : f32) -> f32 {
    let q = p * freq;
    let c = floor(q);
    let f = q - c;
    let u = f * f * f * (f * (f * 6.0 - 15.0) + 10.0);
    var v : array<f32, 8>;
    for (var k = 0; k < 8; k++) {
        let o = vec3f(f32(k & 1), f32((k >> 1) & 1), f32(k >> 2));
        v[k] = dot(cn_grad(c + o, freq), f - o);
    }
    let x0 = mix(v[0], v[1], u.x);
    let x1 = mix(v[2], v[3], u.x);
    let x2 = mix(v[4], v[5], u.x);
    let x3 = mix(v[6], v[7], u.x);
    return mix(mix(x0, x1, u.y), mix(x2, x3, u.y), u.z) * 1.6;
}
// Gradient noise summed over octaves, 0…1.
fn cn_perlin_fbm(p : vec3f, freq : f32, octaves : i32) -> f32 {
    var sum = 0.0;
    var amp = 0.5;
    var fr = freq;
    var norm = 0.0;
    for (var i = 0; i < 8; i++) {
        if (i >= octaves) { break; }
        sum += amp * cn_perlin(p, fr);
        norm += amp;
        amp *= 0.5;
        fr *= 2.0;
    }
    return clamp(0.5 + 0.5 * sum / norm, 0.0, 1.0);
}
`
