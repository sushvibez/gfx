//go:build linux || windows

// Command slice is the cooked 3D slice end to end (roadmap G3-07): an
// interior (a roofed room) and an exterior (a yard), each a streaming
// cell whose props load as the viewer comes near and unload behind; a
// skinned walker with an idle/walk state machine; player settings; all
// read from cooked content — a development cook of content/, or the
// package the game ships — with the material pipelines warmed from the
// manifest before play, the level's boxes and models drawn through the
// material path. The yard has a particle emitter, a cooked resource too
// (emitter.go), drawn by the renderer's particle pass: its pipelines are
// not material variants and are built when the emitter is made, which is
// at load (render.Renderer3D.NewEmitter), so no frame of the route waits
// for them; -check counts them among the pipelines warmed and prints how
// long the load took.
//
// The workflow it is the end of: a designer edits a prop under content/,
// reimports (an incremental cook rebuilds that prop alone), previews it
// (-screenshot), packages the game (script/cmd/package), and the fixed
// route runs from the installed package (-check), which also records the
// cold and warm frame times.
//
// Usage:
//
//	go run ./slice                          # play the route in a window
//	go run ./slice -check [-trace out.jsonl] # the fixed route, headless
//	go run ./slice -screenshot out.png -at 150
//	go run ./slice -check -nod               # with an animation layer on the walker
//	go run ./slice -check -lamps -shadow-budget 1   # four lamps, one shadow map redrawn a frame
package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/gltf"
)

// ---- content ----

type levelDoc struct {
	Comment string     `json:"comment"`
	Sun     [3]float32 `json:"sun"`
	Boxes   []struct {
		Name  string     `json:"name"`
		Pos   [3]float32 `json:"pos"`
		Size  [3]float32 `json:"size"`
		Color [4]float32 `json:"color"`
	} `json:"boxes"`
	Cells []struct {
		Name  string     `json:"name"`
		Min   [2]float64 `json:"min"`
		Max   [2]float64 `json:"max"`
		Props []propDoc  `json:"props"`
	} `json:"cells"`
	Enter, Leave float64
	// Light is the level's baked indirect light (light.go).
	Light lightDoc `json:"light"`
	// Emitter is the level's particle emitter (emitter.go; nil: none).
	Emitter *emitterDoc `json:"emitter"`
	Walker  struct {
		Mesh string     `json:"mesh"`
		Pos  [3]float32 `json:"pos"`
		Near float32    `json:"near"`
	} `json:"walker"`
}

type propDoc struct {
	Name  string     `json:"name"`
	Mesh  string     `json:"mesh"`
	Pos   [3]float32 `json:"pos"`
	Scale [3]float32 `json:"scale"`
}

type settingsDoc struct {
	Comment   string  `json:"comment"`
	FOV       float32 `json:"fov"`
	EyeHeight float32 `json:"eyeHeight"`
}

type routeDoc struct {
	Comment string `json:"comment"`
	TickHz  int    `json:"tickHz"`
	Keys    []struct {
		Tick int        `json:"tick"`
		Pos  [2]float64 `json:"pos"`
		Yaw  float64    `json:"yaw"`
	} `json:"keys"`
	Checkpoints []checkpointDoc `json:"checkpoints"`
}

type checkpointDoc struct {
	Tick   int      `json:"tick"`
	Name   string   `json:"name"`
	Cells  []string `json:"cells"`
	Ready  []string `json:"ready"`
	Walker string   `json:"walker"`
}

// cooked is the slice's content as a cook left it: a manifest and the
// directory of its outputs. A mutex guards the pack: streaming reads run
// on worker goroutines.
type cooked struct {
	dir  string
	pack *content.Pack
	mu   sync.Mutex
}

