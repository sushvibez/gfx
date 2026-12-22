//go:build linux || windows || js

// fps is the first-person walkthrough: the physics/p3 kinematic character
// (MoveAndSlide) walking a small level — corridor walls, a staircase, a 30°
// ramp, a moving platform to ride, and a pressure-plate trigger that slides
// a door open, a checkpoint and a hazard that respawns the player there.
// The simulation runs at fixed ticks (60 Hz, the replays' rate) whatever
// the display does, and each frame draws the pose interpolated between
// the last two ticks. The seed of a first-person game's movement.
//
// Controls: WASD move, drag mouse to look, Space jump, Shift walk slow.
// Gamepad: left stick move, right stick look, A jump.
//
//	cd examples && go run ./fps
//	go run ./fps -screenshot out.png   # scripted walk, then a frame
package main

import (
	_ "embed"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"time"

	"github.com/chewxy/math32"
	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/app/action"
	"github.com/sushvibez/gfx/audio"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/gpu/plat"
	"github.com/sushvibez/gfx/physics/p3"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/frametrace"
	"github.com/sushvibez/gfx/script/gml"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/shell"
)

var lightDir = core.V3(-0.45, -1, -0.3)

// ---- level ------------------------------------------------------------------

// level wraps the gml scene document: solids + physics come from level.gml;
// the door and platform are driven through bound host properties.
type level struct {
	scene    *gml.SceneView
	doorOpen core.Property[float32]
	platX    core.Property[float32]
	plate    p3.BodyID
	// Optional triggers (the benchmark level has neither): a checkpoint
	// that sets where the player respawns, and a hazard that respawns
	// the player there.
	checkpoint, hazard       p3.BodyID
	hasCheckpoint, hasHazard bool
	doorUp                   float32
	t                        float32
	// latch keeps the door open once the plate has opened it (the
	// benchmark route walks through it; the plate walk does not).
	latch, latched bool
}

// levelGML is the level built in, for runs with no source tree around
// them (the web build); a level.gml on disk wins, so it can be edited.
//
//go:embed level.gml
var levelGML string

// replayDir is the directory of the checked-in replays.
func replayDir() string {
	for _, p := range []string{"fps/replay", "replay", "examples/fps/replay"} {
		if _, err := os.Stat(filepath.Join(p, "bench.json")); err == nil {
			return p
		}
	}
	return "replay"
}

func levelPath() string {
	for _, p := range []string{"fps/level.gml", "level.gml", "examples/fps/level.gml"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// levelSource is the level document and the directory its asset paths are
// relative to: level.gml on disk when there is one (so it can be edited),
// else the built-in copy.
func levelSource() (src, baseDir string) {
	if path := levelPath(); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			return string(b), filepath.Dir(path)
		}
	}
	return levelGML, ""
}

func buildLevel() (*level, error) {
	src, dir := levelSource()
	return buildLevelFrom(src, dir)
}

// buildLevelFrom loads a level document (level.gml or the benchmark's,
// bench.go) against the walkthrough's host properties.
func buildLevelFrom(src, baseDir string) (*level, error) {
	l := &level{}
	l.platX.Set(2.2)
	env := gml.NewEnv()
	// Host properties the document binds against (declared BEFORE load).
	env.Float("doorOpen", &l.doorOpen)
	env.Float("platX", &l.platX)
	var err error
	l.scene, err = gml.LoadSceneAt(src, baseDir, env)
	if err != nil {
		return nil, err
	}
	plate, ok := l.scene.Body("plate")
	if !ok {
		return nil, fmt.Errorf("level.gml has no plate trigger")
	}
	l.plate = plate
	l.checkpoint, l.hasCheckpoint = l.scene.Body("checkpoint")
	l.hazard, l.hasHazard = l.scene.Body("hazard")
	return l, nil
}

func (l *level) world() *p3.World { return l.scene.World() }

