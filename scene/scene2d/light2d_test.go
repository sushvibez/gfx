package scene2d

import (
	"math/rand"
	"slices"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// TestLightBounded (roadmap G2-24): a light considers only the segments
// within its radius, so walls far away cost it nothing; its polygon stops
// at the nearest wall.
func TestLightBounded(t *testing.T) {
	set := &Tileset{Name: "walls", Tiles: []TileDef{{Name: "wall", Solid: true}}}
	m := NewTilemap(set)
	m.Set(3, 0, 1)
	for x := 100; x < 400; x += 2 { // a long row of cells far away
		m.Set(x, 0, 1)
	}
	occ := TileOccluders(m, 1)
	poly, segs, rays := Visibility(Light2D{Pos: core.V2(0, 0.5), Radius: 5}, occ)
	if segs != 4 || len(occ) < 600 {
		t.Errorf("considered %d of %d segments, want the near cell's 4", segs, len(occ))
	}
	if rays != len(poly) || rays < 48 {
		t.Errorf("%d rays, %d vertices", rays, len(poly))
	}
	// Straight right the light stops at the cell's face, x 3.
	best := float32(99)
	for _, v := range poly {
		if v.Y > 0.45 && v.Y < 0.55 && v.X > 0 {
			best = min(best, v.X)
		}
	}
	if best < 2.99 || best > 3.01 {
		t.Errorf("to the right the light reaches x %.3f, want the wall at 3", best)
	}
}

// wallMap is a random map of walls, some cells touching only at a corner.
func wallMap(r *rand.Rand, w, h int, fill float32) *Tilemap {
	m := NewTilemap(&Tileset{Name: "walls", Tiles: []TileDef{{Name: "wall", Solid: true}, {Name: "grass"}}})
	for y := -h; y < h; y++ {
		for x := -w; x < w; x++ {
			if r.Float32() < fill {
				m.Set(x, y, 1)
				if r.Intn(2) == 0 { // longer walls
					m.Set(x+1, y, 1)
					m.Set(x+2, y, 1)
				}
			} else if r.Intn(4) == 0 {
				m.Set(x, y, 2)
			}
		}
	}
	return m
}

// cellOccluders is TileOccluders without joining: an edge for each side of a
// solid cell that faces an open one.
func cellOccluders(m *Tilemap, u float32) (out []Segment) {
	for _, cc := range m.Chunks() {
		for i := range ChunkSize * ChunkSize {
			x, y := CellOf(cc, i%ChunkSize, i/ChunkSize)
			if m.Get(x, y) != 1 {
				continue
			}
			for _, e := range [4][6]int{{0, 1, 0, 1, 1, 1}, {0, -1, 0, 0, 1, 0}, {-1, 0, 0, 0, 0, 1}, {1, 0, 1, 0, 1, 1}} {
				if m.Get(x+e[0], y+e[1]) != 1 {
					out = append(out, Segment{core.V2(float32(x+e[2])*u, float32(y+e[3])*u), core.V2(float32(x+e[4])*u, float32(y+e[5])*u)})
				}
			}
		}
	}
	return out
}

// TestTileOccludersCover: the segments cover each open side of a solid cell
// once and nothing else, and none could be joined to another.
func TestTileOccludersCover(t *testing.T) {
	for seed := int64(0); seed < 20; seed++ {
		m := wallMap(rand.New(rand.NewSource(seed)), 25, 12, 0.2)
		want := map[Segment]int{}
		for _, s := range cellOccluders(m, 1) {
			want[s]++
		}
		joined := TileOccluders(m, 1)
		for _, s := range joined {
			e := s.B.Sub(s.A)
			n := e.X + e.Y
			step := e.Scale(1 / n)
			for i := float32(0); i < n; i++ {
				want[Segment{s.A.Add(step.Scale(i)), s.A.Add(step.Scale(i + 1))}]--
			}
		}
		for s, n := range want {
			if n != 0 {
				t.Fatalf("seed %d: side %v is covered %d times too few", seed, s, n)
			}
		}
		if len(joined)*4 > len(want)*3 {
			t.Errorf("seed %d: %d segments for %d sides: walls are not joined", seed, len(joined), len(want))
		}
	}
}

// inPoly reports whether p is inside the polygon (even-odd).
func inPoly(poly []core.Vec2, p core.Vec2) bool {
	in := false
	for i, a := range poly {
		b := poly[(i+1)%len(poly)]
		if (a.Y > p.Y) != (b.Y > p.Y) && p.X < a.X+(p.Y-a.Y)/(b.Y-a.Y)*(b.X-a.X) {
			in = !in
		}
	}
	return in
}

// TestVisibilityLineOfSight: in random levels a point is in the light's
// polygon exactly when no side of a solid cell is between it and the light.
func TestVisibilityLineOfSight(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	lit, dark := 0, 0
	for level := range 150 {
		m := wallMap(r, 14, 14, 0.08)
		l := Light2D{Pos: core.V2(r.Float32()*4+0.013, r.Float32()*4+0.017), Radius: 3 + 8*r.Float32()}
		sides := cellOccluders(m, 1)
		sees := func(p core.Vec2) bool {
			d := p.Sub(l.Pos)
			dist := d.Length()
			for _, s := range sides {
				if h, ok := raySeg(l.Pos, d.Scale(1/dist), s); ok && h < dist {
					return false
				}
			}
			return true
		}
		poly, _, _ := Visibility(l, TileOccluders(m, 1))
	points:
		for range 1000 {
			a, d := 2*math32.Pi*r.Float32(), l.Radius*0.995*math32.Sqrt(r.Float32())
			p := l.Pos.Add(core.V2(math32.Cos(a), math32.Sin(a)).Scale(d))
			want := sees(p)
			for _, o := range []core.Vec2{{X: 0.01}, {X: -0.01}, {Y: 0.01}, {Y: -0.01}} {
				if sees(p.Add(o)) != want {
					continue points // on the edge of a shadow
				}
			}
			if want {
				lit++
			} else {
				dark++
			}
			if got := inPoly(poly, p); got != want {
				t.Errorf("level %d: light at %v, radius %v: %v is lit %v, want %v", level, l.Pos, l.Radius, p, got, want)
				break
			}
		}
	}
	if lit < 20000 || dark < 20000 {
		t.Errorf("%d points lit and %d dark: proves little", lit, dark)
	}
}

// TestLightingKeepsPolygons: whatever is done to the lights and occluders
// between frames, each light's polygon is the one found from nothing.
func TestLightingKeepsPolygons(t *testing.T) {
	for seed := int64(0); seed < 10; seed++ {
		r := rand.New(rand.NewSource(seed))
		pos := func() core.Vec2 { return core.V2(40*r.Float32()-20, 30*r.Float32()-15) }
		segment := func() Segment {
			a := pos()
			return Segment{a, a.Add(core.V2(4*r.Float32()-2, 4*r.Float32()-2))}
		}
		light := func() Light2D { return Light2D{Pos: pos(), Radius: 2 + 4*r.Float32()} }
		lg := &Lighting{Occluders: TileOccluders(wallMap(r, 20, 15, 0.05), 1)}
		for range 12 {
			lg.Lights = append(lg.Lights, light())
		}
		kept := 0
		for frame := range 300 {
			if len(lg.Occluders) == 0 {
				lg.Occluders = append(lg.Occluders, segment())
			}
			k, n := r.Intn(len(lg.Occluders)), r.Intn(len(lg.Lights))
			switch r.Intn(11) {
			case 0: // in place
				lg.Occluders[k].A.X += 0.25
			case 1:
				lg.Occluders = append(lg.Occluders, segment())
			case 2:
				lg.Occluders = slices.Delete(lg.Occluders, k, k+1)
			case 3: // other ones, as many
				lg.Occluders = slices.Clone(lg.Occluders)
				lg.Occluders[k] = segment()
			case 4:
				lg.Lights[n].Pos = pos()
			case 5:
				lg.Lights[n].Radius++
			case 6:
				lg.Lights = append(lg.Lights, light())
			case 7:
				if len(lg.Lights) > 2 {
					lg.Lights = slices.Delete(lg.Lights, n, n+1)
				}
			case 8:
				lg.Lights[0], lg.Lights[n] = lg.Lights[n], lg.Lights[0]
			case 9:
				if r.Intn(10) == 0 {
					lg.Occluders = nil
				}
			}
			lg.update()
			stats := LightStats{Lights: len(lg.Lights), Rebuilt: lg.Stats.Rebuilt}
			for i, l := range lg.Lights {
				poly, segs, rays := Visibility(l, lg.Occluders)
				near := 0
				for _, s := range lg.Occluders {
					if segDist(l.Pos, s) <= l.Radius {
						near++
					}
				}
				if near != segs {
					t.Fatalf("seed %d frame %d: light %d considers %d segments, %d are within its radius", seed, frame, i, segs, near)
				}
				if !slices.Equal(lg.lit[i].poly, poly) {
					t.Fatalf("seed %d frame %d: light %d of %d has a stale polygon", seed, frame, i, len(lg.Lights))
				}
				stats.Segments += segs
				stats.Rays += rays
				stats.Vertices += len(poly)
			}
			if lg.Stats != stats {
				t.Fatalf("seed %d frame %d: stats %+v, want %+v", seed, frame, lg.Stats, stats)
			}
			kept += len(lg.Lights) - lg.Stats.Rebuilt
		}
		if kept < 300 {
			t.Errorf("seed %d: only %d polygons kept over 300 frames", seed, kept)
		}
	}
}

// TestLightingWork: a still frame finds no polygon and allocates nothing; an
// occluder that moves costs only the lights it is near, and a light that
// moves only itself.
func TestLightingWork(t *testing.T) {
	m := wallMap(rand.New(rand.NewSource(1)), 60, 4, 0.1)
	lg := &Lighting{Occluders: append(TileOccluders(m, 1), Segment{core.V2(-50, 0), core.V2(-50, 1)})}
	for i := range 10 {
		lg.Lights = append(lg.Lights, Light2D{Pos: core.V2(float32(i)*10-50.5, 0.5), Radius: 4})
	}
	door := &lg.Occluders[len(lg.Occluders)-1]
	lg.update()
	if lg.Stats.Rebuilt != 10 {
		t.Errorf("the first frame found %d polygons, want 10", lg.Stats.Rebuilt)
	}
	if a := testing.AllocsPerRun(10, lg.update); a != 0 || lg.Stats.Rebuilt != 0 || lg.Stats.Segments == 0 {
		t.Errorf("a still frame: %v allocations, %+v", a, lg.Stats)
	}
	door.B.Y += 0.5
	if lg.update(); lg.Stats.Rebuilt != 1 {
		t.Errorf("a door moved by one light: %d polygons found, want 1", lg.Stats.Rebuilt)
	}
	if a := testing.AllocsPerRun(50, func() { lg.Lights[3].Pos.X += 0.001; lg.update() }); a != 0 || lg.Stats.Rebuilt != 1 {
		t.Errorf("a light moved: %v allocations and %d polygons found, want 0 and 1", a, lg.Stats.Rebuilt)
	}
}
