package audio

import (
	"math"
	"os"
	"sync"
	"testing"
	"time"
)

// constant is a sound of every sample at v, long enough to outlast a test.
func constant(d *Device, v float32, frames int) *Sound {
	s := make([]float32, frames*2)
	for i := range s {
		s[i] = v
	}
	return &Sound{dev: d, samples: s}
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-5 }

// A bus scales what is on it, mute silences it, and the master mixes the
// buses with the voices played straight into it.
func TestBusVolumeAndMute(t *testing.T) {
	d := OpenOffline()
	sfx := d.NewBus("sfx")
	sfx.SetVolume(0.5)
	constant(d, 0.4, SampleRate).LoopOn(sfx, 1, 0)
	constant(d, 0.1, SampleRate).Loop() // the master
	out := d.Mix(blockFrames)
	if !near(out[0], 0.3) || !near(out[len(out)-1], 0.3) {
		t.Fatalf("bus at half and a master voice: %v … %v, want 0.3", out[0], out[len(out)-1])
	}
	sfx.SetMute(true)
	d.Mix(blockFrames) // the ramp down
	if out := d.Mix(blockFrames); !near(out[0], 0.1) {
		t.Fatalf("muted bus: %v, want only the master voice's 0.1", out[0])
	}
	if sfx.Name() != "sfx" || sfx.Volume() != 0.5 {
		t.Errorf("name %q volume %v", sfx.Name(), sfx.Volume())
	}
}

// A voice moved to a bus plays through it from the next block.
func TestVoiceSetBus(t *testing.T) {
	d := OpenOffline()
	quiet := d.NewBus("quiet")
	quiet.SetVolume(0.25)
	v := constant(d, 0.8, SampleRate).Loop()
	if out := d.Mix(blockFrames); !near(out[0], 0.8) {
		t.Fatalf("on the master: %v", out[0])
	}
	v.SetBus(quiet)
	if out := d.Mix(blockFrames); !near(out[0], 0.2) {
		t.Fatalf("on the bus: %v, want 0.2", out[0])
	}
}

// The ambience ducks while the weapons play and comes back after.
func TestBusDucking(t *testing.T) {
	d := OpenOffline()
	sfx, amb := d.NewBus("sfx"), d.NewBus("ambience")
	amb.DuckUnder(sfx, 0.5, 0, 50*time.Millisecond)
	constant(d, 0.2, SampleRate*4).LoopOn(amb, 1, 0)
	if out := d.Mix(blockFrames); !near(out[0], 0.2) {
		t.Fatalf("before the shot: %v, want 0.2", out[0])
	}
	shot := constant(d, 0.3, blockFrames*4).PlayOn(sfx, 1, 0)
	d.Mix(blockFrames) // ducking ramps down across this block
	out := d.Mix(blockFrames)
	if !near(out[0], 0.3+0.1) {
		t.Fatalf("under the shot: %v, want the shot 0.3 and the ambience at half, 0.1", out[0])
	}
	for shot.Playing() {
		d.Mix(blockFrames)
	}
	// The trigger's held level falls, then the ambience comes back.
	for i := 0; i < 200; i++ {
		out = d.Mix(blockFrames)
	}
	if !near(out[0], 0.2) {
		t.Fatalf("a second after the shot: %v, want the ambience back at 0.2", out[0])
	}
	amb.DuckUnder(nil, 0, 0, 0)
	if amb.duck.Load() != nil {
		t.Error("DuckUnder(nil) left the ducking on")
	}
}

// The limiter keeps the mix within full scale, leaves it alone below, and
// lets go after.
func TestLimiter(t *testing.T) {
	d := OpenOffline()
	quiet := constant(d, 0.45, SampleRate).Loop()
	constant(d, 0.45, SampleRate).Loop()
	if out := d.Mix(blockFrames); !near(out[0], 0.9) {
		t.Fatalf("below full scale: %v, want 0.9 untouched", out[0])
	}
	loud := constant(d, 0.6, blockFrames).Play()
	out := d.Mix(blockFrames)
	for i, s := range out {
		if s > 1+1e-6 {
			t.Fatalf("sample %d is %v, over full scale", i, s)
		}
	}
	if d.Stats().Limited == 0 {
		t.Error("the limiter never turned the mix down")
	}
	_ = loud
	quiet.Stop()
	for i := 0; i < 300; i++ { // 1.6 s: the 100 ms release long done
		out = d.Mix(blockFrames)
	}
	if !near(out[0], 0.45) {
		t.Fatalf("after the peak: %v, want 0.45 (the limiter let go)", out[0])
	}
	d.SetLimiter(false)
	constant(d, 0.9, SampleRate).Loop()
	if out := d.Mix(blockFrames); !near(out[0], 1.35) {
		t.Fatalf("limiter off: %v, want the sum 1.35 (clipped only at conversion)", out[0])
	}
}

