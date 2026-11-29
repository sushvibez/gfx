//go:build linux || windows || js

package main

import (
	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/app/action"
	"github.com/sushvibez/gfx/app/replay"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/physics/p2"
)

// recordAutopilot plays the level with a simple bot (hold right; jump
// when a wall or a gap is just ahead, or a coin is above) and records its
// input as a replay — how content/run.json was made. The bot only presses
// keys; the run itself is the game's.
func recordAutopilot(path string) error {
	d, err := openData()
	if err != nil {
		return err
	}
	lb, err := d.read("level.json")
	if err != nil {
		return err
	}
	lv, err := parseLevel(lb)
	if err != nil {
		return err
	}
	g, err := newGame(lv, nil)
	if err != nil {
		return err
	}
	rc := replay.NewRecorder(fixture, 0, tickHz)
	right := []app.KeyEvent{{Down: true, Rune: 'd'}}
	held := false
	for g.tick < 60*30 && !g.finished {
		var keys []app.KeyEvent
		if !held {
			keys, held = right, true
		}
		p := g.player.Pos
		ahead := func(dx, dy float32) bool {
			hit := false
			g.world.OverlapPoint(core.V2(p.X+dx, p.Y+dy), 1, func(p2.BodyID) { hit = true })
			return hit
		}
		wall := ahead(0.9, 0)
		gap := g.player.OnGround && !ahead(1.2, -1.0) && !ahead(0.6, -1.0)
		if g.player.OnGround && (wall || gap) {
			keys = append(keys, app.KeyEvent{Down: true, Rune: ' '}, app.KeyEvent{Rune: ' '})
		}
		in := action.Input{Keys: keys, Focused: true}
		if err := rc.Record(g.tick, in); err != nil {
			return err
		}
		g.step(in)
	}
	rp, err := rc.Finish(g.tick + 30)
	if err != nil {
		return err
	}
	return rp.Save(path)
}
