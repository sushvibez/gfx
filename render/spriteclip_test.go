package render

import (
	"reflect"
	"testing"
	"time"
)

func clip(t *testing.T, loop bool) *Clip {
	t.Helper()
	a := NewAtlas(nil, 64, 16)
	r := func(i int) AtlasRegion { x, _ := a.Add(string(rune('a'+i)), i*16, 0, 16, 16); return x }
	ms := time.Millisecond
	c, err := NewClip(loop,
		ClipFrame{Region: r(0), Dur: 100 * ms, Event: "lift"},
		ClipFrame{Region: r(1), Dur: 50 * ms},
		ClipFrame{Region: r(2), Dur: 100 * ms, Event: "step"},
		ClipFrame{Region: r(3), Dur: 50 * ms, Event: "land"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func names(ev []ClipEvent) []string {
	var out []string
	for _, e := range ev {
		out = append(out, e.Name)
	}
	return out
}

// Exact boundaries choose the new frame.
func TestClipBoundaries(t *testing.T) {
	ms := time.Millisecond
	for _, c := range []struct {
		at    time.Duration
		frame int
	}{{0, 0}, {99 * ms, 0}, {100 * ms, 1}, {149 * ms, 1}, {150 * ms, 2}, {250 * ms, 3}, {299 * ms, 3}, {300 * ms, 0}, {400 * ms, 1}} {
		p := NewClipPlayer(clip(t, true))
		p.Advance(c.at, nil)
		if p.Frame() != c.frame {
			t.Errorf("at %v: frame %d, want %d", c.at, p.Frame(), c.frame)
		}
		// The same time reached in 1 ms steps lands on the same frame.
		q := NewClipPlayer(clip(t, true))
		for d := time.Duration(0); d < c.at; d += ms {
			q.Advance(ms, nil)
		}
		if q.Frame() != c.frame {
			t.Errorf("at %v in 1 ms steps: frame %d, want %d", c.at, q.Frame(), c.frame)
		}
	}
}

// A large step fires every passed frame's event once, in order; small
// steps fire the same sequence.
func TestClipEventsInOrder(t *testing.T) {
	ms := time.Millisecond
	p := NewClipPlayer(clip(t, true))
	got := names(p.Advance(700*ms, nil)) // two cycles and 100 ms: back in frame 1
	want := []string{"lift", "step", "land", "lift", "step", "land", "lift"}
	if !reflect.DeepEqual(got, want) || p.Frame() != 1 {
		t.Fatalf("700 ms step: %v (frame %d), want %v (frame 1)", got, p.Frame(), want)
	}
	q := NewClipPlayer(clip(t, true))
	var small []ClipEvent
	for i := 0; i < 70; i++ {
		small = q.Advance(10*ms, small)
	}
	if !reflect.DeepEqual(names(small), want) {
		t.Fatalf("10 ms steps: %v, want %v", names(small), want)
	}
	// An Advance of zero fires frame 0's entry once and then nothing.
	r := NewClipPlayer(clip(t, true))
	if got := names(r.Advance(0, nil)); !reflect.DeepEqual(got, []string{"lift"}) {
		t.Fatalf("first zero advance: %v", got)
	}
	if got := r.Advance(0, nil); len(got) != 0 {
		t.Fatalf("second zero advance fired %v", got)
	}
	// A huge step delivers every entry, as the same time in small steps
	// does, and lands on the same frame.
	h := NewClipPlayer(clip(t, true))
	ev := h.Advance(time.Hour+100*ms, nil)
	g := NewClipPlayer(clip(t, true))
	var small2 []ClipEvent
	for i := 0; i < 3600; i++ {
		small2 = g.Advance(time.Second, small2)
	}
	small2 = g.Advance(100*ms, small2)
	if !reflect.DeepEqual(ev, small2) || h.Frame() != g.Frame() || h.Frame() != 1 {
		t.Fatalf("an hour: %d events (small steps %d), frame %d (%d)", len(ev), len(small2), h.Frame(), g.Frame())
	}
}

// A clip that does not loop stops on its last frame, Done, and fires its
// last event once.
func TestClipNonLoopingEnd(t *testing.T) {
	ms := time.Millisecond
	p := NewClipPlayer(clip(t, false))
	got := names(p.Advance(1000*ms, nil))
	if !reflect.DeepEqual(got, []string{"lift", "step", "land"}) || p.Frame() != 3 || !p.Done() || p.Playing() {
		t.Fatalf("past the end: %v frame %d done %v", got, p.Frame(), p.Done())
	}
	if got := p.Advance(500*ms, nil); len(got) != 0 || p.Frame() != 3 {
		t.Fatalf("after the end: %v frame %d", got, p.Frame())
	}
	// Exactly at the end is done too; just before is not.
	q := NewClipPlayer(clip(t, false))
	q.Advance(299*ms, nil)
	if q.Done() || q.Frame() != 3 {
		t.Fatalf("1 ms before the end: done %v frame %d", q.Done(), q.Frame())
	}
	q.Advance(ms, nil)
	if !q.Done() || q.Frame() != 3 {
		t.Fatalf("at the end: done %v frame %d", q.Done(), q.Frame())
	}
	// Reset plays again from the start and fires frame 0 again.
	q.Reset()
	if got := names(q.Advance(0, nil)); !reflect.DeepEqual(got, []string{"lift"}) || q.Done() {
		t.Fatalf("after Reset: %v done %v", got, q.Done())
	}
}

func TestClipPauseAndValidation(t *testing.T) {
	ms := time.Millisecond
	p := NewClipPlayer(clip(t, true))
	p.Advance(120*ms, nil)
	p.Pause()
	if got := p.Advance(500*ms, nil); len(got) != 0 || p.Frame() != 1 || p.Playing() {
		t.Fatalf("paused: %v frame %d", got, p.Frame())
	}
	p.Play()
	if got := names(p.Advance(30*ms, nil)); !reflect.DeepEqual(got, []string{"step"}) || p.Frame() != 2 {
		t.Fatalf("resumed: %v frame %d (120 + 30 = 150 ms is frame 2)", got, p.Frame())
	}
	if p.Region().X != 32 {
		t.Fatalf("frame 2's region at x %d", p.Region().X)
	}
	if _, err := NewClip(true); err == nil {
		t.Error("an empty clip was accepted")
	}
	if _, err := NewClip(true, ClipFrame{Dur: 0}); err == nil {
		t.Error("a zero-length frame was accepted")
	}
}
