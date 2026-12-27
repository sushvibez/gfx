//go:build !js

package render

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// skinCrowd is n instances of the chain fixture, each with a player of its
// own at a different time in the clip.
type skinCrowd struct {
	base    *Model
	models  []*Model
	players []*AnimationPlayer
}

func newSkinCrowd(t *testing.T, r *Renderer3D, n int) *skinCrowd {
	t.Helper()
	b, err := os.ReadFile("fbx/testdata/chain.glb")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	base, err := r.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	c := &skinCrowd{base: base}
	for i := 0; i < n; i++ {
		m := base.Instance(r)
		p := NewAnimationPlayer(m, doc.Animations)
		if !p.Play(doc.Animations[0].Name, PlayOpts{Loop: true}) {
			t.Fatal("the fixture's clip did not start")
		}
		p.Advance(float32(i) * 0.037)
		c.models = append(c.models, m)
		c.players = append(c.players, p)
	}
	t.Cleanup(func() {
		for _, m := range c.models {
			m.Release()
		}
		base.Release()
	})
	return c
}

// draw advances every player and queues every instance on a grid.
func (c *skinCrowd) draw(r *Renderer3D, dt float32) {
	for i, m := range c.models {
		if dt > 0 {
			c.players[i].Advance(dt)
		}
		m.Draw(r, core.Mat4Translate(core.V3(float32(i%20)*1.5-14, 0, float32(i/20)*1.5-7)))
	}
}

// skinFrameCost is what one frame of a crowd costs: buffer writes and their
// bytes (queueing the draws and Render together), and Render's encoding.
type skinFrameCost struct {
	writes, bytes int64
	calls         drawCalls
}

func measureSkinFrame(t *testing.T, r *Renderer3D, dev *gpu.Device, q *gpu.Queue, view, dview *gpu.TextureView, queue func()) skinFrameCost {
	t.Helper()
	gpu.ResetUploadStats()
	queue()
	calls := countRender(t, r, dev, q, view, dview)
	w, b, _, _ := gpu.UploadStats()
	return skinFrameCost{writes: int64(w), bytes: int64(b), calls: calls}
}

// needGPUSkin skips a test of the palettes when skinning is on the CPU
// (GFX_CPU_SKIN=1), where there are none.
func needGPUSkin(t *testing.T) {
	if !GPUSkinning {
		t.Skip("CPU skinning: no palettes")
	}
}

// ownPalettes switches a renderer to the path before the shared buffer.
func ownPalettes(r *Renderer3D, on bool) { r.pal.own = on }

