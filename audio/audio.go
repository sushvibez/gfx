// Package audio is the engine's sound playback: a software mixer over a
// tiny platform backend, built the way Godot's AudioServer and Unreal's
// Audio Mixer are: the game never waits on the mix and the mix never waits
// on the game, the mix runs in small blocks a little ahead of the device,
// and voices play through buses with a limiter on the master.
//
//	dev, _ := audio.Open()
//	snd, _ := dev.LoadWAV(wavBytes)
//	snd.Play()                    // fire-and-forget
//	bgm := snd.Loop()             // looping voice
//	bgm.SetVolume(0.4)
//
//	sfx, amb := dev.NewBus("sfx"), dev.NewBus("ambience")
//	amb.DuckUnder(sfx, 0.5, 10*time.Millisecond, 400*time.Millisecond)
//	shot.PlayOn(sfx, 1, 0)        // the ambience dips under it
//
// How a block reaches the speakers: the mixer goroutine renders blocks of
// blockFrames (5.3 ms) into a ring of ringBlocks; the output goroutine
// takes them from the ring and hands each to the backend, whose write
// blocks until the device has room. The ring is what keeps a late mix (a
// collection, a busy core) from reaching the speakers as a gap.
//
// What callers change reaches the mixer without a lock it holds: a
// voice's volume, pan, bus and stop are atomics it reads once a block, a
// bus's settings likewise; a voice started joins a short queue the mixer
// takes at the start of its next block. Gain changes are ramped across a
// block, so a voice moved every frame does not click.
//
// Backends: Windows WASAPI (event-driven, shared mode; winmm waveOut when
// it cannot be opened), Linux ALSA (libasound via ffi, no cgo), Android
// AAudio (cgo, like the rest of that backend), the browser's Web Audio (a
// queue of scheduled buffers). Platforms without a backend get a null
// device that keeps the API working (voices advance and finish) without
// output. Formats: WAV, Ogg Vorbis and MP3, all pure Go.
package audio

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// SampleRate is the mixer's output rate; sounds resample to it at load.
const SampleRate = 48000

// blockFrames is the mix quantum: 256 frames, 5.3 ms at 48 kHz. Small, so
// a sound started now is mixed within a few milliseconds; the ring and the
// device's own buffer, not the block, are what guard against gaps.
const blockFrames = 256

// ringBlocks is how many mixed blocks wait between the mixer and the
// device: 10.7 ms. Each is latency, and each is time the mixer may be late
// without the device running dry.
const ringBlocks = 2

// blockTime is one block's length.
const blockTime = time.Second * blockFrames / SampleRate

// backend is a blocking PCM sink: write paces the output goroutine.
type backend interface {
	// write consumes interleaved stereo S16 frames, blocking until the
	// device has room. An error stops the output.
	write(buf []int16) error
	close()
}

// interrupter is a backend whose write can wait on the device for longer
// than a block: interrupt makes a write in progress, and every later one,
// return an error. Close calls it so a device that stopped taking audio
// cannot hold the output goroutine, and Close with it, forever. It is
// called from the goroutine that closes, while write may be running on the
// output goroutine.
//
// Every backend with a device behind it implements it: WASAPI (a write
// waiting for room returns within wasapiWaitMs), winmm (within a
// millisecond), ALSA (within alsaWaitMs, when the device has no room; a
// device that stalls part-way through a block is not interrupted), AAudio
// (within its write timeout), Web Audio (at once). What interrupt cannot
// reach, mixerExitWait bounds.
type interrupter interface {
	interrupt()
}

// latencier is a backend that knows how much audio it holds queued ahead
// of the speakers.
type latencier interface{ latency() time.Duration }

// dryCounter is a backend that counts the writes that found it with
// nothing left to play: each was a gap.
type dryCounter interface{ dry() int }

// outputRunner is a backend with a thread of its own that its writes must
// be made on (WASAPI's COM thread): the device's output loop runs there,
// so a block goes from the ring to the device without another hop.
type outputRunner interface{ runOutput(loop func()) }

// mixerExitWait is how long Close waits for the output goroutine to come
// out of the backend's write once it has been told to stop. An interrupted
// write returns in milliseconds; this is for a write that cannot be
// interrupted (the driver is stuck inside a call), which would otherwise
// hold Close for ever on any platform.
var mixerExitWait = 2 * time.Second

