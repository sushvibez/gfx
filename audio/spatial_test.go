package audio

import (
	"math"
	"os"
	"testing"

	"github.com/sushvibez/gfx/core"
)

var ear = Listener{Pos: core.Vec3{}, Forward: core.V3(0, 0, -1), Up: core.V3(0, 1, 0)}

// TestSpatialResponse (roadmap G3-20): the distance model and the pan,
// characterised — full volume within Ref, inverse fall-off beyond, flat
// past Max; ahead and behind centred, the sides full left and right.
func TestSpatialResponse(t *testing.T) {
	a := Attenuation{Ref: 1, Max: 50, Rolloff: 1}
	for _, c := range []struct{ d, g float32 }{{0.5, 1}, {1, 1}, {2, 0.5}, {4, 0.25}, {10, 0.1}, {50, 0.02}, {200, 0.02}} {
		if g := a.Gain(c.d); math.Abs(float64(g-c.g)) > 1e-6 {
			t.Errorf("gain at %v: %v, want %v", c.d, g, c.g)
		}
	}
	for _, c := range []struct {
		pos      core.Vec3
		vol, pan float32
	}{
		{core.V3(0, 0, -2), 0.5, 0},      // ahead
		{core.V3(0, 0, 2), 0.5, 0},       // behind
		{core.V3(3, 0, 0), 1.0 / 3, 1},   // right
		{core.V3(-3, 0, 0), 1.0 / 3, -1}, // left
		{core.V3(1, 0, -1), float32(1 / (1 + math.Sqrt2 - 1)), float32(math.Sqrt2 / 2)},
		{core.Vec3{}, 1, 0},
	} {
		v, p := Spatialize(ear, c.pos, a)
		if math.Abs(float64(v-c.vol)) > 1e-5 || math.Abs(float64(p-c.pan)) > 1e-5 {
			t.Errorf("at %v: vol %v pan %v, want %v %v", c.pos, v, p, c.vol, c.pan)
		}
	}
}

// TestSpatialMix: a constant signal placed to the right, the left and far
// away comes out of the offline mixer at the gains the model gives.
func TestSpatialMix(t *testing.T) {
	d := OpenOffline()
	defer d.Close()
	one := make([]float32, 2*4800)
	for i := range one {
		one[i] = 0.5
	}
	s := &Sound{dev: d, samples: one}
	measure := func(pos core.Vec3) (l, r float32) {
		v := s.Play()
		v.Place(ear, pos, DefaultAttenuation, 1)
		out := d.Mix(256)
		v.Stop()
		return out[100], out[101]
	}
	if l, r := measure(core.V3(4, 0, 0)); l != 0 || math.Abs(float64(r-0.125)) > 1e-6 {
		t.Errorf("right at 4: L %v R %v, want 0 and 0.125", l, r)
	}
	if l, r := measure(core.V3(-1, 0, 0)); r != 0 || l != 0.5 {
		t.Errorf("left at 1: L %v R %v, want 0.5 and 0", l, r)
	}
	if l, r := measure(core.V3(0, 0, -1000)); l != r || math.Abs(float64(l-0.005)) > 1e-6 {
		t.Errorf("far ahead: L %v R %v, want 0.005 each (flat past Max)", l, r)
	}
}

// TestStreamMatchesLoad: streaming Ogg and MP3 plays the same samples as
// decoding the whole file, a chunk at a time; seeking lands where the
// loaded sound has that time.
func TestStreamMatchesLoad(t *testing.T) {
	for _, name := range []string{"testdata/sine440.ogg", "testdata/sine440.mp3"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		d := OpenOffline()
		snd, err := d.Load(data)
		if err != nil {
			t.Fatal(err)
		}
		m, err := d.Stream(data)
		if err != nil {
			t.Fatal(err)
		}
		n := min(snd.Frames()-10, 9000)
		m.Play()
		got := d.Mix(n)
		worst := 0.0
		for i := range got {
			worst = max(worst, math.Abs(float64(got[i]-snd.samples[i])))
		}
		if worst > 1e-3 {
			t.Errorf("%s: streamed differs from loaded by up to %.5f", name, worst)
		}
		if err := m.Seek(0.1); err != nil {
			t.Fatal(err)
		}
		got = d.Mix(64)
		off := int(0.1 * SampleRate)
		worst = 0
		for i := 0; i < 64*2; i++ {
			worst = max(worst, math.Abs(float64(got[i]-snd.samples[off*2+i])))
		}
		if worst > 0.02 {
			t.Errorf("%s: after Seek(0.1) differs from the loaded sound at 0.1 s by %.4f", name, worst)
		}
		d.Close()
	}
}

// TestStreamResources: a stream that ends, one that is stopped, one
// looping past its end (still open), and every stream of a closed device
// release their decoders — across an offline device and a real (or null)
// backend opened after it; OpenStreams returns to where it started.
func TestStreamResources(t *testing.T) {
	data, err := os.ReadFile("testdata/sine440.ogg")
	if err != nil {
		t.Fatal(err)
	}
	base := OpenStreams()
	d := OpenOffline()
	ended, _ := d.Stream(data)
	stopped, _ := d.Stream(data)
	looped, _ := d.Stream(data)
	idle, _ := d.Stream(data) // never played
	snd, _ := d.Load(data)
	ended.Play()
	stopped.Play()
	looped.Loop()
	d.Mix(snd.Frames() + 4096)
	stopped.Stop()
	if !ended.Closed() || !stopped.Closed() || looped.Closed() || idle.Closed() {
		t.Fatalf("closed: ended %v stopped %v looped %v idle %v", ended.Closed(), stopped.Closed(), looped.Closed(), idle.Closed())
	}
	if out := d.Mix(256); out[200] == 0 && out[201] == 0 {
		t.Error("the looping stream went silent after its end")
	}
	if OpenStreams() != base+2 {
		t.Errorf("%d streams open, want 2 (looped, idle)", OpenStreams()-base)
	}
	d.Close()
	if OpenStreams() != base || !looped.Closed() {
		t.Fatalf("after closing the device: %d streams open", OpenStreams()-base)
	}
	if err := looped.Seek(0); err == nil {
		t.Error("seek on a closed stream succeeded")
	}
	// Another backend: the platform device (or the null one).
	d2, _ := Open()
	m, err := d2.Stream(data)
	if err != nil {
		t.Fatal(err)
	}
	m.Loop()
	d2.Close()
	if OpenStreams() != base {
		t.Errorf("after the second device: %d streams open", OpenStreams()-base)
	}
	if _, err := d2.Stream(data); err == nil {
		t.Error("a stream opened on a closed device")
	}
}
