package play

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/content/stream"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/scene"
	"github.com/sushvibez/gfx/scene/scenefile"
)

// Drawing draws a Scene: the models of its "mesh" components, lit by its
// "light" components.
//
// A model is loaded once, however many nodes show it, and freed with the last
// of them. Until it is loaded its nodes show nothing; if it cannot be, they
// show a glowing magenta cube 1 m wide.
type Drawing struct {
	// Failed is told of each asset that cannot be loaded. NewDrawing sets it
	// to print to standard error.
	Failed func(asset content.ID, err error)

	scene  *Scene
	r3     *render.Renderer3D
	models *stream.Streamer
	stand  render.Material
	told   map[content.ID]bool // assets Failed knows of

	meshes []*Mesh // in the order they were made
	lights []*Light
	gone   bool // some of either are

	lamps  []lamp // of this frame
	points []render.PointLight
	spots  []render.SpotLight
}

// Mesh is the part a scenefile.Mesh becomes.
type Mesh struct {
	Asset content.ID
	partOf
}

// Light is the part a scenefile.Light becomes. Changes to it show in the next
// frame.
type Light struct {
	scenefile.Light
	partOf
}

// partOf is a part of a Drawing, which looks its node up as it draws.
type partOf struct {
	d    *Drawing
	node scene.Node
	gone bool
}

func (p *partOf) Update() error { return nil }
func (p *partOf) Destroy()      { p.gone, p.d.gone = true, true }

// Destroy lets go of the model.
func (m *Mesh) Destroy() {
	m.partOf.Destroy()
	m.d.models.Release(m.Asset)
	if m.d.models.State(m.Asset) == stream.Absent {
		delete(m.d.told, m.Asset) // it will be tried again
	}
}

// lamp is a point or spot light that is on.
type lamp struct {
	*Light
	at  core.Mat4
	far float32 // from the camera to where its light ends, below 0 inside
}

// NewDrawing makes what draws s through r3. It handles the documents added to
// s from then on. models streams the models, with a Models as its loader; Draw
// pumps it, and it may serve others too.
func NewDrawing(s *Scene, r3 *render.Renderer3D, models *stream.Streamer) *Drawing {
	d := &Drawing{
		scene: s, r3: r3, models: models, told: map[content.ID]bool{},
		stand:  render.Material{Color: render.RGBA{R: 1, B: 1, A: 1}, Unlit: true},
		Failed: func(_ content.ID, err error) { fmt.Fprintln(os.Stderr, "play:", err) },
	}
	s.Handle(scenefile.Mesh{}.Kind(), func(_ *Scene, _ content.ID, n scene.Node, c scenefile.Component) (Part, error) {
		var m scenefile.Mesh
		if !as(c, &m) {
			return nil, errors.New("not a scenefile.Mesh")
		}
		p := &Mesh{Asset: m.Asset, partOf: partOf{d: d, node: n}}
		d.meshes = append(d.meshes, p)
		models.Acquire(m.Asset, 0)
		return p, nil
	})
	s.Handle(scenefile.Light{}.Kind(), func(_ *Scene, _ content.ID, n scene.Node, c scenefile.Component) (Part, error) {
		var l scenefile.Light
		if !as(c, &l) {
			return nil, errors.New("not a scenefile.Light")
		}
		p := &Light{Light: l, partOf: partOf{d: d, node: n}}
		d.lights = append(d.lights, p)
		return p, nil
	})
	return d
}

// as puts a component, or what a pointer to one points at, in v.
func as[T scenefile.Component](c scenefile.Component, v *T) bool {
	if p, ok := any(c).(*T); ok {
		*v = *p
		return true
	}
	t, ok := c.(T)
	*v = t
	return ok
}

