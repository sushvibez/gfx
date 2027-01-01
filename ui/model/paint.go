package model

import (
	"cmp"
	"math"
	"slices"
	"time"
	"unsafe"

	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
)

// Paint is a colour over some faces and parts of a picture.
type Paint struct {
	On    []Marked
	Color ui.RGBA
	Fill  bool    // the faces are that colour, else only their borders
	Rim   float32 // how wide the borders are drawn, 0 for not at all
	// Through has them seen faintly where something is in front of them.
	Through bool
}

// Paint sets the colours, one over the other in their order, until the next
// Show. What is hidden has none.
func (p *Picture) Paint(l []Paint) {
	p.v.coats, p.v.coated = l, false
	p.v.touch()
}

// Only is a part of some of a part's faces, without its edges.
func (p *Part) Only(faces []int) Part {
	out := Part{Name: p.Name, Color: p.Color}
	own := map[uint32]uint32{}
	for _, f := range faces {
		if f < 0 || f >= len(p.Faces) {
			continue
		}
		x := p.Faces[f]
		from := len(out.Triangles)
		for _, t := range p.Triangles[x.From:x.To] {
			for i, k := range t {
				n, ok := own[k]
				if !ok {
					n = uint32(len(out.Points))
					own[k] = n
					out.Points = append(out.Points, p.Points[k])
					if p.Normals != nil {
						out.Normals = append(out.Normals, p.Normals[k])
					}
					if p.Colors != nil {
						out.Colors = append(out.Colors, p.Colors[k])
					}
					if p.Alpha != nil {
						out.Alpha = append(out.Alpha, p.Alpha[k])
					}
				}
				t[i] = n
			}
			out.Triangles = append(out.Triangles, t)
		}
		out.Faces = append(out.Faces, Face{From: from, To: len(out.Triangles), Form: x.Form})
	}
	return out
}

// rim calls do for each piece of the border of a face: the sides that only one
// of its triangles has. Points at the same place count as one, so the seam of a
// cylinder is no border.
func (p *Part) rim(face int, do func(a, b [3]float32)) {
	l := p.Triangles
	if face >= 0 && face < len(p.Faces) {
		l = l[p.Faces[face].From:p.Faces[face].To]
	}
	b := noBox
	for _, t := range l {
		for _, k := range t {
			b = b.with(wide(p.Points[k]))
		}
	}
	if b.empty() {
		return
	}
	cell := max(b.radius()*2e-6, 1e-12)
	type place [3]int64
	type side [2]place
	at := func(k uint32) place {
		q := wide(p.Points[k]).sub(b.lo).mul(1 / cell)
		return place{int64(math.Round(q.X)), int64(math.Round(q.Y)), int64(math.Round(q.Z))}
	}
	type seen struct {
		n    int
		a, b uint32
	}
	sides := map[side]*seen{}
	var order []*seen
	for _, t := range l {
		q := [3]place{at(t[0]), at(t[1]), at(t[2])}
		for i := range 3 {
			j := (i + 1) % 3
			if q[i] == q[j] {
				continue
			}
			s := side{q[i], q[j]}
			if slices.Compare(s[0][:], s[1][:]) > 0 {
				s[0], s[1] = s[1], s[0]
			}
			x := sides[s]
			if x == nil {
				x = &seen{a: t[i], b: t[j]}
				sides[s] = x
				order = append(order, x)
			}
			x.n++
		}
	}
	for _, x := range order {
		if x.n == 1 {
			do(p.Points[x.a], p.Points[x.b])
		}
	}
}

// rims is rim for a face, or for all of a part: its own edges, if it has any.
func (p *Part) rims(face int, do func(a, b [3]float32)) {
	switch {
	case face >= 0 || len(p.Faces) == 0 && len(p.Edges) == 0:
		p.rim(face, do)
	case len(p.Edges) > 0:
		for i := range p.Edges {
			l := p.Edges[i].Points
			for k := 1; k < len(l); k++ {
				do(l[k-1], l[k])
			}
		}
	default:
		for i := range p.Faces {
			p.rim(i, do)
		}
	}
}

// coat is a Paint on the graphics card.
type coat struct {
	marks
	p Paint
	// The views of its faces and borders, and of both seen through something.
	views [4]*gpu.Buffer
}

func (c *coat) release() {
	c.marks.release()
	for _, b := range c.views {
		if b != nil {
			b.Release()
		}
	}
	*c = coat{}
}

