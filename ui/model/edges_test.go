//go:build linux || windows

package model

import (
	"fmt"
	"image"
	"math"
	"slices"
	"testing"

	"github.com/sushvibez/gfx/ui"
)

// covered is a scene of 2 m: a plate of 3 mm, and behind it, touching it,
// bodies with many edges. The plate is the first part.
func covered() *Model {
	m := &Model{Unit: "mm", Parts: []Part{block("plate", Point{0, 0, 0}, Point{2000, 1000, 3})}}
	for i := range 9 {
		for j := range 4 {
			x, y := 100+200*float64(i), 100+220*float64(j)
			m.Parts = append(m.Parts, block("behind", Point{x, y, -60}, Point{x + 130, y + 90, 0}))
			r := rod("round", Point{x + 65, y + 150, 0}, 40, 60)
			for k := range r.Points { // under the plate
				r.Points[k][2] -= 60
			}
			for k := range r.Edges {
				for l := range r.Edges[k].Points {
					r.Edges[k].Points[l][2] -= 60
				}
			}
			m.Parts = append(m.Parts, r)
		}
	}
	return m
}

// look turns the view and draws. zoom 1 shows about 2 m.
func (w *window) look(at Point, yaw, pitch, zoom float64) {
	w.t.Helper()
	w.v.cam = camera{center: at, yaw: yaw * math.Pi / 180, pitch: pitch * math.Pi / 180, scale: float64(w.v.w) / 2200 * zoom}
	w.again()
}

func (w *window) again() {
	w.t.Helper()
	w.v.touch()
	w.send(nil)
}

// inside calls f for each pixel in a flat outline and at least in pixels away
// from its border and the view's.
func (w *window) inside(in float64, f func(x, y int), outline ...Point) {
	var c [][2]float64
	for _, p := range outline {
		x, y := w.at(p)
		c = append(c, [2]float64{float64(x), float64(y)})
	}
	turn := 0.0
	for i, a := range c {
		b := c[(i+1)%len(c)]
		turn += a[0]*b[1] - a[1]*b[0]
	}
	r := w.v.rect
	for y := int(r.Y) + 60; y < int(r.Y+r.H)-60; y++ { // the tools float at the borders
	next:
		for x := int(r.X) + 60; x < int(r.X+r.W)-60; x++ {
			for i, a := range c {
				b := c[(i+1)%len(c)]
				dx, dy := b[0]-a[0], b[1]-a[1]
				if d := (dx*(float64(y)+0.5-a[1]) - dy*(float64(x)+0.5-a[0])) / math.Hypot(dx, dy) * math.Copysign(1, turn); !(d > in) {
					continue next
				}
			}
			f(x, y)
		}
	}
}

func lum(m *image.RGBA, x, y int) float64 {
	c := m.RGBAAt(x, y)
	return 0.3*float64(c.R) + 0.59*float64(c.G) + 0.11*float64(c.B)
}

// ways calls f with several samples to a pixel, and with one as in a very
// large view.
func ways(t *testing.T, f func(t *testing.T)) {
	was := smoothPixels
	defer func() { smoothPixels = was }()
	for _, n := range []int{was, 0} {
		smoothPixels = n
		t.Run(fmt.Sprintf("smooth=%v", n > 0), f)
	}
}

