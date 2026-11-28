// Package replay records and plays back input by simulation tick
// (roadmap G-03): a versioned file of the raw key, mouse, gamepad and
// focus input each fixed tick received, plus the seed and fixture it was
// recorded against, so a run can be repeated exactly.
//
// A game running on a core.FixedStep asks a Player for each tick's input
// (an action.Input) instead of the window, feeds it to its action.Map and
// steps. Because input is indexed by tick, not by frame, the same replay
// gives the same simulation however the ticks fall into frames:
//
//	rp, err := replay.Load("route.json")
//	pl := rp.Player()
//	for tick := uint64(0); tick < rp.Length; tick++ {
//		actions.Update(pl.Input(tick))
//		world.Step(clock.StepSeconds())
//	}
//
// A Recorder captures the same thing from a live run.
//
// The file is JSON: a header (format version, fixture ID, seed, tick
// rate, length in ticks) and records in strictly increasing tick order.
// A tick with no record had no events; gamepad state and focus are
// snapshots that hold until the next record that changes them.
package replay

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/app/action"
)

// Version is the file format this package writes and reads.
const Version = 1

// Replay is a recorded run.
type Replay struct {
	Version int    `json:"version"`
	Fixture string `json:"fixture"` // what the run was recorded against (a level, a route)
	Seed    int64  `json:"seed"`    // the simulation's random seed
	TickHz  int    `json:"tickHz"`  // the fixed tick rate
	Length  uint64 `json:"length"`  // ticks in the run; records are all before it

	Records []Record `json:"records"`
}

// Record is the input of one tick.
type Record struct {
	Tick  uint64           `json:"tick"`
	Keys  []app.KeyEvent   `json:"keys,omitempty"`
	Mouse []app.MouseEvent `json:"mouse,omitempty"`
	// Pads, when set, replaces the gamepad snapshot from this tick on
	// (an empty list: every pad disconnected).
	Pads *[]app.GamepadState `json:"pads,omitempty"`
	// Focus, when set, replaces the focus state from this tick on.
	Focus *bool `json:"focus,omitempty"`
}

// Errors Read and Validate wrap.
var (
	ErrVersion = errors.New("replay: unsupported version")
	ErrOrder   = errors.New("replay: records out of order")
	ErrHeader  = errors.New("replay: bad header")
)

// Validate checks the header and that records are strictly increasing
// and inside the run.
func (r *Replay) Validate() error {
	if r.Version != Version {
		return fmt.Errorf("%w %d (this build reads version %d)", ErrVersion, r.Version, Version)
	}
	if r.Fixture == "" {
		return fmt.Errorf("%w: no fixture", ErrHeader)
	}
	if r.TickHz <= 0 {
		return fmt.Errorf("%w: tick rate %d", ErrHeader, r.TickHz)
	}
	// core.NewFixedStepHz rounds the step to a whole nanosecond; a rate
	// whose step rounds to zero cannot drive a clock.
	if hz := time.Duration(r.TickHz); (time.Second+hz/2)/hz <= 0 {
		return fmt.Errorf("%w: tick rate %d Hz has no whole-nanosecond step", ErrHeader, r.TickHz)
	}
	for i, rec := range r.Records {
		if i > 0 && rec.Tick <= r.Records[i-1].Tick {
			return fmt.Errorf("%w: record %d is tick %d, not after tick %d", ErrOrder, i, rec.Tick, r.Records[i-1].Tick)
		}
		if rec.Tick >= r.Length {
			return fmt.Errorf("%w: record %d is tick %d, past the run's %d ticks", ErrOrder, i, rec.Tick, r.Length)
		}
	}
	return nil
}

// Read decodes and validates a replay. Unknown fields are errors, so a
// file from a newer format that kept the version number is not silently
// misread.
func Read(rd io.Reader) (*Replay, error) {
	dec := json.NewDecoder(rd)
	dec.DisallowUnknownFields()
	var r Replay
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("replay: %w", err)
	}
	// One replay per file: anything after it but white space is an error
	// (a second document, a truncated append).
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("replay: data after the replay")
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return &r, nil
}

