//go:build linux || windows || js

// Command refapp is the UI reference app (roadmap UI-19): a game HUD, a
// pause menu with settings and an outliner, written twice over ONE model
// — once as a Go view (view.go) and once as GML (refapp.gml) — and
// checked by one semantic replay (replay.txt) that both must pass with
// the same checkpoints: pause, controller navigation, changing a
// setting, selecting an outliner item, resume.
//
// Usage:
//
//	go run ./refapp            # the Go view
//	go run ./refapp -gml       # the GML view of the same model
//	go run ./refapp -screenshot out.png [-gml]
//
// It needs no fetched media: the fonts are Go's, the art is boxes.
package main

import (
	"fmt"

	"github.com/sushvibez/gfx/core"
)

// model is the app's state; both views read and write it.
type model struct {
	paused    core.Property[bool]
	subtitles core.Property[bool]
	volume    core.Property[float32] // 0..100, steps of 10
	selected  core.Property[int]     // outliner row, -1 none
	health    core.Property[int]
	ammo      core.Property[int]
	entities  []string
}

func newModel() *model {
	m := &model{entities: []string{"World", "Camera", "Light", "Player"}}
	m.volume.Set(50)
	m.selected.Set(-1)
	m.health.Set(100)
	m.ammo.Set(30)
	return m
}

// status is one line summarising the model; both views show it (as the
// object "status"), so a checkpoint compares the model itself.
func (m *model) status() string {
	sel := "-"
	if i := m.selected.Get(); i >= 0 && i < len(m.entities) {
		sel = m.entities[i]
	}
	return fmt.Sprintf("paused=%v volume=%d subtitles=%v selected=%s", m.paused.Get(), int(m.volume.Get()+0.5), m.subtitles.Get(), sel)
}