// The cost of a crowd of animated instances, per frame (issue #153): with a
// buffer and a bind group per palette, and with the frame's one buffer.
func TestSkinPaletteCost(t *testing.T) {
	needGPUSkin(t)
	dev, q := headlessDevice(t)
	for _, hdr := range []bool{false, true} {
		for _, n := range []int{20, 200} {
			r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
			if err != nil {
				t.Fatal(err)
			}
			fs := DefaultFrameSettings()
			if hdr {
				fs.Tonemap = TonemapHDR // every item through the material pipeline
			}
			r.SetFrameSettings(fs)
			r.SetShadowArea(core.V3(0, 0, 0), 24)
			_, view, dview, release := drawTargets(dev, 128, 128)
			eye := core.V3(0, 14, 22)
			vp := core.Mat4Perspective(0.9, 1, 0.5, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 1, 0), core.V3(0, 1, 0)))
			c := newSkinCrowd(t, r, n)
			measure := func(own bool, dt float32) (cost skinFrameCost) {
				ownPalettes(r, own)
				for f := 0; f < 3; f++ { // the third frame: every buffer and bind group exists
					cost = measureSkinFrame(t, r, dev, q, view, dview, func() {
						r.Begin(vp, core.V3(-0.3, -1, -0.4), eye)
						c.draw(r, dt)
					})
				}
				return cost
			}
			before := measure(true, 1.0/60)
			after := measure(false, 1.0/60)
			still := measure(false, 0)
			path := "legacy"
			if hdr {
				path = "material"
			}
			t.Logf("%s path, %d instances, a buffer per palette: %d buffer writes (%d bytes), Render %+v",
				path, n, before.writes, before.bytes, before.calls)
			t.Logf("%s path, %d instances, one buffer:           %d buffer writes (%d bytes), Render %+v",
				path, n, after.writes, after.bytes, after.calls)
			t.Logf("%s path, %d instances, one buffer, no pose moving: %d buffer writes (%d bytes)",
				path, n, still.writes, still.bytes)
			// One write for all the palettes where there was one each.
			if want := before.writes - int64(n) + 1; after.writes != want {
				t.Errorf("%s path, %d instances: %d buffer writes a frame, want %d", path, n, after.writes, want)
			}
			if after.bytes != before.bytes {
				t.Errorf("%s path, %d instances: %d bytes written, %d before", path, n, after.bytes, before.bytes)
			}
			if before.writes < int64(n) {
				t.Errorf("%s path, %d instances: the path before wrote %d buffers, fewer than one a palette: the measure has moved", path, n, before.writes)
			}
			// Per pass: the frame group, the palettes, and in the main pass
			// the textures (one material per instance on the material path).
			if got, was := after.calls.binds, before.calls.binds; got > was-2*int64(n)+2 {
				t.Errorf("%s path, %d instances: %d bind group sets, %d before: want %d fewer", path, n, got, was, 2*n-2)
			}
			if after.calls.draws != before.calls.draws {
				t.Errorf("draws: %d, before %d", after.calls.draws, before.calls.draws)
			}
			if still.writes != after.writes-1 {
				t.Errorf("%s path, %d instances standing still: %d buffer writes, want %d (no palette)", path, n, still.writes, after.writes-1)
			}
			release()
			for _, m := range c.models {
				m.Release()
			}
			c.models = nil
			r.Release()
		}
	}
}

// skinPictureScene is a renderer under the sun and a shadow-casting spot,
// with a floor, and a crowd to draw on it.
type skinPictureScene struct {
	dev    *gpu.Device
	q      *gpu.Queue
	r      *Renderer3D
	target *gpu.Texture
	view   *gpu.TextureView
	dview  *gpu.TextureView
	c      *skinCrowd
	floor  *Material
	size   float32
	eye    core.Vec3
	vp     core.Mat4
}

const skinPicW, skinPicH = 320, 240

func newSkinPictureScene(t *testing.T, hdr bool, n int) *skinPictureScene {
	t.Helper()
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Release)
	fs := DefaultFrameSettings()
	if hdr {
		fs.Tonemap = TonemapHDR
	}
	r.SetFrameSettings(fs)
	r.SetShadowArea(core.V3(0, 0, 0), 9)
	r.SetSpotLights([]SpotLight{{Pos: core.V3(1, 7, 2), Dir: core.V3(-0.1, -1, -0.2), Color: RGBA{R: 1, G: 0.9, B: 0.7, A: 1},
		Energy: 120, Range: 30, Angle: 0.9, Shadow: true}})
	target, view, dview, release := drawTargets(dev, skinPicW, skinPicH)
	t.Cleanup(release)
	s := &skinPictureScene{dev: dev, q: q, r: r, target: target, view: view, dview: dview}
	s.c = newSkinCrowd(t, r, n)
	lo, hi := s.c.base.Bounds()
	s.size = 1.8 / max(hi.Y-lo.Y, 1e-3)
	s.floor = &Material{Color: RGBA{R: 0.6, G: 0.6, B: 0.6, A: 1}, Roughness: 0.9}
	t.Cleanup(s.floor.Release)
	s.eye = core.V3(1.5, 5, 9)
	s.vp = core.Mat4Perspective(0.8, float32(skinPicW)/skinPicH, 0.3, 100).Mul(core.Mat4LookAt(s.eye, core.V3(0, 0.8, 0), core.V3(0, 1, 0)))
	return s
}

// place is instance i's transform: a grid, five to a row.
func (s *skinPictureScene) place(i int) core.Mat4 {
	p := core.V3(float32(i%5)*1.6-3.2, 0, float32(i/5)*1.6-3)
	return core.Mat4Translate(p).Mul(core.Mat4RotateY(float32(i) * 0.4)).Mul(core.Mat4Scale(core.V3(s.size, s.size, s.size)))
}