// setCoats gives the painter the colours over a scene.
func (r *painter) setCoats(s *scene, l []Paint, shows []bool) {
	r.dropCoats()
	for _, p := range l {
		var refs []ref
		var lines []float32
		for _, m := range p.On {
			if m.Part < 0 || m.Part >= len(s.parts) || !shows[m.Part] || m.Face >= len(s.m.Parts[m.Part].Faces) {
				continue
			}
			refs = append(refs, ref{int32(m.Part), int32(m.Face), -1})
			if p.Rim > 0 {
				s.m.Parts[m.Part].rims(m.Face, func(a, b [3]float32) { lines = appendLine(lines, a, b, 0) })
			}
		}
		if len(refs) == 0 || len(lines) > bufLines*lineWords {
			continue
		}
		c := coat{p: p}
		for i := range c.views {
			c.views[i] = r.dev.CreateBuffer(gpu.BufferUniform|gpu.BufferCopyDst, viewSize)
		}
		if p.Fill {
			r.mark(&c.marks, s, viewBody, refs)
		}
		if len(lines) > 0 {
			c.lines, c.nLines = r.upload(gpu.BufferVertex, unsafe.Pointer(&lines[0]), len(lines)), len(lines)/lineWords
		}
		r.coats = append(r.coats, c)
	}
}

func (r *painter) dropCoats() {
	for i := range r.coats {
		r.coats[i].release()
	}
	r.coats = nil
}

// throughFill and throughRim are how much is left of what is seen through
// something else.
const (
	throughFill = 0.3
	throughRim  = 0.4
)

// drawFills draws the faces of the coats into the pass of the model.
func (r *painter) drawFills(pass *gpu.RenderPass, s *scene, shows []bool, l *gpu.RenderPipeline, view int, through bool) (done func()) {
	var binds []*gpu.BindGroup
	pass.SetPipeline(l)
	for i := range r.coats {
		c := &r.coats[i]
		if !c.p.Fill || through && !c.p.Through {
			continue
		}
		draw := func(b *gpuBatch, from, n int) {
			g := r.bindFor(l, b, c.views[view])
			binds = append(binds, g)
			pass.SetBindGroup(0, g)
			pass.Draw(n, 1, from, 0)
		}
		if c.n > 0 {
			draw(&c.mesh, 0, c.n)
		}
		for _, j := range c.parts {
			if n := len(s.m.Parts[j].Triangles); n > 0 && shows[j] {
				draw(&r.batches[s.parts[j].batch], 3*s.parts[j].first, 3*n)
			}
		}
	}
	return func() {
		for _, g := range binds {
			g.Release()
		}
	}
}

// drawRims draws the borders of the coats over the model.
func (r *painter) drawRims(pass *gpu.RenderPass) (done func()) {
	var binds []*gpu.BindGroup
	layout := r.line.BindGroupLayout(0)
	defer layout.Release()
	pass.SetPipeline(r.line)
	for i := range r.coats {
		c := &r.coats[i]
		if c.nLines == 0 {
			continue
		}
		pass.SetVertexBuffer(0, c.lines)
		for _, view := range []int{3, 1} {
			if view == 3 && !c.p.Through {
				continue
			}
			g := r.dev.CreateBindGroup(layout, gpu.BindGroupEntry{Binding: 0, Buffer: c.views[view]}, gpu.BindGroupEntry{Binding: 1, TextureView: r.depV})
			binds = append(binds, g)
			pass.SetBindGroup(0, g)
			pass.Draw(6, c.nLines, 0, 0)
		}
	}
	return func() {
		for _, g := range binds {
			g.Release()
		}
	}
}

// ---- pins -------------------------------------------------------------------

// Pin is a small sign beside a place of the model, with a line to it.
type Pin struct {
	ID     int
	On     []Marked // it stands at one of these that is seen
	At     *Point   // or at this place
	W, H   float32
	Chosen bool // above the others, and at the edge of the picture if its place is outside
	Color  ui.RGBA
	// Draw draws the sign about its middle. behind says that its place is
	// behind something.
	Draw func(r *render.Renderer2D, f *render.Font, x, y float32, behind bool)
}

// pin is one, with the places that it may stand at.
type pin struct {
	Pin
	spots  []Point
	at     int // the spot
	behind bool
	stale  bool
	way    int     // the direction of its sign
	rect   ui.Rect // of its sign in the picture, none while it is not drawn
}

