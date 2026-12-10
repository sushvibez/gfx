package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	mp3 "github.com/hajimehoshi/go-mp3"
	"github.com/jfreymuth/oggvorbis"
)

// Streamed music (roadmap G3-20): a voice that decodes its file a chunk at
// a time as it plays, instead of all at load.
//
// The rules:
//
//   - Device.Stream opens a WAV, Ogg Vorbis or MP3 file for streaming; the
//     mixer pulls each chunk from the decoder, resampling to SampleRate
//     as it goes (linear, with a cursor carried between chunks), so a
//     long track costs a chunk of memory, not the whole of it.
//   - Play, Loop, Seek (seconds; within the track) and Stop control it.
//     A stopped stream, one that played to its end, and every stream of a
//     closed device close their decoder; OpenStreams counts the decoders
//     open, so a test can see nothing leaks across devices.
//   - Decoding runs in the mixer goroutine, a chunk at a time as a block
//     needs one, under the track's own lock (Seek and Stop take it; the
//     rest of the mix does not).

// openStreams counts streams whose decoder is open.
var openStreams atomic.Int64

// OpenStreams is the number of streams holding a decoder.
func OpenStreams() int { return int(openStreams.Load()) }

// source decodes interleaved stereo float32 at its own rate.
type source interface {
	read(dst []float32) (int, error) // values, a multiple of 2
	seek(frame int64) error
	rate() int
	close()
}

// Music is a streamed track.
type Music struct {
	dev   *Device
	voice *Voice
	src   source

	// mu guards the decoder and its buffer: the mixer holds it while it
	// decodes this track's block, Seek and Stop while they change it.
	mu     sync.Mutex
	buf    []float32 // decoded frames not yet used (stereo, source rate)
	chunk  []float32 // what one read decodes into
	frac   float64   // resampling cursor within buf, in source frames
	closed bool
}

// Stream opens a track for streaming (it does not start playing).
func (d *Device) Stream(data []byte) (*Music, error) {
	var src source
	var err error
	switch {
	case len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE":
		var snd *Sound
		if snd, err = d.LoadWAV(data); err == nil { // already PCM: wrap it
			src = &pcmSource{pcm: snd.samples}
		}
	case len(data) >= 4 && string(data[0:4]) == "OggS":
		src, err = newOggSource(data)
	case len(data) >= 3 && (string(data[0:3]) == "ID3" || (data[0] == 0xff && data[1]&0xe0 == 0xe0)):
		src, err = newMP3Source(data)
	default:
		err = errors.New("audio: unrecognized format (want WAV, Ogg Vorbis or MP3)")
	}
	if err != nil {
		return nil, err
	}
	m := &Music{dev: d, src: src}
	m.voice = &Voice{snd: &Sound{dev: d}, music: m}
	m.voice.vol.Store(1)
	m.voice.stop.Store(true)
	d.streamMu.Lock()
	if d.isClosed() {
		d.streamMu.Unlock()
		src.close()
		return nil, errors.New("audio: stream on a closed device")
	}
	openStreams.Add(1)
	d.streams = append(d.streams, m)
	d.streamMu.Unlock()
	return m, nil
}

// Play starts (or restarts) the track from where it is.
func (m *Music) Play() *Voice { return m.start(false) }

// Loop plays the track over and over.
func (m *Music) Loop() *Voice { return m.start(true) }

func (m *Music) start(loop bool) *Voice {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.voice
	if m.closed || m.dev.isClosed() {
		return v
	}
	v.loop.Store(loop)
	if v.stop.Load() {
		v.stop.Store(false)
		m.dev.enqueue(v)
	}
	return v
}

// Voice is the track's voice (volume, pan, bus, Place).
func (m *Music) Voice() *Voice { return m.voice }

// Seek moves to a time in seconds. It waits for the mixer only while it
// decodes this track's next block, never for the whole mix.
func (m *Music) Seek(seconds float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("audio: seek on a closed stream")
	}
	m.buf, m.frac = m.buf[:0], 0
	return m.src.seek(int64(seconds * float64(m.src.rate())))
}

// Stop ends the track and closes its decoder.
func (m *Music) Stop() {
	m.voice.stop.Store(true)
	m.release()
}

// Closed reports whether the decoder was released.
func (m *Music) Closed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

// release closes the decoder and takes the track off its device's list.
func (m *Music) release() {
	m.mu.Lock()
	m.closeLocked()
	m.mu.Unlock()
	d := m.dev
	d.streamMu.Lock()
	for i, o := range d.streams {
		if o == m {
			d.streams = append(d.streams[:i], d.streams[i+1:]...)
			break
		}
	}
	d.streamMu.Unlock()
}

// closeLocked closes the decoder (m.mu held).
func (m *Music) closeLocked() {
	if !m.closed {
		m.closed = true
		m.src.close()
		m.buf = nil
		openStreams.Add(-1)
	}
}