// shot draws the crowd as queue queues it, between a floor and a few plain
// draws, and reads the picture back.
func (s *skinPictureScene) shot(t *testing.T, queue func()) []byte {
	t.Helper()
	r := s.r
	r.Begin(s.vp, core.V3(-0.4, -1, -0.3), s.eye)
	r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(30, 1, 30))), s.floor)
	r.Draw(r.CubeMesh(), core.Mat4Translate(core.V3(-4.6, 0.5, 0)), RGBA{R: 0.7, G: 0.3, B: 0.2, A: 1})
	queue()
	r.Draw(r.SphereMesh(), core.Mat4Translate(core.V3(4.6, 0.5, 0)), RGBA{R: 0.2, G: 0.4, B: 0.8, A: 1})
	enc := s.dev.CreateCommandEncoder()
	if err := r.Render(enc, s.view, s.dview, gpu.Color{R: 0.1, G: 0.12, B: 0.15, A: 1}); err != nil {
		t.Fatal(err)
	}
	s.q.Submit(enc.Finish())
	pix, err := s.dev.ReadTexture(s.q, s.target, skinPicW, skinPicH)
	if err != nil {
		t.Fatal(err)
	}
	return pix
}

// crowd queues every instance, each in a pose of its own, with plain draws
// between them (so the legacy items' indices have gaps), one instance drawn
// a second time elsewhere and one fading.
func (s *skinPictureScene) crowd() {
	r := s.r
	for i, m := range s.c.models {
		switch {
		case i == 7:
			m.DrawFaded(r, s.place(i), 0.5)
		case i%4 == 1:
			m.DrawTinted(r, s.place(i), RGBA{R: 1, G: 0.7, B: 0.5, A: 1})
		default:
			m.Draw(r, s.place(i))
		}
		if i%3 == 0 {
			r.Draw(r.CubeMesh(), core.Mat4Translate(core.V3(float32(i)*0.4-4, 0.15, 4)).Mul(core.Mat4Scale(core.V3(0.3, 0.3, 0.3))), RGBA{R: 0.8, G: 0.8, B: 0.3, A: 1})
		}
	}
	s.c.models[3].Draw(r, core.Mat4Translate(core.V3(0, 0, 3.4)).Mul(core.Mat4Scale(core.V3(s.size, s.size, s.size))))
}

func picHash(pix []byte) string {
	h := sha256.Sum256(pix)
	return hex.EncodeToString(h[:8])
}