// Pins sets the signs, those that matter most first, until the next Show.
func (p *Picture) Pins(l []Pin) {
	v := p.v
	old := v.pins
	v.pins = nil
	if v.scene == nil {
		return
	}
	for _, x := range l {
		q := pin{Pin: x, stale: true}
		if x.At != nil {
			q.spots = []Point{*x.At}
		} else if q.spots = v.scene.spots(x.On, v.shows); len(q.spots) == 0 {
			continue
		}
		if i := slices.IndexFunc(old, func(o pin) bool { return o.ID == x.ID }); i >= 0 {
			q.way = old[i].way
			if old[i].at < len(q.spots) && q.spots[old[i].at] == old[i].spots[old[i].at] {
				q.at = old[i].at
			}
		}
		v.pins = append(v.pins, q)
	}
	slices.SortStableFunc(v.pins, func(a, b pin) int {
		switch {
		case a.Chosen == b.Chosen:
			return 0
		case a.Chosen:
			return -1
		}
		return 1
	})
	v.touch()
}

// PinAt is where the sign with an ID was drawn in the window; ok is false if it was not.
func (p *Picture) PinAt(id int) (r ui.Rect, ok bool) {
	for i := range p.v.pins {
		if q := &p.v.pins[i]; q.ID == id && q.rect.W > 0 {
			return ui.Rect{X: p.v.rect.X + q.rect.X, Y: p.v.rect.Y + q.rect.Y, W: q.rect.W, H: q.rect.H}, true
		}
	}
	return ui.Rect{}, false
}

// maxSpots is how many places are tried for a pin.
const maxSpots = 12

// spots are places on some faces: the middles of the largest triangles, and
// then of their borders, for the wall of a hole is seen only from its end.
func (s *scene) spots(l []Marked, shows []bool) (out []Point) {
	type spot struct {
		at   Point
		area float64
	}
	var in []spot
	var border []Point
	for _, m := range l {
		if m.Part < 0 || m.Part >= len(s.parts) || !shows[m.Part] {
			continue
		}
		p := &s.m.Parts[m.Part]
		for _, c := range s.parts[m.Part].chunks {
			if m.Face >= 0 && int(c.face) != m.Face {
				continue
			}
			for _, t := range p.Triangles[c.from:c.to] {
				a, b, d := wide(p.Points[t[0]]), wide(p.Points[t[1]]), wide(p.Points[t[2]])
				x := spot{a.add(b).add(d).mul(1.0 / 3), b.sub(a).cross(d.sub(a)).len()}
				if len(in) == maxSpots/2 && x.area <= in[len(in)-1].area {
					continue
				}
				i, _ := slices.BinarySearchFunc(in, x.area, func(y spot, area float64) int { return cmp.Compare(area, y.area) })
				in = slices.Insert(in, i, x)
				in = in[:min(len(in), maxSpots/2)]
			}
		}
		if m.Face >= 0 && m.Face < len(p.Faces) && len(border) < 4000 {
			p.rim(m.Face, func(a, b [3]float32) { border = append(border, wide(a).mid(wide(b))) })
		}
	}
	for _, x := range in {
		out = append(out, x.at)
	}
	n := maxSpots - len(out)
	for i := range min(n, len(border)) {
		out = append(out, border[i*len(border)/min(n, len(border))])
	}
	return out
}

// seenAt reports whether nothing is in front of a place.
func (v *view) seenAt(p Point) bool {
	_, _, back := v.cam.axes()
	far := 2*v.scene.box.radius() + 1
	h, ok := v.scene.surface(ray{p.add(back.mul(far)), back.mul(-1)}, v.shows)
	return !ok || h.along >= far*(1-2e-4)
}

// inside reports whether a place is in the picture, a little from its edge.
func (v *view) inView(p Point) bool {
	x, y := v.cam.toScreen(p, v.w, v.h)
	return x >= 4 && y >= 4 && x <= v.w-4 && y <= v.h-4
}

// settle finds out which spots are seen, for as long as a frame can spare. It
// reports whether there is more to do.
func (v *view) settle() bool {
	if v.pinsFor != v.cam || v.pinsIn != [2]float32{v.w, v.h} {
		v.pinsFor, v.pinsIn = v.cam, [2]float32{v.w, v.h}
		for i := range v.pins {
			v.pins[i].stale = true
		}
	}
	began := time.Now()
	for k := range v.pins {
		i := (v.settled + k) % len(v.pins)
		p := &v.pins[i]
		if !p.stale {
			continue
		}
		if time.Since(began) > 2*time.Millisecond {
			v.settled = i
			return true
		}
		p.stale, p.behind = false, true
		best := -1
		for n := range p.spots { // the one that it has first, so that it stays
			j := (p.at + n) % len(p.spots)
			if !v.inView(p.spots[j]) {
				continue
			}
			if v.seenAt(p.spots[j]) {
				best, p.behind = j, false
				break
			}
			if best < 0 {
				best = j
			}
		}
		if best >= 0 {
			p.at = best
		}
	}
	v.settled = 0
	return false
}

