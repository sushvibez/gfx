package render

import (
	"math/rand/v2"
	"testing"

	"github.com/chewxy/math32"
	"github.com/sushvibez/gfx/core"
)

// pickSphere is a CPU-only UV sphere (no GPU buffers) of 2*seg*(seg-1)
// triangles, bumped so its triangles are not all alike.
func pickSphere(seg int) *Mesh {
	var verts []Vertex3D
	for i := 0; i <= seg; i++ {
		th := math32.Pi * float32(i) / float32(seg)
		for j := 0; j <= seg; j++ {
			ph := 2 * math32.Pi * float32(j) / float32(seg)
			rad := 1 + 0.15*math32.Sin(5*th)*math32.Cos(7*ph)
			verts = append(verts, Vertex3D{Pos: core.V3(
				rad*math32.Sin(th)*math32.Cos(ph), rad*math32.Cos(th), rad*math32.Sin(th)*math32.Sin(ph))})
		}
	}
	var idx []uint32
	for i := 0; i < seg; i++ {
		for j := 0; j < seg; j++ {
			a := uint32(i*(seg+1) + j)
			b := a + uint32(seg+1)
			if i > 0 {
				idx = append(idx, a, b, a+1)
			}
			if i < seg-1 {
				idx = append(idx, a+1, b, b+1)
			}
		}
	}
	m := &Mesh{verts: verts, idx: idx}
	m.bmin, m.bmax = verts[0].Pos, verts[0].Pos
	for _, v := range verts[1:] {
		m.bmin = core.V3(min(m.bmin.X, v.Pos.X), min(m.bmin.Y, v.Pos.Y), min(m.bmin.Z, v.Pos.Z))
		m.bmax = core.V3(max(m.bmax.X, v.Pos.X), max(m.bmax.Y, v.Pos.Y), max(m.bmax.Z, v.Pos.Z))
	}
	return m
}

// place is a transform with rotation and unequal scale.
func pickPlace() core.Mat4 {
	return core.Mat4Translate(core.V3(0.5, -1, 6)).Mul(core.Mat4RotateZ(0.6)).Mul(core.Mat4RotateY(1.1)).Mul(core.Mat4Scale(core.V3(2, 0.7, 1.3)))
}

func boundMesh(verts []Vertex3D, idx []uint32) *Mesh {
	m := &Mesh{verts: verts, idx: idx}
	m.bmin, m.bmax = verts[0].Pos, verts[0].Pos
	for _, v := range verts[1:] {
		m.bmin, m.bmax = vec3Min(m.bmin, v.Pos), vec3Max(m.bmax, v.Pos)
	}
	return m
}

// pickTestMeshes are shapes that try the tree: curved, a random soup, a
// flat axis-aligned grid (boxes without thickness, rays along shared
// edges), and one with repeated and empty triangles.
func pickTestMeshes() map[string]*Mesh {
	rng := rand.New(rand.NewPCG(1, 2))
	f := func() float32 { return rng.Float32()*2 - 1 }
	var soup []Vertex3D
	var soupIdx []uint32
	for i := 0; i < 3000; i++ {
		c := core.V3(f(), f(), f())
		for k := 0; k < 3; k++ {
			soup = append(soup, Vertex3D{Pos: c.Add(core.V3(f(), f(), f()).Scale(0.15))})
			soupIdx = append(soupIdx, uint32(len(soup)-1))
		}
	}
	const n = 24
	var grid []Vertex3D
	var gridIdx []uint32
	for i := 0; i <= n; i++ {
		for j := 0; j <= n; j++ {
			grid = append(grid, Vertex3D{Pos: core.V3(float32(i)/n*2-1, 0, float32(j)/n*2-1)})
		}
	}
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			a := uint32(i*(n+1) + j)
			gridIdx = append(gridIdx, a, a+1, a+n+1, a+1, a+n+2, a+n+1)
		}
	}
	var odd []Vertex3D
	var oddIdx []uint32
	for _, p := range []core.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {Y: 1}, {X: 3, Y: 3, Z: 3}} {
		odd = append(odd, Vertex3D{Pos: p})
	}
	for i := 0; i < 200; i++ {
		oddIdx = append(oddIdx, 0, 1, 2) // the same triangle over and over
		oddIdx = append(oddIdx, 3, 3, 3) // and one without area
	}
	return map[string]*Mesh{
		"sphere": pickSphere(40),
		"soup":   boundMesh(soup, soupIdx),
		"grid":   boundMesh(grid, gridIdx),
		"odd":    boundMesh(odd, oddIdx),
	}
}