// Device owns the backend, the mixer and the output goroutine.
type Device struct {
	be       backend
	stop     chan struct{} // closed by Close
	done     chan struct{} // closed when the output goroutine has left the backend
	mixDone  chan struct{} // closed when the mixer goroutine has returned
	closed   sync.Once
	vol      atomicF32 // device volume, 0..1
	limit    atomic.Bool
	maxVoice atomic.Int32 // 0: no cap

	// Voices started since the mixer last looked: the one lock callers
	// take, held only to append, and taken by the mixer only to swap.
	startMu    sync.Mutex
	started    []*Voice
	spare      []*Voice // the slice the mixer last took, reused for the next
	startShut  bool     // Close has finished the queue: nothing joins it
	capScratch []*Voice

	// The buses, copied on write: the mixer loads the slice once a block.
	busMu sync.Mutex
	buses atomic.Pointer[[]*Bus]

	streamMu sync.Mutex
	streams  []*Music // open streams, closed with the device

	// The ring: block buffers, the indices free to mix into and the ones
	// mixed and waiting for the device.
	ring       [ringBlocks][]int16
	free, full chan int

	// Mixer-owned (the mixer goroutine, or Mix on an offline device).
	mixMu   sync.Mutex // serialises Mix callers on an offline device
	voices  []*Voice
	seq     uint64
	master  []float32
	gain    float32 // the device volume of the last block (ramped)
	limGain float64 // the limiter's gain, 1 when not limiting (float64: in
	limRel  float64 // float32 its per-sample release stalls short of 1)

	// What the mixer has measured of itself (Stats).
	chunks, late, mixNs, worstMixNs, worstWriteNs, stolen, limited, live atomic.Int64
}

// atomicF32 is a float32 read and written atomically.
type atomicF32 struct{ u atomic.Uint32 }

func (a *atomicF32) Load() float32   { return math.Float32frombits(a.u.Load()) }
func (a *atomicF32) Store(v float32) { a.u.Store(math.Float32bits(v)) }

// Stats is the mixer's account of how playback has gone, for finding out
// why sound breaks up: a device fed late plays gaps.
type Stats struct {
	// Chunks is how many blocks (256 frames, 5.3 ms) went to the device.
	Chunks int
	// Dry is how many of them found the device with nothing left queued:
	// each was a gap. Only backends that can tell count it (WASAPI,
	// winmm, ALSA).
	Dry int
	// Late is how many times the device was ready for a block and the
	// ring had none: the mixer, not the device, was slow.
	Late int
	// Mix is the mean time to mix a block and WorstMix the longest.
	Mix, WorstMix time.Duration
	// WorstWrite is the longest the device took to accept a block.
	WorstWrite time.Duration
	// Voices is how many voices the last block mixed; Stolen how many
	// were stopped to keep under SetMaxVoices.
	Voices, Stolen int
	// Limited is how many blocks the master limiter turned down.
	Limited int
	// Latency is about how long a sound started now takes to reach the
	// speakers: a block to be mixed in, the ring, and what the backend
	// holds queued (0 when the backend cannot say).
	Latency time.Duration
}

// Stats reports how playback has gone since the device opened.
func (d *Device) Stats() Stats {
	s := Stats{
		Chunks:     int(d.chunks.Load()),
		Late:       int(d.late.Load()),
		WorstMix:   time.Duration(d.worstMixNs.Load()),
		WorstWrite: time.Duration(d.worstWriteNs.Load()),
		Voices:     int(d.live.Load()),
		Stolen:     int(d.stolen.Load()),
		Limited:    int(d.limited.Load()),
	}
	if s.Chunks > 0 {
		s.Mix = time.Duration(d.mixNs.Load() / int64(s.Chunks))
	}
	if c, ok := d.be.(dryCounter); ok {
		s.Dry = c.dry()
	}
	if l, ok := d.be.(latencier); ok {
		s.Latency = l.latency() + (ringBlocks+1)*blockTime
	}
	return s
}

