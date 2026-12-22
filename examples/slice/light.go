//go:build linux || windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

// The slice's baked indirect light (roadmap G3-16). level.json says where
// the probes stand and how they are baked ("light"); the bake itself is a
// content file beside it (light/probes.bin), made on request:
//
//	go run ./slice -bake
//
// and carried by the cook and the package like any other blob. At start
// the slice reads it and hands it to the renderer: the room is then lit by
// what comes in through its open side and bounces round it, and the light
// fades into the frame's ambient term across the doorway.
//
// The sky the bake gathers is an even one of the renderer's own ambient
// light, so open ground takes under the probes what it takes without
// them: outdoors the picture is what it was.

// lightDoc is level.json's "light".
type lightDoc struct {
	Comment string `json:"comment"`
	// Probes is the baked set's content path ("" leaves the level without).
	Probes string `json:"probes"`
	// Rays, Bounces and Seed are the bake's (render.ProbeBake).
	Rays    int    `json:"rays"`
	Bounces int    `json:"bounces"`
	Seed    uint64 `json:"seed"`
	Volumes []struct {
		Name    string     `json:"name"`
		Min     [3]float32 `json:"min"`
		Max     [3]float32 `json:"max"`
		Counts  [3]int     `json:"counts"`
		FadeMin [3]float32 `json:"fadeMin"`
		FadeMax [3]float32 `json:"fadeMax"`
	} `json:"volumes"`
}

func v3(a [3]float32) core.Vec3 { return core.V3(a[0], a[1], a[2]) }

// probeVolumes is the level's volumes, without their probes.
func (l *levelDoc) probeVolumes() []render.ProbeVolume {
	var out []render.ProbeVolume
	for _, v := range l.Light.Volumes {
		out = append(out, render.ProbeVolume{Min: v3(v.Min), Max: v3(v.Max), Counts: v.Counts, FadeMin: v3(v.FadeMin), FadeMax: v3(v.FadeMax)})
	}
	return out
}

// traceScene is what the bake's rays meet: the level's boxes in their
// colours, and each prop as a box of its size in its material's colour
// (propColor gives it by mesh path). The walker is not in it: it moves.
func (l *levelDoc) traceScene(propColor func(mesh string) [3]float32) []render.TraceInstance {
	var out []render.TraceInstance
	for _, b := range l.Boxes {
		out = append(out, render.TraceInstance{
			Model: core.Mat4TRS(v3(b.Pos), core.QuatIdentity(), v3(b.Size)),
			Color: [3]float32{b.Color[0], b.Color[1], b.Color[2]},
		})
	}
	for _, cell := range l.Cells {
		for _, p := range cell.Props {
			out = append(out, render.TraceInstance{
				Model: core.Mat4TRS(v3(p.Pos), core.QuatIdentity(), v3(p.Scale)),
				Color: propColor(p.Mesh),
			})
		}
	}
	return out
}

// probeBake is the bake's light: the level's sun at the renderer's own
// strength, under an even sky of its ambient light.
func (l *levelDoc) probeBake() render.ProbeBake {
	fs := render.DefaultFrameSettings()
	sky := [3]float32{fs.Ambient.R, fs.Ambient.G, fs.Ambient.B}
	return render.ProbeBake{
		SunDir: v3(l.Sun), Sun: [3]float32{fs.Sun.R, fs.Sun.G, fs.Sun.B},
		SkyTop: sky, SkyHorizon: sky,
		Rays: l.Light.Rays, Bounces: l.Light.Bounces, Seed: l.Light.Seed,
	}
}

// bakeLevel bakes the level's probes from cooked content.
func bakeLevel(c *cooked, l *levelDoc) (*render.ProbeSet, render.ProbeBakeStats, error) {
	var colorErr error
	scene := l.traceScene(func(mesh string) [3]float32 {
		doc, err := c.gltfDoc(mesh)
		if err != nil || len(doc.Materials) == 0 {
			if colorErr == nil {
				colorErr = fmt.Errorf("slice: the bake needs %s's material colour: %v", mesh, err)
			}
			return [3]float32{}
		}
		bc := doc.Materials[0].BaseColor
		return [3]float32{bc[0], bc[1], bc[2]}
	})
	if colorErr != nil {
		return nil, render.ProbeBakeStats{}, colorErr
	}
	return render.BakeProbes(scene, l.probeVolumes(), l.probeBake())
}

// loadProbes reads the level's baked light from the content and gives it
// to the renderer. A level without one is left as it is.
func (s *slice) loadProbes() error {
	if s.level.Light.Probes == "" {
		return nil
	}
	data, err := s.c.read(s.level.Light.Probes)
	if err != nil {
		return fmt.Errorf("%w (bake it: go run ./slice -bake)", err)
	}
	set, err := render.DecodeProbeSet(data)
	if err != nil {
		return fmt.Errorf("slice: %s: %w", s.level.Light.Probes, err)
	}
	if err := s.r3.SetProbes(set); err != nil {
		return err
	}
	s.probes = set
	return nil
}

// runBake bakes the level's probes and writes them into the source
// content (-bake): the development loop's "bake the light again", after
// the level's boxes, its props' places or colours, or its sun changed.
func runBake() error {
	src := sourceDir()
	if src == "" {
		return fmt.Errorf("slice: -bake writes into content/, which is not here (run it from the source tree)")
	}
	c, _, err := openContent()
	if err != nil {
		return err
	}
	level, err := readJSON[levelDoc](c, "level.json")
	if err != nil {
		return err
	}
	if level.Light.Probes == "" {
		return fmt.Errorf("slice: level.json names no probe file (light.probes)")
	}
	set, st, err := bakeLevel(c, level)
	if err != nil {
		return err
	}
	data := set.Encode()
	out := filepath.Join(src, filepath.FromSlash(level.Light.Probes))
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("baked %d probes in %d volumes: %d rays in %v; %d bytes on the GPU, %d written to %s\n",
		st.Probes, st.Volumes, st.Rays, st.Time.Round(time.Millisecond), st.Bytes, len(data), out)
	return nil
}
