package model

import (
	"math"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/navcube"
)

// cubeSize is that of the view cube, in the upper right corner of a picture.
const cubeSize = 120

// steepest is as far as the cube turns up and down: past it its own up is lost.
const steepest = 1.5

// cube is the view cube over a picture. It is made when it is first seen.
type cube struct {
	c      *navcube.Cube
	failed bool
	down   bool // the button was pressed on it
	// The view turns to a side that was clicked.
	turns      bool
	yaw, pitch float32
	fit        bool // it was seen whole, and is to be so again
}

func (v *view) cubeRect() (ui.Rect, bool) {
	if v.of == nil || !v.of.Cube || v.w < 280 || v.h < 200 {
		return ui.Rect{}, false
	}
	return ui.Rect{X: v.rect.X + v.w - cubeSize - 8, Y: v.rect.Y + 8, W: cubeSize, H: cubeSize}, true
}

// faces are the camera's angles as the cube has them, with 0 for the front.
func (v *view) faces() (yaw, pitch float32) {
	y := v.cam.yaw
	if !v.cam.yUp {
		y += math.Pi / 2
	}
	return float32(y), float32(min(max(v.cam.pitch, -steepest), steepest))
}

// face is the other way round.
func (v *view) face(c camera, yaw, pitch float32) camera {
	c.yaw, c.pitch = float64(yaw), float64(pitch)
	if !c.yUp {
		c.yaw -= math.Pi / 2
	}
	c.yaw = math.Remainder(c.yaw, 2*math.Pi)
	if math.Abs(c.pitch) > steepest-1e-3 {
		c.pitch = math.Copysign(math.Pi/2, c.pitch)
	}
	return c
}

// ease goes on with the turn to the side that was clicked.
func (v *view) ease() {
	if !v.cube.turns {
		return
	}
	y, p := v.faces()
	y, p, done := navcube.Ease(y, p, v.cube.yaw, v.cube.pitch)
	c := v.cam
	if done {
		v.cube.turns = false
		c = v.face(c, y, p)
	} else {
		c = v.face(c, y, min(max(p, -steepest+2e-3), steepest-2e-3))
	}
	v.look(c)
	if done && v.cube.fit {
		v.fitAll()
	}
}

// drawCube makes the cube's own picture. Without it all else still works.
func (v *view) drawCube(enc *gpu.CommandEncoder) {
	if _, ok := v.cubeRect(); !ok || v.cube.failed {
		return
	}
	if v.cube.c == nil {
		up, light := navcube.ZUp, core.V3(-0.55, 0.35, -1)
		if v.cam.yUp {
			up, light = navcube.YUp, core.V3(-0.55, -1, -0.35)
		}
		a := v.ctx.App
		c, err := navcube.New(a.Device, a.Queue, a.Format, a.R2, navcube.Options{Up: up, Light: light})
		if err != nil {
			v.cube.failed = true
			return
		}
		c.R3.SetShadowArea(core.V3(500, 0, 500), 8) // none falls on it
		v.cube.c = c
	}
	p := v.colors.Panel
	v.cube.c.SetClear(gpu.Color{R: float64(p.R), G: float64(p.G), B: float64(p.B)})
	v.cube.c.View.ResizeScaled(cubeSize, cubeSize, v.ctx.App.R2.Scale())
	y, q := v.faces()
	if v.cube.c.Render(enc, y, q) != nil {
		v.dropCube()
		v.cube.failed = true
	}
}

func (v *view) showCube(r *render.Renderer2D) {
	if q, ok := v.cubeRect(); ok && v.cube.c != nil {
		if img := v.cube.c.View.Image(); img != nil {
			r.DrawImage(img, q.X, q.Y, q.W, q.H, ui.RGBA{R: 1, G: 1, B: 1, A: 1})
		}
	}
}

func (v *view) dropCube() {
	if v.cube.c != nil {
		v.cube.c.Release()
		v.cube.c = nil
	}
}

// onCube reports whether a side of the cube is at a place in the window.
func (v *view) onCube(x, y float32) bool {
	q, ok := v.cubeRect()
	return ok && v.cube.c != nil && x >= q.X && y >= q.Y && x < q.X+q.W && y < q.Y+q.H && v.cube.c.Pick(x-q.X, y-q.Y) >= 0
}

// hoverCube lights the side under the pointer.
func (v *view) hoverCube(x, y float32) {
	q, ok := v.cubeRect()
	if !ok || v.cube.c == nil {
		return
	}
	was := v.cube.c.Hover
	v.cube.c.HoverAt(x, y, q)
	if v.cube.c.Hover != was {
		v.dirty = true
		v.s.Redraw()
	}
}

// tapCube turns the view to the side at a place in the window.
func (v *view) tapCube(x, y float32) {
	q, ok := v.cubeRect()
	if !ok || v.cube.c == nil {
		return
	}
	if yaw, pitch, ok := v.cube.c.Tap(x-q.X, y-q.Y); ok {
		v.cube.fit = v.whole()
		v.cube.turns, v.cube.yaw, v.cube.pitch = true, yaw, pitch
		v.touch()
	}
}