// mixInto adds the track's next block, resampling from the source rate;
// at the end it loops or stops (closing the decoder).
func (m *Music) mixInto(v *Voice, mix []float32) {
	m.mu.Lock()
	ended := m.mixLocked(v, mix)
	m.mu.Unlock()
	if ended {
		m.release()
	}
}

// mixLocked is mixInto with m.mu held; true when the track ended and its
// decoder must go.
func (m *Music) mixLocked(v *Voice, mix []float32) (ended bool) {
	if m.closed {
		v.stop.Store(true)
		return false
	}
	l0, r0, l1, r1 := v.gains()
	step := float64(m.src.rate()) / SampleRate
	n := len(mix) / 2
	for i := 0; i < n; i++ {
		// Need frames floor(frac) and floor(frac)+1 in buf.
		for int(m.frac)+1 >= len(m.buf)/2 {
			if ok, end := m.refill(v); !ok {
				return end
			}
		}
		j := int(m.frac)
		f := float32(m.frac - float64(j))
		l := m.buf[j*2]*(1-f) + m.buf[j*2+2]*f
		r := m.buf[j*2+1]*(1-f) + m.buf[j*2+3]*f
		t := float32(i+1) / float32(n)
		mix[i*2] += l * (l0 + (l1-l0)*t)
		mix[i*2+1] += r * (r0 + (r1-r0)*t)
		m.frac += step
	}
	// Drop the frames behind the cursor.
	if j := int(m.frac); j > 0 {
		m.buf = append(m.buf[:0], m.buf[j*2:]...)
		m.frac -= float64(j)
	}
	return false
}

// refill decodes more frames. ok is false when the voice stopped: at the
// end of a track not looping, or on a decoding error (end then says the
// decoder is to be released).
func (m *Music) refill(v *Voice) (ok, end bool) {
	if len(m.chunk) == 0 {
		m.chunk = make([]float32, 2048)
	}
	n, err := m.src.read(m.chunk)
	m.buf = append(m.buf, m.chunk[:n]...)
	if n > 0 {
		return true, false
	}
	if err == nil || errors.Is(err, io.EOF) {
		if v.loop.Load() && m.src.seek(0) == nil {
			return true, false
		}
	}
	v.stop.Store(true)
	return false, true
}

// pcmSource streams already-decoded PCM (WAV).
type pcmSource struct {
	pcm []float32
	pos int
}

func (p *pcmSource) read(dst []float32) (int, error) {
	if p.pos >= len(p.pcm) {
		return 0, io.EOF
	}
	n := copy(dst, p.pcm[p.pos:])
	n -= n % 2
	p.pos += n
	return n, nil
}
func (p *pcmSource) seek(f int64) error {
	p.pos = int(min(max(f, 0)*2, int64(len(p.pcm))))
	return nil
}
func (p *pcmSource) rate() int { return SampleRate }
func (p *pcmSource) close()    { p.pcm = nil }

type oggSource struct {
	r    *oggvorbis.Reader
	ch   int
	mono []float32
}

func newOggSource(data []byte) (*oggSource, error) {
	r, err := oggvorbis.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("audio: ogg: %w", err)
	}
	if c := r.Channels(); c != 1 && c != 2 {
		return nil, fmt.Errorf("audio: ogg: %d channels unsupported", c)
	}
	return &oggSource{r: r, ch: r.Channels()}, nil
}

func (o *oggSource) read(dst []float32) (int, error) {
	if o.ch == 2 {
		return o.r.Read(dst)
	}
	if cap(o.mono) < len(dst)/2 {
		o.mono = make([]float32, len(dst)/2)
	}
	n, err := o.r.Read(o.mono[:len(dst)/2])
	for i := 0; i < n; i++ {
		dst[i*2], dst[i*2+1] = o.mono[i], o.mono[i]
	}
	return n * 2, err
}
func (o *oggSource) seek(f int64) error { return o.r.SetPosition(f) }
func (o *oggSource) rate() int          { return o.r.SampleRate() }
func (o *oggSource) close()             { o.r = nil }

type mp3Source struct {
	d   *mp3.Decoder
	raw []byte
}

func newMP3Source(data []byte) (*mp3Source, error) {
	d, err := mp3.NewDecoder(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("audio: mp3: %w", err)
	}
	return &mp3Source{d: d}, nil
}

// read: go-mp3 emits 16-bit little-endian stereo.
func (s *mp3Source) read(dst []float32) (int, error) {
	if cap(s.raw) < len(dst)*2 {
		s.raw = make([]byte, len(dst)*2)
	}
	n, err := s.d.Read(s.raw[:len(dst)*2])
	n -= n % 4
	for i := 0; i < n/2; i++ {
		dst[i] = float32(int16(binary.LittleEndian.Uint16(s.raw[i*2:]))) / 32768
	}
	return n / 2, err
}
func (s *mp3Source) seek(f int64) error { _, err := s.d.Seek(f*4, io.SeekStart); return err }
func (s *mp3Source) rate() int          { return s.d.SampleRate() }
func (s *mp3Source) close()             { s.d = nil }