// step animates the movers by setting the bound properties — the scene
// rebuild re-poses the physics bodies and the draws together.
func (l *level) step(dt float32, doorOpen bool) {
	l.t += dt
	l.scene.Advance(dt) // animated MeshInstances
	l.platX.Set(2.2 + 1.2*math32.Sin(l.t*0.8))
	target := float32(0)
	if doorOpen || l.latched {
		target = 1
		l.latched = l.latch
	}
	speed := dt * 1.5
	if l.doorUp < target {
		l.doorUp = math32.Min(l.doorUp+speed, 1)
	} else if l.doorUp > target {
		l.doorUp = math32.Max(l.doorUp-speed, 0)
	}
	l.doorOpen.Set(l.doorUp)
}

func (l *level) draw(r3 *render.Renderer3D) error {
	f, err := l.scene.Frame()
	if err != nil {
		return err
	}
	f.DrawMaterials(r3) // the material pipeline: one path for the slice (G3-03)
	return nil
}

// ---- player -----------------------------------------------------------------

type player struct {
	l          *level
	char       *p3.Character
	yaw, pitch float32
	vel        core.Vec3
	triggers   p3.TriggerEvents
	inZone     bool // standing on the pressure plate

	// Each trigger fires once per crossing: an enter when the capsule
	// starts to overlap it, an exit when it stops. Counted per role.
	plateEnters, hazardEnters, respawns int
	spawn                               core.Vec3 // where a respawn puts the player
	spawnYaw                            float32
	respawn                             bool // a hazard was entered this tick
}

var startPos = core.V3(0, 0.9, 0)

func newPlayer(l *level) *player {
	p := &player{l: l, char: p3.NewCharacter(l.world(), startPos, 0.35, 0.55), spawn: startPos}
	p.yaw = 0 // facing +Z into the level
	return p
}

// enter and exit dispatch trigger events by body.
func (p *player) enter(id p3.BodyID) {
	switch {
	case id == p.l.plate:
		p.inZone = true
		p.plateEnters++
	case p.l.hasCheckpoint && id == p.l.checkpoint:
		if c, _, ok := p.l.world().Pose(id); ok {
			p.spawn, p.spawnYaw = core.V3(c.X, startPos.Y, c.Z), p.yaw
		}
	case p.l.hasHazard && id == p.l.hazard:
		p.hazardEnters++
		p.respawn = true
	}
}

func (p *player) exit(id p3.BodyID) {
	if id == p.l.plate {
		p.inZone = false
	}
}

// update applies one frame of input → movement.
func (p *player) update(dt float32, move core.Vec3, look [2]float32, jump bool) {
	const (
		speed    = 4.0
		jumpVel  = 5.0
		gravity  = -12.0
		lookRate = 2.2
	)
	p.yaw += look[0] * lookRate
	p.pitch = clamp(p.pitch+look[1]*lookRate, -1.4, 1.4)

	// Move vector in facing space (yaw only).
	sin, cos := math32.Sincos(p.yaw)
	fwd := core.V3(sin, 0, cos)
	right := core.V3(cos, 0, -sin)
	vel := fwd.Scale(move.Z * speed).Add(right.Scale(move.X * speed))
	vel.Y = p.vel.Y + gravity*dt
	if p.char.OnGround {
		vel.Y = gravity * dt
		if jump {
			vel.Y = jumpVel
		}
	}
	p.vel = p.char.MoveAndSlide(vel, dt)

	p.triggers.Update(p.char, p3.LayerAll, p.enter, p.exit)
	if p.respawn {
		// Back to the last checkpoint, standing still. The hazard's exit
		// comes on the next tick's update, like any other exit.
		p.respawn = false
		p.respawns++
		p.char.Pos, p.vel, p.yaw, p.pitch = p.spawn, core.Vec3{}, p.spawnYaw, 0
	}
}

// viewProj builds the first-person camera at eye height (capsule centre
// sits at 0.9, so +0.30 puts the eye at 1.2m — deliberately below a real
// 1.6m eye line; the level reads better slightly low).
func (p *player) viewProj(w, h int) (core.Mat4, core.Vec3) {
	return pose{pos: p.char.Pos, yaw: p.yaw, pitch: p.pitch}.viewProj(w, h)
}

