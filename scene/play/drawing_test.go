//go:build !js

package play

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/content/stream"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/scene/scenefile"
)

// cookPanel cooks a white square, 1 m wide, that faces +Z: a glTF file and
// the file of its vertices.
func cookPanel(t *testing.T) (*content.Pack, content.ID) {
	t.Helper()
	src, out := t.TempDir(), t.TempDir()
	var bin []byte
	for _, f := range []float32{
		-0.5, -0.5, 0, 0.5, -0.5, 0, 0.5, 0.5, 0, -0.5, 0.5, 0, // places
		0, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1, // normals
	} {
		bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
	}
	for _, i := range []uint16{0, 1, 2, 0, 2, 3} {
		bin = binary.LittleEndian.AppendUint16(bin, i)
	}
	js := fmt.Sprintf(`{"asset":{"version":"2.0"},"scene":0,"scenes":[{"nodes":[0]}],"nodes":[{"mesh":0}],
"materials":[{"pbrMetallicRoughness":{"metallicFactor":0,"roughnessFactor":1}}],
"meshes":[{"primitives":[{"attributes":{"POSITION":0,"NORMAL":1},"indices":2,"material":0}]}],
"buffers":[{"uri":"panel.bin","byteLength":%d}],
"bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":48},{"buffer":0,"byteOffset":48,"byteLength":48},{"buffer":0,"byteOffset":96,"byteLength":12}],
"accessors":[{"bufferView":0,"componentType":5126,"count":4,"type":"VEC3","min":[-0.5,-0.5,0],"max":[0.5,0.5,0]},
{"bufferView":1,"componentType":5126,"count":4,"type":"VEC3"},{"bufferView":2,"componentType":5123,"count":6,"type":"SCALAR"}]}`, len(bin))
	for name, b := range map[string][]byte{"panel.gltf": []byte(js), "panel.bin": bin} {
		if err := os.WriteFile(filepath.Join(src, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := content.Cook(src, out, content.Options{NoMetaWrite: true}); err != nil {
		t.Fatal(err)
	}
	pack, err := content.OpenPack(out)
	if err != nil {
		t.Fatal(err)
	}
	return pack, content.PathID("panel.gltf")
}

// stage draws a scene into 100 x 100 pixels, 10 to the metre, seen from +Z,
// on black.
type stage struct {
	*Drawing
	t            *testing.T
	s            *Scene
	dev          *gpu.Device
	q            *gpu.Queue
	target       *gpu.Texture
	color, depth *gpu.TextureView
	panel        content.ID
	failed       []content.ID
}

func newStage(t *testing.T) *stage {
	t.Helper()
	lib := os.Getenv("GFX_WGPU_LIB")
	if lib == "" {
		lib, _ = filepath.Abs(filepath.Join("..", "..", "build", "wgpu", gpu.DefaultLibNames()[0]))
		if _, err := os.Stat(lib); err != nil {
			t.Skip("wgpu-native not found")
		}
	}
	inst, err := gpu.NewInstance(lib)
	if err != nil {
		t.Skip(err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Skip(err)
	}
	dev, err := adapter.RequestDevice()
	if err != nil {
		t.Skip(err)
	}
	st := &stage{t: t, s: New(nil), dev: dev, q: dev.Queue()}
	r3, err := render.New3D(dev, st.q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	fs := render.DefaultFrameSettings()
	fs.Ambient = render.RGBA{R: 1e-9}
	r3.SetFrameSettings(fs)
	st.target = dev.CreateRenderTexture(100, 100, gpu.FormatRGBA8Unorm)
	st.color, st.depth = st.target.CreateView(), dev.CreateDepthTexture(100, 100).CreateView()
	pack, id := cookPanel(t)
	st.panel = id
	st.Drawing = NewDrawing(st.s, r3, stream.New(&Models{Pack: pack, R3: r3}, stream.Go{}, stream.Limits{}))
	st.Failed = func(id content.ID, _ error) { st.failed = append(st.failed, id) }
	t.Cleanup(func() {
		st.Release()
		r3.Release()
	})
	return st
}

func (st *stage) add(nodes ...scenefile.Node) {
	st.t.Helper()
	if err := st.s.Add(&scenefile.Doc{Nodes: nodes}, content.ID{}); err != nil {
		st.t.Fatal(err)
	}
}

// frame loads what is on its way, draws a frame and returns what reads the
// colour at a place, in metres.
func (st *stage) frame() func(x, y float32) [3]byte {
	st.t.Helper()
	if !st.models.Settle(10 * time.Second) {
		st.t.Fatal("the models did not load")
	}
	if err := st.s.Update(); err != nil {
		st.t.Fatal(err)
	}
	eye := core.V3(0, 0, 5)
	st.Draw(core.Mat4Ortho(-5, 5, -5, 5, 0.1, 10).Mul(core.Mat4LookAt(eye, core.Vec3{}, core.V3(0, 1, 0))), eye)
	enc := st.dev.CreateCommandEncoder()
	if err := st.r3.Render(enc, st.color, st.depth, gpu.Color{A: 1}); err != nil {
		st.t.Fatal(err)
	}
	st.q.Submit(enc.Finish())
	pix, err := st.dev.ReadTexture(st.q, st.target, 100, 100)
	if err != nil {
		st.t.Fatal(err)
	}
	return func(x, y float32) [3]byte {
		i := (int(50-y*10)*100 + int(50+x*10)) * 4
		return [3]byte(pix[i : i+3])
	}
}

var black [3]byte

func sun(id content.ID) scenefile.Node {
	return node(id, content.ID{}, core.Vec3{}, scenefile.Light{Type: "sun", Color: [3]float32{1, 1, 1}, Intensity: 3})
}

func TestMeshesShareAModelAndFreeIt(t *testing.T) {
	st := newStage(t)
	tall := node(right, yard, core.V3(2, 0, 0), scenefile.Mesh{Asset: st.panel})
	tall.Scale.Y = 4
	st.add(node(yard, content.ID{}, core.V3(0, 1, 0)), sun(ball),
		node(left, yard, core.V3(-2, 0, 0), scenefile.Mesh{Asset: st.panel}), tall)

	at := st.frame()
	for _, p := range []struct {
		x, y float32
		lit  bool
	}{{-2, 1, true}, {2, 1, true}, {2, 2.8, true}, {-2, 2.8, false}, {-2, 0.2, false}, {0, 1, false}, {3, 1, false}} {
		if c := at(p.x, p.y); (c != black) != p.lit {
			t.Errorf("at %v, %v: %v; lit should be %v", p.x, p.y, c, p.lit)
		}
	}
	if n := st.models.Stats().Uploads; n != 1 {
		t.Errorf("%d uploads for one asset", n)
	}

	// A node moves and its mesh with it.
	n, _ := st.s.Node(left)
	st.s.Tree.SetLocal(n, core.V3(-2, -3, 0), core.QuatIdentity(), core.V3(1, 1, 1))
	if at = st.frame(); at(-2, 1) != black || at(-2, -2) == black {
		t.Errorf("after the move: %v where it was, %v where it is", at(-2, 1), at(-2, -2))
	}

	st.s.Remove(left)
	if at = st.frame(); at(-2, -2) != black || at(2, 1) == black {
		t.Errorf("with one removed: %v where it was, %v at the other", at(-2, -2), at(2, 1))
	}
	if r := st.models.Residency()[""]; r.Count != 1 || r.Bytes == 0 {
		t.Errorf("one node still shows the model; resident: %+v", r)
	}
	st.s.Remove(yard)
	if r := st.models.Residency()[""]; r.Count != 0 || r.Bytes != 0 {
		t.Errorf("nothing shows the model; resident: %+v", r)
	}
	if at = st.frame(); at(2, 1) != black {
		t.Errorf("the removed mesh is drawn: %v", at(2, 1))
	}
}

func TestLights(t *testing.T) {
	st := newStage(t)
	wall := node(yard, content.ID{}, core.V3(0, 0, 0), scenefile.Mesh{Asset: st.panel})
	wall.Scale = core.V3(10, 10, 1)
	slope := wall // faces up as much as forward, so that it meets light from above
	slope.Rot = core.QuatAxisAngle(core.V3(1, 0, 0), -math.Pi/4)
	st.add(slope)
	if c := st.frame()(0, 0); c != black {
		t.Errorf("with no light: %v", c)
	}
	st.s.Remove(yard)
	st.add(wall)

	// A sun shines along -Z; turned round, it is behind the wall.
	st.add(sun(ball))
	if c := st.frame()(0, 0); c == black {
		t.Error("the sun does not light the wall it shines at")
	}
	n, _ := st.s.Node(ball)
	st.s.Tree.SetLocal(n, core.Vec3{}, core.QuatAxisAngle(core.V3(0, 1, 0), math.Pi), core.V3(1, 1, 1))
	if c := st.frame()(0, 0); c != black {
		t.Errorf("a sun behind the wall lights it: %v", c)
	}
	st.s.Remove(ball)

	// A red lamp on the left, a green spot on the right that shines at the
	// wall, and one that is off.
	st.add(
		node(left, content.ID{}, core.V3(-3, 0, 1), scenefile.Light{Type: "point", Color: [3]float32{1, 0, 0}, Intensity: 9, Range: 2}),
		node(right, content.ID{}, core.V3(3, 0, 2), scenefile.Light{Type: "spot", Color: [3]float32{0, 1, 0}, Intensity: 9, Range: 5}),
		node(zone, content.ID{}, core.V3(0, 3, 1), scenefile.Light{Type: "point", Color: [3]float32{0, 0, 1}, Range: 2}))
	at := st.frame()
	if c := at(-3, 0); c[0] == 0 || c[1] != 0 || c[2] != 0 {
		t.Errorf("under the red lamp: %v", c)
	}
	if c := at(3, 0); c[0] != 0 || c[1] == 0 || c[2] != 0 {
		t.Errorf("under the green spot: %v", c)
	}
	for _, p := range [][2]float32{{0, 0}, {3, 3}, {0, 3}} {
		if c := at(p[0], p[1]); c != black {
			t.Errorf("out of the lights, at %v: %v", p, c)
		}
	}
	// The spot turned up shines past where it did.
	n, _ = st.s.Node(right)
	st.s.Tree.SetLocal(n, core.V3(3, 0, 2), core.QuatAxisAngle(core.V3(1, 0, 0), 1), core.V3(1, 1, 1))
	if at = st.frame(); at(3, 0) != black || at(3, 3) == black {
		t.Errorf("the spot turned up: %v where it shone, %v where it shines", at(3, 0), at(3, 3))
	}
	// A part can be changed as the game runs.
	st.s.Parts(left)[0].(*Light).Color = [3]float32{0, 0, 1}
	if c := st.frame()(-3, 0); c[0] != 0 || c[2] == 0 {
		t.Errorf("the lamp made blue: %v", c)
	}
}

// With more lamps than the renderer has room for, those far off give way.
func TestNearestLampsShine(t *testing.T) {
	st := newStage(t)
	wall := node(yard, content.ID{}, core.Vec3{}, scenefile.Mesh{Asset: st.panel})
	wall.Scale = core.V3(10, 10, 1)
	st.add(wall)
	for i := range render.MaxLights {
		st.add(node(content.PathID(fmt.Sprint("far", i)), content.ID{}, core.V3(1000, float32(i), 1), scenefile.Light{Type: "point", Color: [3]float32{1, 1, 1}, Intensity: 9}))
	}
	st.add(node(left, content.ID{}, core.V3(-3, 0, 1), scenefile.Light{Type: "spot", Color: [3]float32{1, 1, 1}, Intensity: 9}))
	if c := st.frame()(-3, 0); c == black {
		t.Error("the near lamp gave way to the far ones")
	}
}

func TestMissingAssetIsShown(t *testing.T) {
	st := newStage(t)
	gone := hexID('e')
	doc := []scenefile.Node{
		node(left, content.ID{}, core.V3(-2, 0, 0), scenefile.Mesh{Asset: gone}),
		node(right, content.ID{}, core.V3(2, 0, 0), scenefile.Mesh{Asset: gone})}
	st.add(doc...)
	st.frame()
	at := st.frame() // told once, not every frame
	for _, x := range []float32{-2, 2} {
		if c := at(x, 0); c != [3]byte{255, 0, 255} {
			t.Errorf("the stand-in at %v is %v; it needs no light", x, c)
		}
	}
	if len(st.failed) != 1 || st.failed[0] != gone {
		t.Errorf("told of %v, want %v once", st.failed, gone)
	}
	// Added again, it is tried again.
	st.s.Remove(left)
	st.s.Remove(right)
	st.add(doc...)
	st.frame()
	if len(st.failed) != 2 {
		t.Errorf("told %d times, want twice", len(st.failed))
	}
}

// A frame of a still scene makes no garbage of the Drawing's own.
func TestDrawAllocs(t *testing.T) {
	st := newStage(t)
	st.add(sun(ball))
	for i := range 40 {
		st.add(node(content.PathID(fmt.Sprint("n", i)), content.ID{}, core.V3(float32(i%10), float32(i/10), 0),
			scenefile.Mesh{Asset: st.panel}, scenefile.Light{Type: "point", Color: [3]float32{1, 1, 1}, Intensity: 1}))
	}
	st.frame()
	st.frame()
	if n := testing.AllocsPerRun(20, func() {
		st.light(core.Vec3{})
		for _, m := range st.meshes {
			st.models.Get(m.Asset)
		}
	}); n > 0 {
		t.Errorf("%v allocations", n)
	}
}