// TestHiddenEdges: what is behind a thin plate does not come through, from
// far or near, straight or aslant; nor does what is selected there.
func TestHiddenEdges(t *testing.T) {
	ways(t, func(t *testing.T) {
		w := open(t, "light", give(covered()))
		w.v.fit, w.v.home = false, false
		top := []Point{{0, 0, 3}, {2000, 0, 3}, {2000, 1000, 3}, {0, 1000, 3}}
		selected := []ref{{1, -1, 5}, {1, 1, -1}}
		differ := func(what string, a, b *image.RGBA) {
			t.Helper()
			n, all := 0, 0
			w.inside(3, func(x, y int) {
				all++
				if math.Abs(lum(a, x, y)-lum(b, x, y)) > 3 {
					n++
				}
			}, top...)
			if n > 0 || all < 300 {
				t.Errorf("%s: %d of the plate's %d pixels", what, n, all)
			}
		}
		for _, pitch := range []float64{90, 60, 35, 12, 5} {
			for _, zoom := range []float64{0.3, 1, 3, 20} {
				if pitch < 12 && zoom < 1 {
					continue // no inside is left
				}
				name := fmt.Sprintf("from %g° at %g", pitch, zoom)
				w.look(Point{170, 145, 3}, -63, pitch, zoom)
				with := w.image()
				if zoom == 1 && pitch == 35 {
					w.save("hidden-" + w.way())
				}
				w.v.edges = false
				w.again()
				bare := w.image()
				differ(name+", edges", with, bare)
				w.v.sel = selected
				w.again()
				differ(name+", selected", w.image(), bare)
				w.v.sel = nil
				for _, h := range selected {
					w.v.hover, w.v.over = h, true
					w.again()
					differ(name+", under the pointer", w.image(), bare)
				}
				w.v.over, w.v.edges = false, true
			}
		}
	})
}

// TestWholeEdges: the edges of what is seen have no gaps, however steep.
func TestWholeEdges(t *testing.T) {
	ways(t, func(t *testing.T) {
		// A plate on a table, so that behind each edge there is a face.
		m := &Model{Unit: "mm", Parts: []Part{block("plate", Point{300, 200, 0}, Point{1700, 800, 30}), block("table", Point{0, 0, -40}, Point{2000, 1000, 0})}}
		w := open(t, "light", give(m))
		w.v.fit, w.v.home = false, false
		for _, pitch := range []float64{90, 45, 20, 8, 3} {
			for _, yaw := range []float64{-90, -63, -45, 7} {
				for _, zoom := range []float64{1, 2.5} {
					w.look(Point{1000, 500, 0}, yaw, pitch, zoom)
					for _, kind := range []string{"edges", "selected", "under the pointer"} {
						for j, e := range m.Parts[0].Edges {
							a, b := wide(e.Points[0]), wide(e.Points[1])
							if a.Z != 30 || b.Z != 30 || kind != "edges" && j > 6 {
								continue
							}
							w.v.sel, w.v.over, w.v.edges = nil, false, false
							w.again()
							bare := w.image()
							switch kind {
							case "edges":
								w.v.edges = true
							case "selected":
								w.v.sel = []ref{{0, -1, int32(j)}}
							default:
								w.v.hover, w.v.over = ref{0, -1, int32(j)}, true
							}
							w.again()
							with := w.image()
							gaps, all := 0, 0
							const n = 700
							for i := 5; i < n-5; i++ {
								x, y := w.at(a.add(b.sub(a).mul(float64(i) / n)))
								if r := w.v.rect; x < r.X+60 || y < r.Y+60 || x > r.X+r.W-60 || y > r.Y+r.H-60 {
									continue
								}
								all++
								p, q := with.RGBAAt(int(x), int(y)), bare.RGBAAt(int(x), int(y))
								if math.Abs(float64(p.R)-float64(q.R))+math.Abs(float64(p.G)-float64(q.G))+math.Abs(float64(p.B)-float64(q.B)) < 30 {
									gaps++
								}
							}
							if gaps > 0 {
								t.Errorf("%s, pitch %g, yaw %g, zoom %g: edge %d has gaps at %d of %d places", kind, pitch, yaw, zoom, j, gaps, all)
							}
						}
					}
					w.v.sel, w.v.over, w.v.edges = nil, false, true
				}
			}
		}
		w.look(Point{1000, 500, 0}, -63, 8, 1)
		w.save("whole-" + w.way())
	})
}

