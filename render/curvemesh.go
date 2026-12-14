package render

import (
	"slices"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Meshes along a curve: a cross-section drawn out along it (Sweep: pipes,
// cables, roads, kerbs) and a piece repeated and bent along it (BendMesh:
// rails, fences, chains). Both are made once, on the CPU, and uploaded like
// any other mesh (Renderer3D.NewMesh).
//
// A curve that turns more tightly than the mesh is wide folds the mesh over
// itself on the inside of the turn; nothing here prevents it.

// SweepOptions says how Sweep follows the curve. The zero value makes a
// pipe: closed ends, no twisting.
type SweepOptions struct {
	// Open: the profile is a strip, not a ring. Given from left to right it
	// faces up, as a road does.
	Open bool
	// Up keeps the profile upright: a road's is (0, 1, 0). Zero lets it
	// turn with the curve instead, without twisting, as a pipe does.
	Up core.Vec3
	// NoCaps leaves the ends of a ring swept along an open curve open.
	NoCaps bool
	// MaxStep is the longest stretch between two rings (0: any), and
	// MaxTurn the most the curve turns between them, in radians (0: 5
	// degrees).
	MaxStep, MaxTurn float32
	// TexLength is how much of the curve one repeat of the texture covers.
	// 0 is the length of the profile, which the texture goes across once,
	// so that it is not stretched. Round a closed curve it is adjusted to
	// meet itself.
	TexLength float32
}

// ringVert is one vertex of a swept profile: where it is, its normal, how
// far across the texture.
type ringVert struct {
	p, n core.Vec2
	u    float32
}

// Sweep draws profile out along the curve. The profile's X is to the right
// and its Y up, looking forward along the curve, whose line passes through
// its origin. Corners sharper than 30 degrees stay sharp. A curve of no
// length or a profile of fewer than two points gives no mesh.
func Sweep(c *core.Curve, profile []core.Vec2, o SweepOptions) (verts []Vertex3D, idx []uint32) {
	ring, edges, around := sweepRing(profile, o.Open)
	if len(edges) == 0 || c.Length() == 0 {
		return nil, nil
	}
	stations := c.Stations(o.MaxStep, o.MaxTurn)
	frames := c.Frames(stations, o.Up)
	texLen := o.TexLength
	if texLen <= 0 {
		texLen = around
	}
	if c.Closed() {
		texLen = c.Length() / max(1, math32.Round(c.Length()/texLen))
	}
	place := func(f *core.CurveFrame, v core.Vec2) core.Vec3 { return f.Right.Scale(v.X).Add(f.Up.Scale(v.Y)) }
	n := uint32(len(ring))
	verts = make([]Vertex3D, 0, len(frames)*len(ring))
	idx = make([]uint32, 0, (len(frames)-1)*len(edges)*6)
	for i := range frames {
		f := &frames[i]
		for _, rv := range ring {
			verts = append(verts, Vertex3D{Pos: f.Pos.Add(place(f, rv.p)), Normal: place(f, rv.n), U: rv.u, V: stations[i] / texLen})
		}
		if i == 0 {
			continue
		}
		at := uint32(i-1) * n
		for _, e := range edges {
			a, b := at+e, at+e+1
			idx = append(idx, a, b, a+n, b, b+n, a+n)
		}
	}
	if o.Open || o.NoCaps || c.Closed() {
		return verts, idx
	}
	poly := clockwise(profile)
	tris := earClip(poly)
	for _, end := range [2]bool{false, true} {
		f, normal := &frames[0], frames[0].Forward.Neg()
		if end {
			f = &frames[len(frames)-1]
			normal = f.Forward
		}
		base := uint32(len(verts))
		for _, p := range poly {
			verts = append(verts, Vertex3D{Pos: f.Pos.Add(place(f, p)), Normal: normal, U: p.X / around, V: p.Y / around})
		}
		for _, t := range tris {
			// Clockwise seen from behind is how the far end faces away.
			a, b, c := base+t[0], base+t[1], base+t[2]
			if !end {
				b, c = c, b
			}
			idx = append(idx, a, b, c)
		}
	}
	return verts, idx
}

// sweepRing is the profile as vertices, with the ones each edge starts at
// (it ends at the next), and its length. Normals point to the left of the
// way the points go, which is up for a strip from left to right and out for
// a ring taken clockwise.
func sweepRing(profile []core.Vec2, open bool) (ring []ringVert, edges []uint32, around float32) {
	pts := slices.Compact(slices.Clone(profile))
	if !open {
		pts = clockwise(profile)
		if len(pts) < 3 {
			return nil, nil, 0
		}
		pts = append(pts, pts[0])
	}
	if len(pts) < 2 {
		return nil, nil, 0
	}
	normals := make([]core.Vec2, len(pts)-1)
	for i := range normals {
		d := pts[i+1].Sub(pts[i])
		around += d.Length()
		normals[i] = core.V2(-d.Y, d.X).Normalize()
	}
	const smooth = 0.866 // the cosine of 30 degrees
	// meet is the normal at a corner between two edges, for the first.
	meet := func(a, b core.Vec2) core.Vec2 {
		if a.Dot(b) < smooth {
			return a
		}
		return a.Add(b).Normalize()
	}
	last, u := len(normals)-1, float32(0)
	for i, nrm := range normals {
		before, after := nrm, nrm
		if i > 0 {
			before = normals[i-1]
		} else if !open {
			before = normals[last]
		}
		if i < last {
			after = normals[i+1]
		} else if !open {
			after = normals[0]
		}
		if i == 0 || nrm.Dot(before) < smooth {
			ring = append(ring, ringVert{pts[i], meet(nrm, before), u})
		}
		edges = append(edges, uint32(len(ring)-1))
		u += pts[i+1].Sub(pts[i]).Length() / around
		ring = append(ring, ringVert{pts[i+1], meet(nrm, after), u})
	}
	return ring, edges, around
}

// clockwise is the ring without repeated points, turning clockwise.
func clockwise(profile []core.Vec2) []core.Vec2 {
	pts := slices.Compact(slices.Clone(profile))
	if len(pts) > 1 && pts[0] == pts[len(pts)-1] {
		pts = pts[:len(pts)-1]
	}
	area := float32(0)
	for i, p := range pts {
		q := pts[(i+1)%len(pts)]
		area += p.X*q.Y - q.X*p.Y
	}
	if area > 0 {
		slices.Reverse(pts)
	}
	return pts
}

// earClip cuts a clockwise ring that does not cross itself into triangles,
// which turn clockwise too.
func earClip(pts []core.Vec2) [][3]uint32 {
	left := make([]uint32, len(pts))
	for i := range left {
		left[i] = uint32(i)
	}
	turn := func(a, b, c core.Vec2) float32 { return (b.X-a.X)*(c.Y-a.Y) - (b.Y-a.Y)*(c.X-a.X) }
	var out [][3]uint32
	for len(left) > 3 {
		n, cut := len(left), -1
		for i := range left {
			ia, ib, ic := left[(i+n-1)%n], left[i], left[(i+1)%n]
			a, b, c := pts[ia], pts[ib], pts[ic]
			if turn(a, b, c) >= 0 {
				continue
			}
			clear := true
			for _, k := range left {
				p := pts[k]
				if k != ia && k != ib && k != ic && p != a && p != b && p != c &&
					turn(a, b, p) <= 0 && turn(b, c, p) <= 0 && turn(c, a, p) <= 0 {
					clear = false
					break
				}
			}
			if clear {
				cut = i
				break
			}
		}
		if cut < 0 {
			cut = 0 // points in line, or a ring that crosses itself
		}
		out = append(out, [3]uint32{left[(cut+n-1)%n], left[cut], left[(cut+1)%n]})
		left = slices.Delete(left, cut, cut+1)
	}
	if len(left) == 3 {
		out = append(out, [3]uint32(left))
	}
	return out
}

// BendOptions says how BendMesh lays the pieces.
type BendOptions struct {
	// Count is how many pieces (0: as many as fit best). They are stretched
	// or squeezed to fill the curve exactly.
	Count int
	// Up keeps the pieces upright; zero lets them turn with the curve (see
	// SweepOptions.Up).
	Up core.Vec3
}

// BendMesh repeats a mesh along the curve and bends every piece to it. The
// mesh lies along Z, its front toward +Z, with Y up (as glTF has it), and
// the curve's line runs through X = Y = 0. Only its vertices are moved, so a
// long piece needs some along its length to bend at. A curve or a mesh of no
// length gives no mesh.
func BendMesh(c *core.Curve, verts []Vertex3D, idx []uint32, o BendOptions) ([]Vertex3D, []uint32) {
	if len(verts) == 0 || c.Length() == 0 {
		return nil, nil
	}
	lo, hi := verts[0].Pos.Z, verts[0].Pos.Z
	for i := range verts {
		lo, hi = min(lo, verts[i].Pos.Z), max(hi, verts[i].Pos.Z)
	}
	long := hi - lo
	if long <= 0 {
		return nil, nil
	}
	count := o.Count
	if count <= 0 {
		count = max(1, int(math32.Round(c.Length()/long)))
	}
	// A frame for every place along the piece a vertex is at, each piece.
	zs := make([]float32, len(verts))
	for i := range verts {
		zs[i] = verts[i].Pos.Z
	}
	slices.Sort(zs)
	zs = slices.Compact(zs)
	slot := make([]int, len(verts))
	for i := range verts {
		slot[i], _ = slices.BinarySearch(zs, verts[i].Pos.Z)
	}
	step := c.Length() / float32(count)
	dists := make([]float32, 0, count*len(zs))
	for n := range count {
		for _, z := range zs {
			dists = append(dists, (float32(n)+(z-lo)/long)*step)
		}
	}
	frames := c.Frames(dists, o.Up)
	stretch := step / long
	outV := make([]Vertex3D, 0, count*len(verts))
	outI := make([]uint32, 0, count*len(idx))
	for n := range count {
		base := uint32(len(outV))
		for i, v := range verts {
			f := &frames[n*len(zs)+slot[i]]
			// +X is to the LEFT of something that faces +Z with Y up.
			turn := func(x, y, z float32) core.Vec3 {
				return f.Right.Scale(-x).Add(f.Up.Scale(y)).Add(f.Forward.Scale(z))
			}
			nrm := v.Normal
			tan := turn(v.Tan.X, v.Tan.Y, v.Tan.Z*stretch).Normalize()
			v.Pos = f.Pos.Add(turn(v.Pos.X, v.Pos.Y, 0))
			v.Normal = turn(nrm.X, nrm.Y, nrm.Z/stretch).Normalize()
			v.Tan = core.V4(tan.X, tan.Y, tan.Z, v.Tan.W)
			outV = append(outV, v)
		}
		for _, k := range idx {
			outI = append(outI, base+k)
		}
	}
	return outV, outI
}
