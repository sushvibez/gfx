//go:build linux || windows

package main

import (
	"path/filepath"
	"runtime"
	"testing"
	"weak"

	"github.com/sushvibez/gfx/app/action"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/physics/p2"
)

func devRead(name string) ([]byte, error) { return devContent.ReadFile("content/" + name) }

// visit puts the player at p and runs a tick there.
func visit(t *testing.T, c *campaign, p core.Vec2) {
	t.Helper()
	c.g.player.Pos, c.g.player.Vel = p, core.Vec2{}
	if err := c.step(action.Input{}); err != nil {
		t.Fatal(err)
	}
}

func finishPos(c *campaign) core.Vec2 {
	p, _ := c.g.world.Pos(c.g.finish)
	return p
}

func anyCoin(c *campaign) core.Vec2 {
	var best core.Vec2
	first := true
	for _, p := range c.g.coins { // the leftmost, for a fixed choice
		if first || p.X < best.X || p.X == best.X && p.Y < best.Y {
			best, first = p, false
		}
	}
	return best
}

func anyCheck(c *campaign) core.Vec2 {
	for _, p := range c.g.checks {
		return p
	}
	return core.Vec2{}
}

// TestCampaignTransitionAndState (roadmap G2-19): the finish leads to the
// second level, built on its own tileset in a fresh world and not
// finished; each level keeps its coins and checkpoint across visits;
// falling respawns at the current level's checkpoint.
func TestCampaignTransitionAndState(t *testing.T) {
	c, err := newCampaign(devRead, nil, "level.json")
	if err != nil {
		t.Fatal(err)
	}
	coins1 := len(c.g.coins)
	visit(t, c, anyCoin(c))
	visit(t, c, anyCheck(c))
	check1 := c.g.respawn
	if c.score != 1 || len(c.g.coins) != coins1-1 || check1 == c.g.start {
		t.Fatalf("level 1: score %d, coins %d of %d, respawn %v", c.score, len(c.g.coins), coins1, check1)
	}
	old := c.g
	visit(t, c, finishPos(c))
	if c.level != "level2.json" || c.g == old || c.g.finished || c.g.tiles.Tileset.Name != "ice" || c.transitions != 1 {
		t.Fatalf("after the finish: level %q, tileset %q, finished %v", c.level, c.g.tiles.Tileset.Name, c.g.finished)
	}
	if c.g.world == old.world {
		t.Fatal("the second level shares the first one's world")
	}
	// The old level's world can still be stepped by a stale reference;
	// nothing in it reaches the campaign.
	old.player.Pos = finishPos(c)
	old.step(action.Input{})
	if c.g.finished || c.level != "level2.json" {
		t.Fatal("stepping the unloaded level touched the campaign")
	}
	// Level 2: its checkpoint, then a fall respawns there.
	visit(t, c, anyCheck(c))
	check2 := c.g.respawn
	visit(t, c, core.V2(c.g.start.X, -10))
	if c.g.player.Pos != check2 || c.g.deaths != 1 {
		t.Errorf("fell in level 2: respawned at %v, want its checkpoint %v", c.g.player.Pos, check2)
	}
	// Back to level 1: its taken coin stays taken, it starts at its own
	// checkpoint, and the score carried.
	visit(t, c, finishPos(c))
	if c.level != "level.json" || len(c.g.coins) != coins1-1 || c.g.player.Pos != check1 || c.score != 1 {
		t.Errorf("back in level 1: level %q, coins %d (want %d), at %v (want %v), score %d",
			c.level, len(c.g.coins), coins1-1, c.g.player.Pos, check1, c.score)
	}
}

// TestCampaignRoundTripsBounded: two round trips leave each level's body
// count at what a fresh build of it (less the coins taken) has, and every
// level left behind is freed.
func TestCampaignRoundTripsBounded(t *testing.T) {
	c, err := newCampaign(devRead, nil, "level.json")
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]int{}
	var left []weak.Pointer[game]
	for trip := 0; trip < 4; trip++ {
		n := c.g.world.Count()
		if b, ok := base[c.level]; !ok {
			base[c.level] = n
		} else if n != b {
			t.Errorf("visit %d to %s: %d bodies, first visit %d", trip, c.level, n, b)
		}
		left = append(left, weak.Make(c.g))
		visit(t, c, finishPos(c))
	}
	runtime.GC()
	runtime.GC()
	for i, w := range left {
		if w.Value() != nil {
			t.Errorf("the level left on transition %d was not freed", i)
		}
	}
	if c.transitions != 4 {
		t.Errorf("%d transitions", c.transitions)
	}
}

// TestCampaignSaveLoad: a save taken in the second level loads into the
// same level, score, coins and checkpoint, and both then play on alike.
func TestCampaignSaveLoad(t *testing.T) {
	c, err := newCampaign(devRead, nil, "level.json")
	if err != nil {
		t.Fatal(err)
	}
	visit(t, c, anyCoin(c))
	visit(t, c, finishPos(c))
	visit(t, c, anyCoin(c))
	visit(t, c, anyCheck(c))
	saved := c.save()
	d, err := loadCampaign(saved, devRead, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.level != c.level || d.score != 2 || len(d.g.coins) != len(c.g.coins) || d.g.respawn != c.g.respawn {
		t.Fatalf("loaded: level %q score %d coins %d respawn %v; saved: %q %d %d %v",
			d.level, d.score, len(d.g.coins), d.g.respawn, c.level, c.score, len(c.g.coins), c.g.respawn)
	}
	// The same ticks from the loaded start and from a fresh restart at the
	// checkpoint match.
	c.g.player.Pos, c.g.player.Vel = c.g.respawn, core.Vec2{}
	d.g.player.Pos, d.g.player.Vel = d.g.respawn, core.Vec2{}
	for i := 0; i < 90; i++ {
		c.g.player.Step(p2.Move{X: 1}, 1.0/tickHz)
		d.g.player.Step(p2.Move{X: 1}, 1.0/tickHz)
	}
	if c.g.player.Pos != d.g.player.Pos {
		t.Errorf("after 90 ticks: saved run at %v, loaded at %v", c.g.player.Pos, d.g.player.Pos)
	}
	if _, err := loadCampaign([]byte(`{"version":9}`), devRead, nil); err == nil {
		t.Error("a save of another version loaded")
	}
}

// TestSaveFixtureV1 (roadmap G-16): the version-1 save written by G2-19
// (testdata/save-v1.json, no envelope) loads into its known checkpoint —
// the second level, at its checkpoint, score 2, one coin gone in each
// level — and written back it is version 2 and loads the same.
func TestSaveFixtureV1(t *testing.T) {
	c, used, ver, err := readSave("testdata/save-v1.json", devRead, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "level level2.json score 2 falls 0 coins left 3 at (15.500, 3.451)"
	if ver != 1 || used != "testdata/save-v1.json" || c.describe() != want {
		t.Fatalf("v1 fixture: version %d from %s: %s; want %s", ver, used, c.describe(), want)
	}
	if st := c.states["level.json"]; st == nil || len(st.Taken) != 1 {
		t.Errorf("level 1's taken coins: %+v", st)
	}
	path := filepath.Join(t.TempDir(), "slot.save")
	if err := c.writeSave(path); err != nil {
		t.Fatal(err)
	}
	d, _, ver, err := readSave(path, devRead, nil)
	if err != nil || ver != 2 || d.describe() != want {
		t.Errorf("written back: version %d: %v %v", ver, d, err)
	}
}