// TestSmoothEdges: edges where one face runs smoothly into the next, such as
// those along a rounding, have no gaps either, from near and from far.
func TestSmoothEdges(t *testing.T) {
	ways(t, func(t *testing.T) {
		r := rod("rod", Point{1000, 500, 0}, 300, 900)
		r.Edges = nil
		for i := 0; i < 48; i += 6 {
			r.Edges = append(r.Edges, Edge{Points: [][3]float32{r.Points[2*i], r.Points[2*i+1]}, Form: Form{Kind: Straight, At: wide(r.Points[2*i]), Dir: Point{0, 0, 1}}})
		}
		w := open(t, "light", give(&Model{Unit: "mm", Parts: []Part{r}}))
		w.v.fit, w.v.home = false, false
		for _, zoom := range []float64{0.2, 1, 6} {
			for _, pitch := range []float64{60, 30, 4} {
				for yaw := -90.0; yaw < 0; yaw += 17 {
					w.look(Point{1000, 500, 450}, yaw, pitch, zoom)
					_, _, back := w.v.cam.axes()
					w.v.edges = false
					w.again()
					bare := w.image()
					w.v.edges = true
					w.again()
					with := w.image()
					gaps, all := 0, 0
					for _, e := range r.Edges {
						a, b := wide(e.Points[0]), wide(e.Points[1])
						least := 0.1
						if zoom < 1 {
							least = 0.6 // within 3 pixels of the rim an edge may fade
						}
						if n := (Point{a.X - 1000, a.Y - 500, 0}).unit(); n.dot(Point{back.X, back.Y, 0}.unit()) < least {
							continue
						}
						for i := 5; i < 695; i++ {
							x, y := w.at(a.add(b.sub(a).mul(float64(i) / 700)))
							if r := w.v.rect; x < r.X+60 || y < r.Y+60 || x > r.X+r.W-60 || y > r.Y+r.H-60 {
								continue
							}
							all++
							p, q := with.RGBAAt(int(x), int(y)), bare.RGBAAt(int(x), int(y))
							if math.Abs(float64(p.R)-float64(q.R))+math.Abs(float64(p.G)-float64(q.G))+math.Abs(float64(p.B)-float64(q.B)) < 30 {
								gaps++
							}
						}
					}
					if gaps > 0 || zoom <= 1 && all < 700 {
						t.Errorf("pitch %g, yaw %g, zoom %g: gaps at %d of %d places", pitch, yaw, zoom, gaps, all)
					}
				}
			}
		}
		w.look(Point{1000, 500, 450}, -63, 30, 1)
		w.save("smooth-" + w.way())
	})
}

// stack is a small part of many thin discs.
func stack(c Point) Part {
	out := Part{Name: "stack", Color: ui.RGB(0xd98a3b)}
	for i := range 12 {
		r := rod("", c, 10+2*float64(i%2), 2)
		up := c.Z + 2*float64(i)
		k := uint32(len(out.Points))
		for _, q := range r.Points {
			out.Points = append(out.Points, [3]float32{q[0], q[1], q[2] + float32(up)})
		}
		out.Normals = append(out.Normals, r.Normals...)
		for _, f := range r.Faces {
			f.From, f.To = f.From+len(out.Triangles), f.To+len(out.Triangles)
			f.Form = Form{}
			out.Faces = append(out.Faces, f)
		}
		for _, q := range r.Triangles {
			out.Triangles = append(out.Triangles, [3]uint32{q[0] + k, q[1] + k, q[2] + k})
		}
		for _, e := range r.Edges {
			var pts [][3]float32
			for _, q := range e.Points {
				pts = append(pts, [3]float32{q[0], q[1], q[2] + float32(up)})
			}
			out.Edges = append(out.Edges, Edge{Points: pts})
		}
	}
	return out
}

// TestSmallParts: from far away a small part with many edges has its own
// colour, near by it has its edges.
func TestSmallParts(t *testing.T) {
	ways(t, func(t *testing.T) {
		m := &Model{Unit: "mm", Parts: []Part{block("plate", Point{0, 0, -20}, Point{2000, 1000, 0})}}
		for i := range 10 {
			m.Parts = append(m.Parts, stack(Point{200 + 150*float64(i), 500, 0}))
		}
		w := open(t, "light", give(m))
		w.v.fit, w.v.home = false, false
		for _, c := range []struct {
			zoom     float64
			from, to float64 // of the lightness it has without edges
		}{{0.5, 0.88, 1.01}, {1, 0.88, 1.01}, {2, 0.8, 1.01}, {25, 0.5, 0.97}} {
			w.look(Point{800, 500, 10}, -63, 30, c.zoom)
			with := w.image()
			if c.zoom == 2 {
				w.save("small-" + w.way())
			}
			w.v.edges = false
			w.again()
			bare := w.image()
			w.v.edges = true
			sum, was, n := 0.0, 0.0, 0
			r := w.v.rect
			for y := int(r.Y) + 60; y < int(r.Y+r.H)-60; y++ {
				for x := int(r.X) + 60; x < int(r.X+r.W)-60; x++ {
					if q := bare.RGBAAt(x, y); int(q.R) > int(q.B)+40 {
						sum, was, n = sum+lum(with, x, y), was+lum(bare, x, y), n+1
					}
				}
			}
			if q := sum / was; n < 20 || q < c.from || q > c.to {
				t.Errorf("at %g: %.2f of the lightness, %d pixels", c.zoom, q, n)
			} else {
				t.Logf("at %g: %.2f of the lightness, %d pixels", c.zoom, q, n)
			}
		}
	})
}

