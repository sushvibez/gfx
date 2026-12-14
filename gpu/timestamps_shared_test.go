package gpu

import (
	"testing"
	"time"
)

// timedFrames is what a run of timestampFrames measured.
type timedFrames struct {
	frames  []uint64 // frame numbers in the order they were delivered
	trivial []int64  // ns per frame
	heavy   []int64
	compute []int64
	other   int // results under any other label
	wall    time.Duration
	polled  int // frames delivered by Poll during the run, before the drain
}

const timestampHeavyWGSL = `
@vertex fn vs(@builtin(vertex_index) i : u32) -> @builtin(position) vec4f {
    let p = vec2f(f32((i << 1u) & 2u), f32(i & 2u));
    return vec4f(p * 2.0 - 1.0, 0.0, 1.0);
}
@fragment fn cheap() -> @location(0) vec4f { return vec4f(0.25); }
@fragment fn costly(@builtin(position) pos : vec4f) -> @location(0) vec4f {
    var a = pos.x * 0.001 + pos.y * 0.002;
    for (var i = 0; i < 400; i++) {
        a = sin(a * 1.7 + f32(i)) * cos(a + 0.3) + 0.01;
    }
    return vec4f(a, a, a, 1.0);
}
@group(0) @binding(0) var<storage, read_write> values : array<f32>;
@compute @workgroup_size(64)
fn work(@builtin(global_invocation_id) id : vec3u) {
    if (id.x < arrayLength(&values)) { values[id.x] = values[id.x] + 1.0; }
}`

// timestampFrames renders n frames of three timed passes each — one
// trivial (a triangle into 8×8 texels), one heavy (a 400-step loop a
// texel over 512×512) and a compute pass — through ring, polling after
// every submit and draining at the end. It works with a nil ring too:
// that is the path without the feature.
func timestampFrames(t *testing.T, dev *Device, q *Queue, ring *TimestampRing, n int) timedFrames {
	t.Helper()
	mod, err := dev.CreateShaderModuleWGSL("timestamps", timestampHeavyWGSL)
	if err != nil {
		t.Fatal(err)
	}
	defer mod.Release()
	pipe := func(entry string) *RenderPipeline {
		p, err := dev.CreateRenderPipeline(&RenderPipelineDesc{Shader: mod, VertexEntry: "vs", FragmentEntry: entry, Format: FormatRGBA8Unorm})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	cheap, costly := pipe("cheap"), pipe("costly")
	defer cheap.Release()
	defer costly.Release()
	cpipe, err := dev.CreateComputePipeline(mod, "work")
	if err != nil {
		t.Fatal(err)
	}
	defer cpipe.Release()
	vals := dev.CreateBuffer(BufferStorage|BufferCopyDst|BufferCopySrc, 4*1024)
	defer vals.Release()
	layout := cpipe.BindGroupLayout(0)
	defer layout.Release()
	bind := dev.CreateBindGroup(layout, BindGroupEntry{Binding: 0, Buffer: vals})
	defer bind.Release()
	small := dev.CreateRenderTexture(8, 8, FormatRGBA8Unorm)
	defer small.Release()
	big := dev.CreateRenderTexture(512, 512, FormatRGBA8Unorm)
	defer big.Release()
	sv, bv := small.CreateView(), big.CreateView()
	defer sv.Release()
	defer bv.Release()

	var out timedFrames
	got := func(frame uint64, label string, ns int64) {
		if len(out.frames) == 0 || out.frames[len(out.frames)-1] != frame {
			out.frames = append(out.frames, frame)
		}
		switch label {
		case "trivial":
			out.trivial = append(out.trivial, ns)
		case "heavy":
			out.heavy = append(out.heavy, ns)
		case "compute":
			out.compute = append(out.compute, ns)
		default:
			out.other++
		}
	}
	t0 := time.Now()
	for f := 0; f < n; f++ {
		enc := dev.CreateCommandEncoder()
		ring.Begin(enc, uint64(100+f))
		enc.PassLabel("trivial")
		rp := enc.BeginRenderPass(sv, Color{})
		rp.SetPipeline(cheap)
		rp.Draw(3, 1, 0, 0)
		rp.End()
		enc.PassLabel("heavy")
		rp = enc.BeginRenderPass(bv, Color{})
		rp.SetPipeline(costly)
		rp.Draw(3, 1, 0, 0)
		rp.End()
		enc.PassLabel("compute")
		cp := enc.BeginComputePass()
		cp.SetPipeline(cpipe)
		cp.SetBindGroup(0, bind)
		cp.Dispatch(16, 1, 1)
		cp.End()
		ring.End(enc)
		q.Submit(enc.Finish())
		out.polled += ring.Poll(got)
		time.Sleep(2 * time.Millisecond) // a frame's pause; in a browser it lets maps settle
	}
	if !ring.Drain(20*time.Second, got) {
		t.Errorf("timestamps still in flight after the drain: %d frames", ring.InFlight())
	}
	out.wall = time.Since(t0)
	return out
}

// checkTimedFrames holds a run with the feature to what it must show.
func checkTimedFrames(t *testing.T, r timedFrames, n int) {
	t.Helper()
	if len(r.frames) != n || len(r.trivial) != n || len(r.heavy) != n || len(r.compute) != n || r.other != 0 {
		t.Fatalf("results: %d frames, %d trivial, %d heavy, %d compute, %d other; want %d of each and no other",
			len(r.frames), len(r.trivial), len(r.heavy), len(r.compute), r.other, n)
	}
	for i, f := range r.frames {
		if f != uint64(100+i) {
			t.Fatalf("frames delivered as %v, want 100.. in order", r.frames)
		}
	}
	var sumT, sumH int64
	for i := range r.heavy {
		h, tr, c := r.heavy[i], r.trivial[i], r.compute[i]
		if h <= 0 || tr < 0 || c < 0 {
			t.Errorf("frame %d: heavy %d ns, trivial %d ns, compute %d ns: want heavy positive, none negative", i, h, tr, c)
		}
		if time.Duration(h+tr+c) >= r.wall {
			t.Errorf("frame %d: passes took %v, more than the whole run's wall time %v", i, time.Duration(h+tr+c), r.wall)
		}
		sumT += tr
		sumH += h
	}
	if sumH <= 4*sumT {
		t.Errorf("heavy passes %v in all, trivial %v: the heavy pass should be several times the trivial one",
			time.Duration(sumH), time.Duration(sumT))
	}
	t.Logf("%d frames in %v (%d delivered by Poll before the drain): trivial %v, heavy %v, compute %v a frame",
		n, r.wall, r.polled, time.Duration(sumT/int64(n)), time.Duration(sumH/int64(n)), r.compute)
}