func savePic(t *testing.T, pix []byte, name string) {
	if os.Getenv("GFX_SKIN_PICS") == "" {
		return
	}
	img := &image.RGBA{Pix: pix, Stride: skinPicW * 4, Rect: image.Rect(0, 0, skinPicW, skinPicH)}
	f, err := os.Create(filepath.Join(os.Getenv("GFX_SKIN_PICS"), name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	_ = png.Encode(f, img)
}

func diffPixels(a, b []byte) (n int) {
	for i := 0; i+4 <= len(a) && i+4 <= len(b); i += 4 {
		if !bytes.Equal(a[i:i+4], b[i:i+4]) {
			n++
		}
	}
	return n
}

// Twenty instances in twenty poses, through the main pass, the sun's
// shadow pass and a spot's, are the same picture to the byte out of the
// frame's one palette buffer as out of a buffer per palette; on the legacy
// path and on the material path, and over frames in which the poses move,
// stand still and move again.
func TestSkinPaletteSamePicture(t *testing.T) {
	for _, hdr := range []bool{false, true} {
		name := "legacy"
		if hdr {
			name = "material"
		}
		s := newSkinPictureScene(t, hdr, 20)
		step := func(dt float32) {
			for _, p := range s.c.players {
				p.Advance(dt)
			}
		}
		var first []byte
		for f, dt := range []float32{0, 0.21, 0, 0.13} {
			step(dt)
			ownPalettes(s.r, true)
			want := s.shot(t, s.crowd)
			again := s.shot(t, s.crowd)
			ownPalettes(s.r, false)
			got := s.shot(t, s.crowd)
			still := s.shot(t, s.crowd) // nothing moved: no palette is written
			if !bytes.Equal(want, again) {
				t.Fatalf("%s, frame %d: the same frame drawn twice the same way differs: the comparison proves nothing", name, f)
			}
			t.Logf("%s, frame %d: picture %s", name, f, picHash(got))
			if n := diffPixels(want, got); n != 0 {
				savePic(t, want, name+"-own")
				savePic(t, got, name+"-shared")
				t.Errorf("%s, frame %d: %d of %d pixels differ between a buffer per palette and one buffer", name, f, n, skinPicW*skinPicH)
			}
			if n := diffPixels(want, still); n != 0 {
				t.Errorf("%s, frame %d: %d pixels differ in the frame after, in which no pose moved", name, f, n)
			}
			if f == 0 {
				first = got
				savePic(t, got, name)
				seen := map[[3]byte]bool{}
				for i := 0; i < len(got); i += 4 {
					seen[[3]byte{got[i] >> 4, got[i+1] >> 4, got[i+2] >> 4}] = true
				}
				if len(seen) < 25 {
					t.Errorf("%s: only %d colours in the picture: the scene did not draw", name, len(seen))
				}
			} else if f == 1 && diffPixels(first, got) < 200 {
				t.Errorf("%s: the picture hardly changed when every pose moved: the poses are not in it", name)
			}
		}
	}
}

// A palette is stored once however often its model is drawn in a pose, a
// second time when the pose changes between two draws, and instances in
// one pose share a copy.
func TestSkinPaletteStoredOnce(t *testing.T) {
	needGPUSkin(t)
	s := newSkinPictureScene(t, true, 6)
	r, ms := s.r, s.c.models
	joints := len(ms[0].skins[0].Joints)
	stored := func(queue func()) int {
		s.shot(t, queue)
		if len(r.pal.data)%joints != 0 {
			t.Fatalf("%d matrices stored, not a multiple of the skin's %d", len(r.pal.data), joints)
		}
		return len(r.pal.data) / joints
	}
	if n := stored(func() {
		for i := 0; i < 3; i++ {
			ms[0].Draw(r, s.place(i))
		}
	}); n != 1 {
		t.Errorf("one model drawn three times: %d palettes stored, want 1", n)
	}
	if n := stored(func() {
		ms[0].Draw(r, s.place(0))
		s.c.players[0].Advance(0.3)
		ms[0].Draw(r, s.place(1))
		ms[0].Draw(r, s.place(2))
	}); n != 2 {
		t.Errorf("one model drawn, posed anew and drawn twice: %d palettes stored, want 2", n)
	}
	// Three fresh instances in the base's pose, between two that differ.
	var same []*Model
	for i := 0; i < 3; i++ {
		m := s.c.base.Instance(r)
		defer m.Release()
		same = append(same, m)
	}
	var pix []byte
	queue := func() {
		ms[1].Draw(r, s.place(0))
		s.c.base.Draw(r, s.place(1))
		same[0].Draw(r, s.place(2))
		ms[2].Draw(r, s.place(3))
		same[1].Draw(r, s.place(4))
		same[2].Draw(r, s.place(5))
	}
	if n := stored(func() { queue() }); n != 3 {
		t.Errorf("two posed instances, the base and three instances in its pose: %d palettes stored, want 3", n)
	}
	pix = s.shot(t, queue)
	ownPalettes(r, true)
	want := s.shot(t, queue)
	ownPalettes(r, false)
	if n := diffPixels(want, pix); n != 0 {
		t.Errorf("shared palettes: %d pixels differ from a buffer per palette", n)
	}
}

// A palette that comes back to a place another held in between is written
// again: the buffer is only left alone when it holds the frame already.
func TestSkinPaletteNotStale(t *testing.T) {
	needGPUSkin(t)
	s := newSkinPictureScene(t, false, 3)
	r, ms := s.r, s.c.models
	one := func(i int) func() { return func() { ms[i].Draw(r, s.place(7)) } }
	a := s.shot(t, one(0))
	b := s.shot(t, one(1))
	if diffPixels(a, b) == 0 {
		t.Fatal("two poses draw the same picture: the test proves nothing")
	}
	if got := s.shot(t, one(0)); diffPixels(a, got) != 0 {
		t.Error("a palette back in the place another held in between drew the other's pose")
	}
	// Fewer palettes, then the first set again, in another order.
	all := func(order ...int) func() {
		return func() {
			for _, i := range order {
				ms[i].Draw(r, s.place(7+i))
			}
		}
	}
	want := s.shot(t, all(0, 1, 2))
	s.shot(t, all(0))
	if got := s.shot(t, all(0, 1, 2)); diffPixels(want, got) != 0 {
		t.Error("palettes left out of a frame came back wrong")
	}
	if got := s.shot(t, all(2, 0, 1)); diffPixels(want, got) != 0 {
		t.Error("palettes queued in another order drew another picture")
	}
	// A frame begun and never rendered leaves the buffer as it was.
	r.Begin(s.vp, core.V3(-0.4, -1, -0.3), s.eye)
	all(1, 2, 0)()
	if got := s.shot(t, all(1, 2, 0)); diffPixels(want, got) != 0 {
		t.Error("the frame after one that was never rendered drew another picture")
	}
}

// The palette buffer grows by doubling and keeps its size when the crowd
// shrinks.
func TestSkinPaletteBufferGrows(t *testing.T) {
	needGPUSkin(t)
	const n = 300
	s := newSkinPictureScene(t, true, n)
	r, ms := s.r, s.c.models
	need := n * len(ms[0].skins[0].Joints) * 64
	if need <= 2*16*1024 {
		t.Fatalf("%d instances need %d bytes: not enough to grow the buffer twice", n, need)
	}
	crowd := func(k int) func() {
		return func() {
			for i := 0; i < k; i++ {
				ms[i].Draw(r, s.place(i%25))
			}
		}
	}
	s.shot(t, crowd(1))
	small := r.pal.buf.Size()
	sizes := []int{small}
	for _, k := range []int{n / 3, n, 2, n} {
		s.shot(t, crowd(k))
		size := r.pal.buf.Size()
		if size < sizes[len(sizes)-1] {
			t.Errorf("%d instances: the buffer shrank from %d to %d bytes", k, sizes[len(sizes)-1], size)
		}
		if size != sizes[len(sizes)-1] && size < 2*sizes[len(sizes)-1] {
			t.Errorf("%d instances: the buffer grew from %d to %d bytes, less than double", k, sizes[len(sizes)-1], size)
		}
		sizes = append(sizes, size)
	}
	if got := sizes[len(sizes)-1]; got < need || got > 2*need {
		t.Errorf("the buffer is %d bytes for %d of palettes", got, need)
	}
	t.Logf("palette buffer sizes: %v", sizes)
}

// TestInstanceReleasesItsMaterial: an instance made before its base was ever
// drawn makes the mapped path's material itself, and releases it with its bind
// groups, which hold the model's textures. One made afterwards draws with the
// base's, which stays until the base goes.
func TestInstanceReleasesItsMaterial(t *testing.T) {
	needGPUSkin(t)
	s := newSkinPictureScene(t, true, 1)
	bound := func(m *Material) bool {
		for _, b := range m.bind {
			if b != nil {
				return true
			}
		}
		return false
	}
	early, base := s.c.models[0], s.c.base
	s.shot(t, func() { early.Draw(s.r, s.place(0)) })
	own := early.items[0].mat
	if own == nil || !bound(own) || base.items[0].mat != nil {
		t.Fatal("the instance was to draw with a material of its own")
	}
	early.Release()
	if bound(own) {
		t.Error("the instance's bind groups outlive it")
	}

	s.shot(t, func() { base.Draw(s.r, s.place(0)) })
	late := base.Instance(s.r)
	s.shot(t, func() { late.Draw(s.r, s.place(1)) })
	shared := base.items[0].mat
	if late.items[0].mat != shared {
		t.Fatal("the later instance was to draw with its base's material")
	}
	late.Release()
	if !bound(shared) {
		t.Error("an instance released its base's material")
	}
}