// newDevice makes a device over be with its mixer state, not yet started.
func newDevice(be backend) *Device {
	d := &Device{be: be, stop: make(chan struct{}), done: make(chan struct{}), mixDone: make(chan struct{})}
	d.vol.Store(1)
	d.limit.Store(true)
	d.gain, d.limGain = 1, 1
	// The limiter lets go over about 100 ms.
	d.limRel = 1 - math.Exp(-1/(0.1*SampleRate))
	d.master = make([]float32, blockFrames*2)
	d.free, d.full = make(chan int, ringBlocks), make(chan int, ringBlocks)
	for i := range d.ring {
		d.ring[i] = make([]int16, blockFrames*2)
		d.free <- i
	}
	return d
}

// run starts the mixer and the output loop (on the backend's thread when
// it has one).
func (d *Device) run() {
	go d.mixLoop()
	if r, ok := d.be.(outputRunner); ok {
		r.runOutput(d.outputLoop)
		return
	}
	go d.outputLoop()
}

// Open starts the platform audio device (falling back to a silent null
// device, so callers never need a special no-audio path).
func Open() (*Device, error) {
	be, err := openBackend()
	if err != nil {
		be = newNullBackend()
	}
	d := newDevice(be)
	d.run()
	return d, nil
}

// OpenOffline makes a device with no backend and no goroutines: Mix
// renders its output on demand (tests, offline rendering, measuring the
// mixer). Close releases its streams.
func OpenOffline() *Device {
	d := newDevice(nullSink{})
	close(d.done)
	close(d.mixDone)
	return d
}

type nullSink struct{}

func (nullSink) write([]int16) error { return nil }
func (nullSink) close()              {}

// SetVolume scales all output (0..1). The change is ramped across a block.
func (d *Device) SetVolume(v float32) { d.vol.Store(clamp01(v)) }

// SetLimiter turns the master limiter on or off (on when opened). It is
// transparent until the mix would clip: then it turns the whole mix down
// at once, never letting a sample over full scale, and lets go over about
// 100 ms. Off, a mix that would clip is clipped.
func (d *Device) SetLimiter(on bool) { d.limit.Store(on) }

// SetMaxVoices caps how many voices play at once (0, the default: no
// cap). Past the cap, a voice started stops the one that matters least:
// a one-shot before a loop, the quietest, then the oldest.
func (d *Device) SetMaxVoices(n int) { d.maxVoice.Store(int32(max(n, 0))) }

// Close stops the mixer and releases the device. The backend is closed
// only once the output goroutine has left it, so nothing is written to a
// closed device.
//
// Close returns in bounded time on every platform. It interrupts the
// backend's write, waits at most mixerExitWait for the output goroutine to
// leave it, and then closes the backend. If it has not left by then (the
// device is stuck inside a write that cannot be interrupted), Close says
// so on stderr and returns anyway; the goroutine and the device stay
// behind and are closed if the write ever returns.
//
// Closing twice is harmless, as is closing from several goroutines: the
// later calls wait for the first and return. After Close, sounds of this
// device may still be held and asked to play; a voice started then is
// already finished (Playing reports false) and nothing is mixed.
func (d *Device) Close() {
	d.closed.Do(func() {
		close(d.stop)
		if in, ok := d.be.(interrupter); ok {
			in.interrupt()
		}
		<-d.mixDone // the mixer never waits on the device: it leaves at once
		d.finishVoices()
		wait := time.NewTimer(mixerExitWait)
		defer wait.Stop()
		select {
		case <-d.done:
			d.be.close()
		case <-wait.C:
			fmt.Fprintf(os.Stderr, "audio: the device did not return from a write within %v of closing; leaving it behind\n", mixerExitWait)
			go func() {
				<-d.done
				d.be.close()
			}()
		}
		d.closeStreams()
	})
}

// finishVoices stops every voice the mixer had or was about to take, once
// it has gone, so none of them reports Playing for ever; voices started
// from here on are finished at once (enqueue).
func (d *Device) finishVoices() {
	d.startMu.Lock()
	d.startShut = true
	st := d.started
	d.started = nil
	d.startMu.Unlock()
	for _, v := range st {
		v.stop.Store(true)
	}
	for _, v := range d.voices {
		v.stop.Store(true)
	}
	clear(d.voices)
	d.voices = d.voices[:0]
}

