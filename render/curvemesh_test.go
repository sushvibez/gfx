package render

import (
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// checkFaces fails when a triangle faces away from its vertices' normals,
// and returns the volume the mesh encloses and whether every edge has two
// sides (vertices in one place count as one).
func checkFaces(t *testing.T, verts []Vertex3D, idx []uint32) (volume float32, shut bool) {
	t.Helper()
	type pt [3]int32
	at := func(v core.Vec3) pt {
		return pt{int32(math32.Round(v.X * 1000)), int32(math32.Round(v.Y * 1000)), int32(math32.Round(v.Z * 1000))}
	}
	edges := map[[2]pt]int{}
	for i := 0; i+2 < len(idx); i += 3 {
		a, b, c := verts[idx[i]], verts[idx[i+1]], verts[idx[i+2]]
		face := b.Pos.Sub(a.Pos).Cross(c.Pos.Sub(a.Pos))
		for _, v := range [...]Vertex3D{a, b, c} {
			if math32.Abs(v.Normal.Length()-1) > 1e-3 {
				t.Fatalf("a normal is %v long", v.Normal.Length())
			}
			if face.Length() > 1e-7 && face.Normalize().Dot(v.Normal) < 0.5 {
				t.Fatalf("triangle %d faces %v, its normal is %v", i/3, face.Normalize(), v.Normal)
			}
		}
		volume += a.Pos.Cross(b.Pos).Dot(c.Pos) / 6
		p := [3]pt{at(a.Pos), at(b.Pos), at(c.Pos)}
		for k := range 3 {
			edges[[2]pt{p[k], p[(k+1)%3]}]++
			edges[[2]pt{p[(k+1)%3], p[k]}]--
		}
	}
	for _, n := range edges {
		if n != 0 {
			return volume, false
		}
	}
	return volume, true
}

func ring(r float32, n int) []core.Vec2 {
	out := make([]core.Vec2, n)
	for i := range out {
		s, c := math32.Sincos(float32(i) / float32(n) * 2 * math32.Pi)
		out[i] = core.V2(r*c, r*s)
	}
	return out
}

func nearRel(a, b, rel float32) bool { return math32.Abs(a-b) <= rel*math32.Abs(b) }

// railSection is an I beam: a profile with inward corners.
var railSection = []core.Vec2{{X: -3, Y: 0}, {X: 3, Y: 0}, {X: 3, Y: 1}, {X: 0.5, Y: 1}, {X: 0.5, Y: 4}, {X: 2, Y: 4},
	{X: 2, Y: 5}, {X: -2, Y: 5}, {X: -2, Y: 4}, {X: -0.5, Y: 4}, {X: -0.5, Y: 1}, {X: -3, Y: 1}}

const railArea = 6 + 3 + 4

func TestSweepSolids(t *testing.T) {
	up := core.V3(0, 1, 0)
	line := core.CurveThrough([]core.Vec3{{}, {X: 20, Y: 5, Z: -7}}, false)
	bend := core.CurveThrough([]core.Vec3{{}, {X: 30}, {X: 60, Y: 10, Z: 30}, {X: 60, Y: 40, Z: 60}}, false)
	loop := core.CurveThrough([]core.Vec3{{X: 30}, {Z: 30}, {X: -30}, {Z: -30}}, true)
	for _, c := range []struct {
		name    string
		curve   *core.Curve
		profile []core.Vec2
		area    float32
		o       SweepOptions
	}{
		{"pipe, straight", line, ring(1, 24), 0.5 * 24 * math32.Sin(2*math32.Pi/24), SweepOptions{}},
		{"pipe, bent", bend, ring(1, 24), 0.5 * 24 * math32.Sin(2*math32.Pi/24), SweepOptions{}},
		{"pipe, round", loop, ring(1, 24), 0.5 * 24 * math32.Sin(2*math32.Pi/24), SweepOptions{}},
		{"rail, straight", line, railSection, railArea, SweepOptions{Up: up}},
		{"rail, bent", bend, railSection, railArea, SweepOptions{Up: up}},
	} {
		verts, idx := Sweep(c.curve, c.profile, c.o)
		vol, shut := checkFaces(t, verts, idx)
		if !shut {
			t.Errorf("%s: the surface has gaps", c.name)
		}
		// Area times the way its middle goes, which for a rail above the
		// line is a little more or less than the line's own length.
		if !nearRel(vol, c.area*c.curve.Length(), 0.05) {
			t.Errorf("%s: holds %v, want about %v", c.name, vol, c.area*c.curve.Length())
		}
		// Which way round the profile is given does not matter.
		back := make([]core.Vec2, len(c.profile))
		for i, p := range c.profile {
			back[len(back)-1-i] = p
		}
		verts, idx = Sweep(c.curve, back, c.o)
		if v, _ := checkFaces(t, verts, idx); !nearRel(v, vol, 0.001) {
			t.Errorf("%s: the profile given backwards holds %v, want %v", c.name, v, vol)
		}
	}
	verts, idx := Sweep(line, ring(1, 8), SweepOptions{NoCaps: true})
	if _, shut := checkFaces(t, verts, idx); shut {
		t.Error("NoCaps left the ends closed")
	}
}

func TestSweepRoad(t *testing.T) {
	c := core.CurveThrough([]core.Vec3{{}, {X: 50, Y: 4}, {X: 90, Z: 40}}, false)
	verts, idx := Sweep(c, []core.Vec2{{X: -4}, {X: 4}}, SweepOptions{Open: true, Up: core.V3(0, 1, 0), TexLength: 8})
	checkFaces(t, verts, idx)
	for i := 0; i < len(verts); i += 2 {
		l, r := verts[i], verts[i+1]
		if l.Normal.Y < 0.9 || math32.Abs(l.Pos.Y-r.Pos.Y) > 1e-3 || !nearRel(r.Pos.Sub(l.Pos).Length(), 8, 0.001) {
			t.Fatalf("the road is not level, 8 wide and facing up at %d: %+v %+v", i, l, r)
		}
		if l.U != 0 || r.U != 1 || l.V != r.V {
			t.Fatalf("texture at %d: %v,%v and %v,%v", i, l.U, l.V, r.U, r.V)
		}
	}
	if v := verts[len(verts)-1].V; !nearRel(v, c.Length()/8, 0.001) {
		t.Errorf("the texture repeats %v times over %v, want one in 8", v, c.Length())
	}
	// Left of forward: the road sets off toward +X, so left is -Z.
	if verts[0].Pos.Z > -3 {
		t.Errorf("the profile's left is at %v", verts[0].Pos)
	}
	// Round a closed curve a whole number of repeats.
	loop := core.CurveThrough([]core.Vec3{{X: 30}, {Z: 30}, {X: -30}, {Z: -30}}, true)
	verts, _ = Sweep(loop, ring(1, 8), SweepOptions{TexLength: 7})
	if v := verts[len(verts)-1].V; math32.Abs(v-math32.Round(v)) > 1e-3 {
		t.Errorf("round a closed curve the texture repeats %v times", v)
	}
}

func TestSweepCorners(t *testing.T) {
	line := core.CurveThrough([]core.Vec3{{}, {Z: 10}}, false)
	box, _ := Sweep(line, []core.Vec2{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}}, SweepOptions{NoCaps: true})
	if len(box) != 2*8 {
		t.Errorf("a box has %d vertices at two rings, want 16: its corners are sharp", len(box))
	}
	pipe, _ := Sweep(line, ring(1, 24), SweepOptions{NoCaps: true})
	if len(pipe) != 2*25 {
		t.Errorf("a pipe of 24 sides has %d vertices at two rings, want 50: smooth, with one seam", len(pipe))
	}
	for _, v := range pipe {
		if v.Normal.Dot(core.V3(v.Pos.X, v.Pos.Y, 0).Normalize()) < 0.999 {
			t.Fatalf("a pipe's normal at %v is %v", v.Pos, v.Normal)
		}
	}
}