// openContent opens the installed package's content, or — in
// development, run from the source tree — cooks content/ into a
// temporary directory (incrementally, keeping it between runs).
func openContent() (*cooked, string, error) {
	dir, info, err := content.CheckLaunch()
	if err != nil {
		return nil, "", err // a broken package is named before anything loads
	}
	if info != nil && info.Content != "" {
		p, err := content.OpenPack(filepath.Join(dir, info.Content))
		if err != nil {
			return nil, "", err
		}
		return &cooked{dir: filepath.Join(dir, info.Content), pack: p}, "the package in " + dir, nil
	}
	src := sourceDir()
	if src == "" {
		return nil, "", fmt.Errorf("slice: no package and no content/ directory to cook")
	}
	out := filepath.Join(os.TempDir(), "gfx-slice-cooked")
	if _, _, err := content.CookReport(src, out, cookOptions()); err != nil {
		return nil, "", err
	}
	p, err := content.OpenPack(out)
	if err != nil {
		return nil, "", err
	}
	return &cooked{dir: out, pack: p}, "a development cook of " + src, nil
}

// openCooked opens a cook's output directory.
func openCooked(dir string) (*cooked, error) {
	p, err := content.OpenPack(dir)
	if err != nil {
		return nil, err
	}
	return &cooked{dir: dir, pack: p}, nil
}

// sourceDir finds content/ beside the program's source.
func sourceDir() string {
	for _, d := range []string{"content", filepath.Join("slice", "content"), filepath.Join("examples", "slice", "content")} {
		if st, err := os.Stat(filepath.Join(d, "level.json")); err == nil && !st.IsDir() {
			return d
		}
	}
	return ""
}

// read returns a content file's (first) output by source path.
func (c *cooked) read(source string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h, err := c.pack.Acquire(c.idOf(source), "")
	if err != nil {
		return nil, fmt.Errorf("slice: %s: %w", source, err)
	}
	defer h.Release()
	return append([]byte(nil), h.Data...), nil
}

// idOf is a source path's content ID, from the manifest.
func (c *cooked) idOf(source string) content.ID {
	for _, e := range c.pack.Manifest().Entries {
		if e.Source == source {
			return e.ID
		}
	}
	return content.PathID(source)
}

// readOutput reads a cooked output by its manifest path (WarmFromManifest).
func (c *cooked) readOutput(p string) ([]byte, error) {
	return os.ReadFile(filepath.Join(c.dir, filepath.FromSlash(p)))
}

// gltfDoc parses a cooked mesh, its content: references resolved.
func (c *cooked) gltfDoc(source string) (*gltf.Document, error) {
	data, err := c.read(source)
	if err != nil {
		return nil, err
	}
	return gltf.Parse(data, func(uri string) ([]byte, error) {
		id, err := content.ParseID(strings.TrimPrefix(uri, "content:"))
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		e, ok := c.pack.Entry(id)
		c.mu.Unlock()
		if !ok || len(e.Outputs) == 0 {
			return nil, fmt.Errorf("slice: %s references content %s, which the package lacks", source, id)
		}
		return c.readOutput(e.Outputs[0].Path)
	})
}

func readJSON[T any](c *cooked, source string) (*T, error) {
	b, err := c.read(source)
	if err != nil {
		return nil, err
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("slice: %s: %w", source, err)
	}
	return &v, nil
}

// ---- the route ----

// at is the viewer's ground position and yaw at a tick (linear between
// keys, held after the last).
func (r *routeDoc) at(tick int) (x, z, yaw float64) {
	k := r.Keys
	if tick <= k[0].Tick {
		return k[0].Pos[0], k[0].Pos[1], k[0].Yaw
	}
	for i := 1; i < len(k); i++ {
		if tick <= k[i].Tick {
			f := float64(tick-k[i-1].Tick) / float64(k[i].Tick-k[i-1].Tick)
			lerp := func(a, b float64) float64 { return a + (b-a)*f }
			return lerp(k[i-1].Pos[0], k[i].Pos[0]), lerp(k[i-1].Pos[1], k[i].Pos[1]), lerp(k[i-1].Yaw, k[i].Yaw)
		}
	}
	last := k[len(k)-1]
	return last.Pos[0], last.Pos[1], last.Yaw
}

func (r *routeDoc) length() int { return r.Keys[len(r.Keys)-1].Tick }

// ---- the slice ----

// prop is a placed prop: its streamed mesh resource and transform.
type prop struct {
	name  string
	cell  string
	mesh  content.ID
	world core.Mat4
}