// closeStreams releases the decoders of the device's streams.
func (d *Device) closeStreams() {
	d.streamMu.Lock()
	ms := d.streams
	d.streams = nil
	d.streamMu.Unlock()
	for _, m := range ms {
		m.release()
	}
}

// isClosed reports whether Close has been called.
func (d *Device) isClosed() bool {
	select {
	case <-d.stop:
		return true
	default:
		return false
	}
}

// Mix renders frames of the device's output (interleaved stereo, after
// the buses, the device volume and the limiter, before the final 16-bit
// conversion) as the mixer would; for an offline device. A part block at
// the end is mixed whole and the rest of it dropped.
func (d *Device) Mix(frames int) []float32 {
	d.mixMu.Lock()
	defer d.mixMu.Unlock()
	out := make([]float32, 0, frames*2)
	for len(out) < frames*2 {
		mix := d.mixBlock()
		out = append(out, mix[:min(len(mix), frames*2-len(out))]...)
	}
	return out
}

// mixLoop mixes blocks into the ring until Close, never ahead of the
// ring's free slots.
func (d *Device) mixLoop() {
	defer close(d.mixDone)
	for {
		var slot int
		select {
		case <-d.stop:
			return
		case slot = <-d.free:
		}
		t0 := time.Now()
		mix := d.mixBlock()
		out := d.ring[slot]
		for i, s := range mix {
			out[i] = int16(max(-1, min(1, s)) * 32767)
		}
		ns := int64(time.Since(t0))
		d.mixNs.Add(ns)
		if ns > d.worstMixNs.Load() {
			d.worstMixNs.Store(ns)
		}
		d.full <- slot // never blocks: a slot taken from free has room in full
	}
}

// outputLoop hands mixed blocks to the backend until Close or a failed
// write. It runs on a thread of its own: the device's pace is its pace.
func (d *Device) outputLoop() {
	defer close(d.done)
	runtime.LockOSThread()
	first := true
	for {
		var slot int
		select {
		case slot = <-d.full:
		default:
			if !first {
				d.late.Add(1) // ready for a block, and none mixed
			}
			select {
			case <-d.stop:
				return
			case slot = <-d.full:
			}
		}
		first = false
		select {
		case <-d.stop:
			return
		default:
		}
		t0 := time.Now()
		if err := d.be.write(d.ring[slot]); err != nil {
			return
		}
		if w := int64(time.Since(t0)); w > d.worstWriteNs.Load() {
			d.worstWriteNs.Store(w)
		}
		d.chunks.Add(1)
		d.free <- slot
	}
}

// mixBlock mixes one block: takes the voices started since the last,
// keeps under the voice cap, mixes every voice into its bus, the buses
// (ducked) into the master, and applies the device volume and the
// limiter. The slice is the device's and is overwritten by the next block.
func (d *Device) mixBlock() []float32 {
	d.takeStarted()
	d.capVoices()
	var buses []*Bus
	if p := d.buses.Load(); p != nil {
		buses = *p
	}
	clear(d.master)
	for _, b := range buses {
		if len(b.buf) != len(d.master) {
			b.buf = make([]float32, len(d.master))
		}
		clear(b.buf)
	}
	live := d.voices[:0]
	for _, v := range d.voices {
		if v.stop.Load() {
			v.inMix = false
			continue
		}
		dst := d.master
		if b := v.bus.Load(); b != nil && b.dev == d && b.buf != nil {
			dst = b.buf
		}
		v.mixInto(dst)
		if v.stop.Load() {
			v.inMix = false
			continue
		}
		live = append(live, v)
	}
	// The slots past the live voices still point at finished ones, and
	// through them at their sounds' PCM.
	clear(d.voices[len(live):])
	d.voices = live
	d.live.Store(int64(len(live)))
	mixBuses(buses, d.master)
	d.finish(d.master)
	return d.master
}