// The tree must answer as trying every triangle does: the same nearest
// triangle at the same distance, for rays from everywhere.
func TestPickTreeMatchesBruteForce(t *testing.T) {
	for name, mesh := range pickTestMeshes() {
		r := &Renderer3D{}
		place := pickPlace()
		r.items = append(r.items,
			drawItem{mesh: mesh, model: place, tag: 1},
			drawItem{mesh: mesh, model: core.Mat4Translate(core.V3(-3, 2, 9)), tag: 2})
		rng := rand.New(rand.NewPCG(7, 9))
		f := func() float32 { return rng.Float32()*2 - 1 }
		hits := 0
		const rays = 4000
		for i := 0; i < rays; i++ {
			// From around the scene towards a point of the mesh's box (some
			// from inside it, some along the axes, some on the grid's lines).
			target := core.V3(f(), f(), f()).Scale(1.1)
			origin := core.V3(f(), f(), f()).Scale(12)
			switch i % 8 {
			case 5:
				origin = core.V3(f(), f(), f())
			case 6:
				target = core.V3(math32.Round(f()*12)/12, 0, f())
				origin = target.Add(core.V3(0, 5, 0))
			}
			model := place
			if i%3 == 0 {
				model = r.items[1].model
			}
			target, origin = model.MulPoint(target), model.MulPoint(origin)
			if i%8 == 7 {
				origin = core.V3(target.X, target.Y, -20) // axis-aligned in the world
			}
			d := target.Sub(origin)
			if d.Length() == 0 {
				continue
			}
			dir := d.Normalize()
			want, wok := r.pickWhere(origin, dir, nil, true)
			got, gok := r.pickWhere(origin, dir, nil, false)
			if wok != gok {
				t.Fatalf("%s ray %d: brute force hit=%v (%+v), tree hit=%v (%+v)", name, i, wok, want, gok, got)
			}
			if !wok {
				continue
			}
			hits++
			if got != want {
				t.Fatalf("%s ray %d: tree %+v, brute force %+v", name, i, got, want)
			}
		}
		if mesh.pick == nil || mesh.pick.bvh == nil {
			t.Fatalf("%s: no tree was built", name)
		}
		if hits < rays/10 {
			t.Fatalf("%s: only %d of %d rays hit: the test tries too little", name, hits, rays)
		}
	}
}

// A mesh whose vertices are rewritten after a pick is picked as it is now,
// not as the tree built before remembers it.
func TestPickAfterRewrite(t *testing.T) {
	mesh := pickSphere(40)
	r := &Renderer3D{}
	r.items = append(r.items, drawItem{mesh: mesh, model: core.Mat4Translate(core.V3(0, 0, 5)), tag: 1})
	o, d := core.V3(0, 0.9, 0), core.V3(0, 0, 1)
	before, ok := r.Pick(o, d)
	if !ok || mesh.pick.bvh == nil {
		t.Fatalf("before the rewrite: hit=%v, tree=%v", ok, mesh.pick.bvh != nil)
	}
	// Half the size and moved two units along the ray: the old ray passes
	// above it now, and a central one meets it further on.
	moved := make([]Vertex3D, len(mesh.verts))
	for i, v := range mesh.verts {
		moved[i] = Vertex3D{Pos: v.Pos.Scale(0.5).Add(core.V3(0, 0, 2))}
	}
	mesh.rewritten(moved)
	if hit, ok := r.Pick(o, d); ok {
		t.Fatalf("the ray that hit the old shape (T %v) still hits: %+v", before.T, hit)
	}
	o = core.V3(0.1, 0.2, 0)
	for pass := 0; pass < 3; pass++ { // the second pass builds the new tree
		got, ok := r.Pick(o, d)
		want, wok := r.pickWhere(o, d, nil, true)
		if !ok || !wok || got != want {
			t.Fatalf("pass %d after the rewrite: %+v %v, brute force %+v %v", pass, got, ok, want, wok)
		}
		if got.T < 6.3 || got.T > 6.8 { // the front of a sphere of radius ~0.5 at z = 7
			t.Fatalf("pass %d after the rewrite: T = %v, want about 6.5", pass, got.T)
		}
	}
	if mesh.pick.bvh == nil {
		t.Fatal("no tree for the rewritten vertices after three picks")
	}
	// Rewritten again: the tree goes at once.
	mesh.rewritten(mesh.verts)
	if hit, ok := r.Pick(core.V3(0, 0.9, 0), d); !ok || math32.Abs(hit.T-before.T) > 1e-5 {
		t.Fatalf("restored: %+v %v, want T %v", hit, ok, before.T)
	}
}