// viewProj is the first-person camera at a pose.
func (v pose) viewProj(w, h int) (core.Mat4, core.Vec3) {
	eye := v.pos.Add(core.V3(0, 0.30, 0))
	sy, cy := math32.Sincos(v.yaw)
	sp, cp := math32.Sincos(v.pitch)
	fwd := core.V3(sy*cp, sp, cy*cp)
	view := core.Mat4LookAt(eye, eye.Add(fwd), core.V3(0, 1, 0))
	proj := core.Mat4Perspective(1.1, float32(w)/float32(h), 0.05, 200)
	return proj.Mul(view), eye
}

func clamp(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ---- audio ------------------------------------------------------------------

// sounds are synthesized feedback clips (no assets): a plate ping and a
// door rumble, mixed by the audio module (silent null device when no
// audio hardware is present).
type sounds struct {
	dev    *audio.Device
	ping   *audio.Sound
	whoosh *audio.Sound
}

func newSounds() *sounds {
	dev, err := audio.Open()
	if err != nil {
		return &sounds{}
	}
	s := &sounds{dev: dev}
	s.ping = synth(dev, 0.12, func(t float32) float32 {
		return 0.4 * math32.Sin(2*math32.Pi*880*t) * (1 - t/0.12)
	})
	s.whoosh = synth(dev, 0.5, func(t float32) float32 {
		env := math32.Sin(math32.Pi * t / 0.5)
		return 0.3 * env * math32.Sin(2*math32.Pi*(90+60*t)*t)
	})
	return s
}

// synth builds a mono clip from a sample function over [0, dur) seconds.
func synth(dev *audio.Device, dur float32, f func(t float32) float32) *audio.Sound {
	n := int(dur * audio.SampleRate)
	pcm := make([]byte, 44+n*2)
	copy(pcm[0:], "RIFF")
	binary.LittleEndian.PutUint32(pcm[4:], uint32(36+n*2))
	copy(pcm[8:], "WAVE")
	copy(pcm[12:], "fmt ")
	binary.LittleEndian.PutUint32(pcm[16:], 16)
	binary.LittleEndian.PutUint16(pcm[20:], 1)
	binary.LittleEndian.PutUint16(pcm[22:], 1)
	binary.LittleEndian.PutUint32(pcm[24:], audio.SampleRate)
	binary.LittleEndian.PutUint32(pcm[28:], audio.SampleRate*2)
	binary.LittleEndian.PutUint16(pcm[32:], 2)
	binary.LittleEndian.PutUint16(pcm[34:], 16)
	copy(pcm[36:], "data")
	binary.LittleEndian.PutUint32(pcm[40:], uint32(n*2))
	for i := 0; i < n; i++ {
		v := int16(f(float32(i)/audio.SampleRate) * 32767)
		binary.LittleEndian.PutUint16(pcm[44+i*2:], uint16(v))
	}
	snd, err := dev.LoadWAV(pcm)
	if err != nil {
		return nil
	}
	return snd
}

func (s *sounds) play(snd *audio.Sound) {
	if snd != nil {
		snd.Play()
	}
}

// ---- app --------------------------------------------------------------------

func fontBytes() []byte {
	_, b := fontSource()
	return b
}

// fontSource is the HUD font and where it came from (the report names it:
// which font is rasterised changes the glyph uploads).
func fontSource() (string, []byte) {
	for _, p := range []string{
		"/usr/share/fonts/truetype/ubuntu/Ubuntu-R.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
	} {
		if b, err := os.ReadFile(p); err == nil {
			return p, b
		}
	}
	return "built-in Go Regular (golang.org/x/image/font/gofont/goregular)", goregular.TTF
}

func main() {
	frames := flag.Int("frames", 0, "exit after N frames (0 = run until closed)")
	shot := flag.String("screenshot", "", "scripted walk (or -replay), then one frame to a PNG")
	replayPath := flag.String("replay", "", "play a tick-indexed input replay (app/replay) and print checkpoints; bounded, no window")
	tracePath := flag.String("trace", "", "with -replay: render every tick offscreen and write a frame trace (render/frametrace JSON Lines)")
	build := flag.String("build", "dev", "with -trace or -bench: the build ID recorded in the trace")
	bench := flag.Bool("bench", false, "run the benchmark route (replay/bench.json) rendered offscreen every tick; prints checkpoint telemetry; with -trace and -shots dir")
	shots := flag.String("shots", "", "with -bench: write a PNG per checkpoint into this directory")
	every := flag.Uint64("every", 60, "with -replay: print a checkpoint every N ticks")
	reportPath := flag.String("report", "", "with -replay: render the route offscreen twice (cold, then warm) at one tick per frame, at most -frames each, and write the baseline report (JSON)")
	size := flag.String("size", "", "with -report: the offscreen target, WIDTHxHEIGHT (default 1024x640)")
	flag.BoolVar(&gpuTime, "gpu-time", true, "with -report or -trace: time each pass on the GPU where the device has timestamp queries")
	flag.BoolVar(&sparksOn, "sparks", false, "a GPU particle emitter in the corridor (render.Emitter3D), stepped a tick a frame")
	flag.Parse()
	var err error
	switch {
	case *reportPath != "":
		if *replayPath == "" {
			err = fmt.Errorf("-report needs -replay route.json (the benchmark route is %s)", filepath.Join(replayDir(), "bench.json"))
			break
		}
		err = runReport(*replayPath, *reportPath, *build, *size, *frames)
	case *bench:
		err = runBench(replayDir(), *tracePath, *shots, *build)
	case *replayPath != "" && *tracePath != "":
		err = traceReplay(*replayPath, *tracePath, *build, *shot)
	case *replayPath != "":
		err = runReplay(*replayPath, *every, *shot)
	case *shot != "":
		var s *fpsSim
		if s, err = scriptedWalk(); err == nil {
			err = headless(*shot, s)
		}
	default:
		err = run(*frames)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "fps:", err)
		os.Exit(1)
	}
}