// takeStarted moves the voices started since the last block into the mix.
func (d *Device) takeStarted() {
	d.startMu.Lock()
	st := d.started
	d.started = d.spare[:0]
	d.startMu.Unlock()
	for _, v := range st {
		if v.inMix || v.stop.Load() {
			continue // restarted before it left, or stopped before it began
		}
		v.inMix = true
		d.seq++
		v.seq = d.seq
		d.voices = append(d.voices, v)
	}
	clear(st)
	d.spare = st // the queue's next slice, once this one has been read
}

// capVoices stops voices past SetMaxVoices: a one-shot before a loop, the
// quietest, then the oldest. Voices already stopped do not count, and a
// streamed track is never taken (it is music, and its decoder would stay
// open).
func (d *Device) capVoices() {
	n := int(d.maxVoice.Load())
	if n <= 0 || len(d.voices) <= n {
		return
	}
	order := d.capScratch[:0]
	live := 0
	for _, v := range d.voices {
		if v.stop.Load() {
			continue
		}
		live++
		if v.music == nil {
			order = append(order, v)
		}
	}
	d.capScratch = order
	if live <= n {
		return
	}
	slices.SortStableFunc(order, func(a, b *Voice) int {
		if la, lb := a.loop.Load(), b.loop.Load(); la != lb {
			if la {
				return 1
			}
			return -1
		}
		if ga, gb := a.vol.Load(), b.vol.Load(); ga != gb {
			if ga < gb {
				return -1
			}
			return 1
		}
		switch {
		case a.seq < b.seq:
			return -1
		case a.seq > b.seq:
			return 1
		}
		return 0
	})
	for _, v := range order[:min(live-n, len(order))] {
		v.stop.Store(true)
		d.stolen.Add(1)
	}
	clear(order)
}

