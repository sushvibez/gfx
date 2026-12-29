//go:build !js

package render

import (
	"math"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

func TestGridSteps(t *testing.T) {
	last, lastShare := 0.0, 0.0
	for p := 1e-4; p < 1e4; p *= 1.003 {
		for _, unit := range []float64{1, 25.4} {
			now, next, share, _ := gridSteps(p, unit)
			least, lead := now.fine/p, now.fine/unit/math.Pow(10, math.Floor(math.Log10(now.fine/unit)+1e-9))
			if least < gridMinPixels*(1-1e-6) || least > 2.5*gridMinPixels*(1+1e-6) {
				t.Fatalf("lines %v pixels apart at %v", least, p)
			}
			if n := math.Round(lead); math.Abs(lead-n) > 1e-6 || n != 1 && n != 2 && n != 5 {
				t.Fatalf("a step of %v at %v", now.fine/unit, p)
			}
			if k := now.strong / now.fine; math.Abs(k-math.Round(k)) > 1e-6 || next.fine <= now.fine {
				t.Fatalf("%v then %v", now, next)
			}
			if unit != 1 {
				continue
			}
			// The next step has taken over whole when it becomes the present one.
			if last != 0 && now.fine > last*1.001 && lastShare < 0.97 {
				t.Fatalf("a jump from %v to %v at a share of %v", last, now.fine, lastShare)
			}
			last, lastShare = now.fine, share
		}
	}
	if s := (Grid3D{}).Step(); s != 0 {
		t.Errorf("a grid of nothing has a step of %v", s)
	}
}

// gridShot draws a grid on z = 0, seen from eye towards at, and a cube on it
// if cube is not 0. It returns the brightness of a pixel's green.
func gridShot(t *testing.T, r *Renderer3D, device *gpu.Device, queue *gpu.Queue, eye, at core.Vec3, ortho bool, cube float32, change func(*Grid3D)) func(x, y int) int {
	t.Helper()
	const w = 200
	d := eye.Sub(at).Length()
	proj := core.Mat4Perspective(math32.Pi/3, 1, d/500, d*40)
	g := Grid3D{
		U: core.V3(1, 0, 0), V: core.V3(0, 1, 0), Center: eye, Reach: d * 38,
		Pixel: 2 * d * math32.Tan(math32.Pi/6) / w,
		Line:  RGBA{1, 1, 1, 0.5}, Strong: RGBA{1, 1, 1, 1},
	}
	if ortho {
		h := d * math32.Tan(math32.Pi/6)
		proj, g.Center = core.Mat4Ortho(-h, h, -h, h, -d*40, d*40), at
	}
	if change != nil {
		change(&g)
	}
	r.Begin(proj.Mul(core.Mat4LookAt(eye, at, core.V3(0, 1, 0.01))), core.V3(-0.35, -1, -0.4), eye)
	r.DrawGrid(g)
	if cube > 0 {
		r.DrawUnlit(r.CubeMesh(), core.Mat4Translate(core.V3(at.X, at.Y, cube/2)).Mul(core.Mat4Scale(core.V3(cube, cube, cube))), RGBA{1, 0, 0, 1})
	}
	target := device.CreateRenderTexture(w, w, gpu.FormatRGBA8Unorm)
	view, depth := target.CreateView(), device.CreateDepthTexture(w, w)
	depthView := depth.CreateView()
	defer func() { depthView.Release(); depth.Release(); view.Release(); target.Release() }()
	enc := device.CreateCommandEncoder()
	if err := r.Render(enc, view, depthView, gpu.Color{A: 1}); err != nil {
		t.Fatal(err)
	}
	queue.Submit(enc.Finish())
	pix, err := device.ReadTexture(queue, target, w, w)
	if err != nil {
		t.Fatal(err)
	}
	return func(x, y int) int { return int(pix[(y*w+x)*4+1]) } // the cube has no green
}

func TestDrawGrid(t *testing.T) {
	matLibPath = wgpuLib(t)
	device, queue := matDevice()
	if device == nil {
		t.Skip("no headless device")
	}
	r, err := New3D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	count := func(px func(x, y int) int, x0, y0, x1, y1 int) (n int) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if px(x, y) > 40 {
					n++
				}
			}
		}
		return n
	}
	at := core.V3(0, 0, 0)
	for _, size := range []float32{0.5, 20, 1000, 200000} {
		for _, ortho := range []bool{false, true} {
			for name, eye := range map[string]core.Vec3{
				"above": core.V3(0.1, -0.5, 1), "below": core.V3(0.1, -0.5, -1), "flat": core.V3(0.1, -1, 0.3),
			} {
				px := gridShot(t, r, device, queue, eye.Scale(size), at, ortho, 0, nil)
				all, corner := count(px, 0, 0, 200, 200), count(px, 0, 160, 60, 200)
				if all < 1000 || all > 30000 || corner < 30 {
					t.Errorf("%v %s, ortho %v: %d pixels of lines, %d in the corner", size, name, ortho, all, corner)
				}
			}
		}
	}

	// A cube on the plane hides it, and its lower face, which lies in the
	// plane, does so from below.
	for _, z := range []float32{100, -100} {
		for _, ortho := range []bool{false, true} {
			px := gridShot(t, r, device, queue, core.V3(3, -4, z), at, ortho, 40, nil)
			if n := count(px, 75, 75, 125, 125); n != 0 {
				t.Errorf("from %v, ortho %v: %d pixels of the grid show through a cube", z, ortho, n)
			}
		}
	}

	// Far from the origin the lines are where they are near it.
	far := core.V3(40000, -70000, 0)
	a := gridShot(t, r, device, queue, core.V3(0, 0, 100), at, true, 0, nil)
	b := gridShot(t, r, device, queue, core.V3(0, 0, 100).Add(far), far, true, 0, nil)
	off := 0
	for y := range 200 {
		for x := range 200 {
			if d := a(x, y) - b(x, y); d > 30 || d < -30 {
				off++
			}
		}
	}
	if off > 200 {
		t.Errorf("%d pixels differ far from the origin", off)
	}

	// Nothing where there is nothing to draw, and nothing that piles up.
	if n := count(gridShot(t, r, device, queue, core.V3(0, -50, 100), at, false, 0, func(g *Grid3D) { g.Pixel = 0 }), 0, 0, 200, 200); n != 0 {
		t.Errorf("a grid without a scale drew %d pixels", n)
	}
	was := gpu.BindGroups()
	for range 20 {
		gridShot(t, r, device, queue, core.V3(0, -50, 100), at, false, 10, nil)
	}
	if n := gpu.BindGroups() - was; n != 0 {
		t.Errorf("20 pictures leave %d bind groups", n)
	}
	for range maxGrids + 5 {
		r.DrawGrid(Grid3D{Pixel: 1, Reach: 10, U: core.V3(1, 0, 0), V: core.V3(0, 1, 0)})
	}
	if len(r.grid.list) != maxGrids {
		t.Errorf("%d grids are queued", len(r.grid.list))
	}
}
