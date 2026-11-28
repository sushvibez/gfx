package replay

import (
	"bytes"
	"errors"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/app/action"
	"github.com/sushvibez/gfx/core"
)

func pad(x float32, a bool) []app.GamepadState {
	p := []app.GamepadState{{Connected: true}}
	p[0].Axes[0] = x
	p[0].Buttons[app.PadA] = a
	return p
}

// route records a short run: walk right, jump twice (key and pad), push
// the stick, lose focus mid-hold, come back.
func route(t *testing.T) *Replay {
	t.Helper()
	rc := NewRecorder("test/route", 42, 60)
	inputs := map[uint64]action.Input{
		3:  {Keys: []app.KeyEvent{{Down: true, Rune: 'd'}}, Focused: true},
		20: {Keys: []app.KeyEvent{{Down: true, Rune: ' '}}, Focused: true},
		21: {Keys: []app.KeyEvent{{Rune: ' '}}, Focused: true},
		40: {Keys: []app.KeyEvent{{Rune: 'd'}}, Pads: pad(0.6, false), Focused: true},
		55: {Pads: pad(0.6, true), Focused: true},
		56: {Pads: pad(-1, false), Focused: true},
		70: {Keys: []app.KeyEvent{{Down: true, Rune: 'd'}}, Pads: pad(-1, false), Focused: true},
		80: {Pads: pad(-1, false), Focused: false},
		90: {Pads: pad(0, false), Focused: true},
	}
	var cur action.Input = action.Input{Focused: true}
	for tick := uint64(0); tick < 120; tick++ {
		in, ok := inputs[tick]
		if ok {
			cur = in
		} else {
			cur = action.Input{Pads: cur.Pads, Focused: cur.Focused}
		}
		if err := rc.Record(tick, cur); err != nil {
			t.Fatal(err)
		}
	}
	r, err := rc.Finish(120)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRecordWriteReadRoundTrip(t *testing.T) {
	r := route(t)
	if len(r.Records) != 9 {
		t.Fatalf("%d records, want 9 (ticks with nothing new store nothing)", len(r.Records))
	}
	var b bytes.Buffer
	if err := r.Write(&b); err != nil {
		t.Fatal(err)
	}
	first := bytes.Clone(b.Bytes())
	back, err := Read(&b)
	if err != nil {
		t.Fatalf("read back: %v\n%s", err, first)
	}
	if !reflect.DeepEqual(r, back) {
		t.Fatalf("round trip changed the replay:\n%+v\n%+v", r, back)
	}
	var b2 bytes.Buffer
	if err := back.Write(&b2); err != nil || !bytes.Equal(first, b2.Bytes()) {
		t.Fatalf("second write differs (%v)", err)
	}
}

func TestReadRejects(t *testing.T) {
	good := `{"version":1,"fixture":"f","seed":1,"tickHz":60,"length":10,"records":[{"tick":1},{"tick":4}]}`
	if _, err := Read(strings.NewReader(good)); err != nil {
		t.Fatalf("good file: %v", err)
	}
	cases := []struct {
		name, src string
		want      error
		mention   string
	}{
		{"future version", strings.Replace(good, `"version":1`, `"version":2`, 1), ErrVersion, "version 2"},
		{"no version", strings.Replace(good, `"version":1,`, ``, 1), ErrVersion, "version 0"},
		{"out of order", strings.Replace(good, `{"tick":4}`, `{"tick":0}`, 1), ErrOrder, "record 1 is tick 0, not after tick 1"},
		{"duplicate tick", strings.Replace(good, `{"tick":4}`, `{"tick":1}`, 1), ErrOrder, "not after tick 1"},
		{"past the end", strings.Replace(good, `{"tick":4}`, `{"tick":10}`, 1), ErrOrder, "past the run's 10 ticks"},
		{"no fixture", strings.Replace(good, `"fixture":"f"`, `"fixture":""`, 1), ErrHeader, "no fixture"},
		{"no tick rate", strings.Replace(good, `"tickHz":60`, `"tickHz":0`, 1), ErrHeader, "tick rate"},
		{"unknown field", strings.Replace(good, `"seed":1`, `"seed":1,"speed":3`, 1), nil, "unknown field"},
		{"not json", `version 1`, nil, "invalid character"},
	}
	for _, c := range cases {
		_, err := Read(strings.NewReader(c.src))
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		if c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if !strings.Contains(err.Error(), c.mention) {
			t.Errorf("%s: %q does not mention %q", c.name, err, c.mention)
		}
	}
	rc := NewRecorder("f", 0, 60)
	_ = rc.Record(5, action.Input{Focused: true})
	if err := rc.Record(5, action.Input{Focused: true}); !errors.Is(err, ErrOrder) {
		t.Errorf("recording tick 5 twice: %v", err)
	}
	if _, err := rc.Finish(5); err != nil {
		t.Errorf("empty recording: %v", err)
	}
}

// sim is a toy fixed-step simulation driven only by actions.
type sim struct {
	m       *action.Map
	x, v    float64
	jumps   int
	tick    uint64
	history []state
}

type state struct {
	tick  uint64
	x, v  float64
	jumps int
}

func newSim() *sim {
	m := action.NewMap()
	m.Bind("left", action.Rune('a'), action.PadAxis(0, -1))
	m.Bind("right", action.Rune('d'), action.PadAxis(0, +1))
	m.Bind("jump", action.Rune(' '), action.PadButton(app.PadA))
	return &sim{m: m}
}

func (s *sim) step(in action.Input, dt float64) {
	s.m.Update(in)
	s.v += (float64(s.m.Axis("left", "right"))*4 - s.v) * dt * 8
	s.x += s.v * dt
	if s.m.Pressed("jump") {
		s.jumps++
	}
	s.tick++
	if s.tick%10 == 0 {
		s.history = append(s.history, state{s.tick, s.x, s.v, s.jumps})
	}
}

// run plays the replay through a FixedStep fed by the given frame times,
// until every tick has run.
func run(t *testing.T, r *Replay, frames func(i int) time.Duration) *sim {
	t.Helper()
	clock := core.NewFixedStepHz(r.TickHz, 0)
	pl := r.Player()
	s := newSim()
	for i := 0; s.tick < r.Length; i++ {
		if i > 1_000_000 {
			t.Fatal("replay did not finish")
		}
		for n := clock.Advance(frames(i)); n > 0 && s.tick < r.Length; n-- {
			s.step(pl.Input(s.tick), clock.StepSeconds())
		}
	}
	return s
}

// The acceptance check: the same replay in two frame groupings reaches
// equal checkpoint state.
func TestSameReplayTwoFrameGroupings(t *testing.T) {
	r := route(t)
	a := run(t, r, func(int) time.Duration { return time.Second / 60 }) // one tick a frame
	rng := rand.New(rand.NewSource(7))
	b := run(t, r, func(int) time.Duration { // jittery frames, 0 to 7 ticks, under the cap
		return time.Duration(rng.Int63n(int64(7 * time.Second / 60)))
	})
	c := run(t, r, func(int) time.Duration { return time.Second / 240 }) // four frames a tick
	if len(a.history) != 12 {
		t.Fatalf("%d checkpoints, want 12", len(a.history))
	}
	if !reflect.DeepEqual(a.history, b.history) || !reflect.DeepEqual(a.history, c.history) {
		t.Fatalf("groupings diverged:\n%v\n%v\n%v", a.history, b.history, c.history)
	}
	// And the run did something: two jumps (key, pad), and focus loss
	// released the held d (x stops climbing from tick 80).
	last := a.history[len(a.history)-1]
	if last.jumps != 2 {
		t.Fatalf("jumps = %d, want 2", last.jumps)
	}
	if a.x == 0 {
		t.Fatal("the run never moved")
	}
}

// Pads and focus are snapshots that hold until the next record; a tick
// asked for twice restarts the player.
func TestPlayerSnapshots(t *testing.T) {
	r := route(t)
	pl := r.Player()
	if in := pl.Input(41); len(in.Pads) != 1 || in.Pads[0].Axes[0] != 0.6 || len(in.Keys) != 0 {
		t.Fatalf("tick 41: %+v", in)
	}
	if in := pl.Input(85); in.Focused {
		t.Fatal("tick 85 should be unfocused")
	}
	if in := pl.Input(90); !in.Focused || in.Pads[0].Axes[0] != 0 {
		t.Fatalf("tick 90: %+v", in)
	}
	if in := pl.Input(3); len(in.Keys) != 1 || in.Keys[0].Rune != 'd' || in.Pads != nil {
		t.Fatalf("restart at tick 3: %+v", in)
	}
}

func TestTickRateRange(t *testing.T) {
	for hz, ok := range map[int]bool{1: true, 60: true, 2_000_000_000: true, 2_000_000_001: false} {
		r := &Replay{Version: Version, Fixture: "f", TickHz: hz, Length: 1}
		if err := r.Validate(); (err == nil) != ok {
			t.Errorf("%d Hz: %v", hz, err)
		}
	}
}