// slice is the running game: level, streaming, walker.
type slice struct {
	c        *cooked
	level    *levelDoc
	settings *settingsDoc
	route    *routeDoc
	r3       *render.Renderer3D
	stream   *stream
	cells    *cellSet
	props    []prop
	walker   *render.Model
	anims    *render.AnimStates
	steps    int                // walker footsteps heard (clip events)
	nod      *nod               // -nod: the walker's head nods on a layer (nil without)
	lamps    []render.SpotLight // -lamps: the level's shadow-casting lamps (shadows.go)
	tick     int
	x, z     float64
	yaw      float64
	boxMat   map[int]*render.Material
	probes   *render.ProbeSet  // the level's baked light, as the renderer holds it (nil: none)
	emitter  *render.Emitter3D // the level's particle emitter (nil: none)
}

func newSlice(c *cooked, r3 *render.Renderer3D) (*slice, error) {
	s := &slice{c: c, r3: r3, boxMat: map[int]*render.Material{}}
	var err error
	if s.level, err = readJSON[levelDoc](c, "level.json"); err != nil {
		return nil, err
	}
	if s.settings, err = readJSON[settingsDoc](c, "settings.json"); err != nil {
		return nil, err
	}
	if s.route, err = readJSON[routeDoc](c, "route.json"); err != nil {
		return nil, err
	}
	// Warm every material pipeline the cooked meshes declare, before play.
	if _, err := r3.WarmFromManifest(c.pack.Manifest(), c.readOutput); err != nil {
		return nil, err
	}
	// The level's baked indirect light, if it has one.
	if err := s.loadProbes(); err != nil {
		return nil, err
	}
	// The level's particle emitter, if it has one.
	if err := s.loadEmitter(); err != nil {
		return nil, err
	}
	// The walker is always present: built now, animated by its machine.
	doc, err := c.gltfDoc(s.level.Walker.Mesh)
	if err != nil {
		return nil, err
	}
	if s.walker, err = r3.BuildModel(doc); err != nil {
		return nil, err
	}
	clips := doc.Animations
	if nodWalker {
		clips = append(clips[:len(clips):len(clips)], nodClip(doc))
	}
	player := render.NewAnimationPlayer(s.walker, clips)
	player.SetClipEvents("Walk", render.ClipMark{Time: 0.25, Name: "step"}, render.ClipMark{Time: 0.75, Name: "step"})
	player.OnEvent = func(render.AnimEvent) { s.steps++ }
	if s.anims, err = walkerStates(player); err != nil {
		return nil, err
	}
	if nodWalker {
		if s.nod, err = newNod(s, player, clips); err != nil {
			return nil, err
		}
	}
	// Streaming: each cell's props by mesh resource.
	s.stream = newStream(c, r3)
	s.cells = &cellSet{s: s.stream, enter: s.level.Enter, leave: s.level.Leave}
	for _, cell := range s.level.Cells {
		var ids []content.ID
		for _, p := range cell.Props {
			id := c.idOf(p.Mesh)
			ids = append(ids, id)
			s.props = append(s.props, prop{name: p.Name, cell: cell.Name, mesh: id,
				world: core.Mat4TRS(core.V3(p.Pos[0], p.Pos[1], p.Pos[2]), core.QuatIdentity(), core.V3(p.Scale[0], p.Scale[1], p.Scale[2]))})
		}
		s.cells.add(cell.Name, cell.Min, cell.Max, ids)
	}
	if sliceLamps {
		s.lamps = lampLights(s.level)
	}
	// The models go down the material pipelines, as the level's boxes do,
	// whenever there is light only those pipelines read: the level's baked
	// light (a crate or a walker on the plain path would stand in the dark
	// room lit as if it were outdoors) or the lamps (which light what the
	// material pipelines draw, and only that casts into their maps). A
	// level with neither keeps its models on the plain path.
	r3.ModelMaterials = s.probes != nil || sliceLamps
	s.place()
	return s, nil
}

