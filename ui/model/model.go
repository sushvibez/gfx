// Package model shows 3D models in the tabs of ui/workbench: solids with their
// faces and edges, or bare meshes, in parts that can be hidden, with sizes and
// measuring. A program gives Viewer the function that makes a Model of a file.
package model

import (
	"cmp"
	"errors"
	"math"
	"slices"

	"github.com/sushvibez/gfx/ui"
)

// Point is a place or a direction.
type Point struct{ X, Y, Z float64 }

func (a Point) add(b Point) Point    { return Point{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }
func (a Point) sub(b Point) Point    { return Point{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }
func (a Point) mul(k float64) Point  { return Point{a.X * k, a.Y * k, a.Z * k} }
func (a Point) dot(b Point) float64  { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }
func (a Point) len() float64         { return math.Sqrt(a.dot(a)) }
func (a Point) dist(b Point) float64 { return a.sub(b).len() }
func (a Point) mid(b Point) Point    { return a.add(b).mul(0.5) }
func (a Point) cross(b Point) Point {
	return Point{a.Y*b.Z - a.Z*b.Y, a.Z*b.X - a.X*b.Z, a.X*b.Y - a.Y*b.X}
}
func (a Point) in(b [3]float32) Point { return a.add(wide(b)) }

func (a Point) unit() Point {
	if l := a.len(); l > 0 {
		return a.mul(1 / l)
	}
	return a
}

func wide(p [3]float32) Point { return Point{float64(p[0]), float64(p[1]), float64(p[2])} }

// Kind is what a face or an edge is, as far as it can be measured.
type Kind uint8

const (
	// Free is any other form.
	Free     Kind = iota
	Straight      // an edge along Dir
	Round         // an edge: a circle or an arc about At, in the plane across Dir
	Flat          // a face through At, across Dir
	Cylinder      // about the line through At along Dir
	Cone          // likewise; Angle is between its axis and its side
	Sphere        // about At
	Torus         // Radius to the middle of its tube, whose own is Tube
)

// Form is the exact form behind a face or an edge.
type Form struct {
	Kind         Kind
	At, Dir      Point
	Radius, Tube float64
	Angle        float64 // radians
}

// Face is a run of a part's triangles that belong together.
type Face struct {
	From, To int // in Part.Triangles
	Form     Form
}

// Edge is a line on a part, as points close to each other.
type Edge struct {
	Points [][3]float32 // from Model.Origin
	Form   Form
}

// Part is a body of the model.
type Part struct {
	Name string
	// Color is what it is drawn in; without one (A is 0) it is a colour of
	// the window. With an A below 1 it is seen through.
	Color ui.RGBA
	// Hidden is how it begins.
	Hidden bool

	Points    [][3]float32 // from Model.Origin
	Normals   [][3]float32 // one to each point, or none: it is then drawn in facets
	Colors    [][3]uint8   // one to each point, or none
	Alpha     []uint8      // likewise, in place of Color.A: below 255 it is seen through
	Triangles [][3]uint32
	// Faces hold all triangles in their order; without any the part is a
	// bare mesh, whose corners are what can be measured.
	Faces []Face
	Edges []Edge
	Facts []Fact
	// Ends are the corners of the box that the body fills exactly, from
	// Model.Origin, where the mesh only comes close to it: the part's size.
	// Without them (both are the same) the mesh says it.
	Ends [2]Point
	// Within is the group that it is in, counted from 1, or 0.
	Within int
}

// Group is what some parts and other groups are listed under.
type Group struct {
	Name   string
	Within int // another one that comes before it, counted from 1, or 0
}

// Step is one of those that the model was made in.
type Step struct {
	Name, What string
	Off        bool // it is not done
}

// Fact is a line of text about the model.
type Fact struct{ Name, Value string }

// Model is what is shown. It is not to be changed afterwards.
type Model struct {
	Origin Point // of all points of its parts
	Parts  []Part
	Groups []Group
	Steps  []Step
	// YUp is for a file whose Y points up; else it is Z.
	YUp bool
	// Unit follows the lengths: "mm". "" if it is not known; the user can
	// then choose one of Units, which changes nothing but what is written.
	Unit  string
	Units []string
	Facts []Fact
	// Missing says what the file has and the model does not.
	Missing []string
	// Note is a sentence above the picture, about something that misleads
	// who doesn't know it.
	Note string
	// Apart is for parts that are not where they belong to each other: a
	// sentence that says why. The user then sees one part at a time, chosen
	// from the list, and nothing is said about the whole.
	Apart string
}

const (
	maxTriangles = 4 << 20
	maxParts     = 100_000
	maxEdgeLines = 4 << 20
	chunkSize    = 256 // triangles
	far          = 1e15
)

// ErrMany is for a model with more than is shown.
var ErrMany = errors.New("It has more than 4 million triangles or lines, which is too much to be shown.")

// Triangles is how many triangles a model may have.
const Triangles = maxTriangles

type box struct{ lo, hi Point }

var noBox = box{Point{math.Inf(1), math.Inf(1), math.Inf(1)}, Point{math.Inf(-1), math.Inf(-1), math.Inf(-1)}}

func (b box) empty() bool { return b.hi.X < b.lo.X }

func (b box) with(p Point) box {
	return box{Point{min(b.lo.X, p.X), min(b.lo.Y, p.Y), min(b.lo.Z, p.Z)}, Point{max(b.hi.X, p.X), max(b.hi.Y, p.Y), max(b.hi.Z, p.Z)}}
}

func (b box) union(o box) box {
	if o.empty() {
		return b
	}
	return b.with(o.lo).with(o.hi)
}

func (b box) center() Point { return b.lo.mid(b.hi) }
func (b box) size() Point   { return b.hi.sub(b.lo) }

// radius is that of the ball around the box.
func (b box) radius() float64 {
	if b.empty() {
		return 0
	}
	return b.size().len() / 2
}

// chunk is a run of triangles of one face.
type chunk struct {
	box      box
	face     int32
	from, to int32
}

type partScene struct {
	box    box
	chunks []chunk
	edges  []box
	// Where its triangles and lines lie on the graphics card.
	batch, first int
	line, lines  int
}

// batch is a run of parts that share buffers.
type batch struct {
	verts []uint32 // vertexWords for each
	tris  []uint32
}

const (
	vertexWords = 5 // place, normal, colour
	noNormal    = 1 << 30
	batchVerts  = 1 << 20 // a batch is shut when it has as many
)

// scene is a model made ready to be drawn and searched. Its places are from
// the model's origin.
type scene struct {
	m         *Model
	parts     []partScene
	box       box
	triangles int
	batches   []batch   // until they are on the graphics card
	lines     []float32 // likewise: lineWords for each
	sent      bool      // they were, and have to be built again for another time
	glass     []int     // the parts of which something is seen through
	cut       *cut      // nil for none
	clear     bool      // what lies behind a face is seen through it
}

func finite(p [3]float32) bool {
	for _, x := range p {
		if !(math.Abs(float64(x)) < far) {
			return false
		}
	}
	return true
}

// newScene takes a model apart. It is called away from the UI.
func newScene(m *Model) (*scene, error) {
	s := &scene{m: m, parts: make([]partScene, len(m.Parts)), box: noBox}
	if len(m.Parts) > maxParts {
		return nil, errors.New("It has more than 100,000 parts, which is too much to be shown.")
	}
	for i, g := range m.Groups {
		if g.Within < 0 || g.Within > i {
			return nil, errors.New("Its groups are damaged.")
		}
	}
	lines := 0
	for i := range m.Parts {
		p := &m.Parts[i]
		if p.Within < 0 || p.Within > len(m.Groups) {
			return nil, errors.New("Its groups are damaged.")
		}
		s.triangles += len(p.Triangles)
		for j := range p.Edges {
			lines += len(p.Edges[j].Points)
		}
		if s.triangles > maxTriangles || lines > maxEdgeLines {
			return nil, ErrMany
		}
	}
	for i := range m.Parts {
		if err := s.part(i); err != nil {
			return nil, err
		}
		if m.Parts[i].glassy() {
			s.glass = append(s.glass, i)
		}
	}
	s.build()
	return s, nil
}

// build makes what goes to the graphics card.
func (s *scene) build() {
	s.batches, s.lines = nil, nil
	for i := range s.parts {
		p, out := &s.m.Parts[i], &s.parts[i]
		out.line = len(s.lines) / lineWords
		room := 0.0
		if len(p.Edges) > 0 {
			room = s.room(i)
		}
		for j := range p.Edges {
			pts := p.Edges[j].Points
			about := room
			if room < far { // nor may a short edge be a blot
				about = min(room, 2*out.edges[j].radius())
			}
			for k := 1; k < len(pts); k++ {
				s.lines = appendLine(s.lines, pts[k-1], pts[k], float32(about))
			}
		}
		out.lines = len(s.lines)/lineWords - out.line
		s.pack(p, out)
	}
}

func (s *scene) part(i int) error {
	p, out := &s.m.Parts[i], &s.parts[i]
	out.box = noBox
	bad := errors.New("One of its parts is damaged.")
	for _, q := range p.Points {
		if !finite(q) {
			return errors.New("It has places that are too far away.")
		}
	}
	n := uint32(len(p.Points))
	if p.Normals != nil && len(p.Normals) != len(p.Points) || p.Colors != nil && len(p.Colors) != len(p.Points) || p.Alpha != nil && len(p.Alpha) != len(p.Points) {
		return bad
	}
	for _, t := range p.Triangles {
		if t[0] >= n || t[1] >= n || t[2] >= n {
			return bad
		}
	}
	add := func(face int32, from, to int) {
		for ; from < to; from += chunkSize {
			c := chunk{box: noBox, face: face, from: int32(from), to: int32(min(from+chunkSize, to))}
			for _, t := range p.Triangles[c.from:c.to] {
				for _, k := range t {
					c.box = c.box.with(wide(p.Points[k]))
				}
			}
			out.chunks = append(out.chunks, c)
			out.box = out.box.union(c.box)
		}
	}
	at := 0
	for j, f := range p.Faces {
		if f.From != at || f.To < f.From || f.To > len(p.Triangles) {
			return bad
		}
		add(int32(j), f.From, f.To)
		at = f.To
	}
	if len(p.Faces) > 0 && at != len(p.Triangles) {
		return bad
	}
	if len(p.Faces) == 0 {
		add(-1, 0, len(p.Triangles))
	}

	out.edges = make([]box, len(p.Edges))
	for j := range p.Edges {
		b := noBox
		for _, q := range p.Edges[j].Points {
			if !finite(q) {
				return errors.New("It has places that are too far away.")
			}
			b = b.with(wide(q))
		}
		out.edges[j] = b
		out.box = out.box.union(b)
	}
	if e := (box{p.Ends[0], p.Ends[1]}); e.lo != e.hi && !out.box.empty() {
		slack := 0.02 * out.box.radius()
		if !(e.lo.sub(out.box.lo).len() <= slack && e.hi.sub(out.box.hi).len() <= slack) {
			return bad
		}
		out.box = e
	}
	s.box = s.box.union(out.box)
	return nil
}

const lineWords = 7 // two places, and the room there is about the edge

func appendLine(l []float32, a, b [3]float32, room float32) []float32 {
	return append(l, a[0], a[1], a[2], b[0], b[1], b[2], room)
}

// room is about how far a part's edges are from each other: that of a small
// part or one with many edges is little. Without a surface none is too close.
func (s *scene) room(i int) float64 {
	p := &s.m.Parts[i]
	if len(p.Triangles) == 0 {
		return far
	}
	length := 0.0
	for j := range p.Edges {
		length += s.length(ref{int32(i), -1, int32(j)})
	}
	return 2 * s.area(ref{int32(i), -1, -1}) / max(length, 1e-12)
}

// pack puts a part's mesh into the last batch, or a new one.
func (s *scene) pack(p *Part, out *partScene) {
	if len(p.Triangles) == 0 {
		return
	}
	last := len(s.batches) - 1
	if last < 0 || len(s.batches[last].verts)/vertexWords+len(p.Points) > batchVerts && len(s.batches[last].verts) > 0 {
		s.batches = append(s.batches, batch{})
		last++
	}
	b := &s.batches[last]
	out.batch, out.first = last, len(b.tris)/3
	base := uint32(len(b.verts) / vertexWords)
	b.verts = appendVerts(b.verts, p)
	for _, t := range p.Triangles {
		b.tris = append(b.tris, base+t[0], base+t[1], base+t[2])
	}
}

// glassy reports whether something of a part is seen through.
func (p *Part) glassy() bool {
	if p.Alpha != nil {
		return slices.ContainsFunc(p.Alpha, func(a uint8) bool { return a < 255 })
	}
	return p.Color.A > 0 && p.Color.A < 254.5/255
}

// seenThrough sets how much there is of a colour. Nothing would be the window's.
func seenThrough(color uint32, a uint8) uint32 {
	if color == 0 && a < 255 {
		color = packColor(uint8(bodyColor.R*255+0.5), uint8(bodyColor.G*255+0.5), uint8(bodyColor.B*255+0.5))
	}
	if color == 0 {
		return 0
	}
	return color&0xffffff | uint32(max(a, 4))<<24
}

func appendVerts(v []uint32, p *Part) []uint32 {
	color := uint32(0) // the window's
	if p.Color.A > 0 {
		color = packColor(uint8(p.Color.R*255+0.5), uint8(p.Color.G*255+0.5), uint8(p.Color.B*255+0.5))
	}
	whole := uint8(255)
	if p.Color.A > 0 && p.Color.A < 1 {
		whole = uint8(p.Color.A*255 + 0.5)
	}
	for i, q := range p.Points {
		n, c := uint32(noNormal), color
		if p.Normals != nil {
			n = packNormal(p.Normals[i])
		}
		if p.Colors != nil {
			c = packColor(p.Colors[i][0], p.Colors[i][1], p.Colors[i][2])
		}
		a := whole
		if p.Alpha != nil {
			a = p.Alpha[i]
		}
		c = seenThrough(c, a)
		v = append(v, math.Float32bits(q[0]), math.Float32bits(q[1]), math.Float32bits(q[2]), n, c)
	}
	return v
}

func packColor(r, g, b uint8) uint32 { return uint32(r) | uint32(g)<<8 | uint32(b)<<16 | 0xff<<24 }

func packNormal(n [3]float32) uint32 {
	l := math.Sqrt(float64(n[0])*float64(n[0]) + float64(n[1])*float64(n[1]) + float64(n[2])*float64(n[2]))
	if !(l > 1e-12) || math.IsInf(l, 0) {
		return noNormal
	}
	out := uint32(0)
	for i, x := range n {
		out |= uint32(math.Round((float64(x)/l+1)*511)) << (10 * i)
	}
	return out
}

// ---- searching --------------------------------------------------------------

// ref names a part, and a face or an edge of it. Both are -1 in a bare mesh.
type ref struct{ part, face, edge int32 }

// ray looks along dir, which has the length 1, from a place in front of all.
type ray struct{ at, dir Point }

// meets reports whether a ray passes a box, grown by near.
func (r ray) meets(b box, near float64) bool {
	lo, hi := math.Inf(-1), math.Inf(1)
	for _, x := range [3][4]float64{{r.at.X, r.dir.X, b.lo.X, b.hi.X}, {r.at.Y, r.dir.Y, b.lo.Y, b.hi.Y}, {r.at.Z, r.dir.Z, b.lo.Z, b.hi.Z}} {
		from, to := x[2]-near-x[0], x[3]+near-x[0]
		if math.Abs(x[1]) < 1e-12 {
			if from > 0 || to < 0 {
				return false
			}
			continue
		}
		p, q := from/x[1], to/x[1]
		lo, hi = max(lo, min(p, q)), min(hi, max(p, q))
	}
	return lo <= hi
}

// hits is how far along the ray a triangle is.
func (r ray) hits(a, b, c Point) (float64, bool) {
	u, v := b.sub(a), c.sub(a)
	h := r.dir.cross(v)
	d := u.dot(h)
	if math.Abs(d) < 1e-300 {
		return 0, false
	}
	t := r.at.sub(a)
	x := t.dot(h) / d
	q := t.cross(u)
	y := r.dir.dot(q) / d
	if x < 0 || y < 0 || x+y > 1 {
		return 0, false
	}
	return v.dot(q) / d, true
}

// hit is a place on the model.
type hit struct {
	ref
	at    Point
	along float64 // the ray
	tri   int32
}

// surface is the nearest triangle on a ray.
func (s *scene) surface(r ray, shows []bool) (hit, bool) {
	best := hit{along: math.Inf(1)}
	for i := range s.parts {
		ps := &s.parts[i]
		if !shows[i] || !r.meets(ps.box, 0) {
			continue
		}
		p := &s.m.Parts[i]
		for _, c := range ps.chunks {
			if !r.meets(c.box, 0) {
				continue
			}
			for k := c.from; k < c.to; k++ {
				t := p.Triangles[k]
				if d, ok := r.hits(wide(p.Points[t[0]]), wide(p.Points[t[1]]), wide(p.Points[t[2]])); ok && d < best.along && !s.cut.gone(r.at.add(r.dir.mul(d))) {
					best = hit{ref: ref{int32(i), c.face, -1}, along: d, tri: k}
				}
			}
		}
	}
	// What closes the cut is the part's, and none of its faces.
	if part, d, ok := s.cut.capAt(r); ok && d < best.along {
		best = hit{ref: ref{int32(part), -1, -1}, along: d, tri: -1}
	}
	best.at = r.at.add(r.dir.mul(best.along))
	return best, !math.IsInf(best.along, 1)
}

// nearSegment is the place of a piece of an edge that the ray passes closest.
func (r ray) nearSegment(a, b Point) (at Point, away, along float64) {
	across := func(p Point) Point { return p.sub(r.dir.mul(p.dot(r.dir))) }
	u, w := across(b.sub(a)), across(r.at.sub(a))
	t := 0.0
	if l := u.dot(u); l > 0 {
		t = min(max(w.dot(u)/l, 0), 1)
	}
	at = a.add(b.sub(a).mul(t))
	d := at.sub(r.at)
	return at, across(d).len(), d.dot(r.dir)
}

// pick is what the user points at: an edge within near of the ray that no
// face hides, else the face.
func (s *scene) pick(r ray, near float64, shows []bool) (hit, bool) {
	face, ok := s.surface(r, shows)
	type close struct {
		hit
		away float64
	}
	var edges []close
	for i := range s.parts {
		ps := &s.parts[i]
		if !shows[i] || !r.meets(ps.box, near) {
			continue
		}
		for j := range ps.edges {
			if !r.meets(ps.edges[j], near) {
				continue
			}
			best := close{away: near}
			pts := s.m.Parts[i].Edges[j].Points
			for k := 1; k < len(pts); k++ {
				at, d, along := r.nearSegment(wide(pts[k-1]), wide(pts[k]))
				if d < best.away && (!ok || s.clear || along < face.along+2*near) && !s.cut.gone(at) {
					best = close{hit{ref: ref{int32(i), -1, int32(j)}, at: at, along: along}, d}
				}
			}
			if best.away < near {
				edges = append(edges, best)
			}
		}
	}
	slices.SortStableFunc(edges, func(a, b close) int { return cmp.Compare(a.away, b.away) })
	// Where a model is far away very many may be near, each hidden by another.
	for _, e := range edges[:min(len(edges), 32)] {
		if s.clear || s.open(e.at, e.along, r.dir, shows) {
			return e.hit, true
		}
	}
	return face, ok
}

// open reports whether no face hides a place of an edge, which is so far along
// a ray in the direction dir.
func (s *scene) open(at Point, along float64, dir Point, shows []bool) bool {
	h, ok := s.surface(ray{at.sub(dir.mul(along)), dir}, shows)
	return !ok || h.along >= along-1e-4*s.box.radius()
}

// snap is the place that is measured at: an edge's end, middle or centre, or
// a mesh's corner if one is near, else where the pointer is on the model.
func (s *scene) snap(r ray, near float64, shows []bool) (at Point, what string, ok bool) {
	across := func(q Point) float64 { _, d, _ := r.nearSegment(q, q); return d }
	h, ok := s.pick(r, near, shows)
	if !ok { // just beside a bare mesh, at a corner of its outline
		best := near * 1.5
		for i := range s.parts {
			ps, p := &s.parts[i], &s.m.Parts[i]
			if !shows[i] || len(p.Faces) > 0 || !r.meets(ps.box, best) {
				continue
			}
			for _, c := range ps.chunks {
				if !r.meets(c.box, best) {
					continue
				}
				for _, t := range p.Triangles[c.from:c.to] {
					for _, k := range t {
						if q := wide(p.Points[k]); across(q) < best && !s.cut.gone(q) {
							best, at, what = across(q), q, "corner"
						}
					}
				}
			}
		}
		return at, what, what != ""
	}
	p := &s.m.Parts[h.part]
	if h.edge >= 0 {
		e := &p.Edges[h.edge]
		a, b := wide(e.Points[0]), wide(e.Points[len(e.Points)-1])
		closed := a.dist(b) < 1e-9*(1+s.box.radius())
		close := func(q Point) bool { return across(q) < near*1.5 && !s.cut.gone(q) }
		switch {
		case !closed && close(a) && (across(a) <= across(b) || !close(b)):
			return a, "end", true
		case !closed && close(b):
			return b, "end", true
		case e.Form.Kind == Round:
			return e.Form.At.sub(s.m.Origin), "centre", true
		case e.Form.Kind == Straight && close(a.mid(b)):
			return a.mid(b), "middle", true
		}
		return h.at, "on the edge", true
	}
	if len(p.Faces) == 0 && h.tri >= 0 {
		best := near * 1.5
		for _, k := range p.Triangles[h.tri] {
			if q := wide(p.Points[k]); across(q) < best {
				best, at, what = across(q), q, "corner"
			}
		}
		if what != "" {
			return at, what, true
		}
	}
	return h.at, "on the surface", true
}

// ---- measuring --------------------------------------------------------------

func (s *scene) form(r ref) Form {
	p := &s.m.Parts[r.part]
	switch {
	case r.edge >= 0:
		return p.Edges[r.edge].Form
	case r.face >= 0:
		return p.Faces[r.face].Form
	}
	return Form{}
}

func (s *scene) area(r ref) float64 {
	p := &s.m.Parts[r.part]
	l := p.Triangles
	if r.face >= 0 {
		l = l[p.Faces[r.face].From:p.Faces[r.face].To]
	}
	sum := 0.0
	for _, t := range l {
		a := wide(p.Points[t[0]])
		sum += wide(p.Points[t[1]]).sub(a).cross(wide(p.Points[t[2]]).sub(a)).len() / 2
	}
	return sum
}

func (s *scene) length(r ref) float64 {
	sum := 0.0
	pts := s.m.Parts[r.part].Edges[r.edge].Points
	for k := 1; k < len(pts); k++ {
		sum += wide(pts[k-1]).dist(wide(pts[k]))
	}
	return sum
}

// between is what can be said about two forms: how far they are apart, and
// the angle they make. Only what is exact is said.
type between struct {
	distance float64
	of       string // "Distance", "Distance of the axes"; "" for none
	angle    float64
	angled   bool
}

func relate(a, b Form) (out between) {
	const same = 1e-7 // radians
	axis := func(f Form) bool {
		return f.Kind == Straight || f.Kind == Round || f.Kind == Cylinder || f.Kind == Cone
	}
	point := func(f Form) bool { return f.Kind == Sphere }
	d := b.At.sub(a.At)
	switch {
	case point(a) && point(b):
		return between{distance: d.len(), of: "Between the centres"}
	case point(a) && b.Kind == Flat, a.Kind == Flat && point(b):
		n := a.Dir
		if a.Kind != Flat {
			n = b.Dir
		}
		return between{distance: math.Abs(d.dot(n)), of: "Centre to the plane"}
	case !(axis(a) || a.Kind == Flat) || !(axis(b) || b.Kind == Flat):
		return out
	}
	cross, dot := a.Dir.cross(b.Dir).len(), math.Abs(a.Dir.dot(b.Dir))
	angle := math.Atan2(cross, dot)
	along := angle < same
	across := math.Pi/2-angle < same
	switch {
	case a.Kind == Flat && b.Kind == Flat:
		if along {
			return between{distance: math.Abs(d.dot(a.Dir)), of: "Distance"}
		}
		return between{angle: angle, angled: true}
	case a.Kind == Flat || b.Kind == Flat:
		n := a.Dir
		if a.Kind != Flat {
			n = b.Dir
		}
		if across {
			return between{distance: math.Abs(d.dot(n)), of: "Axis to the plane"}
		}
		return between{angle: math.Pi/2 - angle, angled: true}
	}
	if a.Kind == Round && b.Kind == Round {
		out = between{distance: d.len(), of: "Between the centres"}
		out.angle, out.angled = angle, !along
		return out
	}
	name := "Between the axes"
	if a.Kind == Straight && b.Kind == Straight {
		name = "Between the lines"
	}
	if along {
		return between{distance: d.sub(a.Dir.mul(d.dot(a.Dir))).len(), of: name}
	}
	return between{distance: math.Abs(d.dot(a.Dir.cross(b.Dir).unit())), of: name, angle: angle, angled: true}
}
