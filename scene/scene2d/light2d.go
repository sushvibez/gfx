package scene2d

import (
	"sort"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

// 2D lights (roadmap G2-24): point lights of bounded radius that walls
// block, multiplied over the scene drawn before them.
//
// The rules:
//
//   - A Lighting pass darkens what was drawn before it to Ambient, and
//     lets each Light2D's colour through within its Radius, fading to
//     nothing at the edge, wherever the light can see: its visibility
//     polygon, found by casting rays at the ends of every occluder segment
//     within its radius (and around the circle), stops at the nearest
//     segment. A point behind an occluder, seen from the light, gets only
//     the ambient.
//   - It is bounded: a light only considers segments that come within its
//     radius, so its cost follows what is near it, not the level's size.
//     Stats reports the lights, the segments they considered, the rays
//     and the polygon vertices of the last Draw.
//   - The pass is one blend group composited with Multiply (render's
//     BeginGroup/EndGroup): what is drawn after it — the HUD — is not lit.
//   - Overlapping lights do not add up: where two reach, the one drawn
//     later shows over the other's falloff.
//   - TileOccluders turns a tilemap's solid cells into the segments
//     between solid and open cells.

// Segment is an occluding edge in world units.
type Segment struct{ A, B core.Vec2 }

// Light2D is a point light.
type Light2D struct {
	Pos    core.Vec2
	Radius float32 // world units
	Color  render.RGBA
}

// LightStats is a Draw's work.
type LightStats struct {
	Lights, Segments, Rays, Vertices int
}

// Lighting draws lights over a scene.
type Lighting struct {
	Ambient   render.RGBA // what an unlit pixel is multiplied by
	Lights    []Light2D
	Occluders []Segment
	Stats     LightStats
}

// Visibility is the polygon (world units, counter-clockwise by angle) of
// what a light reaches, and the number of segments and rays it took.
func Visibility(l Light2D, occ []Segment) (poly []core.Vec2, segs, rays int) {
	var near []Segment
	r := l.Radius
	for _, s := range occ {
		if segDist(l.Pos, s) <= r {
			near = append(near, s)
		}
	}
	// Directions: the circle (so an open light is round) and both sides
	// of every nearby endpoint.
	var angles []float32
	const ring = 48
	for i := 0; i < ring; i++ {
		angles = append(angles, 2*math32.Pi*float32(i)/ring)
	}
	for _, s := range near {
		for _, p := range [2]core.Vec2{s.A, s.B} {
			a := math32.Atan2(p.Y-l.Pos.Y, p.X-l.Pos.X)
			angles = append(angles, a-1e-4, a, a+1e-4)
		}
	}
	for i, a := range angles {
		for a < 0 {
			a += 2 * math32.Pi
		}
		for a >= 2*math32.Pi {
			a -= 2 * math32.Pi
		}
		angles[i] = a
	}
	sort.Slice(angles, func(i, j int) bool { return angles[i] < angles[j] })
	for _, a := range angles {
		d := core.V2(math32.Cos(a), math32.Sin(a))
		t := r
		for _, s := range near {
			if h, ok := raySeg(l.Pos, d, s); ok && h < t {
				t = h
			}
		}
		poly = append(poly, l.Pos.Add(d.Scale(t)))
	}
	return poly, len(near), len(angles)
}

// raySeg is the distance along o + t·d (d unit) to segment s.
func raySeg(o, d core.Vec2, s Segment) (float32, bool) {
	e := s.B.Sub(s.A)
	den := d.X*e.Y - d.Y*e.X
	if math32.Abs(den) < 1e-9 {
		return 0, false
	}
	w := s.A.Sub(o)
	t := (w.X*e.Y - w.Y*e.X) / den
	u := (w.X*d.Y - w.Y*d.X) / den
	if t < 0 || u < 0 || u > 1 {
		return 0, false
	}
	return t, true
}

// segDist is the distance from p to segment s.
func segDist(p core.Vec2, s Segment) float32 {
	e := s.B.Sub(s.A)
	t := float32(0)
	if l := e.Dot(e); l > 0 {
		t = min(max(p.Sub(s.A).Dot(e)/l, 0), 1)
	}
	return p.Sub(s.A.Add(e.Scale(t))).Length()
}

// Draw multiplies the lighting over what the renderer has drawn so far,
// through the camera (no rotation for the light falloff's circle).
func (lg *Lighting) Draw(r *render.Renderer2D, cam Camera) {
	lg.Stats = LightStats{Lights: len(lg.Lights)}
	r.BeginGroup()
	r.FillRect(0, 0, cam.Width, cam.Height, lg.Ambient)
	k := one(cam.PixelsPerUnit) * one(cam.Zoom)
	for _, l := range lg.Lights {
		poly, segs, rays := Visibility(l, lg.Occluders)
		lg.Stats.Segments += segs
		lg.Stats.Rays += rays
		lg.Stats.Vertices += len(poly)
		p := render.NewPath()
		for i, v := range poly {
			s := cam.WorldToScreen(v)
			if i == 0 {
				p.MoveTo(s.X, s.Y)
			} else {
				p.LineTo(s.X, s.Y)
			}
		}
		p.Close()
		c := cam.WorldToScreen(l.Pos)
		edge := lg.Ambient
		edge.A = 0
		r.PushClipPath(p, render.NonZero)
		r.FillRadialRing(c.X, c.Y, 0, l.Radius*k, []render.GradientStop{{Pos: 0, Col: l.Color}, {Pos: 1, Col: edge}})
		r.PopClip()
	}
	r.EndGroup(render.BlendMultiply, 1)
}

// TileOccluders is the segments between a tilemap's solid cells and open
// ones (unit world units per cell, zero meaning 1).
func TileOccluders(m *Tilemap, unit float32) []Segment {
	u := one(unit)
	solid := func(x, y int) bool {
		d, ok := m.Tileset.Tile(m.Get(x, y))
		return ok && d.Solid
	}
	var out []Segment
	for _, cc := range m.Chunks() {
		ch := m.Chunk(cc)
		for i, id := range ch.Cells {
			if d, ok := m.Tileset.Tile(id); !ok || !d.Solid {
				continue
			}
			x, y := CellOf(cc, i%ChunkSize, i/ChunkSize)
			fx, fy := float32(x)*u, float32(y)*u
			if !solid(x, y+1) {
				out = append(out, Segment{core.V2(fx, fy+u), core.V2(fx+u, fy+u)})
			}
			if !solid(x, y-1) {
				out = append(out, Segment{core.V2(fx, fy), core.V2(fx+u, fy)})
			}
			if !solid(x-1, y) {
				out = append(out, Segment{core.V2(fx, fy), core.V2(fx, fy+u)})
			}
			if !solid(x+1, y) {
				out = append(out, Segment{core.V2(fx+u, fy), core.V2(fx+u, fy+u)})
			}
		}
	}
	return out
}