// boxPiece is a 1 x 2 piece, 4 long toward +Z, in n slices, closed.
func boxPiece(n int) ([]Vertex3D, []uint32) {
	line := core.CurveThrough([]core.Vec3{{}, {Z: 4}}, false)
	return Sweep(line, []core.Vec2{{X: -0.5}, {X: 0.5}, {X: 0.5, Y: 2}, {X: -0.5, Y: 2}}, SweepOptions{Up: core.V3(0, 1, 0), MaxStep: 4 / float32(n)})
}

func TestBendMesh(t *testing.T) {
	up := core.V3(0, 1, 0)
	verts, idx := boxPiece(8)
	piece, _ := checkFaces(t, verts, idx)
	// Straight on, at its own length: nothing moves.
	same, _ := BendMesh(core.CurveThrough([]core.Vec3{{}, {Z: 4}}, false), verts, idx, BendOptions{Up: up})
	for i := range same {
		if same[i].Pos.Sub(verts[i].Pos).Length() > 1e-3 || same[i].Normal.Dot(verts[i].Normal) < 0.999 {
			t.Fatalf("vertex %d went from %v to %v", i, verts[i].Pos, same[i].Pos)
		}
	}
	c := core.CurveThrough([]core.Vec3{{}, {X: 30}, {X: 60, Y: 5, Z: 30}}, false)
	bent, bentIdx := BendMesh(c, verts, idx, BendOptions{Up: up})
	n := len(bent) / len(verts)
	if want := int(math32.Round(c.Length() / 4)); n != want || len(bentIdx) != n*len(idx) {
		t.Fatalf("%d pieces of 4 along %v, want %d", n, c.Length(), want)
	}
	vol, _ := checkFaces(t, bent, bentIdx)
	if want := piece * c.Length() / 4; !nearRel(vol, want, 0.02) {
		t.Errorf("the pieces hold %v, want %v", vol, want)
	}
	// Each piece ends where the next begins.
	far := func(verts []Vertex3D, d float32) (least float32) {
		least = 1e9
		for _, v := range verts {
			least = min(least, v.Pos.Sub(c.At(d)).Length())
		}
		return least
	}
	for k := 1; k < n; k++ {
		d := c.Length() * float32(k) / float32(n)
		for _, p := range [...]int{k - 1, k} {
			if g := far(bent[p*len(verts):(p+1)*len(verts)], d); g > 0.51 {
				t.Errorf("piece %d is %v from joint %d", p, g, k)
			}
		}
	}
	if two, _ := BendMesh(c, verts, idx, BendOptions{Count: 2}); len(two) != 2*len(verts) {
		t.Errorf("Count 2 gave %d pieces", len(two)/len(verts))
	}
}

func TestCurveMeshNothing(t *testing.T) {
	dot, line := core.CurveThrough(nil, false), core.CurveThrough([]core.Vec3{{}, {X: 1}}, false)
	for i, n := range []int{
		count(Sweep(dot, ring(1, 8), SweepOptions{})),
		count(Sweep(line, nil, SweepOptions{})),
		count(Sweep(line, ring(1, 2), SweepOptions{})),
		count(Sweep(line, []core.Vec2{{X: 1}}, SweepOptions{Open: true})),
		count(BendMesh(line, nil, nil, BendOptions{})),
		count(BendMesh(line, make([]Vertex3D, 3), []uint32{0, 1, 2}, BendOptions{})),
	} {
		if n != 0 {
			t.Errorf("case %d gave a mesh", i)
		}
	}
}

func count(v []Vertex3D, _ []uint32) int { return len(v) }