// finish applies the device volume (ramped across the block) and the
// limiter to the master block.
func (d *Device) finish(mix []float32) {
	g0, g1 := d.gain, d.vol.Load()
	d.gain = g1
	limiting := d.limit.Load()
	lg, limited := d.limGain, false
	n := len(mix) / 2
	for i := 0; i < n; i++ {
		g := g0 + (g1-g0)*float32(i+1)/float32(n)
		l, r := mix[i*2]*g, mix[i*2+1]*g
		if limiting {
			// Let go a step, unless that would put this frame over full
			// scale: then turn down at once to exactly full scale.
			lg += (1 - lg) * d.limRel
			if peak := float64(max(abs32(l), abs32(r))); peak*lg > 1 {
				lg = 1 / peak
				limited = true
			}
			l, r = float32(float64(l)*lg), float32(float64(r)*lg)
		}
		mix[i*2], mix[i*2+1] = l, r
	}
	if !limiting {
		lg = 1
	}
	d.limGain = lg
	if limited {
		d.limited.Add(1)
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// Sound is a decoded, device-rate PCM buffer (interleaved stereo float32),
// shareable by any number of simultaneous voices.
type Sound struct {
	dev     *Device
	samples []float32 // interleaved L,R at SampleRate
}

// Frames returns the sound's length in frames.
func (s *Sound) Frames() int { return len(s.samples) / 2 }

// Play starts the sound once, at full volume, centred.
func (s *Sound) Play() *Voice { return s.start(nil, false, 1, 0) }

// PlayMix starts the sound once at a volume (0..1) and pan (-1 left .. 1
// right, see Voice.SetPan). Unlike Play followed by SetVolume/SetPan, the
// mixer never sees the voice at full volume or centred, not even for its
// first block.
func (s *Sound) PlayMix(vol, pan float32) *Voice { return s.start(nil, false, vol, pan) }

// PlayOn starts the sound once on a bus (nil: the master) at a volume and
// pan, as PlayMix does.
func (s *Sound) PlayOn(b *Bus, vol, pan float32) *Voice { return s.start(b, false, vol, pan) }

// Loop starts the sound looping until stopped.
func (s *Sound) Loop() *Voice { return s.start(nil, true, 1, 0) }

// LoopOn starts the sound looping on a bus (nil: the master) at a volume
// and pan.
func (s *Sound) LoopOn(b *Bus, vol, pan float32) *Voice { return s.start(b, true, vol, pan) }

func (s *Sound) start(b *Bus, loop bool, vol, pan float32) *Voice {
	v := &Voice{snd: s}
	v.vol.Store(clamp01(vol))
	v.pan.Store(clampPan(pan))
	v.loop.Store(loop)
	v.bus.Store(b)
	s.dev.enqueue(v)
	return v
}

// enqueue hands a voice to the mixer for its next block; on a closed
// device the voice is finished at once.
func (d *Device) enqueue(v *Voice) {
	if d.isClosed() {
		v.stop.Store(true)
		return
	}
	d.startMu.Lock()
	if d.startShut {
		d.startMu.Unlock()
		v.stop.Store(true)
		return
	}
	d.started = append(d.started, v)
	d.startMu.Unlock()
}

// Voice is one playing instance of a Sound.
type Voice struct {
	snd  *Sound
	vol  atomicF32
	pan  atomicF32 // -1 left .. 1 right
	loop atomic.Bool
	stop atomic.Bool
	bus  atomic.Pointer[Bus]

	music *Music // a streamed track's voice (stream.go)

	// Mixer-owned.
	pos    int     // frame cursor
	gl, gr float32 // the gains of the last block mixed, for the ramp
	mixed  bool    // a block has been mixed (the first is not ramped)
	inMix  bool    // in the mixer's list
	seq    uint64  // start order, for the voice cap
}

func (v *Voice) dev() *Device { return v.snd.dev }

// SetVolume scales this voice (0..1). The change is ramped across the next
// block.
func (v *Voice) SetVolume(vol float32) { v.vol.Store(clamp01(vol)) }

// SetPan places the voice between the speakers: -1 is the left speaker
// only, 0 centred (both at the voice's volume), 1 the right only. It is a
// balance: the side the voice moves away from fades linearly while the
// near side stays at full volume, so a centred voice is unchanged and
// panning never makes a voice louder than its volume (nothing to clip).
func (v *Voice) SetPan(pan float32) { v.pan.Store(clampPan(pan)) }

// SetBus sends the voice through a bus from its next block (nil: the
// master).
func (v *Voice) SetBus(b *Bus) { v.bus.Store(b) }

// Stop ends the voice; it is removed on the next mix.
func (v *Voice) Stop() { v.stop.Store(true) }

// Playing reports whether the voice is still audible (not stopped/finished).
func (v *Voice) Playing() bool { return !v.stop.Load() }

// gains is the voice's left and right gain from its volume and pan now,
// and where the block starts from: its last block's, or the same for the
// first block (a voice never fades in from silence or full scale).
func (v *Voice) gains() (l0, r0, l1, r1 float32) {
	l1, r1 = panGains(v.pan.Load())
	vol := v.vol.Load()
	l1, r1 = l1*vol, r1*vol
	l0, r0 = v.gl, v.gr
	if !v.mixed {
		l0, r0 = l1, r1
	}
	v.gl, v.gr, v.mixed = l1, r1, true
	return
}

// mixInto adds the voice's next block into mix (interleaved stereo),
// advancing the cursor; a non-looping voice that reaches the end stops.
// Only whole frames play, and a sound without one has nothing to loop
// over: its voice stops at once, looping or not.
func (v *Voice) mixInto(mix []float32) {
	if v.music != nil {
		v.music.mixInto(v, mix)
		return
	}
	src := v.snd.samples
	frames := len(src) / 2
	if frames == 0 {
		v.stop.Store(true)
		return
	}
	l0, r0, l1, r1 := v.gains()
	loop := v.loop.Load()
	n := len(mix) / 2
	for i := 0; i < n; i++ {
		if v.pos >= frames {
			if !loop {
				v.stop.Store(true)
				return
			}
			v.pos = 0
		}
		t := float32(i+1) / float32(n)
		gl, gr := l0+(l1-l0)*t, r0+(r1-r0)*t
		mix[i*2] += src[v.pos*2] * gl
		mix[i*2+1] += src[v.pos*2+1] * gr
		v.pos++
	}
}

// panGains is the left and right gain for a pan (see Voice.SetPan).
func panGains(pan float32) (l, r float32) {
	return min(1, 1-pan), min(1, 1+pan)
}

func clampPan(p float32) float32 { return max(-1, min(1, p)) }

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// errUnsupported is returned by platforms without a native backend.
var errUnsupported = fmt.Errorf("audio: no backend on this platform")
