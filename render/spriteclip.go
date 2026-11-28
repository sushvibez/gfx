package render

import (
	"errors"
	"fmt"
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

// maxClipEvents bounds the events one Advance fires (a huge step over a
// looping clip of short frames would otherwise fire without end).
const maxClipEvents = 4096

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
// entered to events (which it returns; pass nil to allocate).
func (p *ClipPlayer) Advance(dt time.Duration, events []ClipEvent) []ClipEvent {
	fire := func(i int) {
		if e := p.clip.Frames[i].Event; e != "" && len(events) < maxClipEvents {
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
	// Skip whole cycles past the event cap in one step: their events
	// would be dropped anyway, and stepping through them is wasted work.
	if p.clip.Loop && dt > p.clip.total*time.Duration(maxClipEvents) {
		dt %= p.clip.total
		dt += p.clip.total * time.Duration(maxClipEvents) // keep the cycles that still fire
	}
	p.into += dt
	for p.into >= fs[p.frame].Dur {
		if p.frame == len(fs)-1 && !p.clip.Loop {
			p.into = fs[p.frame].Dur
			p.done = true
			return events
		}
		p.into -= fs[p.frame].Dur
		p.frame = (p.frame + 1) % len(fs)
		fire(p.frame)
	}
	return events
}
