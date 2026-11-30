//go:build linux || windows || js

package main

import (
	_ "embed"

	"github.com/sushvibez/gfx/script/gml"
	"github.com/sushvibez/gfx/ui"
)

//go:embed refapp.gml
var refappGML string

// gmlView loads refapp.gml against the model.
func gmlView(m *model) (func() ui.Element, error) {
	env := gml.NewEnv()
	env.Bool("paused", &m.paused)
	env.Bool("subtitles", &m.subtitles)
	env.Float("volume", &m.volume)
	env.Int("selected", &m.selected)
	env.Int("health", &m.health)
	env.Int("ammo", &m.ammo)
	ents := make([]any, len(m.entities))
	for i, e := range m.entities {
		ents[i] = e
	}
	env.Set("entities", ents)
	env.Func("status", m.status)
	d, err := gml.LoadString(refappGML, env)
	if err != nil {
		return nil, err
	}
	return d.View(), nil
}
