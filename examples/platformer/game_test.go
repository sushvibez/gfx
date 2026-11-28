//go:build linux || windows

package main

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/app/action"
)

// Roadmap G2-11: the replay reaches the finish with the expected score
// and position, the same every run.
func TestReplayReachesFinish(t *testing.T) {
	run := func() *game {
		g, err := playReplay("replay/run.json", 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	g := run()
	if !g.finished || g.score != 3 || g.deaths != 0 {
		t.Fatalf("end: %s (finished %v)", g.hud(), g.finished)
	}
	if x := g.player.Pos.X; x < 82 || x > 86 {
		t.Fatalf("finished at x %v, want by the flag (about 84)", x)
	}
	h := run()
	if h.player.Pos != g.player.Pos || h.tick != g.tick || h.score != g.score {
		t.Fatalf("a second replay differs: %v %d vs %v %d", h.player.Pos, h.tick, g.player.Pos, g.tick)
	}
}

// Falling into a gap returns the player to the last checkpoint reached:
// the start before it, the checkpoint after it.
func TestFallRespawnsAtCheckpoint(t *testing.T) {
	g, err := newGame(nil)
	if err != nil {
		t.Fatal(err)
	}
	right := action.Input{Keys: []app.KeyEvent{{Down: true, Rune: 'd'}}, Focused: true}
	g.step(right)
	for i := 0; i < 600 && g.deaths == 0; i++ { // never jumps: falls in the first gap
		g.step(action.Input{Focused: true})
	}
	if g.deaths != 1 || g.respawn != g.start {
		t.Fatalf("first fall: deaths %d respawn %v, want 1 and the start %v", g.deaths, g.respawn, g.start)
	}
	// Ride the recorded run past the checkpoint, then stop jumping.
	h, err := playReplay("replay/run.json", 340, nil)
	if err != nil {
		t.Fatal(err)
	}
	if h.respawn == h.start {
		t.Fatalf("tick 340 has not reached the checkpoint (x %v)", h.player.Pos.X)
	}
	cp := h.respawn
	for i := 0; i < 600 && h.deaths == 0; i++ {
		h.step(action.Input{Focused: true}) // the d held by the replay stays held
	}
	if h.deaths != 1 || h.player.Pos.Sub(cp).Length() > 0.5 {
		t.Fatalf("second fall: deaths %d at %v, want back at the checkpoint %v", h.deaths, h.player.Pos, cp)
	}
}

// A checkpoint frame renders from the generated art alone (GPU; skips
// without wgpu-native): the runner's blue and the coins' gold are on it.
func TestRenderCheckpoint(t *testing.T) {
	out := filepath.Join(t.TempDir(), "shot.png")
	if err := screenshot("replay/run.json", 330, out); err != nil {
		if strings.Contains(err.Error(), "wgpu") || strings.Contains(err.Error(), "adapter") || strings.Contains(err.Error(), "load") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	var runner, gold int
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			r, g, bl = r>>8, g>>8, bl>>8
			if r < 100 && g > 120 && g < 160 && bl > 200 {
				runner++
			}
			if r > 230 && g > 190 && bl < 100 {
				gold++
			}
		}
	}
	if runner < 100 || gold < 100 {
		t.Fatalf("runner pixels %d, gold pixels %d", runner, gold)
	}
}