// aside are the directions that a sign may lie in from its place.
var aside = [8][2]float32{{0.7, -0.7}, {-0.7, -0.7}, {0.7, 0.7}, {-0.7, 0.7}, {0, -1}, {1, 0}, {0, 1}, {-1, 0}}

func apart(a, b ui.Rect, room float32) bool {
	return a.X >= b.X+b.W+room || b.X >= a.X+a.W+room || a.Y >= b.Y+b.H+room || b.Y >= a.Y+a.H+room
}

// drawPins draws the signs, each where there is room for it. One without room
// is left out.
func (v *view) drawPins(r *render.Renderer2D, f *render.Font, rect ui.Rect) {
	if len(v.pins) == 0 {
		return
	}
	if v.settle() {
		v.s.Redraw()
	}
	var taken []ui.Rect
	if q, ok := v.cubeRect(); ok {
		taken = append(taken, ui.Rect{X: q.X - v.rect.X, Y: q.Y - v.rect.Y, W: q.W, H: q.H})
	}
	all := ui.Rect{W: v.w, H: v.h}
	free := func(q ui.Rect) bool {
		if q.X < 2 || q.Y < 2 || q.X+q.W > all.W-2 || q.Y+q.H > all.H-2 {
			return false
		}
		return !slices.ContainsFunc(taken, func(o ui.Rect) bool { return !apart(o, q, 2) })
	}
	for i := range v.pins {
		p := &v.pins[i]
		p.rect = ui.Rect{}
		x, y := v.cam.toScreen(p.spots[p.at], v.w, v.h)
		if x < 0 || y < 0 || x > v.w || y > v.h {
			if p.Chosen {
				x, y = min(max(x, p.W/2+4), v.w-p.W/2-4), min(max(y, p.H/2+4), v.h-p.H/2-4)
				p.rect = ui.Rect{X: x - p.W/2, Y: y - p.H/2, W: p.W, H: p.H}
				taken = append(taken, p.rect)
			}
			continue
		}
		for _, d := range []float32{22, 40, 62} {
			for n := range aside {
				w := (p.way + n) % len(aside)
				cx, cy := x+aside[w][0]*(d+p.W/2-9), y+aside[w][1]*d
				if q := (ui.Rect{X: cx - p.W/2, Y: cy - p.H/2, W: p.W, H: p.H}); free(q) {
					p.rect, p.way = q, w
					break
				}
			}
			if p.rect.W > 0 {
				break
			}
		}
		if p.rect.W > 0 {
			taken = append(taken, p.rect)
		}
	}
	for i := len(v.pins) - 1; i >= 0; i-- { // the first above the others
		p := &v.pins[i]
		if p.rect.W == 0 {
			continue
		}
		c := p.Color
		if p.behind {
			c.A *= 0.5
		}
		x, y := v.cam.toScreen(p.spots[p.at], v.w, v.h)
		cx, cy := p.rect.X+p.rect.W/2, p.rect.Y+p.rect.H/2
		var l render.Path
		l.MoveTo(rect.X+cx, rect.Y+cy)
		l.LineTo(rect.X+x, rect.Y+y)
		r.StrokePathAA(&l, 1.5, c)
		if x >= 0 && y >= 0 && x <= v.w && y <= v.h {
			r.FillRoundRect(rect.X+x-2.5, rect.Y+y-2.5, 5, 5, 2.5, c)
		}
		p.Draw(r, f, rect.X+cx, rect.Y+cy, p.behind)
	}
}

// pinAt is the sign at a place in the window, nil for none.
func (v *view) pinAt(x, y float32) *pin {
	x, y = x-v.rect.X, y-v.rect.Y
	for i := range v.pins {
		if q := v.pins[i].rect; q.W > 0 && x >= q.X-2 && y >= q.Y-2 && x < q.X+q.W+2 && y < q.Y+q.H+2 {
			return &v.pins[i]
		}
	}
	return nil
}
