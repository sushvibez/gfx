//go:build !js

package render

import (
	"bytes"
	"fmt"
	"math"
	"math/rand"
	"testing"

	"github.com/chewxy/math32"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// identityPaths is the corpus the tessellation is held to its old self on:
// both tessellators (ear clipper and scanline), holes, self-crossings,
// nesting, degenerate input, and coordinates from 1e-4 to 1e30 and beyond
// what a float32 is a number for.
func identityPaths() map[string]*Path {
	out := map[string]*Path{}
	poly := func(pts ...float32) *Path {
		p := NewPath()
		for i := 0; i+1 < len(pts); i += 2 {
			if i == 0 {
				p.MoveTo(pts[i], pts[i+1])
			} else {
				p.LineTo(pts[i], pts[i+1])
			}
		}
		return p.Close()
	}
	star := func(cx, cy, r float32, n, skip int) *Path {
		p := NewPath()
		for i := 0; i < n; i++ {
			a := float32(i*skip) * 2 * math32.Pi / float32(n)
			x, y := cx+r*math32.Sin(a), cy-r*math32.Cos(a)
			if i == 0 {
				p.MoveTo(x, y)
			} else {
				p.LineTo(x, y)
			}
		}
		return p.Close()
	}
	out["triangle"] = poly(10, 10, 90, 20, 40, 80)
	out["rect"] = poly(10, 10, 90, 10, 90, 60, 10, 60)
	out["rect-repeated-start"] = poly(10, 10, 90, 10, 90, 60, 10, 60, 10, 10)
	out["concave"] = poly(10, 10, 90, 10, 90, 90, 50, 40, 10, 90)
	out["collinear-runs"] = poly(10, 10, 30, 10, 50, 10, 90, 10, 90, 50, 90, 90, 10, 90, 10, 40)
	out["pentagram"] = star(60, 60, 50, 5, 2)
	out["star-7-3"] = star(60, 60, 50, 7, 3)
	out["bowtie"] = poly(10, 10, 90, 90, 90, 10, 10, 90)
	out["open-two-points"] = NewPath().MoveTo(10, 10).LineTo(90, 90)
	out["empty"] = NewPath()
	out["flat"] = poly(10, 10, 50, 10, 90, 10)
	// Holes and nesting: same and opposite winding, so the rules differ.
	frame := poly(10, 10, 110, 10, 110, 110, 10, 110)
	frame.MoveTo(30, 30).LineTo(30, 90).LineTo(90, 90).LineTo(90, 30).Close()
	out["hole-opposite"] = frame
	same := poly(10, 10, 110, 10, 110, 110, 10, 110)
	same.MoveTo(30, 30).LineTo(90, 30).LineTo(90, 90).LineTo(30, 90).Close()
	same.MoveTo(50, 50).LineTo(70, 50).LineTo(70, 70).LineTo(50, 70).Close()
	out["nested-same"] = same
	over := poly(10, 10, 80, 10, 80, 80, 10, 80)
	over.MoveTo(40, 40).LineTo(110, 40).LineTo(110, 110).LineTo(40, 110).Close()
	over.MoveTo(60, 0).LineTo(120, 60).LineTo(60, 120).LineTo(0, 60).Close()
	out["overlapping"] = over
	// Curves, fixed and adaptive.
	blob := func(tol float32) *Path {
		p := NewPath().Flatness(tol)
		p.MoveTo(60, 10)
		p.CubicTo(110, 10, 110, 60, 60, 110)
		p.CubicTo(10, 60, 10, 10, 60, 10)
		return p.Close()
	}
	out["blob-fixed"], out["blob-adaptive"] = blob(0), blob(0.25)
	loop := NewPath().MoveTo(10, 100)
	loop.CubicTo(200, -60, -80, -60, 110, 100) // crosses itself
	out["cubic-loop"] = loop.Close()
	out["gear-adaptive"] = benchGear(150, 150, 120, 0.1)
	out["gear-fixed-small"] = benchGear(60, 60, 40, 0)
	for i, p := range benchMedium(0.1)[:8] {
		out[fmt.Sprintf("medium-%d", i)] = p
	}
	// A comb: many edges starting on one Y, the sweep's bulk arrival, with
	// a bar across it so it takes the scanline.
	comb := NewPath()
	for i := 0; i < 60; i++ {
		x := float32(i) * 6
		comb.MoveTo(x, 0).LineTo(x+4, 0).LineTo(x+2+float32(i%5), 40+float32(i%7)*9).Close()
	}
	comb.MoveTo(0, 20).LineTo(360, 22).LineTo(360, 30).LineTo(0, 28).Close()
	out["comb"] = comb
	// Random outlines: most cross themselves, a few times or a great deal.
	rng := rand.New(rand.NewSource(155))
	for i := 0; i < 40; i++ {
		p := NewPath()
		for s := 0; s <= i%3; s++ {
			n := 3 + rng.Intn(40)
			for k := 0; k < n; k++ {
				x, y := rng.Float32()*200, rng.Float32()*200
				if i%4 == 0 {
					x, y = math32.Round(x/20)*20, math32.Round(y/20)*20 // shared Ys, repeats
				}
				if k == 0 {
					p.MoveTo(x, y)
				} else {
					p.LineTo(x, y)
				}
			}
			p.Close()
		}
		out[fmt.Sprintf("random-%02d", i)] = p
	}
	// More than selfCrossMax edges that DO cross: the search is skipped and
	// the slabs are cut at vertices only.
	big := NewPath()
	for k := 0; k < 400; k++ {
		x, y := rng.Float32()*300, rng.Float32()*300
		if k == 0 {
			big.MoveTo(x, y)
		} else {
			big.LineTo(x, y)
		}
	}
	big.Close().MoveTo(100, 100).LineTo(200, 100).LineTo(150, 200).Close()
	out["random-400"] = big
	// Every one of those again, tiny and huge.
	scaled := func(p *Path, k float32) *Path {
		p.flushSub()
		q := NewPath()
		for i, s := range p.subs {
			for j, pt := range s {
				if j == 0 {
					q.MoveTo(pt.X*k, pt.Y*k)
				} else {
					q.LineTo(pt.X*k, pt.Y*k)
				}
			}
			if p.closed[i] {
				q.Close()
			}
		}
		q.flushSub()
		return q
	}
	for name, p := range out {
		for _, k := range []float32{1e-4, 1e6, 1e18, 1e30, 3e37} {
			out[fmt.Sprintf("%s@%g", name, k)] = scaled(p, k)
		}
	}
	// Not numbers at all: the sweep must stand down, not differ.
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	bad := poly(10, 10, 90, nan, 90, 90, 10, 90)
	bad.MoveTo(30, 30).LineTo(60, 30).LineTo(60, 60).Close()
	out["nan-y"] = bad
	bad = poly(10, 10, 90, 10, 90, inf, 10, 90)
	bad.MoveTo(30, 30).LineTo(60, 30).LineTo(60, 60).Close()
	out["inf-y"] = bad
	bad = poly(10, -inf, 90, 10, 90, inf, nan, 90)
	bad.MoveTo(30, 30).LineTo(60, -inf).LineTo(60, 60).Close()
	out["mixed-nonfinite"] = bad
	out["nan-x"] = poly(10, 10, nan, 10, 90, 90, 10, 90, 50, 50, 20, 70)
	for _, p := range out {
		p.flushSub()
	}
	return out
}

func sameBits(a, b []core.Vec2) bool {
	return len(a) == len(b) && bytes.Equal(vec2Bytes(a), vec2Bytes(b))
}

// The tessellator with its scratch buffers and edge sweep produces the
// triangles the old one did — the same ones, in the same order, bit for
// bit — over the whole corpus, with one scratch carried from path to path.
func TestTessellationIdentical(t *testing.T) {
	long(t)
	paths := identityPaths()
	var s tessScratch
	var buf []core.Vec2
	tris, scan := 0, 0
	for pass := 0; pass < 2; pass++ { // twice: the scratch is dirty by then
		for name, p := range paths {
			for _, rule := range []FillRule{EvenOdd, NonZero} {
				want := legacyTriangulateRule(p.subs, rule, nil)
				buf = s.triangulate(p.subs, rule, buf[:0])
				if !sameBits(buf, want) {
					t.Errorf("%s rule %d: %d triangle points, the old tessellation gave %d (or other bits)",
						name, rule, len(buf), len(want))
				}
				if got := triangulateRule(p.subs, rule, nil); !sameBits(got, want) {
					t.Errorf("%s rule %d: triangulateRule differs from the old tessellation", name, rule)
				}
				tris += len(want) / 3
				if len(p.subs) > 1 && len(want) > 0 {
					scan++
				}
			}
		}
	}
	if tris == 0 || scan == 0 {
		t.Fatalf("corpus tessellated to %d triangles, %d scanline fills: nothing was compared", tris, scan)
	}
	t.Logf("%d paths, %d triangles compared", len(paths), tris/2)
}

// The renderer's path triangles, through the cache, are the old
// tessellation's on every frame: before a path is kept, when it is, and
// after it changes.
func TestPathCacheIdentical(t *testing.T) {
	long(t)
	paths := identityPaths()
	r := &Renderer2D{}
	for frame := 0; frame < 4; frame++ {
		r.paths.beginFrame()
		for name, p := range paths {
			for _, rule := range []FillRule{EvenOdd, NonZero} {
				want := legacyTriangulateRule(p.subs, rule, nil)
				if got := r.pathTris(p, rule); !sameBits(got, want) {
					t.Fatalf("frame %d, %s rule %d: differs from the old tessellation", frame, name, rule)
				}
			}
		}
	}
	c := &r.paths
	if c.hits == 0 || c.stored == 0 {
		t.Fatalf("hits %d, stored %d: the cache was never used", c.hits, c.stored)
	}
	if c.size > pathCacheBudget {
		t.Errorf("cache holds %d bytes, budget %d", c.size, pathCacheBudget)
	}
	t.Logf("hits %d, misses %d, stored %d (%d bytes)", c.hits, c.misses, c.stored, c.size)
}

func cacheStar(n int, r float32) *Path {
	p := NewPath()
	for i := 0; i < n; i++ {
		a := float32(i) * 2 * math32.Pi / float32(n)
		rr := r
		if i%2 == 1 {
			rr = r / 2
		}
		if i == 0 {
			p.MoveTo(100+rr*math32.Cos(a), 100+rr*math32.Sin(a))
		} else {
			p.LineTo(100+rr*math32.Cos(a), 100+rr*math32.Sin(a))
		}
	}
	return p.Close()
}

// A path is kept the second frame it is drawn and served from then on;
// changing it — in place, or by drawing another Path — is seen at once.
func TestPathCacheRefreshesOnMutation(t *testing.T) {
	r := &Renderer2D{}
	c := &r.paths
	p := cacheStar(40, 80)
	draw := func(p *Path) []core.Vec2 {
		t.Helper()
		got := r.pathTris(p, NonZero)
		if want := legacyTriangulateRule(p.subs, NonZero, nil); !sameBits(got, want) {
			t.Fatalf("frame %d: wrong triangles", c.frame)
		}
		return got
	}
	c.beginFrame()
	draw(p)
	draw(p) // twice in one frame is still once seen
	if c.stored != 0 {
		t.Fatalf("stored on first sight")
	}
	c.beginFrame()
	draw(p)
	if c.stored != 1 {
		t.Fatalf("stored %d after the second frame, want 1", c.stored)
	}
	c.beginFrame()
	a := draw(p)
	// A different Path value with the same points is the same entry.
	b := draw(p.Translated(0, 0))
	if c.hits != 2 || &a[0] != &b[0] {
		t.Fatalf("hits %d: an unchanged path was tessellated again", c.hits)
	}
	// Mutated in place: one more point on the outline.
	before := len(a)
	p.MoveTo(10, 10).LineTo(60, 10).LineTo(60, 60).LineTo(10, 60).Close()
	hits := c.hits
	if got := draw(p); len(got) == before || c.hits != hits {
		t.Fatalf("a changed path was served its old triangles")
	}
	// A point moved without the counts changing.
	p.subs[0][3].X += 0.5
	if draw(p); c.hits != hits {
		t.Fatalf("a moved point was served the old triangles")
	}
	c.beginFrame()
	draw(p)
	c.beginFrame()
	if draw(p); c.hits != hits+1 {
		t.Fatalf("the changed path was never kept (hits %d)", c.hits-hits)
	}
	// The rule is part of the key.
	if got := r.pathTris(p, EvenOdd); !sameBits(got, legacyTriangulateRule(p.subs, EvenOdd, nil)) {
		t.Fatalf("the other rule was served this one's triangles")
	}
}

// Two hundred steady paths are all being served within a few frames,
// whatever slots of the seen-once table they share.
func TestPathCacheSettles(t *testing.T) {
	r := &Renderer2D{}
	ps := benchMedium(0.1)
	frame := func() {
		r.paths.beginFrame()
		for _, p := range ps {
			r.pathTris(p, NonZero)
		}
	}
	for i := 0; i < 8; i++ {
		frame()
	}
	misses := r.paths.misses
	frame()
	if r.paths.misses != misses || len(r.paths.entries) != len(ps) {
		t.Fatalf("after 8 frames %d of %d paths are kept, %d still missed",
			len(r.paths.entries), len(ps), r.paths.misses-misses)
	}
}

// The cache stays inside its budget, drops the least recently drawn
// first, forgets what has not been drawn for a long time, and can be
// turned off.
func TestPathCacheBounded(t *testing.T) {
	r := &Renderer2D{}
	c := &r.paths
	const budget = 64 << 10
	r.SetPathCacheBudget(budget)
	var ps []*Path
	for i := 0; i < 200; i++ {
		ps = append(ps, cacheStar(40+2*i, 80))
	}
	for frame := 0; frame < 3; frame++ {
		c.beginFrame()
		for _, p := range ps {
			r.pathTris(p, NonZero)
			if c.size > budget {
				t.Fatalf("cache holds %d bytes, budget %d", c.size, budget)
			}
		}
	}
	if c.evicted == 0 || len(c.entries) == 0 {
		t.Fatalf("evicted %d, holding %d: the budget was never met", c.evicted, len(c.entries))
	}
	total := 0
	for e := c.head; e != nil; e = e.next {
		total += e.size
		if (e.next == nil) != (e == c.tail) {
			t.Fatalf("list and tail disagree")
		}
	}
	if total != c.size {
		t.Fatalf("entries add up to %d bytes, the cache counts %d", total, c.size)
	}
	// One path over half the budget is not kept at all.
	bigOne := cacheStar(6000, 80)
	stored := c.stored
	for frame := 0; frame < 3; frame++ {
		c.beginFrame()
		r.pathTris(bigOne, NonZero)
	}
	if c.stored != stored {
		t.Fatalf("a path bigger than half the budget was kept")
	}
	// Left undrawn, everything goes.
	for i := 0; i < pathCacheIdle+2*pathCacheSweep; i++ {
		c.beginFrame()
	}
	if len(c.entries) != 0 || c.size != 0 || c.head != nil || c.tail != nil {
		t.Fatalf("%d entries (%d bytes) survive %d idle frames", len(c.entries), c.size, pathCacheIdle)
	}
	// Off: nothing is kept, the triangles are still right.
	r.SetPathCacheBudget(0)
	for frame := 0; frame < 3; frame++ {
		c.beginFrame()
		if got := r.pathTris(ps[0], NonZero); !sameBits(got, legacyTriangulateRule(ps[0].subs, NonZero, nil)) {
			t.Fatalf("wrong triangles with the cache off")
		}
	}
	if len(c.entries) != 0 {
		t.Fatalf("the cache kept %d entries while off", len(c.entries))
	}
}

// A warm frame of path fills allocates nothing: paths the cache holds,
// paths too small for it, and paths that change every frame.
func TestPathFillAllocs(t *testing.T) {
	r := &Renderer2D{}
	steady := benchMedium(0.1)[:40]
	small := NewPath().MoveTo(0, 0).LineTo(10, 0).LineTo(10, 10).LineTo(0, 10).Close()
	moving := cacheStar(60, 80)
	holed := benchGear(150, 150, 120, 0.1)
	n := float32(0)
	frame := func() {
		r.paths.beginFrame()
		for _, p := range steady {
			r.pathTris(p, NonZero)
		}
		r.pathTris(small, EvenOdd)
		n++
		moving.subs[0][0].X = 180 + n/1024 // another path each frame
		r.pathTris(moving, EvenOdd)
		holed.subs[0][0].X = 250 + n/1024
		r.pathTris(holed, EvenOdd)
	}
	if got := frameAllocs(frame); got != 0 {
		t.Errorf("a warm frame of path fills: %.0f allocs, want 0", got)
	}
	if r.paths.hits == 0 {
		t.Fatalf("nothing was served from the cache")
	}
}

// pathFrames draws four frames of path fills on one renderer and returns
// each frame's vertex stream and pixels. The path "morph" changes between
// frames; everything else is drawn again unchanged, which is what the
// cache serves.
func pathFrames(t *testing.T, legacy bool) (verts [][]float32, pix [][]byte) {
	t.Helper()
	const W, H = 256, 256
	device, queue := headlessDevice(t)
	target := device.CreateRenderTexture(W, H, gpu.FormatRGBA8Unorm)
	defer target.Release()
	view := target.CreateView()
	defer view.Release()
	r, err := New2D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatalf("New2D: %v", err)
	}
	defer r.Release()
	if legacy {
		r.paths.legacy = legacyTriangulateRule
	}
	paths := identityPaths()
	pick := []string{"pentagram", "star-7-3", "bowtie", "hole-opposite", "nested-same", "overlapping",
		"blob-fixed", "blob-adaptive", "cubic-loop", "concave", "comb", "random-05", "random-12", "random-400"}
	red := RGBA{R: 1, G: 0.3, B: 0.2, A: 0.8}
	blue := RGBA{R: 0.2, G: 0.4, B: 1, A: 0.8}
	stops := []GradientStop{{0, red}, {0.4, RGBA{G: 1, A: 1}}, {1, blue}}
	gear := paths["gear-adaptive"]
	for frame := 0; frame < 4; frame++ {
		morph := cacheStar(30+2*frame, 60+10*float32(frame))
		r.Begin(W, H)
		// Both rules side by side, at scales from a speck to past the target.
		for i, name := range pick {
			p := paths[name]
			for k, rule := range []FillRule{EvenOdd, NonZero} {
				r.PushTransform(Scale2(0.25, 0.25, 0, 0))
				r.PushTransform(Translate2(float32(i%7)*130, float32(i/7*2+k)*130))
				r.FillPathRule(p, red, rule)
				r.PopTransform()
				r.PopTransform()
			}
		}
		r.FillPathRule(gear, blue, EvenOdd)
		r.PushScale(0.02, 0.02, 200, 20) // tiny
		r.FillPathRule(gear, red, NonZero)
		r.PopTransform()
		r.PushScale(40, 40, 128, 128) // huge
		r.FillPathRule(paths["hole-opposite"], RGBA{G: 1, A: 0.2}, EvenOdd)
		r.PopTransform()
		// Paths whose own coordinates are tiny and huge, scaled back.
		r.PushScale(1e4, 1e4, 0, 0)
		r.FillPathRule(paths["pentagram@0.0001"], blue, NonZero)
		r.PopTransform()
		r.PushScale(1e-6, 1e-6, 0, 0)
		r.FillPathRule(paths["nested-same@1e+06"], blue, EvenOdd)
		r.PopTransform()
		// The gradient fills and a path clip take the same triangles.
		r.FillPathGradientRule(paths["overlapping"].Translated(120, 120), red, blue, 0.6, NonZero)
		r.FillPathRampRule(paths["star-7-3"].Translated(0, 130), 1.1, stops, EvenOdd)
		r.FillPathRampAxis(paths["blob-adaptive"].Translated(130, 0), 140, 20, 230, 100, stops, NonZero)
		r.FillPathGradientStops(gear.Translated(-40, -40), red, blue, 0.3, 0.2, 0.7)
		r.PushClipPath(paths["pentagram"].Translated(60, 60), EvenOdd)
		r.FillRect(0, 0, W, H, RGBA{R: 1, G: 1, B: 1, A: 0.3})
		r.PopClip()
		// The one that changes.
		r.FillPathRule(morph, RGBA{R: 1, G: 1, A: 0.7}, NonZero)
		r.FillPathRule(morph.Translated(float32(frame)*7, 90), RGBA{B: 1, G: 1, A: 0.7}, EvenOdd)

		v := append([]float32(nil), r.verts...)
		v = append(v, r.clipVerts...)
		verts = append(verts, v)
		enc := device.CreateCommandEncoder()
		pass := enc.BeginRenderPass(view, gpu.Color{A: 1})
		if err := r.Flush(pass); err != nil {
			t.Fatalf("Flush: %v", err)
		}
		pass.End()
		queue.Submit(enc.Finish())
		px, err := device.ReadTexture(queue, target, W, H)
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		pix = append(pix, px)
	}
	if !legacy && r.paths.hits == 0 {
		t.Fatalf("the frames never hit the cache")
	}
	return verts, pix
}

