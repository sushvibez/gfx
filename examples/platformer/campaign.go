//go:build linux || windows || js

package main

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/sushvibez/gfx/app/action"
	"github.com/sushvibez/gfx/core"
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
//   - Save writes the level, the score and every level's state as JSON;
//     loading it builds the saved level in the saved state.
type campaign struct {
	read    func(name string) ([]byte, error)
	regions *atlasRegions

	level       string // the current level's content name
	g           *game
	states      map[string]*levelState
	score       int
	transitions int
}

// levelState is what the campaign keeps of one level.
type levelState struct {
	Taken   []core.Vec2 `json:"taken,omitempty"`   // coin positions collected
	Respawn *core.Vec2  `json:"respawn,omitempty"` // the last checkpoint reached
}

type savedCampaign struct {
	Version int                    `json:"version"`
	Level   string                 `json:"level"`
	Score   int                    `json:"score"`
	States  map[string]*levelState `json:"states"`
}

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
	g.step(in)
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

// save writes the campaign.
func (c *campaign) save() []byte {
	b, _ := json.MarshalIndent(savedCampaign{Version: 1, Level: c.level, Score: c.score, States: c.states}, "", " ")
	return b
}

// loadCampaign restores a saved campaign.
func loadCampaign(b []byte, read func(string) ([]byte, error), regions *atlasRegions) (*campaign, error) {
	var s savedCampaign
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("save: %w", err)
	}
	if s.Version != 1 {
		return nil, fmt.Errorf("save version %d; this build reads version 1", s.Version)
	}
	c := &campaign{read: read, regions: regions, states: s.States, score: s.Score}
	if c.states == nil {
		c.states = map[string]*levelState{}
	}
	return c, c.enter(s.Level)
}