// walkerStates is the walker's idle/walk machine on a player.
func walkerStates(player *render.AnimationPlayer) (*render.AnimStates, error) {
	return render.NewAnimStates(player, "idle",
		[]render.AnimState{{Name: "idle", Clip: "Idle", Loop: true}, {Name: "walk", Clip: "Walk", Loop: true}},
		[]render.AnimTransition{
			{From: "idle", To: "walk", Fade: 0.25, When: func(p render.AnimParams) bool { return p["near"] > 0 }},
			{From: "walk", To: "idle", Fade: 0.4, When: func(p render.AnimParams) bool { return p["near"] == 0 }},
		})
}

// nod is the walker's animation layer (roadmap G3-26, -nod): each time the
// walker starts to walk its head nods, an action on a layer masked to the
// Head, while the machine below goes on walking. The route checks it
// against a second walker that has no layer: the spine is the same to the
// bit on every tick, and the action is gone on the tick it is due.
type nod struct {
	layer  *render.AnimLayer
	ticks  int                // the action's length
	left   int                // ticks of the running action still to come
	plain  *render.Model      // the walker without the layer
	states *render.AnimStates // and its machine
	count  int                // nods started
	moved  int                // ticks on which the head was not the machine's
	err    error              // the first thing found wrong
}

// nodWalker turns the nod on for every slice the program makes.
var nodWalker bool

// Fades of the nod, in ticks.
const nodIn, nodOut = 4, 6

// nodClip is the action: the head tips forward and comes back in 0.6 s.
// It is made here, not cooked: the content has the two locomotion clips.
func nodClip(doc *gltf.Document) gltf.Animation {
	head := 0
	for i := range doc.Nodes {
		if doc.Nodes[i].Name == "Head" {
			head = i
		}
	}
	return gltf.Animation{Name: "Nod", Duration: 0.6, Channels: []gltf.AnimChannel{{Node: head, Path: gltf.PathRotation,
		Times: []float32{0, 0.3, 0.6},
		Rot:   []core.Quat{core.QuatIdentity(), core.QuatAxisAngle(core.V3(1, 0, 0), 0.7), core.QuatIdentity()}}}}
}

func newNod(s *slice, player *render.AnimationPlayer, clips []gltf.Animation) (*nod, error) {
	mask, err := render.NewJointMask(s.walker).Add("Head", 1)
	if err != nil {
		return nil, err
	}
	n := &nod{ticks: player.ClipTicks("Nod", 1/float32(s.route.TickHz)), plain: s.walker.Instance(s.r3)}
	if n.layer, err = player.Layers().Add("nod", mask); err != nil {
		return nil, err
	}
	if n.states, err = walkerStates(render.NewAnimationPlayer(n.plain, clips)); err != nil {
		return nil, err
	}
	s.anims.OnState = func(_, to string) {
		if to != "walk" {
			return
		}
		if err := n.layer.PlayAction("Nod", n.ticks, nodIn, nodOut); err != nil && n.err == nil {
			n.err = err
		}
		n.left, n.count = n.ticks, n.count+1
	}
	return n, nil
}

// check steps the plain walker with the same input and compares.
func (n *nod) check(s *slice, near float32) {
	n.states.Set("near", near)
	n.states.Step(1 / float32(s.route.TickHz))
	spine, _ := s.walker.JointWorld("Spine")
	head, _ := s.walker.JointWorld("Head")
	plainSpine, _ := n.plain.JointWorld("Spine")
	plainHead, _ := n.plain.JointWorld("Head")
	acting := n.left > 0
	if acting {
		n.left--
	}
	if head != plainHead {
		n.moved++
	}
	switch {
	case n.err != nil:
	case spine != plainSpine:
		n.err = fmt.Errorf("tick %d: the nod moved the walker's spine", s.tick)
	case acting != (n.layer.Effective() > 0):
		n.err = fmt.Errorf("tick %d: the nod has weight %v with %d of its ticks to come", s.tick, n.layer.Effective(), n.left)
	case !acting && head != plainHead:
		n.err = fmt.Errorf("tick %d: the nod is over and the head is not the machine's", s.tick)
	}
}