// Four frames of path fills — both rules, self-crossing outlines, holes,
// gradients, a path clip, scales from 0.02 to 40, a path that changes
// every frame — come out of the renderer byte for byte as they do with the
// old tessellation switched in: the vertices it queues and the pixels read
// back.
func TestPathRenderIdentical(t *testing.T) {
	oldV, oldP := pathFrames(t, true)
	newV, newP := pathFrames(t, false)
	for f := range oldV {
		if len(oldV[f]) == 0 {
			t.Fatalf("frame %d queued nothing", f)
		}
		if len(oldV[f]) != len(newV[f]) {
			t.Fatalf("frame %d: %d vertex floats, the old tessellation queued %d", f, len(newV[f]), len(oldV[f]))
		}
		for i := range oldV[f] {
			if math.Float32bits(oldV[f][i]) != math.Float32bits(newV[f][i]) {
				t.Fatalf("frame %d: vertex float %d differs", f, i)
			}
		}
		if !bytes.Equal(oldP[f], newP[f]) {
			t.Errorf("frame %d: pixels differ from the old tessellation's", f)
		}
		lit := 0
		for i := 0; i < len(newP[f]); i += 4 {
			if newP[f][i] != 0 || newP[f][i+1] != 0 || newP[f][i+2] != 0 {
				lit++
			}
		}
		if lit < len(newP[f])/4/10 {
			t.Errorf("frame %d: only %d pixels drawn", f, lit)
		}
		if f > 0 && bytes.Equal(newP[f], newP[f-1]) {
			t.Errorf("frame %d equals frame %d: the changed path was not redrawn", f, f-1)
		}
	}
}
