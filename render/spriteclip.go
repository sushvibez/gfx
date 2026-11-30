package render

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// Sprite animation (roadmap G2-03): a Clip is a sequence of atlas regions
// with per-frame durations and optional named events; a ClipPlayer plays
// it on simulation time (the fixed tick, not the wall clock), so a replay
// animates identically.
//
// The rules:
//
//   - Time is whole nanoseconds. Frame i covers [start_i, start_i+dur_i):
//     at a time exactly on a boundary the NEW frame shows.
//   - A frame's event fires when playback enters the frame, once per
//     entry, in order — Reset and the first Advance enter frame 0. A step
//     long enough to pass several frames (or, looping, several whole
//     cycles) fires every frame entered on the way, in order.
//   - A looping clip wraps to frame 0. A clip that does not loop stops on
//     its last frame and is Done; later Advances fire nothing.
//   - Pause stops time; Play resumes it where it was.

// ClipFrame is one frame of a clip.
type ClipFrame struct {
	Region AtlasRegion
	Dur    time.Duration
	Event  string // fired when the frame is entered; "" fires nothing
}

// Clip is an animation.
type Clip struct {
	Frames []ClipFrame
	Loop   bool
	total  time.Duration
}

// NewClip validates frames (at least one, every duration positive).
func NewClip(loop bool, frames ...ClipFrame) (*Clip, error) {
	if len(frames) == 0 {
		return nil, errors.New("render: a clip needs at least one frame")
	}
	var total time.Duration
	for i, f := range frames {
		if f.Dur <= 0 {
			return nil, fmt.Errorf("render: clip frame %d has duration %v", i, f.Dur)
		}
		if total > math.MaxInt64-f.Dur {
			return nil, fmt.Errorf("render: clip frames from 0 to %d last longer than a time.Duration holds", i)
		}
		total += f.Dur
	}
	return &Clip{Frames: append([]ClipFrame(nil), frames...), Loop: loop, total: total}, nil
}

// Duration is one pass through the clip.
func (c *Clip) Duration() time.Duration { return c.total }

// ClipEvent is an event a ClipPlayer fired.
type ClipEvent struct {
	Frame int
	Name  string
}

// ClipPlayer plays a clip.
type ClipPlayer struct {
	clip    *Clip
	frame   int
	into    time.Duration // time since the current frame began
	paused  bool
	done    bool
	entered bool // frame 0's entry has fired
}

// NewClipPlayer starts a player at the beginning of the clip, playing.
func NewClipPlayer(c *Clip) *ClipPlayer { return &ClipPlayer{clip: c} }

// Reset returns to the start of the clip, playing; the next Advance fires
// frame 0's event again.
func (p *ClipPlayer) Reset() { *p = ClipPlayer{clip: p.clip} }

// Play resumes, Pause stops time.
func (p *ClipPlayer) Play()  { p.paused = false }
func (p *ClipPlayer) Pause() { p.paused = true }

// Playing reports whether time advances (not paused and not done).
func (p *ClipPlayer) Playing() bool { return !p.paused && !p.done }

// Done reports whether a non-looping clip has reached its end.
func (p *ClipPlayer) Done() bool { return p.done }

// Frame is the index of the frame showing.
func (p *ClipPlayer) Frame() int { return p.frame }

// Region is the atlas region showing.
func (p *ClipPlayer) Region() AtlasRegion { return p.clip.Frames[p.frame].Region }

// Advance moves playback dt forward, appending the events of every frame
// entered to events (which it returns; pass nil to allocate). Every entry
// fires, in order, however large dt is: whole passes through a looping
// clip are counted rather than stepped, so the work is in the events
// delivered, not in the frames crossed.
func (p *ClipPlayer) Advance(dt time.Duration, events []ClipEvent) []ClipEvent {
	fire := func(i int) {
		if e := p.clip.Frames[i].Event; e != "" {
			events = append(events, ClipEvent{Frame: i, Name: e})
		}
	}
	if !p.entered {
		p.entered = true
		fire(0)
	}
	if p.paused || p.done || dt <= 0 {
		return events
	}
	fs := p.clip.Frames
	// step crosses frame boundaries while dt lasts; with stopAtCycle it
	// returns on re-entering frame 0. It never adds to into past a
	// frame's duration, so nothing overflows.
	step := func(stopAtCycle bool) {
		for dt > 0 {
			left := fs[p.frame].Dur - p.into
			if dt < left {
				p.into += dt
				dt = 0
				return
			}
			if p.frame == len(fs)-1 && !p.clip.Loop {
				p.into = fs[p.frame].Dur
				p.done = true
				dt = 0
				return
			}
			dt -= left
			p.into = 0
			p.frame = (p.frame + 1) % len(fs)
			fire(p.frame)
			if stopAtCycle && p.frame == 0 {
				return
			}
		}
	}
	if !p.clip.Loop {
		step(false)
		return events
	}
	step(true)
	if n := int64(dt / p.clip.total); n > 0 {
		// n whole passes from frame 0: frames 1..last then 0 again, each.
		var pass []ClipEvent
		for i := 1; i <= len(fs); i++ {
			if e := fs[i%len(fs)].Event; e != "" {
				pass = append(pass, ClipEvent{Frame: i % len(fs), Name: e})
			}
		}
		for ; n > 0 && len(pass) > 0; n-- {
			events = append(events, pass...)
		}
		dt %= p.clip.total
	}
	step(false)
	return events
}