// matRecords is the instance records DrawInstanced writes, as far as a
// pick reads them: the model matrices.
func matRecords(models ...core.Mat4) []matInst {
	out := make([]matInst, 0, len(models))
	for _, m := range models {
		out = append(out, matInst{rows: [12]float32{
			m[0], m[4], m[8], m[12],
			m[1], m[5], m[9], m[13],
			m[2], m[6], m[10], m[14],
		}})
	}
	return out
}

// Every instance of an instanced draw is picked, and the hit says which.
func TestPickInstance(t *testing.T) {
	cube := unitCubeMesh()
	r := &Renderer3D{}
	r.items = append(r.items, drawItem{mesh: cube, model: core.Mat4Translate(core.V3(0, 9, 5)), tag: 1})
	var models []core.Mat4
	for i := 0; i < 5; i++ {
		models = append(models, core.Mat4Translate(core.V3(float32(i)*3, 0, 5)))
	}
	// A single material draw first, so the instanced one's records do not
	// start the buffer.
	r.minst = append(matRecords(core.Mat4Translate(core.V3(0, -9, 5))), matRecords(models...)...)
	r.mitems = append(r.mitems,
		matItem{mesh: cube, base: 0, count: 1, tag: 2},
		matItem{mesh: cube, base: 1, count: 5, tag: 3, model: models[0]})
	hit, ok := r.Pick(core.V3(6, 0, 0), core.V3(0, 0, 1))
	if !ok || hit.Instance != 2 || hit.Tag != 3 || hit.Index != 2 {
		t.Fatalf("third instance: %+v %v, want instance 2 of tag 3 at index 2", hit, ok)
	}
	if math32.Abs(hit.T-4.5) > 1e-4 || math32.Abs(hit.Point.X-6) > 1e-4 {
		t.Fatalf("third instance: T %v at %v, want 4.5 at x 6", hit.T, hit.Point)
	}
	// Along the row: the nearest instance in the ray's way, not the first.
	hit, ok = r.Pick(core.V3(20, 0, 5), core.V3(-1, 0, 0))
	if !ok || hit.Instance != 4 || math32.Abs(hit.T-7.5) > 1e-4 {
		t.Fatalf("along the row: %+v %v, want instance 4 at 7.5", hit, ok)
	}
	if _, ok := r.Pick(core.V3(7.5, 0, 0), core.V3(0, 0, 1)); ok {
		t.Fatal("a ray between two instances hit")
	}
	if hit, ok := r.Pick(core.V3(0, 0, 0), core.V3(0, 0, 1)); !ok || hit.Instance != 0 || hit.Tag != 3 {
		t.Fatalf("first instance: %+v %v", hit, ok)
	}
}

// pickSkinnedSphere is the sphere bound to two joints, the upper turned.
func pickSkinnedSphere(seg int) (*Mesh, [2]*skinPalette) {
	mesh := pickSphere(seg)
	mesh.joints = make([][4]uint16, len(mesh.verts))
	mesh.weights = make([][4]float32, len(mesh.verts))
	for i, v := range mesh.verts {
		w := min(max(v.Pos.Y+0.5, 0), 1)
		mesh.joints[i] = [4]uint16{0, 1, 0, 0}
		mesh.weights[i] = [4]float32{1 - w, w, 0, 0}
	}
	return mesh, [2]*skinPalette{
		{mats: []core.Mat4{core.Mat4Identity(), core.Mat4RotateZ(0.3)}},
		{mats: []core.Mat4{core.Mat4Identity(), core.Mat4RotateZ(0.31)}},
	}
}

