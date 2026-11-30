//go:build linux || windows || js

package main

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/sushvibez/gfx/app/action"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/core/savegame"
)

// The campaign (roadmap G2-19): levels joined by their finishes, each with
// its own tileset, and what the player did in each kept across visits and
// in a save.
//
// The rules:
//
//   - Reaching a level's finish enters the level it names in Next. The
//     level being left is dropped whole — its physics world, tilemap,
//     collision and areas — and the next is built fresh in a world of its
//     own: nothing of the old level stays reachable from the campaign, so
//     none of its bodies, area events or flags can act in the new one (the
//     finish just entered does not finish the new level), and it is freed.
//   - Per level, the campaign keeps the coins taken and the last
//     checkpoint reached. Coming back, the taken coins are gone and the
//     player starts at that checkpoint; falling respawns there too. The
//     score is the campaign's.
//   - Save writes the level, the score, the falls and every level's state
//     through core/savegame (roadmap G-16): version 2, with the version-1
//     saves of G2-19 (no envelope, "states" for "levels", no falls)
//     migrated on load; writes to a file are crash-safe. Loading builds
//     the saved level in the saved state.
type campaign struct {
	read    func(name string) ([]byte, error)
	regions *atlasRegions

	level       string // the current level's content name
	g           *game
	states      map[string]*levelState
	score       int
	deaths      int // falls over the whole campaign
	transitions int
}

// levelState is what the campaign keeps of one level.
type levelState struct {
	Taken   []core.Vec2 `json:"taken,omitempty"`   // coin positions collected
	Respawn *core.Vec2  `json:"respawn,omitempty"` // the last checkpoint reached
}

// savedCampaign is a version-2 save's data.
type savedCampaign struct {
	Level  string                 `json:"level"`
	Score  int                    `json:"score"`
	Deaths int                    `json:"deaths"`
	Levels map[string]*levelState `json:"levels"`
}

// saveFormat is the campaign's save format.
var saveFormat = &savegame.Format{Name: "platformer-campaign", Version: 2,
	Migrations: map[int]func(json.RawMessage) (json.RawMessage, error){
		// Version 1 (G2-19): {"version":1,"level","score","states"}.
		1: func(d json.RawMessage) (json.RawMessage, error) {
			var v1 struct {
				Level  string                 `json:"level"`
				Score  int                    `json:"score"`
				States map[string]*levelState `json:"states"`
			}
			if err := json.Unmarshal(d, &v1); err != nil {
				return nil, err
			}
			return json.Marshal(savedCampaign{Level: v1.Level, Score: v1.Score, Levels: v1.States})
		},
	}}

// newCampaign starts at the first level.
func newCampaign(read func(string) ([]byte, error), regions *atlasRegions, first string) (*campaign, error) {
	c := &campaign{read: read, regions: regions, states: map[string]*levelState{}}
	return c, c.enter(first)
}

// enter builds a level, in the state the campaign kept for it.
func (c *campaign) enter(name string) error {
	b, err := c.read(name)
	if err != nil {
		return err
	}
	lv, err := parseLevel(b)
	if err != nil {
		return err
	}
	g, err := newGame(lv, c.regions)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	st := c.states[name]
	if st == nil {
		st = &levelState{}
		c.states[name] = st
	}
	for id, p := range g.coins {
		if slices.Contains(st.Taken, p) {
			delete(g.coins, id)
			g.world.Remove(id)
		}
	}
	if st.Respawn != nil {
		g.respawn = *st.Respawn
		g.player.Pos = g.respawn
		g.world.SetPos(g.pbody, g.respawn)
	}
	g.score = c.score
	c.level, c.g = name, g
	return nil
}

// step runs one tick of the current level, keeps what happened in it, and
// moves on at its finish.
func (c *campaign) step(in action.Input) error {
	g := c.g
	falls := g.deaths
	g.step(in)
	c.deaths += g.deaths - falls
	st := c.states[c.level]
	st.Taken = append(st.Taken, g.taken...)
	g.taken = g.taken[:0]
	if g.respawn != g.start {
		r := g.respawn
		st.Respawn = &r
	}
	c.score = g.score
	if g.finished {
		b, err := c.read(c.level)
		if err != nil {
			return err
		}
		lv, err := parseLevel(b)
		if err != nil {
			return err
		}
		if lv.Next != "" {
			c.transitions++
			return c.enter(lv.Next)
		}
	}
	return nil
}

func (c *campaign) saved() savedCampaign {
	return savedCampaign{Level: c.level, Score: c.score, Deaths: c.deaths, Levels: c.states}
}

// save encodes the campaign as a save.
func (c *campaign) save() []byte {
	b, _ := saveFormat.Encode(c.saved())
	return b
}

// writeSave saves the campaign to a file, crash-safely.
func (c *campaign) writeSave(path string) error { return saveFormat.Write(path, c.saved()) }

// loadCampaign restores a saved campaign (any version this build reads).
func loadCampaign(b []byte, read func(string) ([]byte, error), regions *atlasRegions) (*campaign, error) {
	var s savedCampaign
	if _, err := saveFormat.Decode(b, &s); err != nil {
		return nil, err
	}
	return fromSave(s, read, regions)
}

// readSave restores the campaign saved at path (or its previous save, if
// that one was torn); it returns the file used and the version read.
func readSave(path string, read func(string) ([]byte, error), regions *atlasRegions) (*campaign, string, int, error) {
	var s savedCampaign
	used, ver, err := saveFormat.Read(path, &s)
	if err != nil {
		return nil, "", 0, err
	}
	c, err := fromSave(s, read, regions)
	return c, used, ver, err
}

func fromSave(s savedCampaign, read func(string) ([]byte, error), regions *atlasRegions) (*campaign, error) {
	if s.Level == "" {
		return nil, fmt.Errorf("save names no level")
	}
	c := &campaign{read: read, regions: regions, states: s.Levels, score: s.Score, deaths: s.Deaths}
	if c.states == nil {
		c.states = map[string]*levelState{}
	}
	return c, c.enter(s.Level)
}

// describe is a one-line account of where the campaign stands.
func (c *campaign) describe() string {
	p := c.g.player.Pos
	return fmt.Sprintf("level %s score %d falls %d coins left %d at (%.3f, %.3f)", c.level, c.score, c.deaths, len(c.g.coins), p.X, p.Y)
}
