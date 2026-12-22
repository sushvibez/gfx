//go:build linux || windows || js

package main

import (
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/particles"
)

// -sparks: one GPU particle emitter (render.Emitter3D, roadmap G3-29) in
// the corridor, a fountain of glowing dots added to the picture. It is
// stepped one tick a rendered frame and starts two seconds in, so a
// -screenshot shows it running; its particles are a function of its seed
// and the frames drawn.
var sparksOn bool

// sparks holds each renderer's emitter (the window's, an offscreen
// target's). The renderer's Release frees it.
var sparks = map[*render.Renderer3D]*render.Emitter3D{}

// stepSparks advances r3's emitter a tick, making it at first use.
func stepSparks(r3 *render.Renderer3D) {
	if !sparksOn {
		return
	}
	e := sparks[r3]
	if e == nil {
		var err error
		e, err = r3.NewEmitter(particles.EmitterParams{
			Seed: 7, Capacity: 4096, Rate: 900,
			Pos: [3]float32{0, 0.15, 6}, Extent: [3]float32{0.3, 0, 0.3}, Dir: [3]float32{0, 1, 0}, Cone: 0.35,
			Speed: [2]float32{3, 6}, Life: [2]float32{1, 2.5},
			Gravity: [3]float32{0, -9.8, 0}, Drag: 0.4, HasGround: true, Ground: 0.03, Bounce: 0.45,
			Kind: particles.Glow, Size: [2]float32{0.025, 0.012}, Emit: [2]float32{3, 1},
			Color:    [2][4]float32{{1, 0.75, 0.35, 1}, {1, 0.25, 0.05, 0}},
			Additive: true,
			BoundsLo: [3]float32{-4, 0, 2}, BoundsHi: [3]float32{4, 4, 10},
		})
		if err != nil {
			sparksOn = false
			return
		}
		sparks[r3] = e
		e.Step(120)
		e.Flush()
	}
	e.Step(1)
}
