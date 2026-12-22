//go:build !js

package render

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// What the resolve costs on the GPU, by the pass timer: the mover scene's
// walking figure at 1920×1080, with motion vectors, in three ways: the
// scene at the full size; at half the size each way with the picture
// stretched by the last pass (the render scale as it was); and at half the
// size with the resolve reconstructing the full size (Post.SetOutputSize).
// The three run in turn, several rounds, and the medians of the rounds'
// medians are printed with their range.
//
//	GFX_TAA_MEASURE=1 go test ./render -run TestTAAMeasure -v
//
// GFX_TAA_MEASURE=quick runs the first way alone; GFX_TAA_MEASURE_NOGONE=1
// switches the rules that drop a pixel's history off. To compare with a
// commit before a change, build that commit's test binary with this file
// and run the two in turn: the machine's load moves the figures by more
// than a change of the shader does.
func TestTAAMeasure(t *testing.T) {
	if os.Getenv("GFX_TAA_MEASURE") == "" {
		t.Skip("set GFX_TAA_MEASURE=1")
	}
	dev, _ := headlessDevice(t)
	if !dev.HasTimestamps() {
		t.Skip("the device has no timestamp queries: nothing to time the passes with")
	}
	timer := NewPassTimerSized(dev, 0, 16)
	if timer == nil {
		t.Skip("no pass timer")
	}
	defer timer.Release()
	if os.Getenv("GFX_TAA_MEASURE_NOGONE") != "" {
		// Without the rules that drop a pixel's history (as the resolve
		// was before it had them): what their branches cost.
		taaNoGone = true
		defer func() { taaNoGone = false }()
	}
	const W, H = 1920, 1080
	const warm, frames, rounds = 40, 160, 3
	type result struct{ taa, post, sum float64 }
	block := func(scale float32, recon bool) result {
		type acc struct{ taa, post, sum int64 }
		got := map[int]*acc{}
		cfg := moverCfg{velocity: true, unnamed: true, frames: warm + frames, w: W, h: H, scale: scale, unread: true, timer: timer}
		cfg.take = func(frame int, label string, ns int64) {
			if frame < warm {
				return
			}
			a := got[frame]
			if a == nil {
				a = &acc{}
				got[frame] = a
			}
			a.sum += ns
			if label == PassPostTAA {
				a.taa += ns
			}
			if strings.HasPrefix(label, "post.") {
				a.post += ns
			}
		}
		cfg.recon = recon
		moverFrames(t, cfg)
		var taas, posts, sums []float64
		for _, a := range got {
			taas = append(taas, float64(a.taa)/1e6)
			posts = append(posts, float64(a.post)/1e6)
			sums = append(sums, float64(a.sum)/1e6)
		}
		if len(sums) < frames/2 {
			t.Fatalf("%d of %d frames were timed (%+v)", len(sums), frames, timer.Stats())
		}
		med := func(v []float64) float64 {
			slices.Sort(v)
			return v[len(v)/2]
		}
		return result{med(taas), med(posts), med(sums)}
	}
	cases := []struct {
		name  string
		scale float32
		recon bool
	}{{"1.0, resolve at 1920×1080", 1, false}, {"0.5, resolve at 960×540, stretched", 0.5, false}, {"0.5, resolve reconstructs 1920×1080", 0.5, true}}
	if os.Getenv("GFX_TAA_MEASURE") == "quick" {
		cases = cases[:1]
	}
	all := make([][]result, len(cases))
	for round := 0; round < rounds; round++ {
		for c, k := range cases {
			r := block(k.scale, k.recon)
			all[c] = append(all[c], r)
			t.Logf("round %d  %-38s resolve %.3f ms, Post's passes %.3f ms, every pass %.3f ms", round, k.name, r.taa, r.post, r.sum)
		}
	}
	for c, k := range cases {
		if len(all[c]) == 0 {
			continue
		}
		rng := func(f func(result) float64) (lo, mid, hi float64) {
			var v []float64
			for _, r := range all[c] {
				v = append(v, f(r))
			}
			slices.Sort(v)
			return v[0], v[len(v)/2], v[len(v)-1]
		}
		al, am, ah := rng(func(r result) float64 { return r.taa })
		bl, bm, bh := rng(func(r result) float64 { return r.post })
		cl, cm, ch := rng(func(r result) float64 { return r.sum })
		t.Logf("%-38s resolve %.3f ms [%.3f…%.3f], Post's passes %.3f ms [%.3f…%.3f], every pass %.3f ms [%.3f…%.3f]",
			k.name, am, al, ah, bm, bl, bh, cm, cl, ch)
	}
}
