//go:build linux || windows || js

package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/sushvibez/gfx/content"
)

// The level and the recorded route are content (roadmap G2-12):
// content/level.json, content/run.json (the replay) and
// content/run.states.json (what the replay must pass through). A
// packaged game reads them from its cooked data by content ID; a
// development run reads the copies embedded from the source tree.
//
// A level is rows of cells, top row first (y up: the last row is y = 0),
// one world unit each:
//
//	#  wall (solid)        =  one-way platform
//	c  coin                C  checkpoint
//	F  finish              P  start

//go:embed content
var devContent embed.FS

type level struct {
	Name    string   `json:"name"`
	Tileset string   `json:"tileset,omitempty"` // "" or "platformer": brick; "ice"
	Next    string   `json:"next,omitempty"`    // the level the finish leads to (campaign.go)
	Rows    []string `json:"rows"`
}

func parseLevel(b []byte) (*level, error) {
	var l level
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, fmt.Errorf("level: %w", err)
	}
	if len(l.Rows) == 0 {
		return nil, fmt.Errorf("level %q has no rows", l.Name)
	}
	return &l, nil
}

// cellPos is a level character's world position: column x, row r counted
// from the top.
func (l *level) cellPos(x, r int) (int, int) { return x, len(l.Rows) - 1 - r }

// data reads the game's content: from the package the executable runs
// in, or (a development run) from the embedded source copies.
type data struct {
	pack     *content.Pack
	packaged string // the package directory, or ""
}

func openData() (*data, error) {
	dir, info, err := content.CheckLaunch()
	if err != nil {
		return nil, err // a broken package is named before anything loads
	}
	if info == nil || info.Content == "" {
		return &data{}, nil
	}
	p, err := content.OpenPack(filepath.Join(dir, info.Content))
	if err != nil {
		return nil, err
	}
	return &data{pack: p, packaged: dir}, nil
}

// read returns a content file by its source path ("level.json").
func (d *data) read(name string) ([]byte, error) {
	if d.pack == nil {
		return devContent.ReadFile("content/" + name)
	}
	h, err := d.pack.Acquire(content.PathID(name), "")
	if err != nil {
		return nil, err
	}
	defer h.Release()
	return append([]byte(nil), h.Data...), nil
}
