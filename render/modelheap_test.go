//go:build !js

package render

import (
	"bytes"
	"os"
	"runtime"
	"testing"
	"unsafe"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// skinnedTubeDoc is skinnedBarDoc at any size: a round tube of rings x segs
// vertices from y=0 to y=2, bound to two joints with a blend across y=1.
func skinnedTubeDoc(rings, segs int) *gltf.Document {
	var p gltf.Primitive
	p.Material = -1
	for ri := range rings {
		y := 2 * float32(ri) / float32(rings-1)
		wb := math32.Max(0, math32.Min(1, (y-0.75)/0.5))
		for si := range segs {
			a := 2 * math32.Pi * float32(si) / float32(segs)
			n := core.V3(math32.Cos(a), 0, math32.Sin(a))
			p.Positions = append(p.Positions, core.V3(0.25*n.X, y, 0.25*n.Z))
			p.Normals = append(p.Normals, n)
			p.UVs = append(p.UVs, core.Vec2{X: float32(si) / float32(segs), Y: y / 2})
			p.Joints = append(p.Joints, [4]uint16{0, 1, 0, 0})
			p.Weights = append(p.Weights, [4]float32{1 - wb, wb, 0, 0})
		}
	}
	for ri := 0; ri+1 < rings; ri++ {
		for si := range segs {
			a := uint32(ri*segs + si)
			b := uint32(ri*segs + (si+1)%segs)
			p.Indices = append(p.Indices, a, b, a+uint32(segs), b, b+uint32(segs), a+uint32(segs))
		}
	}
	return &gltf.Document{
		Meshes: []gltf.Mesh{{Name: "tube", Primitives: []gltf.Primitive{p}}},
		Nodes: []gltf.Node{
			{Name: "tubeMesh", Mesh: 0, Skin: 0, Local: core.Mat4Identity()},
			{Name: "jointA", Mesh: -1, Skin: -1, Local: core.Mat4Identity(), Children: []int{2}},
			{Name: "jointB", Mesh: -1, Skin: -1, Local: core.Mat4Translate(core.V3(0, 1, 0))},
		},
		Roots: []int{0, 1},
		Skins: []gltf.Skin{{
			Joints:      []int{1, 2},
			InverseBind: []core.Mat4{core.Mat4Identity(), core.Mat4Translate(core.V3(0, -1, 0))},
		}},
	}
}

// heapNow is the live Go heap after a collection.
func heapNow() uint64 {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

// modelRig draws skinned models into a small target.
type modelRig struct {
	dev   *gpu.Device
	q     *gpu.Queue
	r     *Renderer3D
	tex   *gpu.Texture
	view  *gpu.TextureView
	depth *gpu.Texture
	dview *gpu.TextureView
}

func newModelRig(t *testing.T) *modelRig {
	t.Helper()
	g := &modelRig{}
	g.dev, g.q = headlessDevice(t)
	var err error
	if g.r, err = New3D(g.dev, g.q, gpu.FormatRGBA8Unorm); err != nil {
		t.Fatal(err)
	}
	g.tex = g.dev.CreateRenderTexture(testW, testW, gpu.FormatRGBA8Unorm)
	g.view = g.tex.CreateView()
	g.depth = g.dev.CreateDepthTexture(testW, testW)
	g.dview = g.depth.CreateView()
	t.Cleanup(func() {
		g.dview.Release()
		g.depth.Release()
		g.view.Release()
		g.tex.Release()
		g.r.Release()
	})
	return g
}

// draw renders the models (alpha < 1: DrawFaded) and reads the picture.
func (g *modelRig) draw(t *testing.T, alpha float32, models ...*Model) []byte {
	t.Helper()
	cam := core.V3(0, 1.2, 4)
	vp := core.Mat4Perspective(math32.Pi/3, 1, 0.1, 100).Mul(core.Mat4LookAt(cam, core.V3(0, 1, 0), core.V3(0, 1, 0)))
	g.r.SetShadowArea(core.V3(0, 1, 0), 4)
	g.r.Begin(vp, core.V3(-0.35, -1, -0.4), cam)
	for i, m := range models {
		at := core.Mat4Translate(core.V3(float32(i)-float32(len(models)-1)/2, 0, 0))
		if alpha < 1 {
			m.DrawFaded(g.r, at, alpha)
		} else {
			m.Draw(g.r, at)
		}
	}
	enc := g.dev.CreateCommandEncoder()
	if err := g.r.Render(enc, g.view, g.dview, gpu.Color{R: 0.1, G: 0.1, B: 0.1, A: 1}); err != nil {
		t.Fatal(err)
	}
	g.q.Submit(enc.Finish())
	pix, err := g.dev.ReadTexture(g.q, g.tex, testW, testW)
	if err != nil {
		t.Fatal(err)
	}
	return pix
}

// A skinned model the GPU skins keeps no CPU copy for the skinner's output:
// the Go heap a built and drawn model holds, for the chain fixture and for
// a 100 000 vertex tube.
func TestModelHeapGPUSkin(t *testing.T) {
	if !GPUSkinning {
		t.Skip("CPU skinning forced")
	}
	g := newModelRig(t)
	b, err := os.ReadFile("fbx/testdata/chain.glb")
	if err != nil {
		t.Fatal(err)
	}
	chain, err := gltf.Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		doc  *gltf.Document
	}{{"chain.glb", chain}, {"tube 250x400", skinnedTubeDoc(250, 400)}} {
		verts := 0
		for _, m := range c.doc.Meshes {
			for _, p := range m.Primitives {
				verts += len(p.Positions)
			}
		}
		before := heapNow()
		m, err := g.r.BuildModel(c.doc)
		if err != nil {
			t.Fatal(err)
		}
		g.draw(t, 1, m)
		inst := m.Instance(g.r)
		g.draw(t, 1, m, inst)
		after := heapNow()
		if !m.gpuSkin {
			t.Fatalf("%s: the model was not skinned on the GPU", c.name)
		}
		scratch := 0
		for _, mm := range []*Model{m, inst} {
			for i := range mm.items {
				scratch += len(mm.items[i].scratch) * int(unsafe.Sizeof(Vertex3D{}))
			}
		}
		t.Logf("%s: %d vertices, %d KB of Go heap held by the model and one instance, %d KB of it skinning scratch",
			c.name, verts, (int64(after)-int64(before))/1024, scratch/1024)
		if scratch != 0 {
			t.Errorf("%s: %d bytes of CPU skinning scratch under GPU skinning", c.name, scratch)
		}
		inst.Release()
		m.Release()
		runtime.KeepAlive(c.doc)
	}
}

// The CPU skinner with its scratch made on first use draws what it drew
// with the scratch made at build time, for a model, its instance, and both
// dissolving.
func TestModelCPUSkinLazyScratch(t *testing.T) {
	defer swapGPUSkinning(false)()
	g := newModelRig(t)
	shots := func(eager bool) [][]byte {
		m, err := g.r.BuildModel(skinnedBarDoc())
		if err != nil {
			t.Fatal(err)
		}
		defer m.Release()
		inst := m.Instance(g.r)
		defer inst.Release()
		if eager { // as BuildModel and Instance made it before
			for _, mm := range []*Model{m, inst} {
				for i := range mm.items {
					if it := &mm.items[i]; it.skin >= 0 {
						it.scratch = make([]Vertex3D, len(it.base))
					}
				}
			}
		}
		var out [][]byte
		for _, step := range []struct{ angle, alpha float32 }{{0, 1}, {0.6, 1}, {-0.4, 1}, {-0.4, 0.5}, {0.9, 0.5}, {0.9, 1}} {
			bend(m, step.angle)
			bend(inst, -step.angle)
			out = append(out, g.draw(t, step.alpha, m, inst))
		}
		if m.gpuSkin || inst.gpuSkin {
			t.Fatal("CPU skinning requested but a model used the GPU path")
		}
		return out
	}
	want, got := shots(true), shots(false)
	for i := range want {
		if !bytes.Equal(want[i], got[i]) {
			t.Errorf("step %d: the lazily made scratch draws another picture", i)
		}
	}
	// And the bends are seen at all: a skinner without scratch stood in
	// its bind pose.
	if bytes.Equal(got[0], got[1]) {
		t.Error("the bent bar draws as the straight one")
	}
}
