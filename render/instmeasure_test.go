//go:build !js

package render

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// What instancing costs a frame today (issue 148: split the per-instance
// draw record from the material constants). Nothing here changes the
// renderer; the tests print the figures a redesign has to beat.
//
//	GFX_INSTANCE_MEASURE=1 go test ./render -run TestInstanceMeasure -v
//
// TestInstanceRecordShare runs always: it holds the record's shape, which
// the design in the issue is sized from.

// instPath is one way of putting n placements of one mesh on screen.
type instPath int

const (
	pathMatInstanced instPath = iota // DrawInstanced: one item per material
	pathMatSingle                    // DrawMaterial per placement
	pathLegacy                       // Draw per placement (the base renderer has no instanced call)
)

func (p instPath) String() string {
	return [...]string{"material DrawInstanced", "material DrawMaterial x n", "legacy Draw x n"}[p]
}

// instCase is one measured configuration.
type instCase struct {
	path   instPath
	n      int
	mats   int  // the placements are dealt round this many materials
	away   bool // the camera stands at the field's edge and looks out of it, at one placement
	cull   bool // Renderer3D.Cull
	lights bool // two shadow-casting spots and the sky map as well as the sun
	none   bool // with away: not even that one
	sphere bool // the 24x16 sphere (736 triangles) instead of the cube (12)
}

// instScene is a renderer with a square field of placements.
type instScene struct {
	t           *testing.T
	c           instCase
	dev         *gpu.Device
	q           *gpu.Queue
	r           *Renderer3D
	target      *gpu.Texture
	view, dview *gpu.TextureView
	mesh        *Mesh
	mats        []*Material
	groups      [][]core.Mat4 // per material
	half        float32       // of the field's side
	vp          core.Mat4
	eye         core.Vec3
	spots       []SpotLight
}

const instSpacing = 2

