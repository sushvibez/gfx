package render

import (
	"math"
	"testing"
	"time"
)

func TestReviewG203LargeLoopDeliversEveryEntry(t *testing.T) {
	c, err := NewClip(true, ClipFrame{Dur: time.Nanosecond, Event: "step"})
	if err != nil {
		t.Fatal(err)
	}
	p := NewClipPlayer(c)
	const crossed = 4097
	got := p.Advance(crossed*time.Nanosecond, nil)
	if len(got) != crossed+1 {
		t.Fatalf("emitted %d entries, want the initial entry and %d crossings", len(got), crossed)
	}
}

func TestReviewG203RejectsUnrepresentableClipTotal(t *testing.T) {
	clip, err := NewClip(false, ClipFrame{Dur: math.MaxInt64}, ClipFrame{Dur: time.Nanosecond})
	if err == nil || clip != nil {
		t.Fatalf("accepted overflowing clip total: clip=%+v err=%v", clip, err)
	}
}