// Past the cap, a one-shot goes before a loop, the quietest first.
func TestMaxVoices(t *testing.T) {
	d := OpenOffline()
	d.SetMaxVoices(2)
	snd := constant(d, 0.1, SampleRate)
	loop := snd.Loop()
	loud := snd.PlayMix(1, 0)
	soft := snd.PlayMix(0.2, 0)
	d.Mix(blockFrames)
	if !loop.Playing() || !loud.Playing() || soft.Playing() {
		t.Fatalf("loop %v loud %v soft %v: want the quiet one-shot stopped", loop.Playing(), loud.Playing(), soft.Playing())
	}
	if s := d.Stats(); s.Stolen != 1 || s.Voices != 2 {
		t.Errorf("stolen %d voices %d, want 1 and 2", s.Stolen, s.Voices)
	}
}

// A volume change ramps across the next block instead of stepping.
func TestVolumeRamp(t *testing.T) {
	d := OpenOffline()
	v := constant(d, 1, SampleRate).Loop()
	d.Mix(blockFrames)
	v.SetVolume(0)
	out := d.Mix(blockFrames)
	if !(out[0] > 0.99 && out[0] < 1) || out[len(out)-1] != 0 {
		t.Fatalf("ramp from %v to %v, want from just under 1 down to 0", out[0], out[len(out)-1])
	}
	for i := 2; i < len(out); i += 2 {
		if out[i] > out[i-2] {
			t.Fatalf("the ramp rose at frame %d", i/2)
		}
	}
	d.SetVolume(0.5)
	v.SetVolume(1)
	d.Mix(blockFrames)
	if out := d.Mix(blockFrames); !near(out[0], 0.5) {
		t.Fatalf("device volume: %v, want 0.5", out[0])
	}
}

// Changing voices and buses from other goroutines while the mixer runs
// needs no lock it holds (go test -race).
func TestControlWhileMixing(t *testing.T) {
	d := OpenOffline()
	d.SetMaxVoices(32)
	bus := d.NewBus("b")
	snd := constant(d, 0.01, SampleRate)
	var vs []*Voice
	for i := 0; i < 8; i++ {
		vs = append(vs, snd.LoopOn(bus, 1, 0))
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				v := vs[(g+i)%len(vs)]
				v.SetVolume(float32(i%10) / 10)
				v.SetPan(float32(i%3) - 1)
				bus.SetVolume(float32(i%5) / 5)
				if i%100 == 0 {
					snd.PlayMix(0.1, 0)
					time.Sleep(100 * time.Microsecond)
				}
				if i%7 == 0 {
					v.SetBus(nil)
				}
			}
		}(g)
	}
	for i := 0; i < 200; i++ {
		d.Mix(blockFrames)
	}
	close(stop)
	wg.Wait()
}

// Voices stopped since the last block do not count against the cap: the
// voice started after them is heard, not stolen.
func TestMaxVoicesIgnoresStopped(t *testing.T) {
	d := OpenOffline()
	d.SetMaxVoices(1)
	snd := constant(d, 0.1, SampleRate)
	bgm := snd.Loop()
	d.Mix(blockFrames)
	bgm.Stop()
	next := snd.Play()
	d.Mix(blockFrames)
	if !next.Playing() || d.Stats().Stolen != 0 {
		t.Fatalf("next playing %v, stolen %d: the stopped loop took its place", next.Playing(), d.Stats().Stolen)
	}
}

// Close finishes every voice: the ones playing and the ones started just
// before.
func TestCloseFinishesVoices(t *testing.T) {
	d := newDevice(newNullBackend())
	d.run()
	snd := &Sound{dev: d, samples: make([]float32, SampleRate*4)}
	playing := snd.Loop()
	for d.Stats().Chunks < 3 {
		time.Sleep(time.Millisecond)
	}
	queued := snd.Play()
	d.Close()
	if playing.Playing() || queued.Playing() || snd.Play().Playing() {
		t.Fatalf("after Close: playing %v queued %v new %v", playing.Playing(), queued.Playing(), snd.Play().Playing())
	}
}

// A block allocates nothing once voices and buses are running: the mixer
// makes no garbage for the collector to pause a game over.
func TestMixBlockAllocatesNothing(t *testing.T) {
	d := OpenOffline()
	d.SetMaxVoices(4)
	sfx, amb := d.NewBus("sfx"), d.NewBus("amb")
	amb.DuckUnder(sfx, 0.5, 0, 100*time.Millisecond)
	snd := constant(d, 0.1, SampleRate*10)
	for i := 0; i < 6; i++ {
		snd.LoopOn(amb, 0.5, 0)
	}
	snd.LoopOn(sfx, 1, 0.3)
	d.mixBlock()
	if n := testing.AllocsPerRun(100, func() { d.mixBlock() }); n != 0 {
		t.Fatalf("%v allocations a block", n)
	}
}

// The voice cap never takes a streamed track.
func TestMaxVoicesSparesMusic(t *testing.T) {
	data, err := os.ReadFile("testdata/sine440.ogg")
	if err != nil {
		t.Fatal(err)
	}
	d := OpenOffline()
	d.SetMaxVoices(1)
	m, err := d.Stream(data)
	if err != nil {
		t.Fatal(err)
	}
	track := m.Loop()
	track.SetVolume(0.01) // the quietest: it would go first
	shot := constant(d, 0.1, SampleRate).Play()
	d.Mix(blockFrames)
	if !track.Playing() || m.Closed() || shot.Playing() {
		t.Fatalf("track playing %v closed %v, shot playing %v: want the track kept", track.Playing(), m.Closed(), shot.Playing())
	}
	d.Close()
}
