// Package audio is the engine's sound playback: a software mixer over a
// tiny platform backend (Godot/Ebiten-style). Decoded sounds are PCM
// buffers; playing one adds a voice to the mixer, which streams mixed
// chunks to the device from its own goroutine.
//
//	dev, _ := audio.Open()
//	snd, _ := dev.LoadWAV(wavBytes)
//	snd.Play()                    // fire-and-forget
//	bgm := snd.Loop()             // looping voice
//	bgm.SetVolume(0.4)
//
// Backends: Linux ALSA (libasound via ffi, no cgo), Windows winmm waveOut,
// Android AAudio (cgo, like the rest of that backend), the browser's Web
// Audio (a queue of scheduled buffers). Platforms without a backend get a
// null device that keeps the API working (voices advance and finish)
// without output. Formats: WAV, Ogg Vorbis and MP3, all pure Go.
package audio

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// SampleRate is the mixer's output rate; sounds resample to it at load.
const SampleRate = 48000

// chunkFrames is the mix quantum: writes of this many frames pace the mixer
// (~21ms at 48kHz — small enough for game feedback, large enough to be safe
// from underruns on desktop).
const chunkFrames = 1024

// backend is a blocking PCM sink: write paces the mix loop.
type backend interface {
	// write consumes interleaved stereo S16 frames, blocking until the
	// device has room. An error stops the mixer.
	write(buf []int16) error
	close()
}

// interrupter is a backend whose write can wait on the device for longer
// than a chunk: interrupt makes a write in progress, and every later one,
// return an error. Close calls it so a device that stopped taking audio
// cannot hold the mixer, and Close with it, forever. It is called from the
// goroutine that closes, while write may be running on the mixer's.
//
// Every backend with a device behind it implements it: winmm (a write
// waiting for a buffer returns within a millisecond), ALSA (within
// alsaWaitMs, when the device has no room; a device that stalls part-way
// through a chunk is not interrupted), AAudio (within its write timeout),
// Web Audio (at once). What interrupt cannot reach, mixerExitWait bounds.
type interrupter interface {
	interrupt()
}

// mixerExitWait is how long Close waits for the mixer to come out of the
// backend's write once it has been told to stop. An interrupted write
// returns in milliseconds; this is for a write that cannot be interrupted
// (the driver is stuck inside a call), which would otherwise hold Close
// for ever on any platform.
var mixerExitWait = 2 * time.Second

// Device owns the backend and the mix goroutine.
type Device struct {
	mu     sync.Mutex
	voices []*Voice
	vol    float32
	be     backend
	stop   chan struct{}
	done   chan struct{}
	closed sync.Once

	streams []*Music // open streams, closed with the device

	// What the mixer has measured of itself (Stats).
	chunks, late, mixNs, worstMixNs, worstWriteNs atomic.Int64
}

// Stats is the mixer's account of how playback has gone, for finding out
// why sound breaks up: a device fed late plays gaps.
type Stats struct {
	// Chunks is how many chunks (1024 frames, 21 ms) went to the device.
	Chunks int
	// Dry is how many of them found the device with nothing left queued:
	// each was a gap. Only backends that can tell count it (winmm).
	Dry int
	// Late is how many chunks were handed over more than a chunk and a
	// half after the one before: the mixer, not the device, was slow.
	Late int
	// Mix is the mean time to mix a chunk and WorstMix the longest; both
	// include waiting for the lock callers take to change a voice.
	Mix, WorstMix time.Duration
	// WorstWrite is the longest the device took to accept a chunk.
	WorstWrite time.Duration
}

// dryCounter is a backend that counts the writes that found it empty.
type dryCounter interface{ dry() int }

// Stats reports how playback has gone since the device opened.
func (d *Device) Stats() Stats {
	s := Stats{
		Chunks:     int(d.chunks.Load()),
		Late:       int(d.late.Load()),
		WorstMix:   time.Duration(d.worstMixNs.Load()),
		WorstWrite: time.Duration(d.worstWriteNs.Load()),
	}
	if s.Chunks > 0 {
		s.Mix = time.Duration(d.mixNs.Load() / int64(s.Chunks))
	}
	if c, ok := d.be.(dryCounter); ok {
		s.Dry = c.dry()
	}
	return s
}

