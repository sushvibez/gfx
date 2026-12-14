package scene2d

import (
	"cmp"
	"slices"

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
//     Its polygon is kept, and found anew only when the light moves, its
//     radius changes or a segment within its radius does: Lights and
//     Occluders may be changed in any way between two Draws.
//     Stats reports the lights, the polygons that were found anew, and the
//     segments, rays and vertices of all the polygons of the last Draw.
//   - The pass is one blend group composited with Multiply (render's
//     BeginGroup/EndGroup): what is drawn after it — the HUD — is not lit.
//   - Overlapping lights do not add up: where two reach, the one drawn
//     later shows over the other's falloff.
//   - TileOccluders turns a tilemap's solid cells into the segments
//     between solid and open cells, one for each straight stretch of wall.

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
	Lights, Rebuilt, Segments, Rays, Vertices int
}

// Lighting draws lights over a scene.
type Lighting struct {
	Ambient   render.RGBA // what an unlit pixel is multiplied by
	Lights    []Light2D
	Occluders []Segment
	Stats     LightStats

	seen    []Segment // Occluders as of the last Draw
	version int       // goes up when they were found changed
	lit     []lit     // a polygon for each light
	near    []Segment // scratch
	angles  []float32 // scratch
}

// lit is what a light reaches and what that was worked out from.
type lit struct {
	pos     core.Vec2
	radius  float32
	near    []Segment // the occluders within its radius
	version int       // Lighting's, when near was last found
	poly    []core.Vec2
	rays    int
}

// Visibility is the polygon (world units, counter-clockwise by angle) of
// what a light reaches, and the number of segments and rays it took.
func Visibility(l Light2D, occ []Segment) (poly []core.Vec2, segs, rays int) {
	v := lit{pos: l.Pos, radius: l.Radius, near: nearLight(nil, l, occ)}
	v.look(nil)
	return v.poly, len(v.near), v.rays
}

// nearLight appends the segments within the light's radius to dst.
func nearLight(dst []Segment, l Light2D, occ []Segment) []Segment {
	// Most are far away, outside the light's box (a little larger than it,
	// for rounding).
	reach := l.Radius + 1e-5*(l.Radius+math32.Abs(l.Pos.X)+math32.Abs(l.Pos.Y))
	x0, y0, x1, y1 := l.Pos.X-reach, l.Pos.Y-reach, l.Pos.X+reach, l.Pos.Y+reach
	for _, s := range occ {
		if s.A.X < x0 && s.B.X < x0 || s.A.X > x1 && s.B.X > x1 || s.A.Y < y0 && s.B.Y < y0 || s.A.Y > y1 && s.B.Y > y1 {
			continue
		}
		if segDist(l.Pos, s) <= l.Radius {
			dst = append(dst, s)
		}
	}
	return dst
}

