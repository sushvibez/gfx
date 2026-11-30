package fbx

import (
	"math"
	"os"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// Roadmap G3-02: the checked-in fixtures import, retarget and animate with
// no external paths, and corrupt variants fail whole.

func loadChainFBX(t *testing.T) *gltf.Document {
	t.Helper()
	b, err := os.ReadFile("testdata/chain.fbx")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	g, err := ToGLTF(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func loadChainGLB(t *testing.T) *gltf.Document {
	t.Helper()
	b, err := os.ReadFile("testdata/chain.glb")
	if err != nil {
		t.Fatal(err)
	}
	g, err := gltf.Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func nodeNamed(t *testing.T, g *gltf.Document, name string) int {
	t.Helper()
	for i, n := range g.Nodes {
		if BaseName(n.Name) == name {
			return i
		}
	}
	t.Fatalf("no node %q", name)
	return -1
}

// zAngle is a rotation's angle about Z in degrees (the fixtures turn
// about Z only).
func zAngle(q core.Quat) float64 {
	return 2 * math.Atan2(float64(q.Z), float64(q.W)) * 180 / math.Pi
}

// checkChain asserts what both fixtures hold.
func checkChain(t *testing.T, label string, g *gltf.Document) {
	t.Helper()
	// Skeleton: Hips → Spine → Head, one unit apart.
	hips, spine, head := nodeNamed(t, g, "Hips"), nodeNamed(t, g, "Spine"), nodeNamed(t, g, "Head")
	if len(g.Nodes[hips].Children) != 1 || g.Nodes[hips].Children[0] != spine || len(g.Nodes[spine].Children) != 1 || g.Nodes[spine].Children[0] != head {
		t.Errorf("%s: the joint chain is not Hips → Spine → Head", label)
	}
	if d := g.Nodes[head].T.Sub(core.V3(0, 1, 0)); d.Dot(d) > 1e-8 {
		t.Errorf("%s: Head rest offset %v", label, g.Nodes[head].T)
	}
	// Mesh: 12 quads, 72 indices, UVs, skinned to the three joints with
	// normalized weights.
	if len(g.Meshes) != 1 || len(g.Meshes[0].Primitives) != 1 {
		t.Fatalf("%s: meshes %d", label, len(g.Meshes))
	}
	p := g.Meshes[0].Primitives[0]
	if len(p.Indices) != 72 || len(p.UVs) != len(p.Positions) || len(p.Weights) != len(p.Positions) {
		t.Errorf("%s: %d indices, %d positions, %d uvs, %d weights", label, len(p.Indices), len(p.Positions), len(p.UVs), len(p.Weights))
	}
	for i, w := range p.Weights {
		if s := w[0] + w[1] + w[2] + w[3]; math.Abs(float64(s)-1) > 1e-5 {
			t.Fatalf("%s: vertex %d weights sum %v", label, i, s)
		}
	}
	if len(g.Skins) != 1 || len(g.Skins[0].Joints) != 3 {
		t.Fatalf("%s: skins %+v", label, g.Skins)
	}
	// Material: the embedded 4x4 checker, red at the origin texel.
	if p.Material < 0 || g.Materials[p.Material].Image == nil {
		t.Fatalf("%s: no textured material", label)
	}
	img := g.Materials[p.Material].Image
	if b := img.Bounds(); b.Dx() != 4 || b.Dy() != 4 {
		t.Errorf("%s: texture %v", label, b)
	}
	if c := img.RGBAAt(0, 0); c.R != 220 || c.G != 30 {
		t.Errorf("%s: texel (0,0) %v", label, c)
	}
	if c := img.RGBAAt(1, 0); c.R != 255 || c.G != 255 {
		t.Errorf("%s: texel (1,0) %v", label, c)
	}
	// Clip: Bend, one second, Spine at 30° and Head at 20° halfway.
	if len(g.Animations) != 1 || g.Animations[0].Name != "Bend" || math.Abs(float64(g.Animations[0].Duration)-1) > 1e-4 {
		t.Fatalf("%s: animations %+v", label, g.Animations)
	}
	nodes := append([]gltf.Node(nil), g.Nodes...)
	for _, c := range []struct {
		at          float32
		spine, head float64
	}{{0, 0, 0}, {0.25, 15, 10}, {0.5, 30, 20}, {1, 0, 0}} {
		g.Animations[0].Apply(c.at, nodes)
		if s, h := zAngle(nodes[spine].R), zAngle(nodes[head].R); math.Abs(s-c.spine) > 0.05 || math.Abs(h-c.head) > 0.05 {
			t.Errorf("%s at %vs: spine %.2f°, head %.2f°; want %v°, %v°", label, c.at, s, h, c.spine, c.head)
		}
	}
}

func TestSliceFBXImport(t *testing.T) { checkChain(t, "chain.fbx", loadChainFBX(t)) }
func TestSliceGLBImport(t *testing.T) { checkChain(t, "chain.glb", loadChainGLB(t)) }

// TestSliceRetarget: the glTF clip retargets onto the FBX skeleton by
// joint name and plays the same angles there.
func TestSliceRetarget(t *testing.T) {
	dst, src := loadChainFBX(t), loadChainGLB(t)
	dst.Animations = nil
	Retarget(dst, src)
	clip := src.Animations[0]
	if len(clip.Channels) != 2 {
		t.Fatalf("retargeted %d channels, want 2", len(clip.Channels))
	}
	spine, head := nodeNamed(t, dst, "Spine"), nodeNamed(t, dst, "Head")
	nodes := append([]gltf.Node(nil), dst.Nodes...)
	clip.Apply(0.5, nodes)
	if s, h := zAngle(nodes[spine].R), zAngle(nodes[head].R); math.Abs(s-30) > 0.05 || math.Abs(h-20) > 0.05 {
		t.Errorf("retargeted pose at 0.5s: spine %.2f°, head %.2f°", s, h)
	}
	// The skinned column's top follows: Head at 0.5 s is the chain bent by
	// 30° then 20° more.
	world := func(i int) core.Mat4 {
		m := nodes[i].Local
		for p := parentOf(dst, i); p >= 0; p = parentOf(dst, p) {
			m = nodes[p].Local.Mul(m)
		}
		return m
	}
	got := core.V3(world(head)[12], world(head)[13], world(head)[14])
	a := 30 * math.Pi / 180
	want := core.V3(-float32(math.Sin(a)), 1+float32(math.Cos(a)), 0)
	if d := got.Sub(want); d.Dot(d) > 1e-6 {
		t.Errorf("Head world at 0.5s %v, want %v", got, want)
	}
}

func parentOf(g *gltf.Document, i int) int {
	for p, n := range g.Nodes {
		for _, c := range n.Children {
			if c == i {
				return p
			}
		}
	}
	return -1
}

// TestSliceCorruptVariantsFail: a damaged copy of either fixture is an
// error with no document — truncated anywhere, or with an index, weight
// or key table that does not match its data.
func TestSliceCorruptVariantsFail(t *testing.T) {
	good, err := os.ReadFile("testdata/chain.fbx")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{10, 27, 100, len(good) / 2, len(good) - 20} {
		if d, err := Parse(good[:n]); err == nil {
			if g, err := ToGLTF(d, nil); err == nil && len(g.Meshes) > 0 {
				t.Errorf("chain.fbx cut to %d bytes imported", n)
			}
		}
	}
	mutate := map[string]func(d *Doc){
		"polygon index out of range": func(d *Doc) { setArr(d, "PolygonVertexIndex", 0, 99) },
		"cluster index out of range": func(d *Doc) { setArr(d, "Indexes", 0, 40) },
		"weights shorter":            func(d *Doc) { trimArr(d, "Weights") },
		"key values shorter":         func(d *Doc) { trimArr(d, "KeyValueFloat") },
		"uv table short":             func(d *Doc) { trimArr(d, "UV") },
		"open last polygon":          func(d *Doc) { setLast(d, "PolygonVertexIndex", 3) },
	}
	for name, m := range mutate {
		d := chainFBXDoc()
		m(d)
		b, err := d.Encode()
		if err != nil {
			t.Fatal(err)
		}
		pd, err := Parse(b)
		if err != nil {
			t.Errorf("%s: the mutated file should parse (it is well-formed FBX): %v", name, err)
			continue
		}
		if g, err := ToGLTF(pd, nil); err == nil || g != nil {
			t.Errorf("%s: imported (err %v)", name, err)
		}
	}
	glb, err := os.ReadFile("testdata/chain.glb")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{11, 20, len(glb) / 2, len(glb) - 8} {
		if g, err := gltf.Parse(glb[:n], nil); err == nil || g != nil {
			t.Errorf("chain.glb cut to %d bytes parsed (err %v)", n, err)
		}
	}
}

// find returns the first record of a name anywhere under n.
func findNode(n *Node, name string) *Node {
	if n.Name == name {
		return n
	}
	for _, c := range n.Children {
		if f := findNode(c, name); f != nil {
			return f
		}
	}
	return nil
}

func setArr(d *Doc, name string, i int, v float64) { findNode(d.Root, name).Props[0].Arr[i] = v }
func trimArr(d *Doc, name string) {
	p := &findNode(d.Root, name).Props[0]
	p.Arr = p.Arr[:len(p.Arr)-1]
}
func setLast(d *Doc, name string, v float64) {
	a := findNode(d.Root, name).Props[0].Arr
	a[len(a)-1] = v
}