func frame(dev *gpu.Device, q *gpu.Queue, r3 *render.Renderer3D, r2 *render.Renderer2D,
	u *ui.UI, l *level, cam pose,
	view, depthView *gpu.TextureView, w, h int) error {
	return framePhased(dev, q, r3, r2, u, l, cam, view, depthView, w, h, noPhase, nil, 0)
}

func noPhase(string) func() { return func() {} }

// The phases of a rendered frame, as framePhased names them (the report
// adds "update" before them and "gpuWait" after).
const (
	phaseBuild  = "build"  // the scene's frame: its draw list queued into the 3D renderer
	phaseEncode = "encode" // the 3D renderer's passes encoded (its uploads included)
	phaseHUD    = "hud"    // the HUD laid out, batched and encoded
	phaseSubmit = "submit" // the command buffer finished and submitted
)

// passHUD is the HUD pass's label in the GPU pass times, beside the 3D
// renderer's own (render.PassShadowSun, render.PassMain).
const passHUD = "hud"

// framePhased is frame with each phase timed: phase opens a named span
// and returns the func that closes it. With a timer (nil: none) the
// frame's passes are timed on the GPU as frame number frameIndex; the
// times come out of the timer's Collect some frames later.
func framePhased(dev *gpu.Device, q *gpu.Queue, r3 *render.Renderer3D, r2 *render.Renderer2D,
	u *ui.UI, l *level, cam pose,
	view, depthView *gpu.TextureView, w, h int, phase func(string) func(),
	timer *render.PassTimer, frameIndex int) error {
	end := phase(phaseBuild)
	vp, eye := cam.viewProj(w, h)
	r3.Begin(vp, lightDir, eye)
	err := l.draw(r3)
	stepSparks(r3) // -sparks
	end()
	if err != nil {
		return err
	}

	end = phase(phaseEncode)
	enc := dev.CreateCommandEncoder()
	timer.Begin(enc, frameIndex)
	err = r3.Render(enc, view, depthView, gpu.Color{R: 0.10, G: 0.11, B: 0.14, A: 1})
	end()
	if err != nil {
		return err
	}
	end = phase(phaseHUD)
	r2.Begin(w, h)
	u.Frame(float32(w), float32(h))
	enc.PassLabel(passHUD)
	pass := enc.BeginRenderPassLoad(view)
	err = r2.Flush(pass)
	pass.End()
	end()
	if err != nil {
		return err
	}
	end = phase(phaseSubmit)
	timer.End(enc) // the timestamps' resolve and copy: no draw, no upload
	q.Submit(enc.Finish())
	end()
	return nil
}

