//go:build !js

package render

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// roundedBlock is a block with one vertical corner rounded in facets, and its
// lines as a drawing has them: around both ends, along the corners, and where
// the rounding begins and ends. off are the places, by pairs, and the normals
// of the faces beside each line. behind is a cross on its lower side.
type roundedBlock struct {
	verts  []Vertex3D
	idx    []uint32
	pts    []core.Vec3
	sides  [][2]core.Vec3
	behind []core.Vec3
}

func newRoundedBlock(w, d, h, round float32, facets int) *roundedBlock {
	b := &roundedBlock{}
	ring := []core.Vec3{{X: 0, Y: 0}, {X: w, Y: 0}, {X: w, Y: d}}
	for i := range facets + 1 { // the corner at 0, d
		s, c := math32.Sincos(float32(i) / float32(facets) * math32.Pi / 2)
		ring = append(ring, core.V3(round-round*s, d-round+round*c, 0))
	}
	up, down := core.V3(0, 0, 1), core.V3(0, 0, -1)
	face := func(n core.Vec3, pts ...core.Vec3) {
		at := uint32(len(b.verts))
		for _, p := range pts {
			b.verts = append(b.verts, Vertex3D{Pos: p, Normal: n})
		}
		for i := 1; i+1 < len(pts); i++ {
			b.idx = append(b.idx, at, at+uint32(i), at+uint32(i)+1)
		}
	}
	line := func(p, q, n, m core.Vec3) {
		b.pts = append(b.pts, p, q)
		b.sides = append(b.sides, [2]core.Vec3{n, m})
	}
	n := len(ring)
	normal := func(i int) core.Vec3 {
		p, q := ring[(i+n)%n], ring[(i+1)%n]
		return core.V3(q.Y-p.Y, p.X-q.X, 0).Normalize()
	}
	top, low := make([]core.Vec3, n), make([]core.Vec3, n)
	lift := core.V3(0, 0, h)
	for i, p := range ring {
		q := ring[(i+1)%n]
		top[i], low[n-1-i] = p.Add(lift), p
		face(normal(i), p, q, q.Add(lift), p.Add(lift))
		line(p, q, normal(i), down)
		line(p.Add(lift), q.Add(lift), normal(i), up)
		if i < 4 || i == n-1 {
			line(p, p.Add(lift), normal(i-1), normal(i))
		}
	}
	face(up, top...)
	face(down, low...)
	b.behind = []core.Vec3{{X: w * 0.2, Y: d * 0.5}, {X: w * 0.8, Y: d * 0.5}, {X: w * 0.5, Y: d * 0.2}, {X: w * 0.5, Y: d * 0.8}}
	return b
}