func newInstScene(t *testing.T, c instCase) *instScene {
	t.Helper()
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	s := &instScene{t: t, c: c, dev: dev, q: q, r: r}
	var release func()
	s.target, s.view, s.dview, release = drawTargets(dev, 256, 256)
	t.Cleanup(func() {
		for _, m := range s.mats {
			m.Release()
		}
		release()
		r.Release()
	})
	r.Cull = c.cull
	fs := DefaultFrameSettings()
	if c.lights {
		fs.Wetness = 0.6 // the sky map is drawn
	}
	r.SetFrameSettings(fs)
	s.mesh = r.CubeMesh()
	if c.sphere {
		s.mesh = r.SphereMesh()
	}
	for i := 0; i < c.mats; i++ {
		f := float32(i+1) / float32(c.mats)
		s.mats = append(s.mats, &Material{Color: RGBA{R: 0.9 * f, G: 0.5, B: 1 - 0.8*f, A: 1}, Roughness: 0.7})
	}
	side := 1
	for side*side < c.n {
		side++
	}
	s.half = float32(side) * instSpacing / 2
	s.groups = make([][]core.Mat4, c.mats)
	for i := 0; i < c.n; i++ {
		x := float32(i%side)*instSpacing - s.half + instSpacing/2
		z := float32(i/side)*instSpacing - s.half + instSpacing/2
		m := core.Mat4Translate(core.V3(x, 0.4, z)).Mul(core.Mat4Scale(core.V3(0.5, 0.8, 0.5)))
		if c.away && !c.none && i == 0 {
			// The one placement the camera looks at, out beyond the edge.
			m = core.Mat4Translate(core.V3(s.half+12, 0.4, 0)).Mul(core.Mat4Scale(core.V3(0.5, 0.8, 0.5)))
		}
		s.groups[i%c.mats] = append(s.groups[i%c.mats], m)
	}
	if c.away {
		s.eye = core.V3(s.half+2, 2, 0)
		s.vp = core.Mat4Perspective(0.9, 1, 0.5, 4*s.half+100).Mul(core.Mat4LookAt(s.eye, core.V3(s.half+12, 0.4, 0), core.V3(0, 1, 0)))
	} else {
		s.eye = core.V3(0, 1.6*s.half, 1.9*s.half)
		s.vp = core.Mat4Perspective(0.9, 1, 0.5, 8*s.half+100).Mul(core.Mat4LookAt(s.eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	}
	if c.lights {
		white := RGBA{R: 1, G: 1, B: 1, A: 1}
		s.spots = []SpotLight{
			{Pos: core.V3(-5, 8, 0), Dir: core.V3(0, -1, 0), Color: white, Energy: 60, Range: 20, Angle: 0.5, Shadow: true},
			{Pos: core.V3(5, 8, 0), Dir: core.V3(0, -1, 0), Color: white, Energy: 60, Range: 20, Angle: 0.5, Shadow: true},
		}
	}
	return s
}

// queue is the frame up to Render: Begin and the draws.
func (s *instScene) queue() {
	r := s.r
	r.SetShadowArea(core.V3(0, 0, 0), s.half*1.5+16)
	r.SetSpotLights(s.spots)
	r.Begin(s.vp, core.V3(-0.4, -1, -0.3), s.eye)
	switch s.c.path {
	case pathMatInstanced:
		for g, models := range s.groups {
			r.DrawInstanced(s.mesh, models, s.mats[g])
		}
	case pathMatSingle:
		for g, models := range s.groups {
			for i := range models {
				r.DrawMaterial(s.mesh, models[i], s.mats[g])
			}
		}
	case pathLegacy:
		for g, models := range s.groups {
			for i := range models {
				r.Draw(s.mesh, models[i], s.mats[g].Color)
			}
		}
	}
}

// frame is one whole frame; it returns what each part took.
func (s *instScene) frame() (queue, render, submit time.Duration) {
	t0 := instNow()
	s.queue()
	t1 := instNow()
	enc := s.dev.CreateCommandEncoder()
	if err := s.r.Render(enc, s.view, s.dview, gpu.Color{A: 1}); err != nil {
		s.t.Fatal(err)
	}
	t2 := instNow()
	s.q.Submit(enc.Finish())
	t3 := instNow()
	return t1 - t0, t2 - t1, t3 - t2
}

// sync waits for the GPU to finish what was submitted (a readback).
func (s *instScene) sync() {
	if _, err := s.dev.ReadTexture(s.q, s.target, 256, 256); err != nil {
		s.t.Fatal(err)
	}
}

// passCounts reads, from the frame Render last recorded, the draw calls and
// the instances each pass was given: the main pass, then the depth passes
// in the shadow cache's numbering. It follows the pass loops (drawItems,
// drawMatItems, drawMatShadows); instMeasure checks its total against the
// encoder's own count.
func (s *instScene) passCounts() (calls, insts [1 + shadowPasses]int) {
	r := s.r
	for _, it := range r.items {
		if !it.hidden {
			calls[0]++
			insts[0]++
		}
		if r.sc.draw[maskSun] && !it.lines {
			calls[1+maskSun]++
			insts[1+maskSun]++
		}
	}
	if len(r.mitems) == 0 {
		return
	}
	for _, i := range r.order {
		if it := &r.mitems[i]; !it.hidden {
			calls[0]++
			insts[0] += it.count
		}
	}
	for p := 0; p < shadowPasses; p++ {
		on := r.sc.draw[p]
		switch {
		case p == maskSky:
			on = on && r.skyOn
		case p >= maskSpot:
			on = on && p-maskSpot < r.spotShadows
		}
		if !on {
			continue
		}
		for _, i := range r.order[:r.opaque] {
			it := &r.mitems[i]
			if r.sc.out[i]&(1<<p) != 0 || (p != maskSun && it.spal != nil) {
				continue
			}
			calls[1+p]++
			insts[1+p] += it.count
		}
	}
	return
}

// inView counts the placements whose bounds the camera's frustum may hold.
func (s *instScene) inView() int {
	planes := frustumPlanes(s.vp)
	n := 0
	for _, g := range s.groups {
		for i := range g {
			if c, e := worldBox(s.mesh.bmin, s.mesh.bmax, g[i]); !boxOutside(&planes, c, e) {
				n++
			}
		}
	}
	return n
}

// instResult is what one configuration costs per frame.
type instResult struct {
	c           instCase
	visible     int
	items       int   // draw items queued
	recordBytes int   // the draw buffers' share of the upload
	upBytes     int64 // all buffer bytes written between Begin and Submit
	upCalls     int64
	// Steady state: the same frame again, so the shadow cache holds.
	calls, insts [1 + shadowPasses]int
	cpu          [3]time.Duration // queue, Render, Submit: medians
	total        time.Duration    // median of the sum
	allocs       float64
	// Every depth pass drawn (noShadowCache): a frame in which something
	// that casts moved.
	callsAll, instsAll [1 + shadowPasses]int
	totalAll           time.Duration
	renderAll          time.Duration
}

func median(d []time.Duration) time.Duration {
	slices.Sort(d)
	return d[len(d)/2]
}

// timeFrames runs frames and returns the medians of their parts and of
// their sum, waiting for the GPU every 16 frames so that the queue of
// submitted work stays short.
func (s *instScene) timeFrames(frames int) (parts [3]time.Duration, total time.Duration) {
	var d [3][]time.Duration
	var sum []time.Duration
	for i := 0; i < frames; i++ {
		a, b, c := s.frame()
		d[0], d[1], d[2] = append(d[0], a), append(d[1], b), append(d[2], c)
		sum = append(sum, a+b+c)
		if i%16 == 15 {
			s.sync()
		}
	}
	for i := range d {
		parts[i] = median(d[i])
	}
	return parts, median(sum)
}

func instMeasure(t *testing.T, c instCase, frames int) instResult {
	t.Helper()
	s := newInstScene(t, c)
	res := instResult{c: c, visible: s.inView()}
	for i := 0; i < 4; i++ { // warm: the buffers have their size, the pipelines exist
		s.frame()
	}
	s.sync()

	// One steady frame, counted.
	bc0, bb0, _, _ := gpu.UploadStats()
	d0, _, _, _, _, _, _ := gpu.CallStats()
	s.frame()
	bc1, bb1, _, _ := gpu.UploadStats()
	d1, _, _, _, _, _, _ := gpu.CallStats()
	res.upCalls, res.upBytes = bc1-bc0, bb1-bb0
	res.items = len(s.r.items) + len(s.r.mitems)
	res.recordBytes = 4 * (len(s.r.data) + len(s.r.mdata))
	res.calls, res.insts = s.passCounts()
	sum := 0
	for _, n := range res.calls {
		sum += n
	}
	if int64(sum) != d1-d0 {
		t.Errorf("%v: the passes add up to %d draw calls, the encoder counted %d", c, sum, d1-d0)
	}

	res.cpu, res.total = s.timeFrames(frames)
	res.allocs = testing.AllocsPerRun(10, func() { s.frame() })
	s.sync()

	s.r.noShadowCache = true
	s.frame()
	d2, _, _, _, _, _, _ := gpu.CallStats()
	s.frame()
	d3, _, _, _, _, _, _ := gpu.CallStats()
	res.callsAll, res.instsAll = s.passCounts()
	sum = 0
	for _, n := range res.callsAll {
		sum += n
	}
	if int64(sum) != d3-d2 {
		t.Errorf("%v, every pass: the passes add up to %d draw calls, the encoder counted %d", c, sum, d3-d2)
	}
	parts, total := s.timeFrames(frames)
	res.totalAll, res.renderAll = total, parts[1]
	s.sync()
	return res
}

func usec(d time.Duration) string { return fmt.Sprintf("%.1f", float64(d)/float64(time.Microsecond)) }

// passList prints the passes as main/sun/spots/sky, the spots that exist
// only.
func passList(v [1 + shadowPasses]int, lights bool) string {
	parts := []string{fmt.Sprint(v[0]), fmt.Sprint(v[1+maskSun])}
	if lights {
		parts = append(parts, fmt.Sprint(v[1+maskSpot]), fmt.Sprint(v[1+maskSpot+1]), fmt.Sprint(v[1+maskSky]))
	}
	return strings.Join(parts, "/")
}

func instMeasureOn(t *testing.T) {
	if os.Getenv("GFX_INSTANCE_MEASURE") == "" {
		t.Skip("set GFX_INSTANCE_MEASURE=1 to measure (about two minutes)")
	}
}

// TestInstanceMeasure prints the per-frame cost of n static placements of
// one mesh through each path, facing them and looking away, with one
// material and with ten.
func TestInstanceMeasure(t *testing.T) {
	instMeasureOn(t)
	var out strings.Builder
	fmt.Fprintf(&out, "\n%-26s %6s %4s %-6s %-5s | %6s %7s | %9s %6s | %-22s %-28s | %-22s %-28s | %7s %7s %7s %7s | %7s %7s | %6s\n",
		"path", "n", "mats", "view", "cull", "items", "visible",
		"upload B", "writes",
		"calls steady", "instances steady",
		"calls all passes", "instances all passes",
		"queue", "Render", "Submit", "total", "Rnd all", "tot all", "allocs")
	for _, n := range []int{1000, 10000} {
		for _, p := range []instPath{pathMatInstanced, pathMatSingle, pathLegacy} {
			for _, v := range []struct {
				mats               int
				away, cull, lights bool
			}{
				{1, false, false, false},
				{1, false, true, false},
				{1, true, true, false},
				{10, false, false, false},
				{10, true, true, false},
				{1, false, false, true},
			} {
				c := instCase{path: p, n: n, mats: v.mats, away: v.away, cull: v.cull, lights: v.lights}
				frames := 200
				if n >= 10000 && p != pathMatInstanced {
					frames = 60
				}
				res := instMeasure(t, c, frames)
				view := "facing"
				if c.away {
					view = "away"
				}
				if c.lights {
					view += "+L"
				}
				fmt.Fprintf(&out, "%-26s %6d %4d %-6s %-5v | %6d %7d | %9d %6d | %-22s %-28s | %-22s %-28s | %7s %7s %7s %7s | %7s %7s | %6.0f\n",
					p, n, c.mats, view, c.cull, res.items, res.visible,
					res.upBytes, res.upCalls,
					passList(res.calls, c.lights), passList(res.insts, c.lights),
					passList(res.callsAll, c.lights), passList(res.instsAll, c.lights),
					usec(res.cpu[0]), usec(res.cpu[1]), usec(res.cpu[2]), usec(res.total),
					usec(res.renderAll), usec(res.totalAll), res.allocs)
				if want := res.recordBytes; c.path != pathLegacy && want != n*matDrawFloats*4 {
					t.Errorf("%v: %d record bytes for %d placements", c, want, n)
				}
			}
		}
	}
	out.WriteString("calls and instances are main/sun, and main/sun/spot0/spot1/sky for view +L; times are medians in µs;\n" +
		"steady: the frame as it repeats (the shadow cache holds); all passes: every depth map drawn, as when a caster moves.\n")
	t.Log(out.String())
}

// TestInstanceMeasureParts times the parts of a 10,000-instance frame one
// at a time, and beside them what the same parts would cost with the
// record the issue proposes (three rows of the model matrix and a word of
// indices, 64 bytes) and with a retained set (a version number).
func TestInstanceMeasureParts(t *testing.T) {
	instMeasureOn(t)
	for _, n := range []int{1000, 10000} {
		s := newInstScene(t, instCase{path: pathMatInstanced, n: n, mats: 1})
		for i := 0; i < 4; i++ {
			s.frame()
		}
		s.sync()
		r := s.r
		models := s.groups[0]
		med := func(reps int, f func()) time.Duration {
			var d []time.Duration
			for i := 0; i < reps; i++ {
				t0 := instNow()
				f()
				d = append(d, instNow()-t0)
			}
			return median(d)
		}
		const reps = 200
		// Today: 48 floats a placement, appended, written, hashed.
		pack := med(reps, func() {
			r.mitems, r.mdata = r.mitems[:0], r.mdata[:0]
			r.DrawInstanced(s.mesh, models, s.mats[0])
		})
		data := floatBytes(r.mdata)
		write := med(reps, func() { r.queue.WriteBuffer(r.mdraws, 0, data) })
		r.orderDraws()
		sig := med(reps, func() { r.shadowSignatures() })
		// The cull test when nothing is in view walks every placement.
		r.Cull = true
		far := core.Mat4Perspective(0.9, 1, 0.5, 100).Mul(core.Mat4LookAt(core.V3(0, 5000, 0), core.V3(0, 9000, 1), core.V3(0, 1, 0)))
		r.frustum = frustumPlanes(far)
		cull := med(reps, func() { r.culled(s.mesh, models) })
		r.Cull = false
		s.sync()

		// Proposed: 16 floats a placement (rows of the model matrix, then
		// material index, palette base and two spare words).
		small := make([]float32, 0, 16*n)
		packSmall := med(reps, func() {
			small = small[:0]
			for i := range models {
				m := &models[i]
				small = append(small,
					m[0], m[4], m[8], m[12],
					m[1], m[5], m[9], m[13],
					m[2], m[6], m[10], m[14],
					0, 0, 0, 0)
			}
		})
		buf := s.dev.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, len(small)*4)
		writeSmall := med(reps, func() { r.queue.WriteBuffer(buf, 0, floatBytes(small)) })
		s.sync()
		buf.Release()
		// A retained set's part of a signature: its identity and version.
		h := uint64(0)
		sigSet := med(reps, func() {
			for i := 0; i < 1000; i++ {
				h = sigMix(sigMix(h, 17), 3)
			}
		}) / 1000
		_ = h

		t.Logf("\nn=%d, one material, material DrawInstanced: parts of a frame (median µs)\n"+
			"  today    : queue (pack %d B/inst) %s, WriteBuffer %d B %s, shadowSignatures %s, cull walk (none in view) %s\n"+
			"  64 B/inst: pack %s, WriteBuffer %d B %s (signature and cull as today)\n"+
			"  retained : pack 0, write 0, signature %d ns (a version number), cull by cell",
			n, matDrawFloats*4, usec(pack), len(data), usec(write), usec(sig), usec(cull),
			usec(packSmall), len(small)*4, usec(writeSmall),
			sigSet.Nanoseconds())
	}
}

// TestInstanceMeasureGPU times whole frames to the end of the GPU's work
// (frames submitted, then a readback), for 10,000 spheres the camera
// faces, looks away from with one of them in view (so the instanced draw
// is kept whole), and looks away from with culling of single draws: what
// culling by cell could take off the main pass, and what the depth passes
// cost when nothing in them is culled.
func TestInstanceMeasureGPU(t *testing.T) {
	instMeasureOn(t)
	const batch = 20
	run := func(c instCase, every bool) time.Duration {
		s := newInstScene(t, c)
		s.r.noShadowCache = every
		for i := 0; i < 4; i++ {
			s.frame()
		}
		s.sync()
		var d []time.Duration
		for rep := 0; rep < 9; rep++ {
			t0 := instNow()
			for i := 0; i < batch; i++ {
				s.frame()
			}
			s.sync()
			d = append(d, (instNow()-t0)/batch)
		}
		return median(d)
	}
	var out strings.Builder
	out.WriteString("\n10,000 spheres (736 triangles each, 7.4 M a pass), ms a frame to the end of the GPU's work (20 frames and a readback, median of 9)\n")
	for _, v := range []struct {
		name string
		c    instCase
	}{
		{"DrawInstanced, facing", instCase{path: pathMatInstanced, n: 10000, mats: 1, cull: true, sphere: true}},
		{"DrawInstanced, away (1 in view: all drawn)", instCase{path: pathMatInstanced, n: 10000, mats: 1, away: true, cull: true, sphere: true}},
		{"DrawInstanced, away (none in view: culled)", instCase{path: pathMatInstanced, n: 10000, mats: 1, away: true, none: true, cull: true, sphere: true}},
		{"DrawMaterial x n, away (1 in view: 1 drawn)", instCase{path: pathMatSingle, n: 10000, mats: 1, away: true, cull: true, sphere: true}},
		{"empty scene (1 sphere)", instCase{path: pathMatInstanced, n: 1, mats: 1, sphere: true}},
	} {
		fmt.Fprintf(&out, "  %-46s shadow cache holding %6.2f   every depth pass drawn %6.2f\n", v.name,
			float64(run(v.c, false))/float64(time.Millisecond), float64(run(v.c, true))/float64(time.Millisecond))
	}
	t.Log(out.String())
}

// TestInstanceRecordShare holds what a material draw record is made of:
// the model matrix, and constants that are the material's alone but for
// one word, the skin palette base (MDraw.p6.w). An instanced draw writes
// the constants once per instance.
func TestInstanceRecordShare(t *testing.T) {
	const record = matDrawFloats * 4
	const model = int(unsafe.Sizeof(core.Mat4{}))
	if record != 192 || model != 64 {
		t.Fatalf("a record is %d bytes with a %d-byte model matrix; the design in instmeasure_test.go is sized for 192 and 64", record, model)
	}
	// Two instances of one draw differ in the model matrix and nowhere
	// else: queue them without a device and compare the records.
	r := &Renderer3D{pickTag: -1}
	mat := &Material{Color: RGBA{R: 0.2, G: 0.4, B: 0.6, A: 1}, Roughness: 0.5, Metallic: 0.3, AlphaCutoff: 0.5, Emission: 2}
	r.drawInstanced(&Mesh{}, []core.Mat4{core.Mat4Translate(core.V3(1, 2, 3)), core.Mat4Translate(core.V3(4, 5, 6))}, mat, nil, nil)
	if len(r.mdata) != 2*matDrawFloats {
		t.Fatalf("%d floats for two instances", len(r.mdata))
	}
	a, b := r.mdata[:matDrawFloats], r.mdata[matDrawFloats:]
	same := 0
	for i := 16; i < matDrawFloats; i++ {
		if a[i] != b[i] {
			t.Errorf("float %d of the record differs between two instances of one draw", i)
		}
		same++
	}
	if slices.Equal(a[:16], b[:16]) {
		t.Error("the two instances have one model matrix")
	}
	// The bottom row of an affine model matrix is (0, 0, 0, 1): 16 more
	// bytes that say nothing.
	for _, m := range [][]float32{a, b} {
		if m[3] != 0 || m[7] != 0 || m[11] != 0 || m[15] != 1 {
			t.Errorf("bottom row %v", []float32{m[3], m[7], m[11], m[15]})
		}
	}
	t.Logf("record %d B: model %d B (48 B without its bottom row), material constants %d B repeated per instance (%.1f %%)",
		record, model, same*4, 100*float32(same*4)/float32(record))
	if same*4 != 128 {
		t.Errorf("%d bytes of material constants, want 128", same*4)
	}
}