// Open starts the platform audio device (falling back to a silent null
// device, so callers never need a special no-audio path).
func Open() (*Device, error) {
	be, err := openBackend()
	if err != nil {
		be = newNullBackend()
	}
	d := &Device{vol: 1, be: be, stop: make(chan struct{}), done: make(chan struct{})}
	go d.mixLoop()
	return d, nil
}

// SetVolume scales all output (0..1).
func (d *Device) SetVolume(v float32) {
	d.mu.Lock()
	d.vol = clamp01(v)
	d.mu.Unlock()
}

// Close stops the mixer and releases the device. The backend is closed
// only once the mixer has left it, so nothing is written to a closed
// device.
//
// Close returns in bounded time on every platform. It interrupts the
// backend's write, waits at most mixerExitWait for the mixer to leave it,
// and then closes the backend. If the mixer has not left by then (the
// device is stuck inside a write that cannot be interrupted), Close says
// so on stderr and returns anyway; the mixer goroutine and the device stay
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
		wait := time.NewTimer(mixerExitWait)
		defer wait.Stop()
		select {
		case <-d.done:
			d.be.close()
			d.closeStreams()
		case <-wait.C:
			fmt.Fprintf(os.Stderr, "audio: the device did not return from a write within %v of closing; leaving it behind\n", mixerExitWait)
			go func() {
				<-d.done
				d.be.close()
			}()
		}
	})
}

// closeStreams releases the decoders of the device's streams (after the
// mixer has left).
func (d *Device) closeStreams() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range d.streams {
		m.closeLocked()
	}
	d.streams = nil
}

// OpenOffline makes a device with no backend and no mixer goroutine: Mix
// renders its output on demand (tests, offline rendering, measuring the
// mixer). Close releases its streams.
func OpenOffline() *Device {
	d := &Device{vol: 1, stop: make(chan struct{}), done: make(chan struct{})}
	close(d.done)
	d.be = nullSink{}
	return d
}

type nullSink struct{}

func (nullSink) write([]int16) error { return nil }
func (nullSink) close()              {}

// Mix renders frames of the device's output (interleaved stereo, before
// the final 16-bit conversion) as the mixer would; for an offline device.
func (d *Device) Mix(frames int) []float32 {
	out := make([]float32, 0, frames*2)
	mix := make([]float32, chunkFrames*2)
	for len(out) < frames*2 {
		for i := range mix {
			mix[i] = 0
		}
		d.mixChunk(mix)
		out = append(out, mix[:min(len(mix), frames*2-len(out))]...)
	}
	return out
}