// lineShot draws a block with its lines and says how many places along the
// lines that are in sight have none (of how many), and how many pixels of a
// line are where none is in sight.
func lineShot(t *testing.T, r *Renderer3D, device *gpu.Device, queue *gpu.Queue, b *roundedBlock, eye, at core.Vec3, ortho bool, name string) (gaps, of, stray int) {
	t.Helper()
	const w = 400
	d := eye.Sub(at).Length()
	proj := core.Mat4Perspective(0.7, 1, d/500, d*40)
	if ortho {
		h := d * math32.Tan(0.35)
		proj = core.Mat4Ortho(-h, h, -h, h, -d*40, d*40)
	}
	vp := proj.Mul(core.Mat4LookAt(eye, at, core.V3(0, 0.01, 1)))
	mesh, lines := r.NewMesh(b.verts, b.idx), r.NewSegments(append(b.pts[:len(b.pts):len(b.pts)], b.behind...))
	defer mesh.Release()
	defer lines.Release()
	r.SetRenderSize(w, w)
	r.Begin(vp, core.V3(-0.35, -1, -0.4), eye)
	r.SetLineRoom(true)
	r.DrawShaded(mesh, core.Mat4Identity(), RGBA{0.8, 0, 0, 1}, 0.45, nil)
	r.DrawLines(lines, core.Mat4Identity(), RGBA{0, 1, 0, 1})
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
	if out := os.Getenv("LINE_SHOTS"); out != "" && name != "" {
		m := image.NewRGBA(image.Rect(0, 0, w, w))
		for i := range w * w {
			m.Set(i%w, i/w, color.RGBA{pix[i*4], pix[i*4+1], pix[i*4+2], 255})
		}
		f, err := os.Create(filepath.Join(out, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, m); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	line := func(x, y int) bool { return x >= 0 && y >= 0 && x < w && y < w && pix[(y*w+x)*4+1] > 200 }
	project := func(p core.Vec3) (x, y int, ok bool) {
		q := vp.MulVec4(core.V4(p.X, p.Y, p.Z, 1))
		return int(math.Floor(float64(q.X/q.W+1) * w / 2)), int(math.Floor(float64(1-q.Y/q.W) * w / 2)), q.Z > 0 && q.Z < q.W
	}
	// Near a line in sight: what may be drawn.
	near := make([]bool, w*w)
	for i, s := range b.sides {
		p, q := b.pts[2*i], b.pts[2*i+1]
		ray := p.Sub(eye)
		if ortho {
			ray = at.Sub(eye)
		}
		if s[0].Dot(ray) >= 0 && s[1].Dot(ray) >= 0 {
			continue // both faces look away
		}
		wasX, wasY := -1, -1
		for k := range 4001 {
			x, y, ok := project(p.Add(q.Sub(p).Scale(float32(k) / 4000)))
			if !ok || x < 2 || y < 2 || x >= w-2 || y >= w-2 || x == wasX && y == wasY {
				continue
			}
			wasX, wasY = x, y
			found := false
			for v := y - 2; v <= y+2; v++ {
				for u := x - 2; u <= x+2; u++ {
					near[v*w+u] = true
					found = found || line(u, v) && max(u-x, x-u, v-y, y-v) < 2
				}
			}
			of++
			if !found {
				gaps++
			}
		}
	}
	for i, ok := range near {
		// (Not at the picture's border, where lines in sight were left out.)
		if x, y := i%w, i/w; !ok && min(x, y) > 4 && max(x, y) < w-5 && line(x, y) {
			stray++
		}
	}
	return gaps, of, stray
}

// TestLinesOnMesh: a line on a mesh is drawn whole, from near and from far,
// and one behind it not at all, however thin the mesh is.
func TestLinesOnMesh(t *testing.T) {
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
	for _, x := range []struct {
		name string
		size core.Vec3 // of the block
		far  float32   // the eye, in lengths of it
		at   core.Vec3 // where it looks, as a share of the size
	}{
		{"block", core.V3(40, 30, 20), 1.8, core.V3(0.5, 0.5, 0.5)},
		{"far", core.V3(40, 30, 20), 12, core.V3(0.5, 0.5, 0.5)},
		{"near", core.V3(40, 30, 20), 0.4, core.V3(0, 1, 1)},
		{"large", core.V3(4000, 3000, 2000), 1.8, core.V3(0.5, 0.5, 0.5)},
		{"small", core.V3(0.4, 0.3, 0.2), 1.8, core.V3(0.5, 0.5, 0.5)},
		// About two pixels thick.
		{"plate", core.V3(40, 30, 0.3), 1.8, core.V3(0.5, 0.5, 0.5)},
	} {
		b := newRoundedBlock(x.size.X, x.size.Y, x.size.Z, x.size.Y/5, 8)
		at := core.V3(x.size.X*x.at.X, x.size.Y*x.at.Y, x.size.Z*x.at.Z)
		for _, ortho := range []bool{false, true} {
			var gaps, of, stray, worst int
			for i := range 24 {
				yaw, pitch := float32(i)*0.277+2, 0.12+float32(i%6)*0.25
				s, c := math32.Sincos(yaw)
				sp, cp := math32.Sincos(pitch)
				eye := at.Add(core.V3(c*cp, s*cp, sp).Scale(x.far * x.size.X))
				name := ""
				if i == 1 {
					name = x.name
					if ortho {
						name += "-ortho"
					}
				}
				g, n, more := lineShot(t, r, device, queue, b, eye, at, ortho, name)
				gaps, of, stray, worst = gaps+g, of+n, stray+more, max(worst, g)
			}
			t.Logf("%s, ortho %v: %d gaps in %d places, %d in one picture; %d stray", x.name, ortho, gaps, of, worst, stray)
			if gaps*500 > of || of < 5000 {
				t.Errorf("%s, ortho %v: %d of %d places along the lines have none", x.name, ortho, gaps, of)
			}
			// Where a hidden line runs into a corner in sight, its last pixels
			// are less than one behind it.
			if stray > 8 {
				t.Errorf("%s, ortho %v: %d pixels of hidden lines", x.name, ortho, stray)
			}
		}
	}
}
