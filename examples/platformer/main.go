//go:build linux || windows || js

// Platformer is the 2D vertical slice (roadmap G2-11): a side-scroller
// built only from the framework's 2D pieces — a tilemap with baked
// collision (scene2d), one-way platforms and a swept character (p2),
// overlap areas for coins, a checkpoint and the finish, an animated
// sprite (render.Clip), layered sprites and a following camera, a HUD,
// input through an action map, at fixed ticks. Its art is generated.
//
//	go run ./platformer                                   # play: A/D or arrows, Space jump, S drop through
//	go run ./platformer -replay platformer/replay/run.json  # replay to the finish, print the result
//	go run ./platformer -replay platformer/replay/run.json -screenshot out.png [-at 300]
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/app/action"
	"github.com/sushvibez/gfx/app/replay"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui/shell"
)

const fixture = "examples/platformer/level"

func main() {
	replayPath := flag.String("replay", "", "play a tick replay to its end and print the result (no window)")
	shot := flag.String("screenshot", "", "with -replay: render a frame to this PNG")
	at := flag.Uint64("at", 0, "with -screenshot: the tick to capture (0: the end)")
	record := flag.String("record", "", "record the autopilot's run to this replay file (development)")
	frames := flag.Int("frames", 0, "exit after N frames (0 = until closed)")
	flag.Parse()
	var err error
	switch {
	case *record != "":
		err = recordAutopilot(*record)
	case *replayPath != "":
		var g *game
		if g, err = playReplay(*replayPath, *at, nil); err == nil {
			fmt.Printf("replay %s: tick %d  %s\n", *replayPath, g.tick, g.hud())
			if *shot != "" {
				err = screenshot(*replayPath, *at, *shot)
			}
		}
	default:
		err = play(*frames)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "platformer:", err)
		os.Exit(1)
	}
}

// playReplay runs a replay on the simulation alone, stopping after tick
// stop (0: the replay's end); each is called after every tick.
func playReplay(path string, stop uint64, each func(*game)) (*game, error) {
	rp, err := replay.Load(path)
	if err != nil {
		return nil, err
	}
	if rp.Fixture != fixture || rp.TickHz != tickHz {
		return nil, fmt.Errorf("replay is for %s at %d Hz, this is %s at %d Hz", rp.Fixture, rp.TickHz, fixture, tickHz)
	}
	return runSim(rp, stop, nil, each)
}

func runSim(rp *replay.Replay, stop uint64, regions *atlasRegions, each func(*game)) (*game, error) {
	g, err := newGame(regions)
	if err != nil {
		return nil, err
	}
	end := rp.Length
	if stop > 0 && stop < end {
		end = stop
	}
	pl := rp.Player()
	for g.tick < end {
		g.step(pl.Input(g.tick))
		if each != nil {
			each(g)
		}
	}
	return g, nil
}

// play is the interactive game in a window: a fixed-step clock under the
// frame loop, the shell's raw events through the action map.
func play(maxFrames int) error {
	clock := core.NewFixedStepHz(tickHz, 0)
	var g *game
	var v *view
	var err error
	last := time.Now()
	return shell.RunGame(shell.Options{Title: "platformer", Width: 960, Height: 540, MaxFrames: maxFrames}, func(f *shell.Frame) bool {
		if v == nil {
			regions, e := makeAtlas(f.G)
			if e != nil {
				err = e
				return false
			}
			if g, e = newGame(regions); e != nil {
				err = e
				return false
			}
			v = newView(g, regions, f.G, f.Font)
		}
		now := time.Now()
		keys := f.In.Events()
		pads := app.Gamepads()
		in := action.Input{Keys: keys, Pads: pads[:], Focused: true}
		for n := clock.Advance(now.Sub(last)); n > 0; n-- {
			g.step(in)
			in.Keys = nil // a frame's events belong to its first tick
		}
		last = now
		v.draw(f.G, float32(f.W), float32(f.H))
		return err == nil
	})
}
