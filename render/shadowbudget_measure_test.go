//go:build !js

package render

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// What a limit on the depth passes saves (roadmap G3-13): the sun, four
// shadow-casting lamps and the sky map over a field of 2,400 cubes at
// 1024×640, with a slab moving under every lamp, so that all six passes
// are dirty every frame. One renderer per limit (none, 3, 2, 1) draws the
// same frames turn by turn, so that what else the machine does falls on
// all alike; a fifth draws the field with nothing moving. Two runs: one
// on the wall clock (queueing the draws, Render, Submit, the wait for the
// GPU to be idle, and the whole frame), and one with the pass timer for
// the depth passes' and the main pass's time on the GPU's own clock (where
// the device has timestamp queries; reading them back makes the wait
// longer, so the two are not taken together). Medians.
//
//	GFX_SHADOW_MEASURE=1 go test ./render -run TestShadowBudgetMeasure -v
func TestShadowBudgetMeasure(t *testing.T) {
	if os.Getenv("GFX_SHADOW_MEASURE") == "" {
		t.Skip("set GFX_SHADOW_MEASURE=1")
	}
	const w, h = 1024, 640
	const cubes, warm, frames = 2400, 12, 120
	dev, q := headlessDevice(t)
	_, view, dview, release := drawTargets(dev, w, h)
	defer release()
	type mode struct {
		name  string
		limit int
		still bool
		s     *cacheScene
		// Per timed frame, ns: the depth passes and the main pass on the
		// GPU; queueing, Render, Submit, WaitIdle and all of it on the CPU.
		shadow, main                      []int64
		queue, render, submit, idle, wall []int64
		passes                            int // depth passes drawn
	}
	modes := []*mode{
		{name: "no limit", limit: 0},
		{name: "limit 3", limit: 3},
		{name: "limit 2", limit: 2},
		{name: "limit 1", limit: 1},
		{name: "nothing moving", limit: 0, still: true},
	}
	eye := core.V3(0, 26, 34)
	vp := core.Mat4Perspective(0.9, float32(w)/h, 0.5, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	queue := func(m *mode, f int) {
		s := m.s
		s.r.SetShadowArea(core.Vec3{}, 26)
		s.r.SetSpotLights(s.spots)
		s.r.Begin(vp, s.sun, eye)
		cube := s.r.CubeMesh()
		s.r.DrawMaterial(cube, core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(80, 1, 60))), s.grey)
		for i := 0; i < cubes; i++ {
			x, z := float32(i%80)*0.5-19.75, float32(i/80)*0.5-7.25
			s.r.DrawMaterial(cube, core.Mat4Translate(core.V3(x, 0.3, z)).Mul(core.Mat4Scale(core.V3(0.3, 0.6, 0.3))), s.grey)
		}
		if m.still {
			f = 0
		}
		s.slabs([MaxSpotShadows]int{f, f, f, f})
	}
	run := func(timer *PassTimer) {
		// By timed frame number: whose frame it is, and which of its frames.
		var owner []*mode
		var index []int
		onPass := func(frame int, label string, ns int64) {
			m, i := owner[frame], index[frame]
			switch {
			case strings.HasPrefix(label, "shadow."):
				m.shadow[i] += ns
			case label == PassMain:
				m.main[i] += ns
			}
		}
		for _, m := range modes {
			*m = mode{name: m.name, limit: m.limit, still: m.still, s: newBudgetScene(t)}
			m.s.r.SetShadowBudget(m.limit)
		}
		for f := 0; f < warm+frames; f++ {
			for _, m := range modes {
				timed := f >= warm
				t0 := instNow()
				queue(m, f)
				enc := dev.CreateCommandEncoder()
				if timed && timer != nil {
					timer.Begin(enc, len(owner))
					owner, index = append(owner, m), append(index, len(m.shadow))
					m.shadow, m.main = append(m.shadow, 0), append(m.main, 0)
				}
				t1 := instNow()
				if err := m.s.r.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
					t.Fatal(err)
				}
				t2 := instNow()
				if timed {
					timer.End(enc)
				}
				q.Submit(enc.Finish())
				t3 := instNow()
				dev.WaitIdle()
				t4 := instNow()
				if !timed {
					continue
				}
				m.queue, m.render = append(m.queue, (t1-t0).Nanoseconds()), append(m.render, (t2-t1).Nanoseconds())
				m.submit, m.idle = append(m.submit, (t3-t2).Nanoseconds()), append(m.idle, (t4-t3).Nanoseconds())
				m.wall = append(m.wall, (t4 - t0).Nanoseconds())
				m.passes += m.s.r.ShadowStats().Redrawn
				timer.Flush(time.Second, onPass)
			}
		}
	}
	median := func(v []int64) float64 {
		if len(v) == 0 {
			return 0
		}
		v = slices.Clone(v)
		slices.Sort(v)
		return float64(v[len(v)/2]) / 1e6
	}
	mean := func(v []int64) float64 {
		var sum int64
		for _, x := range v {
			sum += x
		}
		return float64(sum) / float64(max(len(v), 1)) / 1e6
	}
	t.Logf("%d draws a frame, %d×%d, %d frames of each turn by turn, medians in ms", cubes+5, w, h, frames)
	run(nil)
	t.Log("on the wall clock:")
	for _, m := range modes {
		t.Logf("  %-15s %.2f depth passes a frame: queueing %.2f, Render %.2f, Submit %.2f, the wait for the GPU %.2f; frame %.2f (mean %.2f)",
			m.name, float64(m.passes)/frames, median(m.queue), median(m.render), median(m.submit), median(m.idle), median(m.wall), mean(m.wall))
	}
	timer := NewPassTimerSized(dev, 16, 64)
	if timer == nil {
		t.Log("the device has no timestamp queries: no GPU times")
		return
	}
	defer timer.Release()
	run(timer)
	t.Log("on the GPU's clock:")
	for _, m := range modes {
		// (Under a limit the passes take turns and the sun's is far the
		// largest, so a median frame is a lamp's: the mean says what the
		// limit saves.)
		t.Logf("  %-15s %.2f depth passes a frame: depth passes %.2f (mean %.2f), main pass %.2f",
			m.name, float64(m.passes)/frames, median(m.shadow), mean(m.shadow), median(m.main))
	}
}
