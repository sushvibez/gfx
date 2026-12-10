package audio

// The WASAPI backend apart from the COM calls it makes. Those go through
// wasapiDevice, which wasapi_windows.go fills with a shared-mode,
// event-driven IAudioClient and the tests with a device that plays (and
// fails) on request; this file has no build tag so those tests run on
// every platform, not only on Windows.
//
// How it plays: the device has a buffer of bufferFrames. A write puts as
// much of its block as there is room for, and while there is none waits on
// the device's event, which Windows signals each time it has taken a
// period (about 10 ms) from the buffer. Playback starts once the buffer
// is half full, so the first period is not a gap. When the endpoint goes
// away (headphones pulled out, the audio service restarted) or Windows
// makes another device the default, the backend opens the default again;
// while there is none, it keeps time like the null device and tries again
// once a second.
//
// The device's calls are all made on one thread (serve), and the device's
// output loop runs on it (runOutput): a block goes from the mixer's ring
// to the device with no hop and nothing allocated.

import (
	"errors"
	"sync/atomic"
	"time"
)

// wasapiDevice is a shared-mode render client.
type wasapiDevice interface {
	bufferFrames() uint32
	// padding is how many frames are queued and not yet played.
	padding() (uint32, error)
	// fill appends interleaved stereo frames (no more than there is room
	// for) to the buffer.
	fill(frames []int16) error
	start() error
	// wait returns when the device signals it has taken a period, or after
	// ms milliseconds.
	wait(ms uint32)
	// defaultChanged reports whether Windows has made another endpoint
	// the default since this one was opened.
	defaultChanged() bool
	close()
}

// wasapiWaitMs bounds one wait for room: write looks at stopped between
// waits, so this is how soon a closing mixer gets out of a device that
// has stopped taking audio.
const wasapiWaitMs = 100

// errDeviceLost is a call that found the endpoint gone
// (AUDCLNT_E_DEVICE_INVALIDATED).
var errDeviceLost = errors.New("audio: wasapi endpoint lost")

// wasapiReopenEvery is how often a backend without an endpoint tries to
// open the default again.
var wasapiReopenEvery = time.Second

type wasapiBackend struct {
	open    func() (wasapiDevice, error) // opens the default endpoint
	dev     wasapiDevice                 // nil while there is no endpoint
	started bool
	writes  int
	stopped atomic.Bool
	dries   atomic.Int64
	frames  atomic.Uint32 // the buffer's size, for latency

	// While there is no endpoint: when the next block is due (null pacing)
	// and when to try to open one again.
	next, retry time.Time

	// The device thread: the output loop to run on it, and its end.
	loop     chan func()
	closeReq chan struct{}
	exited   chan struct{}
}

// newWASAPI makes the backend over an open device. Its calls are made on
// the goroutine that runs serve.
func newWASAPI(dev wasapiDevice, open func() (wasapiDevice, error)) *wasapiBackend {
	b := &wasapiBackend{open: open, dev: dev, loop: make(chan func(), 1), closeReq: make(chan struct{}), exited: make(chan struct{})}
	b.frames.Store(dev.bufferFrames())
	return b
}

// serve is the device thread's life once the device is open: run the
// output loop when the Device hands it over, and when the backend is
// closed, release the endpoint.
func (b *wasapiBackend) serve() {
	defer close(b.exited)
	select {
	case loop := <-b.loop:
		loop()
		<-b.closeReq
	case <-b.closeReq:
	}
	if b.dev != nil {
		b.dev.close()
		b.dev = nil
	}
}

// runOutput runs the Device's output loop on the device thread.
func (b *wasapiBackend) runOutput(loop func()) { b.loop <- loop }

// write plays a block (on the device thread: the output loop runs there),
// reopening the endpoint when it is lost or the default changed.
func (b *wasapiBackend) write(buf []int16) error {
	for {
		if b.dev == nil {
			return b.withoutDevice(buf)
		}
		err := errDeviceLost
		if !b.dev.defaultChanged() {
			err = b.fillBlock(buf)
		}
		if !errors.Is(err, errDeviceLost) {
			return err
		}
		// The endpoint went away, or another is the default now: let it go
		// and open the default.
		// What of the block it took is lost with it; the block is played
		// again in full on the new one.
		b.dev.close()
		b.dev, b.started = nil, false
		b.reopen()
	}
}

// reopen opens the default endpoint, if there is one now.
func (b *wasapiBackend) reopen() {
	b.retry = time.Now().Add(wasapiReopenEvery)
	if dev, err := b.open(); err == nil {
		b.dev = dev
		b.frames.Store(dev.bufferFrames())
	}
}

// withoutDevice keeps real time with no endpoint, as the null device does,
// and tries for one again once a second.
func (b *wasapiBackend) withoutDevice(buf []int16) error {
	if b.stopped.Load() {
		return errInterrupted
	}
	if !time.Now().Before(b.retry) {
		b.reopen()
		if b.dev != nil {
			return b.write(buf)
		}
	}
	now := time.Now()
	if b.next.Before(now) {
		b.next = now
	}
	b.next = b.next.Add(time.Duration(len(buf)/2) * time.Second / SampleRate)
	time.Sleep(time.Until(b.next))
	return nil
}

// fillBlock puts a block in the device's buffer, waiting for room.
func (b *wasapiBackend) fillBlock(buf []int16) error {
	first := true
	for len(buf) > 0 {
		if b.stopped.Load() {
			return errInterrupted
		}
		pad, err := b.dev.padding()
		if err != nil {
			return err
		}
		if first && b.started && pad == 0 {
			b.dries.Add(1) // it had played everything: a gap
		}
		first = false
		room := b.dev.bufferFrames() - min(pad, b.dev.bufferFrames())
		if room == 0 {
			if !b.started {
				if err := b.startPlaying(); err != nil {
					return err
				}
			}
			b.dev.wait(wasapiWaitMs)
			continue
		}
		n := min(int(room), len(buf)/2)
		if err := b.dev.fill(buf[:n*2]); err != nil {
			return err
		}
		buf = buf[n*2:]
	}
	b.writes++
	if !b.started {
		// Start once half the buffer is queued: the first period is then
		// not a gap.
		pad, err := b.dev.padding()
		if err != nil {
			return err
		}
		if pad >= b.dev.bufferFrames()/2 {
			return b.startPlaying()
		}
	}
	return nil
}

func (b *wasapiBackend) startPlaying() error {
	if err := b.dev.start(); err != nil {
		return err
	}
	b.started = true
	return nil
}

func (b *wasapiBackend) interrupt() { b.stopped.Store(true) }

// dry is how many blocks found the device with nothing queued.
func (b *wasapiBackend) dry() int { return int(b.dries.Load()) }

// latency is the device's buffer: what it holds queued once full.
func (b *wasapiBackend) latency() time.Duration {
	return time.Duration(b.frames.Load()) * time.Second / SampleRate
}

// close ends the device thread, which releases the endpoint. The Device
// calls it once, after the output loop has returned.
func (b *wasapiBackend) close() {
	b.stopped.Store(true)
	close(b.closeReq)
	<-b.exited
}