// A pick allocates nothing once a mesh's tree (or its posed vertices) is
// there.
func TestPickAllocs(t *testing.T) {
	r := &Renderer3D{}
	r.items = append(r.items, drawItem{mesh: pickSphere(40), model: core.Mat4Translate(core.V3(0, 0, 5)), tag: 1})
	skinned, pals := pickSkinnedSphere(40)
	r.items = append(r.items, drawItem{mesh: skinned, model: core.Mat4Translate(core.V3(4, 0, 5)), tag: 2, spal: pals[0]})
	cube := unitCubeMesh()
	r.minst = matRecords(core.Mat4Translate(core.V3(-4, 0, 5)), core.Mat4Translate(core.V3(-8, 0, 5)))
	r.mitems = append(r.mitems, matItem{mesh: cube, base: 0, count: 2, tag: 3})
	d := core.V3(0, 0, 1)
	for i, x := range []float32{0, 4, -8} {
		if hit, ok := r.Pick(core.V3(x, 0.1, 0), d); !ok || hit.Tag != i+1 {
			t.Fatalf("ray %d: %+v %v", i, hit, ok)
		}
	}
	if n := testing.AllocsPerRun(50, func() {
		r.Pick(core.V3(0, 0.1, 0), d)
		r.Pick(core.V3(4, 0.1, 0), d)
		r.Pick(core.V3(-8, 0.1, 0), d)
	}); n != 0 {
		t.Fatalf("a pick allocates %v times", n)
	}
}

func benchPick(b *testing.B, r *Renderer3D, brute bool) {
	o, d := core.V3(0.1, 0.2, 0), core.V3(0, 0, 1)
	if _, ok := r.pickWhere(o, d, nil, brute); !ok {
		b.Fatal("no hit")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.pickWhere(o, d, nil, brute)
	}
}

// BenchmarkPick100k is one pick of a 100k-triangle mesh, through it.
func BenchmarkPick100k(b *testing.B) {
	mesh := pickSphere(224) // 99,904 triangles
	r := &Renderer3D{}
	r.items = append(r.items, drawItem{mesh: mesh, model: core.Mat4Translate(core.V3(0, 0, 5)), tag: 1})
	b.Run("tree", func(b *testing.B) { benchPick(b, r, false) })
	b.Run("brute", func(b *testing.B) { benchPick(b, r, true) })
	b.Run("build", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			buildPickTree(mesh.verts, mesh.idx)
		}
	})
}

// BenchmarkPickSkinned100k is a pick of a posed 100k-triangle mesh: every
// triangle tried, and in "reposed" the vertices skinned again each time.
func BenchmarkPickSkinned100k(b *testing.B) {
	mesh, pals := pickSkinnedSphere(224)
	r := &Renderer3D{}
	r.items = append(r.items, drawItem{mesh: mesh, model: core.Mat4Translate(core.V3(0, 0, 5)), tag: 1, spal: pals[0]})
	b.Run("same pose", func(b *testing.B) { benchPick(b, r, false) })
	b.Run("reposed", func(b *testing.B) {
		o, d := core.V3(0.1, 0.2, 0), core.V3(0, 0, 1)
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			r.items[0].spal = pals[i&1]
			r.Pick(o, d)
		}
	})
	b.Run("beside", func(b *testing.B) { // rejected by the posed bounds
		o, d := core.V3(3, 0.2, 0), core.V3(0, 0, 1)
		for i := 0; i < b.N; i++ {
			r.Pick(o, d)
		}
	})
}

// BenchmarkPickInstances is a pick through a field of 10,000 instances.
func BenchmarkPickInstances(b *testing.B) {
	cube := unitCubeMesh()
	var models []core.Mat4
	for i := 0; i < 100; i++ {
		for j := 0; j < 100; j++ {
			models = append(models, core.Mat4Translate(core.V3(float32(i)*2-100, float32(j)*2-100, 50)))
		}
	}
	r := &Renderer3D{}
	r.minst = matRecords(models...)
	r.mitems = append(r.mitems, matItem{mesh: cube, base: 0, count: len(models), tag: 1})
	benchPick(b, r, false)
}
