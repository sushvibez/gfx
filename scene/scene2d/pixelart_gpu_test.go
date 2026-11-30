//go:build !js

package scene2d

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
)

// pixelFrame renders a pixel-art game (32×24 texels: a 4×4 red/blue
// checker sprite through a snapped camera) into its own target, presents
// it on an outW×outH output cleared grey, draws a HUD square at logical
// (4, 4) size 3 with the given DPI, and returns the game target's and the
// output's pixels.
func pixelFrame(t *testing.T, camPos core.Vec2, outW, outH int, dpi float32) (game, out []byte) {
	t.Helper()
	lib := os.Getenv("GFX_WGPU_LIB")
	if lib == "" {
		p, _ := filepath.Abs(filepath.Join("..", "..", "build", "wgpu", gpu.DefaultLibNames()[0]))
		if _, err := os.Stat(p); err != nil {
			t.Skip("wgpu-native not found")
		}
		lib = p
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
	q := dev.Queue()
	vp := PixelViewport{W: 32, H: 24}
	low := dev.CreateTexture2D(vp.W, vp.H, gpu.FormatRGBA8Unorm, gpu.TextureRenderAttachment|gpu.TextureBinding|gpu.TextureCopySrc)
	lowView := low.CreateView()
	r, err := render.New2D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	// The game pass.
	checker := make([]byte, 4*4*4)
	for i := 0; i < 16; i++ {
		c := [4]byte{255, 0, 0, 255}
		if (i%4+i/4)%2 == 1 {
			c = [4]byte{0, 0, 255, 255}
		}
		copy(checker[i*4:], c[:])
	}
	atlas := render.NewAtlas(r.NewImageNearest(4, 4, checker), 4, 4)
	reg, _ := atlas.Add("checker", 0, 0, 4, 4)
	cam := Camera{Pos: camPos, PixelsPerUnit: 4, Width: float32(vp.W), Height: float32(vp.H)}.Snapped()
	sq := SpriteQueue{PixelSnap: true}
	sq.Add(SpriteItem{ID: 1, Pos: core.V2(1, 1), Sprite: render.Sprite{Region: reg}, Scale: 0.25})
	r.Begin(vp.W, vp.H)
	sq.Draw(r, cam)
	enc := dev.CreateCommandEncoder()
	pass := enc.BeginRenderPass(lowView, gpu.Color{A: 1})
	if err := r.Flush(pass); err != nil {
		t.Fatal(err)
	}
	pass.End()
	q.Submit(enc.Finish())
	if game, err = dev.ReadTexture(q, low, vp.W, vp.H); err != nil {
		t.Fatal(err)
	}
	// The output pass: present, then the HUD at the window's DPI.
	target := dev.CreateRenderTexture(outW, outH, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	r.Begin(outW, outH)
	r.SetScale(dpi)
	vp.Present(r, r.ImageFromViewNearest(lowView, vp.W, vp.H), outW, outH)
	r.FillRect(4, 4, 3, 3, render.RGBA{G: 1, A: 1})
	enc = dev.CreateCommandEncoder()
	pass = enc.BeginRenderPass(view, gpu.Color{R: 0.5, G: 0.5, B: 0.5, A: 1})
	if err := r.Flush(pass); err != nil {
		t.Fatal(err)
	}
	pass.End()
	q.Submit(enc.Finish())
	if out, err = dev.ReadTexture(q, target, outW, outH); err != nil {
		t.Fatal(err)
	}
	return game, out
}

func px(b []byte, w, x, y int) [3]byte {
	i := (y*w + x) * 4
	return [3]byte{b[i], b[i+1], b[i+2]}
}

// TestPixelArtPresentSharp (roadmap G2-23): at two output sizes the game
// shows at the largest whole-number scale, centred, every output pixel
// exactly the game texel under it (hard edges, no blend), the letterbox
// left as cleared; a HUD drawn at the window's DPI lands at its own
// scaled place whatever the game's scale.
func TestPixelArtPresentSharp(t *testing.T) {
	for _, size := range []struct{ w, h, scale, dpi int }{{100, 80, 3, 1}, {200, 150, 6, 2}} {
		game, out := pixelFrame(t, core.V2(0, 0), size.w, size.h, float32(size.dpi))
		vp := PixelViewport{W: 32, H: 24}
		s, x0, y0 := vp.Fit(size.w, size.h)
		if s != size.scale {
			t.Fatalf("%dx%d: scale %d, want %d", size.w, size.h, s, size.scale)
		}
		colours := map[[3]byte]bool{}
		for y := 0; y < size.h; y++ {
			for x := 0; x < size.w; x++ {
				got := px(out, size.w, x, y)
				// The HUD square: logical (4,4)+3 at the DPI.
				d := size.dpi
				if x >= 4*d && x < 7*d && y >= 4*d && y < 7*d {
					if got != [3]byte{0, 255, 0} {
						t.Fatalf("%dx%d: HUD pixel (%d,%d) %v", size.w, size.h, x, y, got)
					}
					continue
				}
				gx, gy := x-x0, y-y0
				if gx < 0 || gy < 0 || gx >= vp.W*s || gy >= vp.H*s {
					if got != [3]byte{128, 128, 128} && got != [3]byte{127, 127, 127} {
						t.Fatalf("%dx%d: letterbox (%d,%d) is %v", size.w, size.h, x, y, got)
					}
					continue
				}
				want := px(game, vp.W, gx/s, gy/s)
				if got != want {
					t.Fatalf("%dx%d: output (%d,%d) %v, game texel (%d,%d) %v", size.w, size.h, x, y, got, gx/s, gy/s, want)
				}
				colours[got] = true
			}
		}
		if len(colours) != 3 { // red, blue and the black game background only
			t.Errorf("%dx%d: %d colours in the game area, want 3: %v", size.w, size.h, len(colours), colours)
		}
	}
}

// TestPixelArtCameraSteps: with snapping, a camera moved by less than half
// a texel shows the same game image, and one moved by a whole texel
// shifts it by exactly one texel.
func TestPixelArtCameraSteps(t *testing.T) {
	base, _ := pixelFrame(t, core.V2(0, 0), 64, 48, 1)
	near, _ := pixelFrame(t, core.V2(0.1, -0.05), 64, 48, 1) // 0.4 and 0.2 texels
	if string(base) != string(near) {
		t.Error("a sub-texel camera move changed the snapped picture")
	}
	moved, _ := pixelFrame(t, core.V2(0.25, 0), 64, 48, 1) // one texel right
	const w, h = 32, 24
	red := 0
	for y := 0; y < h; y++ {
		for x := 1; x < w; x++ {
			if px(moved, w, x-1, y) != px(base, w, x, y) {
				t.Fatalf("texel (%d,%d): one texel of camera motion did not shift the picture by one texel", x, y)
			}
			if px(base, w, x, y) == [3]byte{255, 0, 0} {
				red++
			}
		}
	}
	if red != 8 {
		t.Errorf("%d red texels in the picture, want the checker's 8", red)
	}
}

// TestPixelViewportFit: the scale and offset, and pointer mapping.
func TestPixelViewportFit(t *testing.T) {
	vp := PixelViewport{W: 320, H: 180}
	if s, x, y := vp.Fit(1920, 1080); s != 6 || x != 0 || y != 0 {
		t.Errorf("1080p: %d at (%d,%d)", s, x, y)
	}
	if s, x, y := vp.Fit(1366, 768); s != 4 || x != 43 || y != 24 {
		t.Errorf("1366x768: %d at (%d,%d)", s, x, y)
	}
	if s, _, _ := vp.Fit(200, 100); s != 1 {
		t.Errorf("smaller than the viewport: scale %d, want 1", s)
	}
	if g, ok := vp.OutputToGame(core.V2(43+4*10+2, 24+4*5+3), 1366, 768); !ok || g.X < 10 || g.X >= 11 || g.Y < 5 || g.Y >= 6 {
		t.Errorf("pointer mapping %v %v", g, ok)
	}
	if _, ok := vp.OutputToGame(core.V2(10, 10), 1366, 768); ok {
		t.Error("the letterbox mapped into the game")
	}
}