// hud builds the crosshair + status overlay.
func hud(p *player, w, h float32) ui.Element {
	dim := ui.RGB(0x9aa0ac)
	cross := ui.Div().Size(4, 4).Rounded(2).Bg(ui.RGBA{R: 1, G: 1, B: 1, A: 0.8})
	status := "walk to the green plate to open the door"
	col := dim
	if p.inZone {
		status = "plate active — door opening"
		col = ui.RGBA{R: 0.25, G: 0.85, B: 0.45, A: 1}
	}
	ground := "airborne"
	if p.char.OnGround {
		ground = "grounded"
	}
	bar := ui.Div().Row().Gap(14).P(8).Bg(ui.RGBA{A: 0.5}).Rounded(8).Children(
		ui.Text(status, col).SizePx(13),
		ui.Text(ground, dim).SizePx(13),
		ui.Text("WASD move · drag look · Space jump", dim).SizePx(13),
	)
	return ui.Div().Children(
		ui.Overlay(cross, w/2-2, h/2-2),
		ui.Overlay(bar, 14, h-46),
	)
}

func run(maxFrames int) error {
	win, err := app.NewWindow(app.Options{Title: "graphics: fps walkthrough", Width: 1024, Height: 640})
	if err != nil {
		return err
	}
	defer win.Destroy()
	inst, err := gpu.NewInstance(plat.LibPaths()...)
	if err != nil {
		return err
	}
	surface, err := plat.NewSurface(inst, win)
	if err != nil {
		return err
	}
	adapter, err := inst.RequestAdapter(surface)
	if err != nil {
		return err
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		return err
	}
	queue := device.Queue()
	format := surface.PreferredFormat(adapter)
	w, h := win.Size()
	surface.Configure(device, w, h, format)

	r3, err := render.New3D(device, queue, format)
	if err != nil {
		return err
	}
	r3.SetShadowArea(core.V3(0, 0, 10), 16)
	r2, err := render.New2D(device, queue, format)
	if err != nil {
		return err
	}
	font, err := r2.NewFont(fontBytes(), 15)
	if err != nil {
		return err
	}

	s, err := newFPSSim()
	if err != nil {
		return err
	}
	l, p := s.l, s.p
	tk := newTicker(s, liveTickHz)
	u := ui.New(r2, font, func() ui.Element { return hud(p, float32(w), float32(h)) })
	in := shell.NewInput()
	snd := newSounds()
	wasOpening := false

	depth := device.CreateDepthTexture(w, h)
	depthView := depth.CreateView()
	last := time.Now()
	var lookX, lookY float32
	var haveLast bool
	var mouseFrame []app.MouseEvent
	rendered := 0
	plateEnters := 0
	var alpha float32
	win.EachFrame(func() bool {
		now := time.Now()
		elapsed := now.Sub(last)
		last = now

		keys := win.KeyEvents()
		mouseFrame = win.MouseEvents()
		in.DrainEvents(keys, mouseFrame)
		// Mouse look: pointer capture (click to grab, Esc to release) gives
		// relative deltas the simulation reads; uncaptured, a drag looks,
		// turned into the same deltas.
		var mouse []app.MouseEvent
		if win.PointerCaptured() {
			mouse = mouseFrame
			if in.Pressed(app.KeyEscape, 0) {
				win.SetPointerCapture(false)
			}
		} else {
			if in.MouseClicked() {
				win.SetPointerCapture(true)
			}
			if in.MouseDown() && haveLast {
				const k = 0.005 / 0.0022 // drag-look rate in capture deltas
				mouse = append(mouse, app.MouseEvent{Kind: app.MouseMove, DX: (in.MouseX - lookX) * k, DY: (in.MouseY - lookY) * k})
			}
		}
		lookX, lookY, haveLast = in.MouseX, in.MouseY, true

		// The simulation runs at fixed ticks (liveTickHz); the frame draws
		// between the last two, alpha of the way.
		pads := app.Gamepads()
		_, alpha = tk.frame(elapsed, action.Input{Keys: keys, Mouse: mouse, Pads: pads[:], Focused: win.Focused()})
		// Audio feedback: plate entry pings, the door rumbles as it starts.
		if p.plateEnters != plateEnters {
			snd.play(snd.ping)
			plateEnters = p.plateEnters
		}
		opening := l.doorUp > 0 && l.doorUp < 1
		if opening && !wasOpening {
			snd.play(snd.whoosh)
		}
		wasOpening = opening

		if nw, nh := win.Size(); nw != w || nh != h {
			w, h = nw, nh
			surface.Configure(device, w, h, format)
			depthView.Release()
			depth.Release()
			depth = device.CreateDepthTexture(w, h)
			depthView = depth.CreateView()
		}
		tex, ok := surface.CurrentTexture()
		if !ok {
			surface.Configure(device, w, h, format)
			return true
		}
		view := tex.CreateView()
		err := s.drawAt(alpha, func(cam pose) error {
			return frame(device, queue, r3, r2, u, l, cam, view, depthView, w, h)
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "fps:", err)
			return false
		}
		// Present BEFORE releasing the swapchain texture — releasing
		// first drops the reference presentation needs and the
		// swapchain slot leaks until acquire blocks (frozen window).
		surface.Present()
		view.Release()
		tex.Release()
		rendered++
		return maxFrames == 0 || rendered < maxFrames
	})
	return nil
}

