//go:build linux || windows || js

// Platformer is the 2D vertical slice (roadmap G2-11, G2-12): a
// side-scroller built only from the framework's 2D pieces — a tilemap
// with baked collision (scene2d), one-way platforms and a swept
// character (p2), overlap areas for coins, a checkpoint and the finish,
// an animated sprite (render.Clip), layered sprites and a following
// camera, a HUD, input through an action map, at fixed ticks. Its art is
// generated; its level and recorded route are content (content/), cooked
// and packaged like a shipped game's.
//
//	go run ./platformer                          # play: A/D or arrows, Space jump, S drop through
//	go run ./platformer -replay run              # the shipped route to the finish, its states checked
//	go run ./platformer -replay run -screenshot out.png [-at 300]
//	go run ./platformer -replay run -stats work.jsonl [-trace frames.jsonl]
//
// Packaged (see TestPackagedRouteRuns): cook content/, then
// script/cmd/package; the packaged binary reads its level and route from
// the package and refuses to start if any of it is missing.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/app/action"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui/shell"
)

const fixture = "examples/platformer/level"

func main() {
	replaySpec := flag.String("replay", "", `play a route to its end and print the result (no window): "run" or a replay file`)
	shot := flag.String("screenshot", "", "with -replay: render a frame to this PNG")
	at := flag.Uint64("at", 0, "with -screenshot: the tick to capture (0: the end)")
	stats := flag.String("stats", "", "with -replay: write each tick's tilemap and collision work to this JSONL file")
	trace := flag.String("trace", "", "with -replay: render every tick offscreen and write a frame trace (JSONL)")
	record := flag.String("record", "", "record the autopilot's run to this replay file (development)")
	recordStates := flag.String("record-states", "", "with -replay: write the route's states to this file (development)")
	frames := flag.Int("frames", 0, "exit after N frames (0 = until closed)")
	load := flag.String("load", "", "load a campaign save (any version this build reads) and print where it stands (no window)")
	save := flag.String("save", "", "with -load: write the loaded campaign to this save file (current version, crash-safe)")
	flag.Parse()
	var err error
	switch {
	case *load != "":
		err = loadCmd(*load, *save)
	case *record != "":
		err = recordAutopilot(*record)
	case *replaySpec != "":
		err = replayCmd(*replaySpec, *at, *shot, *stats, *trace, *recordStates)
	default:
		err = play(*frames)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "platformer:", err)
		os.Exit(1)
	}
}

// loadCmd loads a save and describes it; with out, writes it back at the
// current version.
func loadCmd(path, out string) error {
	d, err := openData()
	if err != nil {
		return err
	}
	c, used, ver, err := readSave(path, d.read, nil)
	if err != nil {
		return err
	}
	fmt.Printf("loaded %s (save version %d): %s\n", filepath.Base(used), ver, c.describe())
	if out != "" {
		if err := c.writeSave(out); err != nil {
			return err
		}
		fmt.Printf("saved %s (version %d)\n", filepath.Base(out), saveFormat.Version)
	}
	return nil
}

func replayCmd(spec string, at uint64, shot, stats, trace, recStates string) error {
	r, err := loadRoute(spec)
	if err != nil {
		return err
	}
	if recStates != "" {
		return r.recordStates(recStates)
	}
	var work []tickWork
	var each func(*game, tickWork)
	if stats != "" {
		each = func(_ *game, w tickWork) { work = append(work, w) }
	}
	stop := at
	if shot == "" {
		stop = 0
	}
	g, err := r.play(stop, nil, each)
	if err != nil {
		return err
	}
	fmt.Printf("replay %s: tick %d  %s  (%d states ok; level from %s)\n", spec, g.tick, g.hud(), r.checked(g.tick), r.from)
	if stats != "" {
		if err := writeWork(stats, work); err != nil {
			return err
		}
	}
	if trace != "" {
		if err := traceRoute(r, trace); err != nil {
			return err
		}
	}
	if shot != "" {
		return screenshot(r, at, shot)
	}
	return nil
}

// writeWork writes the per-tick work and prints its peaks and means.
func writeWork(path string, work []tickWork) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	var maxTiles, maxTests, sumTiles, sumTests, rebuilt int
	for _, w := range work {
		enc.Encode(w)
		maxTiles, maxTests = max(maxTiles, w.VisibleTiles), max(maxTests, w.Tests+w.AreaTests)
		sumTiles += w.VisibleTiles
		sumTests += w.Tests + w.AreaTests
		rebuilt += w.Rebuilt
	}
	if err := f.Close(); err != nil {
		return err
	}
	n := max(len(work), 1)
	fmt.Printf("stats %s: %d ticks; visible tiles mean %d max %d; chunk rebuilds %d; collision tests per tick mean %d max %d\n",
		path, len(work), sumTiles/n, maxTiles, rebuilt, sumTests/n, maxTests)
	return nil
}

// play is the interactive game in a window: a fixed-step clock under the
// frame loop, the shell's raw events through the action map.
func play(maxFrames int) error {
	d, err := openData()
	if err != nil {
		return err
	}
	clock := core.NewFixedStepHz(tickHz, 0)
	var c *campaign
	var regions *atlasRegions
	var v *view
	last := time.Now()
	return shell.RunGame(shell.Options{Title: "platformer", Width: 960, Height: 540, MaxFrames: maxFrames}, func(f *shell.Frame) bool {
		if c == nil {
			var e error
			if regions, e = makeAtlas(f.G); e != nil {
				err = e
				return false
			}
			if c, e = newCampaign(d.read, regions, "level.json"); e != nil {
				err = e
				return false
			}
		}
		if v == nil || v.g != c.g { // a new level: a view of it
			v = newView(c.g, regions, f.G, f.Font)
		}
		now := time.Now()
		pads := app.Gamepads()
		in := action.Input{Keys: f.In.Events(), Pads: pads[:], Focused: true}
		for n := clock.Advance(now.Sub(last)); n > 0; n-- {
			if e := c.step(in); e != nil {
				err = e
				return false
			}
			in.Keys = nil // a frame's events belong to its first tick
		}
		last = now
		v.draw(f.G, float32(f.W), float32(f.H))
		return err == nil
	})
}
