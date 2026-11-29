//go:build linux || windows || js

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"

	"github.com/sushvibez/gfx/app/replay"
	"github.com/sushvibez/gfx/physics/p2"
	"github.com/sushvibez/gfx/scene/scene2d"
)

// A route is a replay over a level with the states it must pass through
// (roadmap G2-12): the replay is only input, so a change to the level —
// a wall moved into the path, a checkpoint taken out — would quietly
// produce a different run; the state assertions catch it at the first
// tick that differs.
type route struct {
	name   string
	lv     *level
	rp     *replay.Replay
	states []state
	from   string // where the level and route were read from
}

// state is what the game looks like at a tick.
type state struct {
	Tick     uint64  `json:"tick"`
	X        float32 `json:"x"`
	Y        float32 `json:"y"`
	Score    int     `json:"score"`
	Falls    int     `json:"falls"`
	RespawnX float32 `json:"respawnX"`
	Finished bool    `json:"finished"`
}

// stateEvery is how often recorded states are kept (and the last tick).
const stateEvery = 60

// The baseline profile: the frame the stats and traces are taken at.
const shotW, shotH = 960, 540

func round2(v float32) float32 { return float32(math.Round(float64(v)*100) / 100) }

func snapshot(g *game) state {
	return state{Tick: g.tick, X: round2(g.player.Pos.X), Y: round2(g.player.Pos.Y), Score: g.score, Falls: g.deaths,
		RespawnX: round2(g.respawn.X), Finished: g.finished}
}

// differs names the first field of got that does not match want.
func (want state) differs(got state) string {
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) <= 0.02 }
	switch {
	case !near(got.X, want.X):
		return fmt.Sprintf("x %.2f, want %.2f", got.X, want.X)
	case !near(got.Y, want.Y):
		return fmt.Sprintf("y %.2f, want %.2f", got.Y, want.Y)
	case got.Score != want.Score:
		return fmt.Sprintf("score %d, want %d", got.Score, want.Score)
	case got.Falls != want.Falls:
		return fmt.Sprintf("falls %d, want %d", got.Falls, want.Falls)
	case !near(got.RespawnX, want.RespawnX):
		return fmt.Sprintf("checkpoint x %.2f, want %.2f", got.RespawnX, want.RespawnX)
	case got.Finished != want.Finished:
		return fmt.Sprintf("finished %v, want %v", got.Finished, want.Finished)
	}
	return ""
}

// loadRoute reads the level and a replay: "run" is the shipped route
// (content/run.json and its states); anything else is a replay file,
// with PATH.states.json beside it when there is one.
func loadRoute(spec string) (*route, error) {
	d, err := openData()
	if err != nil {
		return nil, err
	}
	lb, err := d.read("level.json")
	if err != nil {
		return nil, err
	}
	lv, err := parseLevel(lb)
	if err != nil {
		return nil, err
	}
	r := &route{name: spec, lv: lv, from: "the embedded source content"}
	if d.packaged != "" {
		r.from = "the package in " + d.packaged
	}
	var rb, sb []byte
	if spec == "run" {
		if rb, err = d.read("run.json"); err != nil {
			return nil, err
		}
		sb, _ = d.read("run.states.json")
	} else {
		if rb, err = os.ReadFile(spec); err != nil {
			return nil, err
		}
		sb, _ = os.ReadFile(strings.TrimSuffix(spec, ".json") + ".states.json")
	}
	if r.rp, err = replay.Read(bytes.NewReader(rb)); err != nil {
		return nil, err
	}
	if r.rp.Fixture != fixture || r.rp.TickHz != tickHz {
		return nil, fmt.Errorf("replay is for %s at %d Hz, this is %s at %d Hz", r.rp.Fixture, r.rp.TickHz, fixture, tickHz)
	}
	if sb != nil {
		if err := json.Unmarshal(sb, &r.states); err != nil {
			return nil, fmt.Errorf("%s states: %w", spec, err)
		}
	}
	return r, nil
}

// tickWork is one tick's measured work: what the camera sees of the
// tilemap and what collision cost.
type tickWork struct {
	Tick          uint64 `json:"tick"`
	VisibleChunks int    `json:"visibleChunks"`
	VisibleTiles  int    `json:"visibleTiles"`
	Rebuilt       int    `json:"rebuiltChunks"`
	Queries       int    `json:"queries"`
	Tests         int    `json:"bodyTests"`
	AreaTests     int    `json:"areaTests"`
}

// play runs the route on the simulation, stopping after tick stop (0:
// its end), checking every recorded state on the way; each, when given,
// sees the game after every tick with that tick's work.
func (r *route) play(stop uint64, regions *atlasRegions, each func(*game, tickWork)) (*game, error) {
	g, err := newGame(r.lv, regions)
	if err != nil {
		return nil, err
	}
	end := r.rp.Length
	if stop > 0 && stop < end {
		end = stop
	}
	var tv *scene2d.TilemapView
	if each != nil {
		tv = scene2d.NewTilemapView(g.tiles)
	}
	pl := r.rp.Player()
	next := 0
	for g.tick < end {
		g.world.Work = p2.Work{}
		g.step(pl.Input(g.tick))
		for next < len(r.states) && r.states[next].Tick < g.tick {
			next++
		}
		if next < len(r.states) && r.states[next].Tick == g.tick {
			if d := r.states[next].differs(snapshot(g)); d != "" {
				return g, fmt.Errorf("route %s, tick %d: %s (the level or the game changed under the replay)", r.name, g.tick, d)
			}
			next++
		}
		if each != nil {
			w := tickWork{Tick: g.tick, Queries: g.world.Work.Queries, Tests: g.world.Work.Tests, AreaTests: g.world.Work.AreaTests}
			for _, c := range tv.Prepare(g.camera(shotW, shotH)) {
				w.VisibleChunks++
				for _, id := range g.tiles.Chunk(c).Cells {
					if id != 0 {
						w.VisibleTiles++
					}
				}
			}
			w.Rebuilt = tv.Stats.Rebuilt
			each(g, w)
		}
	}
	return g, nil
}

// checked is how many recorded states a run up to tick end passes.
func (r *route) checked(end uint64) int {
	n := 0
	for _, s := range r.states {
		if s.Tick <= end {
			n++
		}
	}
	return n
}

// recordStates writes the states of a full run of the route to path.
func (r *route) recordStates(path string) error {
	r.states = nil
	var out []state
	g, err := r.play(0, nil, func(g *game, _ tickWork) {
		if g.tick%stateEvery == 0 {
			out = append(out, snapshot(g))
		}
	})
	if err != nil {
		return err
	}
	if last := snapshot(g); len(out) == 0 || out[len(out)-1].Tick != last.Tick {
		out = append(out, last)
	}
	var b bytes.Buffer
	b.WriteString("[\n")
	for i, s := range out {
		line, _ := json.Marshal(s)
		b.WriteString(" ")
		b.Write(line)
		if i < len(out)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("]\n")
	return os.WriteFile(path, b.Bytes(), 0o644)
}
