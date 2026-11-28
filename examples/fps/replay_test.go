//go:build linux || windows

package main

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app/replay"
)

// Roadmap G-03: the same replay played in two frame groupings reaches the
// same checkpoint state.
func TestFPSReplayFrameGroupings(t *testing.T) {
	rp, err := replay.Load("replay/plate.json")
	if err != nil {
		t.Fatal(err)
	}
	_, a, err := playReplay(rp, 10, oneTickFrames(rp.TickHz))
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(3))
	_, b, err := playReplay(rp, 10, func(int) time.Duration { // 0 to 6 ticks a frame, under the cap
		return time.Duration(rng.Int63n(int64(6 * time.Second / 60)))
	})
	if err != nil {
		t.Fatal(err)
	}
	_, c, err := playReplay(rp, 10, func(int) time.Duration { return time.Second / 144 }) // a 144 Hz display
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 28+1 { // ticks 10 to 280, then the end
		t.Fatalf("%d checkpoints, want 29", len(a))
	}
	if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
		for i := range a {
			if a[i] != b[i] || a[i] != c[i] {
				t.Fatalf("checkpoint %d diverged:\n%v\n%v\n%v", i, a[i], b[i], c[i])
			}
		}
	}
	end := a[len(a)-1]
	if end.Tick != 290 || !end.InZone || end.DoorUp < 0.99 {
		t.Fatalf("the plate walk did not open the door: %v", end)
	}
}

func TestFPSReplayWrongFixture(t *testing.T) {
	rp := &replay.Replay{Version: replay.Version, Fixture: "another/level", TickHz: 60, Length: 10}
	if _, _, err := playReplay(rp, 0, oneTickFrames(60)); err == nil || !strings.Contains(err.Error(), "another/level") {
		t.Fatalf("wrong fixture: %v", err)
	}
}