// mixChunk mixes one chunk of every live voice, scaled by the device
// volume, dropping finished voices.
func (d *Device) mixChunk(mix []float32) {
	d.mu.Lock()
	defer d.mu.Unlock()
	live := d.voices[:0]
	for _, v := range d.voices {
		if v.stop {
			continue
		}
		v.mixInto(mix)
		if !v.stop {
			live = append(live, v)
		}
	}
	clear(d.voices[len(live):])
	d.voices = live
	for i := range mix {
		mix[i] *= d.vol
	}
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
func (s *Sound) Play() *Voice { return s.start(false, 1, 0) }

// PlayMix starts the sound once at a volume (0..1) and pan (-1 left .. 1
// right, see Voice.SetPan). Unlike Play followed by SetVolume/SetPan, the
// mixer never sees the voice at full volume or centred, not even for its
// first chunk.
func (s *Sound) PlayMix(vol, pan float32) *Voice { return s.start(false, vol, pan) }

// Loop starts the sound looping until stopped.
func (s *Sound) Loop() *Voice { return s.start(true, 1, 0) }

func (s *Sound) start(loop bool, vol, pan float32) *Voice {
	v := &Voice{snd: s, vol: clamp01(vol), pan: clampPan(pan), loop: loop}
	d := s.dev
	select {
	case <-d.stop:
		// Closed: no mixer will ever take the voice off the list.
		v.stop = true
		return v
	default:
	}
	d.mu.Lock()
	d.voices = append(d.voices, v)
	d.mu.Unlock()
	return v
}

// Voice is one playing instance of a Sound.
type Voice struct {
	snd  *Sound
	pos  int // frame cursor
	vol  float32
	pan  float32 // -1 left .. 1 right
	loop bool
	stop bool

	music *Music // a streamed track's voice (stream.go)
}

func (v *Voice) dev() *Device { return v.snd.dev }

// SetVolume scales this voice (0..1).
func (v *Voice) SetVolume(vol float32) {
	d := v.snd.dev
	d.mu.Lock()
	v.vol = clamp01(vol)
	d.mu.Unlock()
}

// SetPan places the voice between the speakers: -1 is the left speaker
// only, 0 centred (both at the voice's volume), 1 the right only. It is a
// balance: the side the voice moves away from fades linearly while the
// near side stays at full volume, so a centred voice is unchanged and
// panning never makes a voice louder than its volume (nothing to clip).
func (v *Voice) SetPan(pan float32) {
	d := v.snd.dev
	d.mu.Lock()
	v.pan = clampPan(pan)
	d.mu.Unlock()
}

// Stop ends the voice; it is removed on the next mix.
func (v *Voice) Stop() {
	d := v.snd.dev
	d.mu.Lock()
	v.stop = true
	d.mu.Unlock()
}

// Playing reports whether the voice is still audible (not stopped/finished).
func (v *Voice) Playing() bool {
	d := v.snd.dev
	d.mu.Lock()
	defer d.mu.Unlock()
	return !v.stop
}

// mixLoop mixes voices into S16 chunks and feeds the backend until Close.
func (d *Device) mixLoop() {
	defer close(d.done)
	mix := make([]float32, chunkFrames*2)
	out := make([]int16, chunkFrames*2)
	const chunkTime = time.Second * chunkFrames / SampleRate
	var handed time.Time
	for {
		select {
		case <-d.stop:
			return
		default:
		}
		t0 := time.Now()
		for i := range mix {
			mix[i] = 0
		}
		d.mu.Lock()
		vol := d.vol
		live := d.voices[:0]
		for _, v := range d.voices {
			if v.stop {
				continue
			}
			v.mixInto(mix)
			if !v.stop {
				live = append(live, v)
			}
		}
		// The slots past the live voices still point at finished ones, and
		// through them at their sounds' PCM.
		clear(d.voices[len(live):])
		d.voices = live
		d.mu.Unlock()
		for i, s := range mix {
			s *= vol
			switch {
			case s > 1:
				s = 1
			case s < -1:
				s = -1
			}
			out[i] = int16(s * 32767)
		}
		t1 := time.Now()
		if err := d.be.write(out); err != nil {
			return
		}
		t2 := time.Now()
		d.chunks.Add(1)
		d.mixNs.Add(int64(t1.Sub(t0)))
		if m := int64(t1.Sub(t0)); m > d.worstMixNs.Load() {
			d.worstMixNs.Store(m)
		}
		if w := int64(t2.Sub(t1)); w > d.worstWriteNs.Load() {
			d.worstWriteNs.Store(w)
		}
		if !handed.IsZero() && t2.Sub(handed) > chunkTime*3/2 {
			d.late.Add(1)
		}
		handed = t2
	}
}

// mixInto adds the voice's next chunk into mix (interleaved stereo),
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
		v.stop = true
		return
	}
	gl, gr := panGains(v.pan)
	gl, gr = gl*v.vol, gr*v.vol
	for i := 0; i < len(mix); i += 2 {
		if v.pos >= frames {
			if !v.loop {
				v.stop = true
				return
			}
			v.pos = 0
		}
		mix[i] += src[v.pos*2] * gl
		mix[i+1] += src[v.pos*2+1] * gr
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