// TestSmoothOutline: between a body and the ground there are shades.
func TestSmoothOutline(t *testing.T) {
	w := open(t, "light", give(&Model{Unit: "mm", Parts: []Part{block("plate", Point{0, 0, 0}, Point{1000, 600, 10})}}))
	w.v.fit, w.v.home, w.v.edges = false, false, false
	w.look(Point{500, 300, 0}, -75, 90, 1)
	m := w.image()
	in, out := w.pixel(Point{500, 300, 10}), w.pixel(Point{500, -100, 10})
	n := 0
	for i := range 100 {
		x, y := w.at(Point{300 + 4*float64(i), 0, 10})
		for d := -1; d <= 1; d++ {
			if g := int(m.RGBAAt(int(x), int(y)+d).R); g > min(in[0], out[0])+8 && g < max(in[0], out[0])-8 {
				n++
				break
			}
		}
	}
	if n < 40 {
		t.Errorf("only %d of 100 places are shaded (%v, %v)", n, in, out)
	}
}

// way names a picture by how it was drawn.
func (w *window) way() string { return fmt.Sprintf("%d", w.v.paint.samples) }

// TestHiddenPick: an edge behind the plate is not under the pointer either, the
// plate's own ones are.
func TestHiddenPick(t *testing.T) {
	w := open(t, "light", give(covered()))
	w.v.fit, w.v.home = false, false
	w.look(Point{170, 145, 3}, -63, 60, 1)
	e := w.v.scene.m.Parts[1].Edges
	for _, l := range e {
		w.move(wide(l.Points[0]).mid(wide(l.Points[1])))
		if h := w.v.hover; !w.v.over || h.part != 0 || h.edge >= 0 {
			t.Errorf("over a hidden edge the pointer is on %v, %v", h, w.v.over)
		}
	}
	w.move(Point{500, 0, 3})
	if h := w.v.hover; h.part != 0 || h.edge < 0 {
		t.Errorf("over the plate's edge the pointer is on %v", h)
	}
}

// TestRest: what a picture is drawn in goes when it is done, and comes again.
func TestRest(t *testing.T) {
	ways(t, func(t *testing.T) {
		w := open(t, "light", give(covered()))
		p, dev := w.v.paint, w.v.ctx.App.Device
		before, held := w.image(), dev.AllocatedBytes()
		p.rest()
		p.rest()
		w.send(nil)
		pixels := int64(p.w * p.h)
		want := 32 * pixels
		if p.samples == 1 {
			want = 4 * pixels
		}
		if gone := held - dev.AllocatedBytes(); gone < want {
			t.Errorf("%d bytes a pixel came back of %d", gone/pixels, want/pixels)
		}
		w.again()
		if after := w.image(); !slices.Equal(before.Pix, after.Pix) {
			t.Error("the picture is another one")
		}
	})
	// With a selection from one way of drawing to the other.
	w := open(t, "light", give(sample()))
	w.click(Point{20, 12, 20}, 1, false)
	was := smoothPixels
	defer func() { smoothPixels = was }()
	smoothPixels = 0
	if fresh, err := w.v.paint.resize(700, 500); !fresh || err != nil || w.v.paint.samples != 1 {
		t.Fatal(fresh, err, w.v.paint.samples)
	}
	w.again()
	if c := w.pixel(Point{20, 5, 20}); c[2] < c[0]+20 {
		t.Errorf("the selected face is %v", c)
	}
}
