package model

import (
	"cmp"
	"math"
	"slices"
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// A section opens the model at a plane across x, y or z. What the plane goes
// through is closed there, as if it had been sawn, where a part's triangles
// are the whole skin of a body. Where they are not it stays open, and the view
// says so.

// cut is such a plane and what it goes through.
type cut struct {
	axis int     // that it lies across: 0 to 2
	side float64 // 1: what lies further along the axis is gone; -1: what lies before
	at   float64 // from the model's origin
	caps []cap2D // the largest first
	open []int   // the parts that can't be closed
}

// cap2D closes a part. Its places are in the plane, along the two axes that
// come after the cut's.
type cap2D struct {
	part   int
	border []seg
	lo, hi [2]float64
}

type seg struct{ a, b [2]float64 }

func (a Point) along(axis int) float64 {
	switch axis {
	case 0:
		return a.X
	case 1:
		return a.Y
	}
	return a.Z
}

func axisPoint(axis int, x, u, v float64) Point {
	switch axis {
	case 0:
		return Point{x, u, v}
	case 1:
		return Point{v, x, u}
	}
	return Point{u, v, x}
}

// gone reports whether a place is cut away; without a cut none is.
func (c *cut) gone(p Point) bool { return c != nil && c.side*(p.along(c.axis)-c.at) > 0 }

func (c *cut) flat(p Point) [2]float64 {
	return [2]float64{p.along((c.axis + 1) % 3), p.along((c.axis + 2) % 3)}
}

// plane is the cut as the shaders have it: gone is where it is above 0.
func (c *cut) plane() [4]float32 {
	if c == nil {
		return [4]float32{}
	}
	n := axisPoint(c.axis, c.side, 0, 0)
	return [4]float32{float32(n.X), float32(n.Y), float32(n.Z), float32(-c.side * c.at)}
}

// section cuts the parts that show.
func (s *scene) section(axis int, side, at float64, shows []bool) *cut {
	// A hair before a face that lies in the plane, so that the face is either
	// there or not.
	size := s.box.radius() + math.Abs(s.box.lo.along(axis)) + math.Abs(s.box.hi.along(axis))
	c := &cut{axis: axis, side: side, at: float64(float32(at - side*2e-6*size))}
	crosses := func(b box) bool { return b.lo.along(axis) <= c.at && b.hi.along(axis) >= c.at }
	for i := range s.parts {
		ps, p := &s.parts[i], &s.m.Parts[i]
		if !shows[i] || len(p.Triangles) == 0 || !crosses(ps.box) {
			continue
		}
		var l []seg
		for _, k := range ps.chunks {
			if !crosses(k.box) {
				continue
			}
			for _, t := range p.Triangles[k.from:k.to] {
				q := [3]Point{wide(p.Points[t[0]]), wide(p.Points[t[1]]), wide(p.Points[t[2]])}
				g := [3]bool{c.gone(q[0]), c.gone(q[1]), c.gone(q[2])}
				if g[0] == g[1] && g[1] == g[2] {
					continue
				}
				var ends [2][2]float64
				n := 0
				for j := range 3 {
					if e := (j + 1) % 3; g[j] != g[e] {
						ends[n] = c.through(q[j], q[e])
						n++
					}
				}
				if ends[0] != ends[1] {
					l = append(l, seg{ends[0], ends[1]})
				}
			}
		}
		if len(l) == 0 {
			continue
		}
		l, closed := closeUp(l, 2e-3*ps.box.radius())
		if !closed {
			c.open = append(c.open, i)
			continue
		}
		x := cap2D{part: i, border: l, lo: l[0].a, hi: l[0].a}
		for _, e := range l {
			for j := range 2 {
				x.lo[j], x.hi[j] = min(x.lo[j], e.a[j], e.b[j]), max(x.hi[j], e.a[j], e.b[j])
			}
		}
		c.caps = append(c.caps, x)
	}
	// Bodies may lie in each other, as a screw does in its thread: the smaller
	// one is seen.
	size2 := func(x cap2D) float64 { return (x.hi[0] - x.lo[0]) * (x.hi[1] - x.lo[1]) }
	slices.SortStableFunc(c.caps, func(a, b cap2D) int { return cmp.Compare(size2(b), size2(a)) })
	return c
}

// through is where the plane meets the side of a triangle. The two triangles at
// a side get the same place to the last bit, whichever end they begin with.
func (c *cut) through(a, b Point) [2]float64 {
	if a.X > b.X || a.X == b.X && (a.Y > b.Y || a.Y == b.Y && a.Z > b.Z) {
		a, b = b, a
	}
	x, y := a.along(c.axis), b.along(c.axis)
	p, q, t := c.flat(a), c.flat(b), (c.at-x)/(y-x)
	return [2]float64{p[0] + t*(q[0]-p[0]), p[1] + t*(q[1]-p[1])}
}

// maxLoose is how many ends without a neighbour are joined.
const maxLoose = 2000

// closeUp joins ends that lie within near of each other. It reports whether all
// lines are closed then.
func closeUp(l []seg, near float64) ([]seg, bool) {
	count := make(map[[2]float64]int, len(l))
	for _, e := range l {
		count[e.a]++
		count[e.b]++
	}
	var loose [][2]float64
	for _, e := range l { // in an order that stays the same
		for _, p := range [2][2]float64{e.a, e.b} {
			if count[p]%2 == 1 {
				loose = append(loose, p)
				count[p]++
			}
		}
	}
	if len(loose) > maxLoose {
		return l, false
	}
	for len(loose) > 1 {
		p, best, at := loose[0], near, -1
		for i, q := range loose[1:] {
			if d := math.Hypot(p[0]-q[0], p[1]-q[1]); d <= best {
				best, at = d, i+1
			}
		}
		if at < 0 {
			return l, false
		}
		l = append(l, seg{p, loose[at]})
		loose = slices.Delete(loose, at, at+1)[1:]
	}
	return l, len(loose) == 0
}

// has reports whether a place in the plane is in the cap.
func (c *cap2D) has(p [2]float64) bool {
	if p[0] < c.lo[0] || p[0] > c.hi[0] || p[1] < c.lo[1] || p[1] > c.hi[1] {
		return false
	}
	in := false
	for _, e := range c.border {
		if (e.a[1] > p[1]) != (e.b[1] > p[1]) && e.a[0]+(p[1]-e.a[1])/(e.b[1]-e.a[1])*(e.b[0]-e.a[0]) > p[0] {
			in = !in
		}
	}
	return in
}

// capAt is where a ray meets what closes the parts.
func (c *cut) capAt(r ray) (part int, along float64, ok bool) {
	if c == nil {
		return 0, 0, false
	}
	d := r.dir.along(c.axis)
	if math.Abs(d) < 1e-9 {
		return 0, 0, false
	}
	along = (c.at - r.at.along(c.axis)) / d
	p := c.flat(r.at.add(r.dir.mul(along)))
	for i := range slices.Backward(c.caps) {
		if c.caps[i].has(p) {
			return c.caps[i].part, along, true
		}
	}
	return 0, 0, false
}

// slab is a piece of a cap between two heights, with straight sides.
type slab struct{ low, high, lowLeft, lowRight, highLeft, highRight float64 }

// slabs fill the cap: what an odd number of its lines goes around.
func (c *cap2D) slabs() (out []slab) {
	l := make([]seg, 0, len(c.border))
	heights := make([]float64, 0, 2*len(c.border))
	for _, e := range c.border {
		if e.a[1] == e.b[1] {
			continue
		}
		if e.a[1] > e.b[1] {
			e.a, e.b = e.b, e.a
		}
		l = append(l, e)
		heights = append(heights, e.a[1], e.b[1])
	}
	slices.Sort(heights)
	heights = slices.Compact(heights)
	slices.SortStableFunc(l, func(a, b seg) int {
		switch {
		case a.a[1] < b.a[1]:
			return -1
		case a.a[1] > b.a[1]:
			return 1
		}
		return 0
	})
	// Pieces above each other overlap by a hair, so that nothing shines through.
	hair := 1e-5 * math.Hypot(c.hi[0]-c.lo[0], c.hi[1]-c.lo[1])
	at := func(e *seg, y float64) float64 {
		t := min(max((y-e.a[1])/(e.b[1]-e.a[1]), 0), 1)
		return e.a[0] + t*(e.b[0]-e.a[0])
	}
	type between struct {
		left, right int
		from        float64
	}
	from := make([]int, len(l)) // by the line to the left: 1 + its place in was
	done := func(b between, y float64) {
		low, high := b.from-hair, y+hair
		p, q := &l[b.left], &l[b.right]
		out = append(out, slab{low, high, at(p, low), at(q, low), at(p, high), at(q, high)})
	}
	type side struct {
		i int
		x float64
	}
	var now []side
	var was, is []between
	next := 0
	for k := 1; k < len(heights); k++ {
		low, high := heights[k-1], heights[k]
		now = slices.DeleteFunc(now, func(s side) bool { return l[s.i].b[1] <= low })
		for ; next < len(l) && l[next].a[1] <= low; next++ {
			now = append(now, side{i: next})
		}
		for i := range now {
			now[i].x = at(&l[now[i].i], (low+high)/2)
		}
		for i := 1; i < len(now); i++ { // it is nearly in order
			for j := i; j > 0 && now[j].x < now[j-1].x; j-- {
				now[j], now[j-1] = now[j-1], now[j]
			}
		}
		is = is[:0]
		for j, b := range was {
			from[b.left] = j + 1
		}
		for i := 0; i+1 < len(now); i += 2 {
			b := between{now[i].i, now[i+1].i, low}
			if j := from[b.left] - 1; j >= 0 && was[j].right == b.right { // it goes on
				b.from, was[j].right = was[j].from, -1
			}
			is = append(is, b)
		}
		for _, b := range was {
			from[b.left] = 0
		}
		for _, b := range was {
			if b.right >= 0 {
				done(b, low)
			}
		}
		was, is = is, was
	}
	for _, b := range was {
		done(b, heights[len(heights)-1])
	}
	return out
}

// capRun is a part's piece of the caps on the graphics card.
type capRun struct{ part, from, n int }

// setCaps gives the painter what closes the parts.
func (r *painter) setCaps(s *scene) {
	r.caps.release()
	r.capRuns = nil
	c := s.cut
	if c == nil {
		return
	}
	var b batch
	var lines []float32
	// Each lies a hair over the one before.
	hair := c.side * s.box.radius() * min(2e-5, 2e-3/float64(max(len(c.caps), 1)))
	for i := range c.caps {
		x := &c.caps[i]
		color := uint32(0)
		if p := s.m.Parts[x.part].Color; p.A > 0 {
			color = packColor(uint8(p.R*255+0.5), uint8(p.G*255+0.5), uint8(p.B*255+0.5))
		}
		// Across its hatching. Neighbours have it the other way.
		h := axisPoint(c.axis, 0, math.Sqrt2/2, math.Sqrt2/2)
		if x.part%2 == 1 {
			h = axisPoint(c.axis, 0, math.Sqrt2/2, -math.Sqrt2/2)
		}
		hatch := packNormal([3]float32{float32(h.X), float32(h.Y), float32(h.Z)}) | noNormal
		at := func(u, v float64) [3]float32 {
			p := axisPoint(c.axis, c.at+float64(i)*hair, u, v)
			return [3]float32{float32(p.X), float32(p.Y), float32(p.Z)}
		}
		from := len(b.tris)
		for _, q := range x.slabs() {
			k := uint32(len(b.verts) / vertexWords)
			for _, p := range [4][3]float32{at(q.lowLeft, q.low), at(q.lowRight, q.low), at(q.highRight, q.high), at(q.highLeft, q.high)} {
				b.verts = append(b.verts, math.Float32bits(p[0]), math.Float32bits(p[1]), math.Float32bits(p[2]), hatch, color)
			}
			b.tris = append(b.tris, k, k+1, k+2, k, k+2, k+3)
		}
		r.capRuns = append(r.capRuns, capRun{x.part, from, len(b.tris) - from})
		for _, e := range x.border {
			lines = appendLine(lines, at(e.a[0], e.a[1]), at(e.b[0], e.b[1]), 0)
		}
	}
	if len(b.tris) > 0 {
		if g, err := r.batch(b, viewCap); err == nil {
			r.caps.mesh, r.caps.n = g, len(b.tris)
		} else {
			r.capRuns = nil
		}
	}
	if n := len(lines); n > 0 && n <= bufLines*lineWords {
		r.caps.lines, r.caps.nLines = r.upload(gpu.BufferVertex, unsafe.Pointer(&lines[0]), n), n/lineWords
	}
}

// ---- the user's side ----------------------------------------------------------

// sectioner is the section as the user has set it.
type sectioner struct {
	on   bool
	axis int
	side float64
	at   *core.Property[float32] // from the model's origin
}

func (v *view) toggleSection() {
	if v.of != nil || v.scene == nil {
		return
	}
	v.sect.on = !v.sect.on
	if v.sect.on && v.sect.at == nil {
		v.across(0)
		return
	}
	v.section()
}

// across cuts through the middle, and takes away the side that the viewer is on.
func (v *view) across(axis int) {
	_, _, back := v.cam.axes()
	v.sect.axis, v.sect.side = axis, 1
	if back.along(axis) < 0 {
		v.sect.side = -1
	}
	v.sect.at = new(core.Property[float32])
	v.sect.at.Set(float32(v.room().center().along(axis)))
	v.section()
}

// section cuts the scene anew, after a change of the plane or of what shows.
func (v *view) section() {
	s := v.scene
	if s == nil {
		return
	}
	s.cut = nil
	if v.sect.on && v.sect.at != nil {
		b := v.room()
		at := min(max(float64(v.sect.at.Get()), b.lo.along(v.sect.axis)), b.hi.along(v.sect.axis))
		s.cut = s.section(v.sect.axis, v.sect.side, at, v.shows)
	}
	v.capped, v.over = false, false
	v.touch()
}

var axisNames = [3]string{"X", "Y", "Z"}

// openParts says which parts the section can't close, "" for none.
func (v *view) openParts() string {
	c := v.scene.cut
	if c == nil || len(c.open) == 0 {
		return ""
	}
	if len(c.open) == 1 {
		return v.name(c.open[0]) + " is no closed body: it stays open at the cut"
	}
	return thousands(len(c.open)) + " parts are no closed bodies: they stay open at the cut"
}

// strip has what sets the section, below the buttons.
func (v *view) strip(c workbench.Colors) ui.Element {
	b := v.room()
	lo, hi := b.lo.along(v.sect.axis), b.hi.along(v.sect.axis)
	row := ui.Div().Row().CrossFill().H(34).PadXY(10, 0).Gap(4).ItemsCenter().BorderBottom(1, c.Line).Children(v.small("Section across", c.Muted))
	for i, n := range axisNames {
		b := ui.Div().Size(24, 22).Rounded(5).JustifyCenter().ItemsCenter().HoverBg(c.Hover).PressBg(c.Press).OnClick(func() { v.across(i) }).Role(ui.RoleButton, "Section across "+n).Children(v.small(n, c.Text))
		if i == v.sect.axis {
			b.Bg(c.RowFocus)
		}
		row.Children(b)
	}
	at := float64(v.sect.at.Get()) + v.scene.m.Origin.along(v.sect.axis)
	wide := float32(220)
	if p := v.s.PaneWidth(); p > 0 {
		wide = min(max(p-420, 60), 320)
	}
	row.Children(ui.Div().W(6),
		ui.Slider(v.sect.at, wide).Range(float32(lo), float32(hi)).OnMoved(v.section),
		ui.Div().W(6),
		ui.Div().W(92).Access(ui.Access{Role: ui.RoleStaticText, Name: "Section at " + v.long(at), Checked: -1, Expanded: -1}).Children(v.small(v.long(at), c.Text).Truncate()),
		v.chip(c, "Other side", "Show the other side", func() { v.sect.side = -v.sect.side; v.section() }))
	if s := v.openParts(); s != "" {
		row.Children(ui.Div().W(4), workbench.Icon("warning", 14, c.Yellow),
			ui.Div().Grow().Shrink().Access(ui.Access{Role: ui.RoleStaticText, Name: s, Checked: -1, Expanded: -1}).Children(v.small(s, c.Text).Truncate()))
	}
	return row
}

func (v *view) chip(c workbench.Colors, label, tip string, run func()) ui.Element {
	return ui.Div().Row().H(22).PadXY(8, 0).Rounded(5).ItemsCenter().Border(1, c.Outline).HoverBg(c.Hover).PressBg(c.Press).
		OnClick(run).Role(ui.RoleButton, tip).Children(v.small(label, c.Text))
}

func (v *view) toggleXray() {
	if v.of == nil && v.scene != nil {
		v.xray = !v.xray
		v.scene.clear = v.xray
		v.touch()
	}
}
