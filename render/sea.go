package render

import (
	"fmt"
	"math"
	"strings"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Sea is open water with waves (Material.Sea): the surface itself moves, not
// only its normal, and a ship may ride it, since At gives the same surface to
// the CPU. It is a sum of trochoidal (Gerstner) waves on deep water, spread
// about a heading.
//
// The material's mesh is a level grid at height 0, its U the distance between
// its vertices there in metres: waves too short for the grid are left to the
// normals, so a grid may be coarse far off (SeaGrid makes one). Albedo is a
// foam texture (white on black, tiling), Normal a wave map for the finest
// ripples, Color the water's own colour from above, Emission how much light
// comes through the crests.
//
// A hull may lie in it, at the origin with its bow toward +X. The water does
// not enter it, and breaks and trails along it as it makes way. The hull is
// what stays put: move the water past it with Drift.
type Sea struct {
	Height  float32 // significant wave height, crest to trough, in metres
	Length  float32 // of the dominant wave, in metres (0 = from Height)
	Heading float32 // the way the waves travel, radians from +X toward +Z
	Choppy  float32 // how sharp the crests are, 0…1
	Foam    float32 // how readily crests break, 0…1

	DriftX, DriftZ float32 // how far the water has gone past, toward -X and -Z

	HullLength, HullBeam float32 // of the hull at the waterline, 0 for none
	HullX                float32 // where its middle is, if not at the origin
	Speed                float32 // of the hull through the water, m/s

	// Cut takes the water away on the hull's +Z side, for CutHalf each way
	// of CutX along it, so that a cutaway can be seen into.
	CutX, CutHalf float32
	// CutWide is how far out from the middle line it does so, so that beyond
	// the cut there is sea again. Negative, the cut is on the -Z side. 0 is
	// the +Z side as far as the sea goes.
	CutWide float32
}

// seaWaves are the waves that make it up, against the dominant one.
var seaWaves = [...]struct{ length, amp, turn, phase float32 }{
	{1.35, 0.55, 0.12, 0.3}, {1.00, 1.00, -0.14, 2.1}, {0.77, 0.72, 0.45, 4.4}, {0.61, 0.50, -0.58, 1.2},
	{0.46, 0.36, 0.28, 5.3}, {0.33, 0.26, -0.92, 3.6}, {0.24, 0.19, 1.05, 0.9}, {0.17, 0.135, -0.38, 2.8},
	{0.12, 0.10, 1.35, 5.9}, {0.085, 0.07, -1.30, 4.0}, {0.06, 0.05, 0.72, 1.7}, {0.042, 0.036, -1.75, 3.1},
}

// seaNorm makes the waves' significant height (4 times the surface's standard
// deviation) 1.
var seaNorm = func() float32 {
	sum := 0.0
	for _, w := range seaWaves {
		sum += float64(w.amp*w.amp) / 2
	}
	return float32(1 / (4 * math.Sqrt(sum)))
}()

const seaGravity = 9.81

// peak is the dominant wave's length: for a wind sea about 22 heights.
func (s *Sea) peak() float32 {
	if s.Length > 0 {
		return s.Length
	}
	return max(s.Height*22, 6)
}

// sum adds the waves up at a place in the water: how far it is displaced, and
// the surface's slopes.
func (s *Sea) sum(x, z, t float32) (d core.Vec3, sx, sz float32) {
	peak := s.peak()
	for _, w := range seaWaves {
		k := 2 * math32.Pi / (peak * w.length)
		a := s.Height * seaNorm * w.amp
		dz, dx := math32.Sincos(s.Heading + w.turn)
		sn, cs := math32.Sincos(k*(dx*x+dz*z) - math32.Sqrt(seaGravity*k)*t + w.phase)
		d.X += dx * s.Choppy * a * cs
		d.Z += dz * s.Choppy * a * cs
		d.Y += a * sn
		sx += dx * k * a * cs
		sz += dz * k * a * cs
	}
	return d, sx, sz
}

// At is the water's height over a place in the scene at a time, and its
// normal there.
func (s *Sea) At(x, z, t float32) (y float32, normal core.Vec3) {
	// The waves carry the water sideways too: find what came here.
	px, pz := x+s.DriftX, z+s.DriftZ
	qx, qz := px, pz
	var d core.Vec3
	var sx, sz float32
	for range 4 {
		d, sx, sz = s.sum(qx, qz, t)
		qx, qz = px-d.X, pz-d.Z
	}
	return d.Y, core.V3(-sx, 1, -sz).Normalize()
}

// SeaGrid is a mesh for a Sea: a square grid, half wide each way, whose lines
// are fine apart round the origin and draw apart toward its edges.
func SeaGrid(half, fine float32, n int) ([]Vertex3D, []uint32) {
	// x(t) = a t + (half-a) t^5 for t in -1…1, with the spacing at 0 fine.
	a := fine * float32(n) / 2
	line := func(i int) (x, step float32) {
		t := float32(i)/float32(n)*2 - 1
		t4 := t * t * t * t
		return a*t + (half-a)*t4*t, (a + 5*(half-a)*t4) * 2 / float32(n)
	}
	verts := make([]Vertex3D, 0, (n+1)*(n+1))
	for j := 0; j <= n; j++ {
		z, sz := line(j)
		for i := 0; i <= n; i++ {
			x, sx := line(i)
			verts = append(verts, Vertex3D{Pos: core.V3(x, 0, z), Normal: core.V3(0, 1, 0), Tan: core.V4(1, 0, 0, 1), U: max(sx, sz)})
		}
	}
	idx := make([]uint32, 0, n*n*6)
	for j := range uint32(n) {
		for i := range uint32(n) {
			k := j*uint32(n+1) + i
			idx = append(idx, k, k+uint32(n)+1, k+1, k+1, k+uint32(n)+1, k+uint32(n)+2)
		}
	}
	return verts, idx
}

// seaWGSL is the same sum for the GPU, and what is drawn on top of it. A
// draw's parameters that a sea has no use for carry its own: p2 height,
// length, heading, choppiness; p3 drift, speed, foam; p4 the hull's half
// length and half beam, the cut's middle, the hull's; p5.x the cut's half
// length, p5.y how wide it is and on which side.
var seaWGSL = func() string {
	var b strings.Builder
	fmt.Fprintf(&b, "const SEA_WAVES = array<vec4f, %d>(\n", len(seaWaves))
	for _, w := range seaWaves {
		fmt.Fprintf(&b, "    vec4f(%v, %v, %v, %v),\n", w.length, w.amp*seaNorm, w.turn, w.phase)
	}
	b.WriteString(");\n")
	return b.String() + fmt.Sprintf("const SEA_COUNT = %d;\n", len(seaWaves)) + `
const F_SEA = 4096u;
struct SeaSum { d : vec3f, slope : vec2f, fold : f32, lost : f32 }
// Waves shorter than a few times fine are left out; lost is the variance of
// the slopes they would have had.
fn sea_sum(p : vec2f, fine : f32, d : MDraw) -> SeaSum {
    var o : SeaSum;
    let t = frame.env.y;
    for (var i = 0; i < SEA_COUNT; i++) {
        let w = SEA_WAVES[i];
        let len = d.p2.y * w.x;
        let k = 6.2831853 / len;
        let keep = smoothstep(2.0, 5.0, len / max(fine, 1e-3));
        let a = d.p2.x * w.y;
        o.lost += k * k * a * a * 0.5 * (1.0 - keep * keep);
        if (keep <= 0.0) { continue; }
        let dir = vec2f(cos(d.p2.z + w.z), sin(d.p2.z + w.z));
        let th = k * dot(dir, p) - sqrt(9.81 * k) * t + w.w;
        let s = sin(th) * a * keep;
        let c = cos(th) * a * keep;
        o.d += vec3f(dir.x * d.p2.w * c, s, dir.y * d.p2.w * c);
        o.slope += dir * k * c;
        o.fold += d.p2.w * k * s;
    }
    return o;
}
// The hull's half width at the waterline, x along it from its middle: full
// amidships, pointed forward, rounded aft.
fn sea_hull(x : f32, d : MDraw) -> f32 {
    let u = (x - d.p4.w) / max(d.p4.x, 1e-3);
    if (abs(u) >= 1.0) { return 0.0; }
    let f = clamp((u - 0.42) / 0.58, 0.0, 1.0);
    let a = clamp((-u - 0.55) / 0.45, 0.0, 1.0);
    return d.p4.y * (1.0 - pow(f, 1.7)) * sqrt(max(1.0 - a * a * a * 0.85, 0.0));
}
struct SeaShade { n : vec3f, foam : f32, rough : f32, crest : f32 }
fn sea_shade(q : vec2f, fp : f32, world : vec3f, d : MDraw) -> SeaShade {
    let p = q + d.p3.xy;
    let w = sea_sum(p, fp, d);
    var slope = w.slope;
    var fizz = smoothstep(0.42 - 0.30 * d.p3.w, 0.80 - 0.36 * d.p3.w, w.fold + 0.22 * w.d.y / max(d.p2.x, 0.1)) * min(d.p3.w * 1.3, 1.0);
    // The hull's own waves and foam.
    let hl = d.p4.x;
    let hx = q.x - d.p4.w; // along it from its middle
    if (hl > 0.0 && d.p3.z > 0.05) {
        let go = clamp(d.p3.z / 8.0, 0.0, 1.3);
        let side = abs(q.y);
        let hb = sea_hull(q.x, d);
        let off = side - hb;
        let aft = hl - hx; // metres behind the stem
        let jag = 2.5 * sin(q.x * 0.13 + frame.env.y * 0.9) + 1.5 * sin(q.x * 0.37 - frame.env.y * 1.7);
        if (aft > 0.0 && hx > -hl) { // along the side
            let wide = 1.2 + 5.0 * exp(-aft / 40.0) + 1.5 * aft / hl;
            fizz = max(fizz, go * 0.95 * exp(-max(off, 0.0) / wide) * (0.5 + 0.5 * exp(-aft / 70.0)));
        }
        // The bow's wave, thrown off to each side and left behind.
        if (aft > 0.0) {
            let arm = d.p4.y * 0.25 + aft * 0.23 + jag * min(aft / 120.0, 1.0);
            let wide = 1.5 + aft * 0.035;
            let on = exp(-pow((side - arm) / wide, 2.0)) * step(0.0, off);
            fizz = max(fizz, go * on * exp(-aft / (1.1 * hl)) * 0.9);
            // And the train of waves between its arms (Kelvin's).
            let k = 9.81 / max(d.p3.z * d.p3.z, 1.0);
            let dir = vec2f(0.82, 0.57 * sign(q.y));
            let in_arm = smoothstep(1.15, 0.85, side / max(aft * 0.36 + 4.0, 1.0)) * smoothstep(0.0, 25.0, aft) * exp(-aft / (3.5 * hl));
            slope += dir * cos(1.5 * k * dot(dir, q)) * go * 0.10 * in_arm * smoothstep(1.0, 3.0, 4.2 / (k * max(fp, 1e-3)));
        }
        // The wash of the screw, which stays long after the ship.
        let back = -hl * 0.97 - hx;
        if (back > 0.0) {
            let wide = d.p4.y * 0.72 + back * 0.045 + jag * 0.5;
            let in_wash = smoothstep(wide, wide * 0.55, side);
            fizz = max(fizz, go * in_wash * (0.92 * exp(-back / (1.2 * hl)) + 0.28 * exp(-back / (6.0 * hl))));
            slope *= 1.0 - 0.55 * in_wash * exp(-back / (4.0 * hl)); // it is smoother there
        }
    }
    var o : SeaShade;
    o.n = normalize(vec3f(-slope.x, 1.0 - min(w.fold, 0.6), -slope.y));
    o.foam = fizz;
    o.rough = w.lost;
    o.crest = w.d.y / max(d.p2.x, 0.1);
    return o;
}
`
}()