// place moves the viewer to the route's position for the current tick.
func (s *slice) place() {
	s.x, s.z, s.yaw = s.route.at(s.tick)
	s.cells.update(s.x, s.z)
}

// step runs one fixed tick.
func (s *slice) step() {
	w := s.level.Walker
	near := float32(0)
	if math.Hypot(s.x-float64(w.Pos[0]), s.z-float64(w.Pos[2])) < float64(w.Near) {
		near = 1
	}
	s.anims.Set("near", near)
	s.anims.Step(1 / float32(s.route.TickHz))
	if s.nod != nil {
		s.nod.check(s, near)
	}
	s.stream.pump()
	s.tick++
	s.stepEmitter()
	s.place()
}

// eye is the camera: position, view-projection for a w×h target.
func (s *slice) camera(w, h int) (core.Mat4, core.Vec3) {
	eye := core.V3(float32(s.x), s.settings.EyeHeight, float32(s.z))
	fwd := core.V3(float32(math.Cos(s.yaw)), -0.08, float32(math.Sin(s.yaw)))
	view := core.Mat4LookAt(eye, eye.Add(fwd), core.V3(0, 1, 0))
	return core.Mat4Perspective(s.settings.FOV, float32(w)/float32(h), 0.05, 200).Mul(view), eye
}

// draw queues the frame: level boxes, ready props, the walker — all
// through the material path.
func (s *slice) draw(w, h int) {
	vp, eye := s.camera(w, h)
	sun := s.level.Sun
	if s.lamps != nil {
		s.r3.SetSpotLights(s.lamps)
	}
	s.r3.Begin(vp, core.V3(sun[0], sun[1], sun[2]), eye)
	for i, b := range s.level.Boxes {
		m := s.boxMat[i]
		if m == nil {
			m = &render.Material{Color: render.RGBA{R: b.Color[0], G: b.Color[1], B: b.Color[2], A: b.Color[3]}, Roughness: 0.85}
			s.boxMat[i] = m
		}
		s.r3.DrawMaterial(s.r3.CubeMesh(), core.Mat4TRS(core.V3(b.Pos[0], b.Pos[1], b.Pos[2]), core.QuatIdentity(), core.V3(b.Size[0], b.Size[1], b.Size[2])), m)
	}
	for _, p := range s.props {
		if m, ok := s.propModel(p); ok {
			m.Draw(s.r3, p.world)
		}
	}
	wp := s.level.Walker.Pos
	s.walker.Draw(s.r3, core.Mat4Translate(core.V3(wp[0], wp[1], wp[2])))
}

// propModel is a prop's model when its cell is held and its mesh is
// loaded (a mesh two cells share may be loaded for the other).
func (s *slice) propModel(p prop) (*render.Model, bool) {
	held := false
	for _, c := range s.cells.active() {
		held = held || c == p.cell
	}
	if !held {
		return nil, false
	}
	return s.stream.model(p.mesh)
}

// checkpoint reports what a route checkpoint checks, after streaming has
// settled: the cells held, the props whose meshes are ready, the walker's
// state.
func (s *slice) checkpoint(cp checkpointDoc) error {
	s.stream.settle()
	var problems []string
	if got := s.cells.active(); strings.Join(got, ",") != strings.Join(cp.Cells, ",") {
		problems = append(problems, fmt.Sprintf("cells %v, want %v", got, cp.Cells))
	}
	var ready []string
	for _, p := range s.props {
		if _, ok := s.propModel(p); ok {
			ready = append(ready, p.name)
		}
	}
	if strings.Join(ready, ",") != strings.Join(cp.Ready, ",") {
		problems = append(problems, fmt.Sprintf("props ready %v, want %v", ready, cp.Ready))
	}
	if st := s.anims.State(); st != cp.Walker {
		problems = append(problems, fmt.Sprintf("walker %s, want %s", st, cp.Walker))
	}
	if s.nod != nil && s.nod.err != nil {
		problems = append(problems, s.nod.err.Error())
	}
	if len(problems) > 0 {
		return fmt.Errorf("checkpoint %s (tick %d): %s", cp.Name, cp.Tick, strings.Join(problems, "; "))
	}
	return nil
}
