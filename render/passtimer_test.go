//go:build !js

package render

import (
	"slices"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// passTimerScene is a View3D drawing 200 material draws through Post: the
// sun's shadow pass, the main pass and Post's passes on one encoder.
func passTimerScene(t *testing.T) (frame func(timer *PassTimer, index int)) {
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Release)
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	r.SetFrameSettings(fs)
	r.SetShadowArea(core.V3(0, 0, 0), 40)
	post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(post.Release)
	r2, err := New2D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r2.Release)
	v := NewView3D(dev, r2, gpu.FormatRGBA8Unorm)
	t.Cleanup(v.Release)
	v.Post = post
	v.Resize(128, 128)
	s := &allocScene{dev: dev, q: q, r: r}
	s.meshes = [2]*Mesh{r.CubeMesh(), r.SphereMesh()}
	s.mats = [2]*Material{
		{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.8},
		{Color: RGBA{R: 0.2, G: 0.4, B: 0.8, A: 0.5}, Roughness: 0.4},
	}
	t.Cleanup(s.mats[0].Release)
	t.Cleanup(s.mats[1].Release)
	s.eye = core.V3(0, 30, 40)
	s.vp = core.Mat4Perspective(0.9, 1, 0.5, 200).Mul(core.Mat4LookAt(s.eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	return func(timer *PassTimer, index int) {
		s.begin()
		s.draws()
		enc := dev.CreateCommandEncoder()
		timer.Begin(enc, index)
		if err := v.Render(enc, r); err != nil {
			t.Fatal(err)
		}
		timer.End(enc)
		q.Submit(enc.Finish())
	}
}

// A frame's labelled passes come back, a few frames late, under the frame
// number they were begun with: the renderer's and Post's, each label once
// a frame, in the order the passes ran.
func TestPassTimerLabels(t *testing.T) {
	frame := passTimerScene(t)
	dev, _ := headlessDevice(t)
	timer := NewPassTimer(dev)
	if timer == nil {
		if dev.HasTimestamps() {
			t.Fatal("no pass timer on a device with timestamp queries")
		}
		t.Skip("the device has no timestamp queries")
	}
	defer timer.Release()
	const n, first = 6, 40
	got := map[int][]string{}
	var order []int
	var mainNs int64
	fn := func(f int, label string, ns int64) {
		if len(order) == 0 || order[len(order)-1] != f {
			order = append(order, f)
		}
		if slices.Contains(got[f], label) {
			t.Errorf("frame %d: label %q delivered twice", f, label)
		}
		got[f] = append(got[f], label)
		if ns < 0 || ns > int64(5*time.Second) {
			t.Errorf("frame %d: pass %q took %d ns", f, label, ns)
		}
		if label == PassMain {
			mainNs += ns
		}
	}
	t0 := time.Now()
	for i := 0; i < n; i++ {
		frame(timer, first+i)
		timer.Collect(fn)
	}
	if !timer.Flush(10*time.Second, fn) {
		t.Fatal("GPU times still on their way after the flush")
	}
	wall := time.Since(t0)
	if len(order) != n {
		t.Fatalf("frames delivered: %v, want %d", order, n)
	}
	for i, f := range order {
		if f != first+i {
			t.Fatalf("frames delivered as %v, want %d.. in order", order, first)
		}
	}
	for f, labels := range got {
		for _, want := range []string{PassMain, PassPostComposite, PassPostFinal} {
			if !slices.Contains(labels, want) {
				t.Errorf("frame %d: passes %v lack %q", f, labels, want)
			}
		}
		if slices.Contains(labels, PassOther) {
			t.Errorf("frame %d: an unlabelled pass in %v", f, labels)
		}
		if i, j := slices.Index(labels, PassMain), slices.Index(labels, PassPostFinal); i > j {
			t.Errorf("frame %d: passes out of order: %v", f, labels)
		}
	}
	// The first frame draws the sun's shadow map.
	if !slices.Contains(got[first], PassShadowSun) || got[first][0] != PassShadowSun {
		t.Errorf("first frame's passes %v: want the sun's shadow pass first", got[first])
	}
	if mainNs <= 0 || time.Duration(mainNs) >= wall {
		t.Errorf("main pass took %v over %d frames in %v of wall time", time.Duration(mainNs), n, wall)
	}
	if st := timer.Stats(); st != (gpu.TimestampStats{}) {
		t.Errorf("stats %+v", st)
	}
	t.Logf("passes of a frame: %v; main %v a frame", got[first], time.Duration(mainNs/n))
}

// A timed frame allocates nothing a frame without the timer does not
// (but what the platform's ffi allocates to deliver the map's callback),
// and with timing off (no timer: a device without the feature, or the
// switch) every call is a no-op inside the same budget.
func TestPassTimerAllocs(t *testing.T) {
	frame := passTimerScene(t)
	dev, _ := headlessDevice(t)
	off := frameAllocs(func() { frame(nil, 0) })
	if off > budgetView3DPost {
		t.Errorf("frame with a nil timer: %.0f allocs, budget %d", off, budgetView3DPost)
	}
	passTimerOff = true
	none := NewPassTimer(dev)
	passTimerOff = false
	if none != nil {
		t.Fatal("a timer with timing forced off")
	}
	none.Begin(nil, 0)
	none.End(nil)
	if none.Collect(nil) != 0 || !none.Flush(0, nil) || none.Stats() != (gpu.TimestampStats{}) {
		t.Error("a nil timer did something")
	}
	none.Release()

	timer := NewPassTimer(dev)
	if timer == nil {
		t.Logf("untimed frame: %.0f allocs; the device has no timestamp queries", off)
		return
	}
	defer timer.Release()
	i := 0
	sink := func(int, string, int64) {}
	on := frameAllocs(func() {
		frame(timer, i)
		timer.Collect(sink)
		i++
	})
	timer.Flush(10*time.Second, nil)
	t.Logf("frame through Post: %.0f allocs untimed, %.0f timed", off, on)
	// A timed frame takes delivery of one finished buffer map, which is a
	// call from wgpu into Go: what that costs is the platform's ffi, not
	// the timer (callbackAllocs).
	if on > off+callbackAllocs {
		t.Errorf("a timed frame allocates %.0f, an untimed one %.0f, and the map's callback accounts for %d", on, off, callbackAllocs)
	}
}
