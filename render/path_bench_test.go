package render

import (
	"testing"

	"github.com/chewxy/math32"
	"github.com/sushvibez/gfx/core"
)

// benchGear is one large outline of about 400 cubic segments in several
// subpaths: a toothed rim, a bore and a ring of bolt holes. tol > 0 makes
// the cubics adaptive (Path.Flatness), which is how an SVG arrives.
func benchGear(cx, cy, rad, tol float32) *Path {
	p := NewPath()
	if tol > 0 {
		p.Flatness(tol)
	}
	const teeth = 100
	pt := func(a, r float32) (float32, float32) {
		return cx + r*math32.Cos(a), cy + r*math32.Sin(a)
	}
	step := 2 * math32.Pi / teeth
	x, y := pt(0, rad*0.9)
	p.MoveTo(x, y)
	for i := 0; i < teeth; i++ {
		a := float32(i) * step
		// Three cubics a tooth: flank up, crown, flank down.
		c1x, c1y := pt(a+step*0.10, rad*0.90)
		c2x, c2y := pt(a+step*0.15, rad*1.00)
		ex, ey := pt(a+step*0.30, rad*1.00)
		p.CubicTo(c1x, c1y, c2x, c2y, ex, ey)
		c1x, c1y = pt(a+step*0.40, rad*1.02)
		c2x, c2y = pt(a+step*0.50, rad*1.02)
		ex, ey = pt(a+step*0.60, rad*1.00)
		p.CubicTo(c1x, c1y, c2x, c2y, ex, ey)
		c1x, c1y = pt(a+step*0.75, rad*1.00)
		c2x, c2y = pt(a+step*0.80, rad*0.90)
		ex, ey = pt(a+step, rad*0.90)
		p.CubicTo(c1x, c1y, c2x, c2y, ex, ey)
	}
	p.Close()
	circle := func(ox, oy, r float32) {
		const k = 0.5522848
		p.MoveTo(ox+r, oy)
		p.CubicTo(ox+r, oy+k*r, ox+k*r, oy+r, ox, oy+r)
		p.CubicTo(ox-k*r, oy+r, ox-r, oy+k*r, ox-r, oy)
		p.CubicTo(ox-r, oy-k*r, ox-k*r, oy-r, ox, oy-r)
		p.CubicTo(ox+k*r, oy-r, ox+r, oy-k*r, ox+r, oy)
		p.Close()
	}
	circle(cx, cy, rad*0.25) // bore
	for i := 0; i < 24; i++ {
		ox, oy := pt(float32(i)*2*math32.Pi/24, rad*0.6)
		circle(ox, oy, rad*0.05)
	}
	p.flushSub()
	return p
}

// benchMedium is 200 paths of about 30 segments each: half are plain
// polygons (stars, which the ear clipper takes), half mix lines with six
// cubics, and every fourth one of those carries a hole, which sends it to
// the scanline.
func benchMedium(tol float32) []*Path {
	var out []*Path
	for i := 0; i < 200; i++ {
		cx := 40 + float32(i%20)*60
		cy := 40 + float32(i/20)*60
		p := NewPath()
		if tol > 0 {
			p.Flatness(tol)
		}
		if i%2 == 0 {
			for k := 0; k < 30; k++ {
				a := float32(k) * 2 * math32.Pi / 30
				r := float32(24)
				if k%2 == 1 {
					r = 12
				}
				x, y := cx+r*math32.Cos(a), cy+r*math32.Sin(a)
				if k == 0 {
					p.MoveTo(x, y)
				} else {
					p.LineTo(x, y)
				}
			}
			p.Close()
		} else {
			for k := 0; k < 6; k++ {
				a0 := float32(k) * 2 * math32.Pi / 6
				a1 := float32(k+1) * 2 * math32.Pi / 6
				x0, y0 := cx+24*math32.Cos(a0), cy+24*math32.Sin(a0)
				if k == 0 {
					p.MoveTo(x0, y0)
				}
				// Four short lines, then a cubic to the next corner.
				for j := 1; j <= 4; j++ {
					a := a0 + (a1-a0)*float32(j)/10
					r := 24 - float32(j%2)*3
					p.LineTo(cx+r*math32.Cos(a), cy+r*math32.Sin(a))
				}
				am := a0 + (a1-a0)*0.4
				sx, sy := cx+24*math32.Cos(am), cy+24*math32.Sin(am)
				x1, y1 := cx+24*math32.Cos(a1), cy+24*math32.Sin(a1)
				p.CubicTo(sx+(x1-sx)*0.3, sy+(y1-sy)*0.3-4, sx+(x1-sx)*0.7, sy+(y1-sy)*0.7-4, x1, y1)
			}
			p.Close()
			if i%4 == 3 {
				p.MoveTo(cx-6, cy-6).LineTo(cx+6, cy-6).LineTo(cx+6, cy+6).LineTo(cx-6, cy+6).Close()
			}
		}
		p.flushSub()
		out = append(out, p)
	}
	return out
}

func pathPoints(ps ...*Path) (subs, pts int) {
	for _, p := range ps {
		subs += len(p.subs)
		for _, s := range p.subs {
			pts += len(s)
		}
	}
	return
}

// benchScenes are what the path benchmarks fill each frame, the paths
// themselves unchanged from one frame to the next.
func benchScenes() []struct {
	name  string
	rule  FillRule
	paths []*Path
} {
	return []struct {
		name  string
		rule  FillRule
		paths []*Path
	}{
		{"gear400/fixed", EvenOdd, []*Path{benchGear(400, 400, 300, 0)}},
		{"gear400/adaptive", EvenOdd, []*Path{benchGear(400, 400, 300, 0.1)}},
		{"medium200/fixed", NonZero, benchMedium(0)},
		{"medium200/adaptive", NonZero, benchMedium(0.1)},
	}
}

// BenchmarkPathFrame is one frame's tessellation of a scene, three ways:
// "old" is the tessellation as it was (every path again every frame,
// every edge against every slab, fresh buffers); "cold" is the current
// tessellator with the cache off, which is what a path that changes every
// frame costs; "cached" is what the renderer does for a path it has seen.
func BenchmarkPathFrame(b *testing.B) {
	for _, sc := range benchScenes() {
		_, pts := pathPoints(sc.paths...)
		b.Run(sc.name+"/old", func(b *testing.B) {
			var buf []core.Vec2
			n := 0
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				n = 0
				for _, p := range sc.paths {
					buf = legacyTriangulateRule(p.subs, sc.rule, buf[:0])
					n += len(buf) / 3
				}
			}
			b.ReportMetric(float64(pts), "points")
			b.ReportMetric(float64(n), "tris")
		})
		for _, mode := range []string{"cold", "cached"} {
			b.Run(sc.name+"/"+mode, func(b *testing.B) {
				r := &Renderer2D{}
				if mode == "cold" {
					r.SetPathCacheBudget(0)
				}
				frame := func() (n int) {
					r.paths.beginFrame()
					for _, p := range sc.paths {
						n += len(r.pathTris(p, sc.rule)) / 3
					}
					return n
				}
				for i := 0; i < 12; i++ {
					frame()
				}
				n := 0
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					n = frame()
				}
				b.ReportMetric(float64(pts), "points")
				b.ReportMetric(float64(n), "tris")
				b.ReportMetric(float64(r.paths.size), "cache-bytes")
			})
		}
	}
}