// Draw begins a frame of the renderer and queues the scene in it, at the
// world matrices Scene.Update made. The game may then queue more, and renders
// the frame.
//
// The renderer's point lights, spot lights and FrameSettings.Sun become the
// scene's; the rest of its settings stay. The first sun of the scene shines,
// the others do not, and without one there is no sunlight. Of more than
// render.MaxLights lamps, those whose light reaches nearest the camera shine.
func (d *Drawing) Draw(viewProj core.Mat4, eye core.Vec3) {
	if d.gone {
		d.gone = false
		d.meshes = slices.DeleteFunc(d.meshes, func(m *Mesh) bool { return m.gone })
		d.lights = slices.DeleteFunc(d.lights, func(l *Light) bool { return l.gone })
	}
	d.models.Pump()
	d.r3.Begin(viewProj, d.light(eye), eye)
	for _, m := range d.meshes {
		at := d.scene.Tree.WorldMatrix(m.node)
		if model, ok := d.models.Get(m.Asset); ok {
			model := model.(*render.Model)
			model.UseMaterials = true // or the scene's lights would not reach it
			model.Draw(d.r3, at)
			continue
		}
		if err := d.models.Err(m.Asset); err != nil {
			d.r3.DrawMaterial(d.r3.CubeMesh(), at, &d.stand)
			if !d.told[m.Asset] {
				d.told[m.Asset] = true
				if d.Failed != nil {
					d.Failed(m.Asset, err)
				}
			}
		}
	}
}

// light gives the renderer the frame's lights and returns the sun's direction.
func (d *Drawing) light(eye core.Vec3) core.Vec3 {
	sunDir := core.V3(0, -1, 0)
	sun := render.RGBA{R: 1e-9, A: 1} // black, which to SetFrameSettings is "not set"
	noSun := true
	d.lamps, d.points, d.spots = d.lamps[:0], d.points[:0], d.spots[:0]
	for _, l := range d.lights {
		c := l.Color
		if max(c[0], c[1], c[2])*l.Intensity <= 0 {
			continue // off; the renderer takes an energy of 0 for 1
		}
		at := d.scene.Tree.WorldMatrix(l.node)
		if l.Type != "sun" {
			reach := l.Range
			if reach <= 0 {
				reach = 10
			}
			d.lamps = append(d.lamps, lamp{l, at, place(at).Sub(eye).Length() - reach})
		} else if noSun {
			noSun = false
			sun = render.RGBA{R: c[0] * l.Intensity, G: c[1] * l.Intensity, B: c[2] * l.Intensity, A: 1}
			sunDir = ahead(at)
		}
	}
	if len(d.lamps) > render.MaxLights {
		slices.SortStableFunc(d.lamps, func(a, b lamp) int { return cmp.Compare(a.far, b.far) })
		d.lamps = d.lamps[:render.MaxLights]
	}
	for _, l := range d.lamps {
		c := render.RGBA{R: l.Color[0], G: l.Color[1], B: l.Color[2], A: 1}
		if l.Type == "spot" {
			d.spots = append(d.spots, render.SpotLight{Pos: place(l.at), Dir: ahead(l.at), Color: c, Energy: l.Intensity, Range: l.Range})
		} else {
			d.points = append(d.points, render.PointLight{Pos: place(l.at), Color: c, Energy: l.Intensity, Range: l.Range})
		}
	}
	d.r3.SetPointLights(d.points)
	d.r3.SetSpotLights(d.spots)
	fs := d.r3.FrameSettingsOf()
	fs.Sun = sun
	d.r3.SetFrameSettings(fs)
	return sunDir
}

// place is where a world matrix puts its node.
func place(m core.Mat4) core.Vec3 { return core.V3(m[12], m[13], m[14]) }

// ahead is the node's -Z under a world matrix; down if it is scaled to nothing.
func ahead(m core.Mat4) core.Vec3 {
	z := core.V3(-m[8], -m[9], -m[10])
	if n := z.Length(); n > 0 {
		return z.Scale(1 / n)
	}
	return core.V3(0, -1, 0)
}

// Release frees what the Drawing made on the GPU. The models are the
// streamer's, and go as their nodes are removed.
func (d *Drawing) Release() { d.stand.Release() }