// look finds the polygon from the segments near the light. It works in
// angles and returns it, to be used again.
func (v *lit) look(angles []float32) []float32 {
	// Directions: the circle (so an open light is round) and both sides
	// of every nearby endpoint.
	angles = angles[:0]
	const ring = 48
	for i := 0; i < ring; i++ {
		angles = append(angles, 2*math32.Pi*float32(i)/ring)
	}
	for _, s := range v.near {
		for _, p := range v.ends(s) {
			a := math32.Atan2(p.Y-v.pos.Y, p.X-v.pos.X)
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
	slices.Sort(angles)
	v.poly, v.rays = v.poly[:0], len(angles)
	for _, a := range angles {
		d := core.V2(math32.Cos(a), math32.Sin(a))
		t := v.radius
		for _, s := range v.near {
			if h, ok := raySeg(v.pos, d, s); ok && h < t {
				t = h
			}
		}
		v.poly = append(v.poly, v.pos.Add(d.Scale(t)))
	}
	return angles
}

// ends is the ends of the part of s within the light's radius: where a long
// wall leaves the light is a corner of what the light reaches.
func (v *lit) ends(s Segment) [2]core.Vec2 {
	out := [2]core.Vec2{s.A, s.B}
	e := s.B.Sub(s.A)
	l := e.Length()
	if l == 0 {
		return out
	}
	e = e.Scale(1 / l)
	mid := v.pos.Sub(s.A).Dot(e) // along s to the point nearest the light
	d := s.A.Add(e.Scale(mid)).Sub(v.pos)
	half := math32.Sqrt(max(v.radius*v.radius-d.Dot(d), 0))
	if mid-half > 0 {
		out[0] = s.A.Add(e.Scale(mid - half))
	}
	if mid+half < l {
		out[1] = s.A.Add(e.Scale(mid + half))
	}
	return out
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

// update brings the polygons up to date with the lights and the occluders.
func (lg *Lighting) update() {
	lg.Stats = LightStats{Lights: len(lg.Lights)}
	if !slices.Equal(lg.seen, lg.Occluders) {
		lg.seen = append(lg.seen[:0], lg.Occluders...)
		lg.version++
	}
	if n := len(lg.Lights); n > cap(lg.lit) {
		lg.lit = append(lg.lit[:cap(lg.lit)], make([]lit, n-cap(lg.lit))...)
	}
	lg.lit = lg.lit[:len(lg.Lights)]
	for i, l := range lg.Lights {
		v := &lg.lit[i]
		moved := v.poly == nil || v.pos != l.Pos || v.radius != l.Radius
		if moved || v.version != lg.version {
			lg.near = nearLight(lg.near[:0], l, lg.Occluders)
			v.version = lg.version
			if moved || !slices.Equal(lg.near, v.near) {
				v.pos, v.radius = l.Pos, l.Radius
				v.near = append(v.near[:0], lg.near...)
				lg.angles = v.look(lg.angles)
				lg.Stats.Rebuilt++
			}
		}
		lg.Stats.Segments += len(v.near)
		lg.Stats.Rays += v.rays
		lg.Stats.Vertices += len(v.poly)
	}
}

// Draw multiplies the lighting over what the renderer has drawn so far,
// through the camera (no rotation for the light falloff's circle).
func (lg *Lighting) Draw(r *render.Renderer2D, cam Camera) {
	lg.update()
	view := cam.projection()
	r.BeginGroup()
	r.FillRect(0, 0, cam.Width, cam.Height, lg.Ambient)
	k := one(cam.PixelsPerUnit) * one(cam.Zoom)
	for li, l := range lg.Lights {
		p := render.NewPath()
		for i, v := range lg.lit[li].poly {
			s := view.screen(v)
			if i == 0 {
				p.MoveTo(s.X, s.Y)
			} else {
				p.LineTo(s.X, s.Y)
			}
		}
		p.Close()
		c := view.screen(l.Pos)
		edge := lg.Ambient
		edge.A = 0
		r.PushClipPath(p, render.NonZero)
		r.FillRadialRing(c.X, c.Y, 0, l.Radius*k, []render.GradientStop{{Pos: 0, Col: l.Color}, {Pos: 1, Col: edge}})
		r.PopClip()
	}
	r.EndGroup(render.BlendMultiply, 1)
}

// TileOccluders is the segments between a tilemap's solid cells and open
// ones (unit world units per cell, zero meaning 1): the horizontal ones from
// the lowest y, then the vertical ones from the lowest x. Edges that follow
// each other in a line and face the same way are one segment, since a light's
// work grows with the square of the segments near it. (Where two cells touch
// at a corner the edges in line face opposite ways: the corner stays an end,
// which Visibility needs.)
func TileOccluders(m *Tilemap, unit float32) []Segment {
	u := one(unit)
	solid := func(x, y int) bool {
		d, ok := m.Tileset.Tile(m.Get(x, y))
		return ok && d.Solid
	}
	// A cell's edge lies on grid line line, from at to at+1 along it, and
	// faces up the axis or down.
	type edge struct {
		line, at int
		up       bool
	}
	var rows, columns []edge
	for _, cc := range m.Chunks() {
		ch := m.Chunk(cc)
		for i, id := range ch.Cells {
			if d, ok := m.Tileset.Tile(id); !ok || !d.Solid {
				continue
			}
			x, y := CellOf(cc, i%ChunkSize, i/ChunkSize)
			if !solid(x, y+1) {
				rows = append(rows, edge{y + 1, x, true})
			}
			if !solid(x, y-1) {
				rows = append(rows, edge{y, x, false})
			}
			if !solid(x-1, y) {
				columns = append(columns, edge{x, y, false})
			}
			if !solid(x+1, y) {
				columns = append(columns, edge{x + 1, y, true})
			}
		}
	}
	var out []Segment
	merge := func(edges []edge, point func(line, at int) core.Vec2) {
		slices.SortFunc(edges, func(a, b edge) int {
			return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(a.at, b.at))
		})
		for i := 0; i < len(edges); {
			first := edges[i]
			n := 1
			for i+n < len(edges) && edges[i+n] == (edge{first.line, first.at + n, first.up}) {
				n++
			}
			out = append(out, Segment{point(first.line, first.at), point(first.line, first.at+n)})
			i += n
		}
	}
	merge(rows, func(y, x int) core.Vec2 { return core.V2(float32(x)*u, float32(y)*u) })
	merge(columns, func(x, y int) core.Vec2 { return core.V2(float32(x)*u, float32(y)*u) })
	return out
}
