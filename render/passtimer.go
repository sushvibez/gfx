package render

import (
	"strconv"
	"time"

	"github.com/sushvibez/gfx/gpu"
)

// GPU pass timing. Renderer3D and Post name their passes on the command
// encoder (gpu.CommandEncoder.PassLabel) as they record them; that costs
// a nil check and nothing else unless a PassTimer is timing the encoder.
// A frame loop that wants the times wraps its frame:
//
//	timer := render.NewPassTimer(dev) // nil without timestamp queries
//	defer timer.Release()
//	...
//	enc := dev.CreateCommandEncoder()
//	timer.Begin(enc, frame)
//	r3d.Render(enc, post.SceneView(), post.DepthView(), clear)
//	post.Render(enc, dst)
//	timer.End(enc)
//	queue.Submit(enc.Finish())
//	timer.Collect(rec.GPUPass) // a frametrace.Recorder: results of earlier frames
//
// The times arrive a few frames late (the GPU has to finish the frame and
// hand the numbers back; nothing waits for it), each with the frame number
// given to Begin. Every method is a no-op on a nil timer, which is what
// NewPassTimer returns on a device without the feature.
//
// A time is the GPU's own, from the first command of a pass to its last,
// in nanoseconds. Passes sharing a label in one frame are one result,
// their sum (the bloom chain's dozen passes are "post.bloom"). A pass
// begun under no label is "other". The present is in none of them.

// Pass labels of Renderer3D.Render and Post.Render.
const (
	PassShadowSun     = "shadow.sun"
	PassShadowSky     = "shadow.sky"
	PassMain          = "main"
	PassPostBounce    = "post.bounce"
	PassPostSheen     = "post.sheen"
	PassPostAtmos     = "post.atmos" // light shafts, traced reflections, clouds, the air's combine
	PassPostTAA       = "post.taa"
	PassPostMotion    = "post.motion"
	PassPostTemporal  = "post.temporal"
	PassPostAfter     = "post.afterlight" // the AfterLight hook's passes
	PassPostBloom     = "post.bloom"
	PassPostAO        = "post.ao"
	PassPostExposure  = "post.exposure"
	PassPostComposite = "post.composite"
	PassPostFinal     = "post.final"
	PassOther         = "other"
)

// spotPassLabels are the spot shadow passes' labels: "shadow.spot0", ….
var spotPassLabels = func() (l [MaxSpotShadows]string) {
	for i := range l {
		l[i] = "shadow.spot" + strconv.Itoa(i)
	}
	return l
}()

// PassShadowSpot is the label of spot light i's shadow pass.
func PassShadowSpot(i int) string { return spotPassLabels[i] }

// passTimerOff makes NewPassTimer behave as on a device without
// timestamp queries (tests).
var passTimerOff bool

// PassTimer times the labelled passes of a frame on the GPU.
type PassTimer struct {
	ring *gpu.TimestampRing

	// One frame's results being summed by label, in first-seen order.
	frame  uint64
	open   bool
	labels []string
	ns     []int64
	fn     func(frame int, label string, ns int64)
	add    func(frame uint64, label string, ns int64) // t.onPass, made once
}

// NewPassTimer returns a timer for dev, or nil when the device has no
// timestamp queries (gpu.Device.HasTimestamps).
func NewPassTimer(dev *gpu.Device) *PassTimer { return NewPassTimerSized(dev, 0, 0) }

// NewPassTimerSized is NewPassTimer timing up to passes passes a frame
// with up to frames frames' results on their way back at once (0: the
// gpu package's defaults, 64 and 8). A frame begun while that many are
// still out is not timed, so a loop that submits faster than the GPU
// draws — an offscreen run with no present to pace it — wants more
// frames than a window does.
func NewPassTimerSized(dev *gpu.Device, passes, frames int) *PassTimer {
	if passTimerOff {
		return nil
	}
	ring := dev.NewTimestampRing(passes, frames)
	if ring == nil {
		return nil
	}
	t := &PassTimer{ring: ring, labels: make([]string, 0, 32), ns: make([]int64, 0, 32)}
	t.add = t.onPass
	return t
}

// Release frees the timer's GPU objects.
func (t *PassTimer) Release() {
	if t != nil {
		t.ring.Release()
	}
}

// Begin starts timing the passes recorded into enc as frame number frame.
func (t *PassTimer) Begin(enc *gpu.CommandEncoder, frame int) {
	if t != nil {
		t.ring.Begin(enc, uint64(frame))
	}
}

// End closes the frame: call it after the last pass, before enc.Finish.
func (t *PassTimer) End(enc *gpu.CommandEncoder) {
	if t != nil {
		t.ring.End(enc)
	}
}

// Collect hands fn the results that have arrived since the last call,
// oldest frame first: one call per label of a frame, in the order the
// labels first began, with the frame number given to Begin. It never
// waits. A frametrace.Recorder's GPUPass is such an fn. It returns the
// number of frames delivered.
func (t *PassTimer) Collect(fn func(frame int, label string, ns int64)) int {
	if t == nil {
		return 0
	}
	t.fn = fn
	n := t.ring.Poll(t.add)
	t.flush()
	t.fn = nil
	return n
}

// Flush waits up to timeout for the results still on their way and
// delivers them like Collect; it reports whether none are left. For the
// end of a run: it blocks (and in a browser must not run inside a
// js.FuncOf callback).
func (t *PassTimer) Flush(timeout time.Duration, fn func(frame int, label string, ns int64)) bool {
	if t == nil {
		return true
	}
	t.fn = fn
	ok := t.ring.Drain(timeout, t.add)
	t.flush()
	t.fn = nil
	return ok
}

// Stats counts the frames and passes the timer could not time.
func (t *PassTimer) Stats() gpu.TimestampStats {
	if t == nil {
		return gpu.TimestampStats{}
	}
	return t.ring.Stats()
}

func (t *PassTimer) onPass(frame uint64, label string, ns int64) {
	if t.open && frame != t.frame {
		t.flush()
	}
	t.frame, t.open = frame, true
	if label == "" {
		label = PassOther
	}
	for i, l := range t.labels {
		if l == label {
			t.ns[i] += ns
			return
		}
	}
	t.labels = append(t.labels, label)
	t.ns = append(t.ns, ns)
}

func (t *PassTimer) flush() {
	if t.open && t.fn != nil {
		for i, l := range t.labels {
			t.fn(int(t.frame), l, t.ns[i])
		}
	}
	t.open = false
	t.labels, t.ns = t.labels[:0], t.ns[:0]
}
