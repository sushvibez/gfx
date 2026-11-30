//go:build linux || windows

package main

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/app/action"
	"github.com/sushvibez/gfx/content"
)

func shipped(t *testing.T) *route {
	t.Helper()
	r, err := loadRoute("run")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Roadmap G2-11: the replay reaches the finish with the expected score
// and position, the same every run, through every recorded state.
func TestReplayReachesFinish(t *testing.T) {
	r := shipped(t)
	g, err := r.play(0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !g.finished || g.score != 3 || g.deaths != 0 {
		t.Fatalf("end: %s (finished %v)", g.hud(), g.finished)
	}
	if x := g.player.Pos.X; x < 82 || x > 86 {
		t.Fatalf("finished at x %v, want by the flag (about 84)", x)
	}
	if n := r.checked(g.tick); n < 10 || n != len(r.states) {
		t.Fatalf("%d of %d states checked", n, len(r.states))
	}
	h, err := r.play(0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if h.player.Pos != g.player.Pos || h.tick != g.tick || h.score != g.score {
		t.Fatalf("a second replay differs: %v %d vs %v %d", h.player.Pos, h.tick, g.player.Pos, g.tick)
	}
}

// Falling into a gap returns the player to the last checkpoint reached:
// the start before it, the checkpoint after it.
func TestFallRespawnsAtCheckpoint(t *testing.T) {
	r := shipped(t)
	g, err := newGame(r.lv, nil)
	if err != nil {
		t.Fatal(err)
	}
	g.step(action.Input{Keys: []app.KeyEvent{{Down: true, Rune: 'd'}}, Focused: true})
	for i := 0; i < 600 && g.deaths == 0; i++ { // never jumps: falls in the first gap
		g.step(action.Input{Focused: true})
	}
	if g.deaths != 1 || g.respawn != g.start {
		t.Fatalf("first fall: deaths %d respawn %v, want 1 and the start %v", g.deaths, g.respawn, g.start)
	}
	h, err := r.play(340, nil, nil) // past the checkpoint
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

// Roadmap G2-12: a deliberate change to the level under the replay — a
// wall in the path, the checkpoint taken out, a coin taken out — is
// caught by the state assertions, at a tick, naming what differs.
func TestStatesCatchLevelChange(t *testing.T) {
	edit := func(f func(rows []string) []string) *route {
		r := shipped(t)
		lv := *r.lv
		lv.Rows = f(append([]string(nil), lv.Rows...))
		r.lv = &lv
		return r
	}
	set := func(rows []string, ch, with byte, nth int) []string {
		for i, row := range rows {
			for x := 0; x < len(row); x++ {
				if row[x] == ch {
					if nth == 0 {
						rows[i] = row[:x] + string(with) + row[x+1:]
						return rows
					}
					nth--
				}
			}
		}
		t.Fatalf("no %q in the level", ch)
		return nil
	}
	cases := []struct {
		name string
		r    *route
		want string
	}{
		{"wall in the path", edit(func(rows []string) []string {
			rows[7] = rows[7][:16] + "#" + rows[7][17:] // on the floor, before the first gap
			return rows
		}), "x "},
		{"checkpoint removed", edit(func(rows []string) []string { return set(rows, 'C', ' ', 0) }), "checkpoint x"},
		{"coins removed", edit(func(rows []string) []string {
			for i := range rows {
				rows[i] = strings.ReplaceAll(rows[i], "c", " ")
			}
			return rows
		}), "score"},
	}
	for _, c := range cases {
		_, err := c.r.play(0, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "tick ") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want a state failure naming %q", c.name, err, c.want)
		}
	}
}

// Roadmap G2-12: the tilemap and collision work of the route is recorded
// per tick, the same on every run.
func TestRouteWorkStats(t *testing.T) {
	r := shipped(t)
	run := func() []tickWork {
		var w []tickWork
		if _, err := r.play(0, nil, func(g *game, tw tickWork) {
			if !g.finished { // a finished game simulates nothing
				w = append(w, tw)
			}
		}); err != nil {
			t.Fatal(err)
		}
		return w
	}
	a := run()
	if len(a) < 800 {
		t.Fatalf("%d ticks of work before the finish", len(a))
	}
	rebuilt := 0
	for _, w := range a {
		if w.VisibleChunks == 0 || w.VisibleTiles == 0 || w.Queries == 0 || w.Tests == 0 || w.AreaTests == 0 {
			t.Fatalf("tick %d recorded no work: %+v", w.Tick, w)
		}
		rebuilt += w.Rebuilt
	}
	if rebuilt == 0 || rebuilt > 20 {
		t.Fatalf("%d chunk rebuilds over the route: each chunk should be built once", rebuilt)
	}
	if b := run(); !reflect.DeepEqual(a, b) {
		t.Fatal("the work differs between two runs")
	}
}

// A checkpoint frame renders from the generated art alone (GPU; skips
// without wgpu-native): the runner's blue and the coins' gold are on it.
func TestRenderCheckpoint(t *testing.T) {
	out := filepath.Join(t.TempDir(), "shot.png")
	if err := screenshot(shipped(t), 330, out); err != nil {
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

// Roadmap G2-12: the level cooked and packaged runs the same replay from
// a clean directory, reading its level and route from the package; a
// package missing its level does not start.
func TestPackagedRouteRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("cooks, builds and packages")
	}
	tmp := t.TempDir()
	cooked := filepath.Join(tmp, "cooked")
	m, err := content.Cook("content", cooked, content.Options{NoMetaWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Entries) != 4 {
		t.Fatalf("cooked %d assets, want the two levels, route and states", len(m.Entries))
	}
	examples, _ := filepath.Abs("..")
	pkg := filepath.Join(tmp, "pkg")
	cmd := exec.Command("go", "run", "github.com/sushvibez/gfx/script/cmd/package",
		"-name", "platformer", "-pkg", "./platformer", "-module", examples, "-cooked", cooked, "-o", pkg)
	cmd.Dir = examples
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("package: %v\n%s", err, out)
	}
	launch := func() (string, error) {
		clean := filepath.Join(t.TempDir(), "shipped")
		cp := exec.Command("cp", "-r", pkg, clean)
		if out, err := cp.CombinedOutput(); err != nil {
			t.Fatalf("copy: %v %s", err, out)
		}
		exe := filepath.Join(clean, "bin", "platformer")
		if runtime.GOOS == "windows" {
			exe += ".exe"
		}
		run := exec.Command(exe, "-replay", "run")
		run.Dir, run.Env = t.TempDir(), []string{}
		var out bytes.Buffer
		run.Stdout, run.Stderr = &out, &out
		err := run.Run()
		return out.String(), err
	}
	out, err := launch()
	if err != nil || !strings.Contains(out, "tick 883") || !strings.Contains(out, "FINISHED") ||
		!strings.Contains(out, "15 states ok") || !strings.Contains(out, "from the package in") {
		t.Fatalf("packaged replay: %v\n%s", err, out)
	}
	// Saves from the installed game (roadmap G-16): the version-1 fixture
	// loads into its checkpoint, is written back at version 2 crash-safely,
	// and that loads the same.
	fixture, _ := filepath.Abs("testdata/save-v1.json")
	saved := filepath.Join(t.TempDir(), "slot.save")
	exe := filepath.Join(pkg, "bin", "platformer")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	for i, args := range [][]string{{"-load", fixture, "-save", saved}, {"-load", saved}} {
		run := exec.Command(exe, args...)
		run.Dir, run.Env = t.TempDir(), []string{}
		out, err := run.CombinedOutput()
		want := "level level2.json score 2 falls 0 coins left 3 at (15.500, 3.451)"
		if err != nil || !strings.Contains(string(out), want) || !strings.Contains(string(out), fmt.Sprintf("save version %d", i+1)) {
			t.Fatalf("packaged %v: %v\n%s", args, err, out)
		}
	}
	level := filepath.Join(pkg, "data", content.PathID("level.json").String())
	if err := os.RemoveAll(level); err != nil {
		t.Fatal(err)
	}
	out, err = launch()
	if err == nil || !strings.Contains(out, "missing") || !strings.Contains(out, "level.json") {
		t.Fatalf("package without its level: %v\n%s", err, out)
	}
}
