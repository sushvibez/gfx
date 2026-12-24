//go:build linux || windows

package main

import (
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chewxy/math32"
)

// Roadmap G-05: the benchmark route replays from the repository alone,
// reaches each named checkpoint in the state it describes, and does so
// identically whatever the frame grouping.
func TestBenchRoute(t *testing.T) {
	rp, cps, err := loadBenchRoute("replay")
	if err != nil {
		t.Fatal(err)
	}
	a, err := playBench(rp, cps, oneTickFrames(rp.TickHz), nil)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(5))
	b, err := playBench(rp, cps, func(int) time.Duration { return time.Duration(rng.Int63n(int64(5 * time.Second / 60))) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != len(cps) || !reflect.DeepEqual(a, b) {
		t.Fatalf("checkpoints differ between frame groupings or are missing:\n%v\n%v", a, b)
	}
	at := map[string]benchState{}
	for _, s := range a {
		at[s.Name] = s
	}
	check := func(name string, ok bool, why string) {
		if !ok {
			t.Errorf("%s: %s (%v)", name, why, at[name])
		}
	}
	check("corridor-indoor", at["corridor-indoor"].Indoor, "should be indoors")
	check("plate-door-opening", at["plate-door-opening"].InZone && at["plate-door-opening"].DoorUp > 0.5, "should be on the plate with the door rising")
	check("doorway-last-shade", at["doorway-last-shade"].Indoor && at["doorway-last-shade"].DoorUp == 1, "should be indoors at the open door")
	check("doorway-into-sun", !at["doorway-into-sun"].Indoor && at["doorway-into-sun"].Pos.Z > roofEndZ, "should be outdoors past the roof")
	check("yard-props", !at["yard-props"].Indoor && at["yard-props"].Pos.Z > yardStart, "should be in the yard")
	check("yard-turned-hud", math32.Abs(at["yard-turned-hud"].Yaw-math32.Pi/2) < 0.01, "should face +x")
	check("jump-airborne", !at["jump-airborne"].OnGround && at["jump-airborne"].Pos.Y > 1.2, "should be in the air")
}

// The generated level is deterministic and carries its repeated props.
func TestBenchLevelGenerated(t *testing.T) {
	src, _ := levelSource()
	a, b := benchLevelGML(src), benchLevelGML(src)
	if a != b {
		t.Fatal("the bench level is not deterministic")
	}
	if n := strings.Count(a, "Cylinder {") + strings.Count(a, "Box {") - strings.Count(src, "Cylinder {") - strings.Count(src, "Box {"); n != 2+48 {
		t.Fatalf("%d generated solids, want the roof, the yard floor and 48 props", n)
	}
	if _, err := levelFor(benchFixture); err != nil {
		t.Fatal(err)
	}
}

// A rendered run (needs wgpu-native; skips without it) reaches the same
// checkpoints, writes one frame per checkpoint and a trace.
//
// At the 5 s line and not marked long (3.5 to 5.6 s in eleven runs of the
// package, 2026-12-23, their median 4.7): it is what keeps the rendered
// bench in the regression bucket, now that
// TestReviewG05CheckpointCapturesAreDecodable is long.
func TestBenchRendered(t *testing.T) {
	dir := t.TempDir()
	if err := runBench("replay", filepath.Join(dir, "trace.jsonl"), filepath.Join(dir, "shots"), "test"); err != nil {
		if strings.Contains(err.Error(), "wgpu") || strings.Contains(err.Error(), "adapter") || strings.Contains(err.Error(), "load") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	shots, _ := filepath.Glob(filepath.Join(dir, "shots", "*.png"))
	if len(shots) != 7 {
		t.Fatalf("%d checkpoint frames, want 7", len(shots))
	}
	if st, err := os.Stat(filepath.Join(dir, "trace.jsonl")); err != nil || st.Size() == 0 {
		t.Fatalf("trace: %v", err)
	}
}