// Load reads a replay file.
func Load(path string) (*Replay, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err := Read(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// Write validates and encodes the replay, one record per line.
func (r *Replay) Write(w io.Writer) error {
	if err := r.Validate(); err != nil {
		return err
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "{\"version\":%d,\"fixture\":%s,\"seed\":%d,\"tickHz\":%d,\"length\":%d,\"records\":[",
		r.Version, quote(r.Fixture), r.Seed, r.TickHz, r.Length)
	for i, rec := range r.Records {
		if i > 0 {
			b.WriteByte(',')
		}
		line, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		b.WriteString("\n ")
		b.Write(line)
	}
	b.WriteString("\n]}\n")
	_, err := w.Write(b.Bytes())
	return err
}

// Save writes the replay to a file.
func (r *Replay) Save(path string) error {
	var b bytes.Buffer
	if err := r.Write(&b); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Player hands out each tick's input. Ask for ticks in increasing order;
// asking for an earlier tick than the last restarts from the beginning.
type Player struct {
	r       *Replay
	next    int // index of the next record
	last    uint64
	started bool
	pads    []app.GamepadState
	focused bool
}

// Player returns a player at tick 0.
func (r *Replay) Player() *Player { return &Player{r: r, focused: true} }

// Input is the input of tick: its record's events, and the gamepad and
// focus snapshots in force. A tick with no record has no events.
func (p *Player) Input(tick uint64) action.Input {
	if p.started && tick < p.last {
		*p = Player{r: p.r, focused: true}
	}
	p.started, p.last = true, tick
	// Skip records of ticks never asked for, applying their snapshots.
	for p.next < len(p.r.Records) && p.r.Records[p.next].Tick < tick {
		p.apply(&p.r.Records[p.next])
		p.next++
	}
	in := action.Input{Focused: p.focused, Pads: p.pads}
	if p.next < len(p.r.Records) && p.r.Records[p.next].Tick == tick {
		rec := &p.r.Records[p.next]
		p.apply(rec)
		p.next++
		in = action.Input{Keys: rec.Keys, Mouse: rec.Mouse, Pads: p.pads, Focused: p.focused}
	}
	return in
}

func (p *Player) apply(rec *Record) {
	if rec.Pads != nil {
		p.pads = *rec.Pads
	}
	if rec.Focus != nil {
		p.focused = *rec.Focus
	}
}

// Recorder captures a live run tick by tick.
type Recorder struct {
	r       Replay
	pads    []app.GamepadState
	focused bool
	last    uint64
	started bool
}

// NewRecorder starts a recording.
func NewRecorder(fixture string, seed int64, tickHz int) *Recorder {
	return &Recorder{r: Replay{Version: Version, Fixture: fixture, Seed: seed, TickHz: tickHz}, focused: true}
}

// Record stores the input of one tick. Ticks must increase; an empty
// tick (no events, unchanged pads and focus) stores nothing. The input's
// slices are copied.
func (rc *Recorder) Record(tick uint64, in action.Input) error {
	if rc.started && tick <= rc.last {
		return fmt.Errorf("%w: tick %d recorded after tick %d", ErrOrder, tick, rc.last)
	}
	rc.started, rc.last = true, tick
	rec := Record{Tick: tick}
	if len(in.Keys) > 0 {
		rec.Keys = slices.Clone(in.Keys)
	}
	if len(in.Mouse) > 0 {
		rec.Mouse = slices.Clone(in.Mouse)
	}
	if !slices.Equal(in.Pads, rc.pads) {
		pads := slices.Clone(in.Pads)
		if pads == nil {
			pads = []app.GamepadState{}
		}
		rec.Pads = &pads
		rc.pads = pads
	}
	if in.Focused != rc.focused {
		f := in.Focused
		rec.Focus = &f
		rc.focused = f
	}
	if rec.Keys != nil || rec.Mouse != nil || rec.Pads != nil || rec.Focus != nil {
		rc.r.Records = append(rc.r.Records, rec)
	}
	return nil
}

// Finish ends the recording at length ticks and returns the replay.
func (rc *Recorder) Finish(length uint64) (*Replay, error) {
	rc.r.Length = length
	r := rc.r
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return &r, nil
}