func dead(v float32) float32 {
	if v > -0.15 && v < 0.15 {
		return 0
	}
	return v
}

// offscreen is the GPU state for rendering the walkthrough with no window.
type offscreen struct {
	device    *gpu.Device
	queue     *gpu.Queue
	target    *gpu.Texture
	view      *gpu.TextureView
	depthView *gpu.TextureView
	r3        *render.Renderer3D
	r2        *render.Renderer2D
	u         *ui.UI
	p         *player // whose state the HUD shows
	adapter   string  // the GPU adapter's name and backend
	w, h      int
	// timer times the passes on the GPU for the report and the trace; nil
	// when the device has no timestamp queries or -gpu-time=false.
	timer *render.PassTimer
}

// gpuTime is -gpu-time: whether the report and the trace time passes on
// the GPU where the device can.
var gpuTime = true

// gpuTiming is what a trace or report of this target says of GPU pass
// times.
func (o *offscreen) gpuTiming() string {
	if o.timer == nil {
		return frametrace.GPUTimingUnsupported
	}
	return frametrace.GPUTimingTimestamps
}

// renderTimed is render with the frame's passes timed on the GPU as the
// frame rec is recording, and the times that have arrived for earlier
// frames added to them.
func (o *offscreen) renderTimed(s *fpsSim, rec *frametrace.Recorder) error {
	err := framePhased(o.device, o.queue, o.r3, o.r2, o.u, s.l, s.pose(), o.view, o.depthView, o.w, o.h, noPhase, o.timer, rec.FrameIndex())
	if o.timer != nil { // the method value is made only when there is a timer
		o.timer.Collect(rec.GPUPass)
	}
	return err
}

// gpuFlushTimeout bounds the wait for the last frames' GPU times at the
// end of a run.
const gpuFlushTimeout = 5 * time.Second

const offW, offH = 1024, 640

func newOffscreen(s *fpsSim) (*offscreen, error) { return newOffscreenSized(s, offW, offH) }

// newOffscreenSized is newOffscreen with a target of w by h pixels.
func newOffscreenSized(s *fpsSim, w, h int) (*offscreen, error) {
	inst, err := gpu.NewInstance(plat.LibPaths()...)
	if err != nil {
		return nil, err
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		return nil, err
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		return nil, err
	}
	o := &offscreen{device: device, queue: device.Queue(), adapter: adapter.Name(), p: s.p, w: w, h: h}
	o.target = device.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	o.view = o.target.CreateView()
	o.depthView = device.CreateDepthTexture(w, h).CreateView()
	if o.r3, err = render.New3D(device, o.queue, gpu.FormatRGBA8Unorm); err != nil {
		return nil, err
	}
	o.r3.SetShadowArea(core.V3(0, 0, 10), 16)
	if o.r2, err = render.New2D(device, o.queue, gpu.FormatRGBA8Unorm); err != nil {
		return nil, err
	}
	font, err := o.r2.NewFont(fontBytes(), 15)
	if err != nil {
		return nil, err
	}
	o.u = ui.New(o.r2, font, func() ui.Element { return hud(o.p, float32(o.w), float32(o.h)) })
	if gpuTime {
		// A trace submits several frames in the time the GPU draws one
		// (nothing presents, nothing waits), so the timer keeps many
		// frames' results on their way back; past that a frame goes
		// untimed rather than the run waiting.
		o.timer = render.NewPassTimerSized(device, 0, 256)
	}
	return o, nil
}

// render draws the simulation's current state into the offscreen target.
func (o *offscreen) render(s *fpsSim) error {
	return frame(o.device, o.queue, o.r3, o.r2, o.u, s.l, s.pose(), o.view, o.depthView, o.w, o.h)
}

// png reads the target back into a PNG file.
func (o *offscreen) png(path string) error {
	pix, err := o.device.ReadTexture(o.queue, o.target, o.w, o.h)
	if err != nil {
		return err
	}
	img := &image.RGBA{Pix: pix, Stride: o.w * 4, Rect: image.Rect(0, 0, o.w, o.h)}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		return err
	}
	fmt.Println("wrote", path)
	return nil
}

// headless renders the first-person frame of a simulated walk (scripted
// or replayed) to a PNG.
func headless(path string, s *fpsSim) error {
	o, err := newOffscreen(s)
	if err != nil {
		return err
	}
	if err := o.render(s); err != nil {
		return err
	}
	return o.png(path)
}

// scriptedWalk is the -screenshot walk, driven as a player would drive
// it: an app.Headless host takes injected key events, and the live loop's
// own Input and keyMove turn them into movement. Hold W onto the pressure
// plate (z≈13), let go, and stand while the door slides open, then turn
// around for the shot: the landing with the animated character.
// replay/plate.json is the same walk as a replay.
func scriptedWalk() (*fpsSim, error) {
	s, err := newFPSSim()
	if err != nil {
		return nil, err
	}
	l, p := s.l, s.p
	host := app.NewHeadless(app.Options{Width: 1024, Height: 640})
	defer host.Destroy()
	in := shell.NewInput()
	const dt = 1.0 / 60
	for i := 0; i < 290; i++ {
		switch i {
		case 0:
			host.InjectKey(app.KeyEvent{Rune: 'w', Down: true})
		case 200:
			host.InjectKey(app.KeyEvent{Rune: 'w', Down: false})
		}
		host.Step(func() bool {
			in.DrainEvents(host.KeyEvents(), host.MouseEvents())
			l.step(dt, p.inZone)
			p.update(dt, keyMove(in), [2]float32{}, false)
			return true
		})
	}
	p.yaw = math32.Pi
	p.pitch = -0.05
	if !p.inZone && l.doorUp < 0.9 {
		return nil, fmt.Errorf("scripted walk never opened the door (pos %+v, doorUp %v)", p.char.Pos, l.doorUp)
	}
	return s, nil
}

// keyMove is the keyboard's walk direction (WASD), shared by the live loop
// and the headless script.
func keyMove(in *shell.Input) core.Vec3 {
	var move core.Vec3
	if in.Rune('w') {
		move.Z++
	}
	if in.Rune('s') {
		move.Z--
	}
	if in.Rune('d') {
		move.X++
	}
	if in.Rune('a') {
		move.X--
	}
	return move
}
