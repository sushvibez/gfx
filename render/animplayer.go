package render

// AnimationPlayer plays glTF clips on a Model — the Godot AnimationPlayer
// shape, with crossfading:
//
//	player := render.NewAnimationPlayer(model, doc.Animations)
//	player.Play("Idle", render.PlayOpts{Loop: true})
//	// on a state change:
//	player.Play("Firing Rifle", render.PlayOpts{Fade: 0.15})
//	// per frame:
//	player.Advance(dt)
//	model.Draw(r3, transform)
//
// Advance samples the current clip into the model's node pose and
// recomputes item transforms. While a fade is running BOTH clips are
// sampled — each into its own gltf.Pose buffer, starting from the model's
// rest pose so joints only one clip drives fade against rest — and the two
// are mixed per joint (translation/scale lerp, rotation short-arc slerp)
// before being written back into the hierarchy. Buffers are reused, so a
// blended frame allocates nothing.

import "github.com/sushvibez/gfx/render/gltf"

// PlayOpts configures one Play call.
type PlayOpts struct {
	Loop  bool    // wrap at the clip end (else clamp, stop and report Finished)
	Fade  float32 // seconds to crossfade from the pose currently playing
	Speed float32 // playback rate; 0 means 1
}

// AnimationPlayer drives a Model's node pose from a clip list.
type AnimationPlayer struct {
	// Loop is the running clip's looping flag. PlayOpts.Loop writes it, a
	// Play/PlayIndex without options inherits it, and flipping it mid-clip
	// takes effect immediately (the pre-crossfade API's behaviour).
	Loop bool

	// OnFinished fires once when a non-looping clip reaches its end.
	OnFinished func(name string)
	// onLoop fires each time a looping clip wraps (SetClipCallbacks).
	onLoop func(name string)

	model *Model
	clips []gltf.Animation
	rest  gltf.Pose // model's bind pose: the baseline every sample starts from

	current  int
	t        float32
	speed    float32
	playing  bool
	finished bool

	// Crossfade source: the clip that was playing when Play(Fade>0) ran.
	prev      int
	prevT     float32
	prevSpeed float32
	prevLoop  bool
	fading    bool
	fadeT     float32
	fadeLen   float32

	poseCur, posePrev, poseOut gltf.Pose
	lastOut                    gltf.Pose // the pose apply last wrote

	// cursors holds, per clip, the key each channel was last sampled at:
	// this player's place in the clip, which other players share. A clip
	// playing as both sides of a crossfade (a restart with a fade) sends
	// its cursor back and forth, which costs searches, not correctness.
	cursors []gltf.KeyCursor

	// Interrupted crossfade (G3-04): a Play with a fade while a fade is in
	// flight fades from the blended pose as it stood (poseFrom, frozen)
	// rather than from the outgoing clip alone, so the pose does not jump;
	// fromWeights is what that frozen pose was made of.
	frozen      bool
	poseFrom    gltf.Pose
	fromWeights []ClipWeight

	// Clip events (G3-04): markers by clip index, fired by Advance.
	marks   map[int][]ClipMark
	OnEvent func(e AnimEvent)
	events  []pendingEvent

	// Layers above the pose (G3-26, animlayers.go); nil until Layers().
	layers *AnimLayers
	// A layer's own player has layer set: it samples into its buffers and
	// never writes the model, which the base player does after mixing the
	// layers. stale says its buffers are behind its state (it samples only
	// when its pose is asked for, so a layer at weight 0 samples nothing).
	layer *AnimLayer
	stale bool
	// held is set by Stop and cleared by Resume and Play: while it is set
	// Advance moves nothing, the layers included, whatever state the
	// player's own clip is in.
	held bool
}

// ClipWeight is one clip's share of the pose.
type ClipWeight struct {
	Clip   string
	Weight float32
}

// ClipMark is a named instant in a clip (a footstep, a hit frame).
type ClipMark struct {
	Time float32 // seconds into the clip
	Name string
}

// AnimEvent is a ClipMark a clip passed.
type AnimEvent struct {
	Clip string
	Name string
	Time float32 // the mark's time in its clip
}

type pendingEvent struct {
	at    float32 // seconds into the Advance step at which it was passed
	order int     // tie-break: the outgoing clip first, then marks in time order
	e     AnimEvent
}

// NewAnimationPlayer wraps a model with its document's clips.
func NewAnimationPlayer(m *Model, clips []gltf.Animation) *AnimationPlayer {
	p := &AnimationPlayer{Loop: true, model: m, clips: clips, current: -1, prev: -1, speed: 1}
	if m != nil {
		p.rest = gltf.NewPose(m.nodes)
		p.poseCur = gltf.NewPose(m.nodes)
		p.posePrev = gltf.NewPose(m.nodes)
		p.poseOut = gltf.NewPose(m.nodes)
	}
	return p
}

// Clips returns the clip names in order.
func (p *AnimationPlayer) Clips() []string {
	out := make([]string, len(p.clips))
	for i := range p.clips {
		out[i] = p.clips[i].Name
	}
	return out
}

// SetClipCallbacks registers the clip lifecycle hooks: finished fires once
// when a non-looping clip hits its end (same hook as OnFinished), looped
// fires every time a looping clip wraps. Either may be nil.
func (p *AnimationPlayer) SetClipCallbacks(finished, looped func(name string)) {
	p.OnFinished, p.onLoop = finished, looped
}

// Play starts the named clip, optionally crossfading from the current pose
// (false if the name is unknown). With no PlayOpts it behaves like the
// pre-crossfade API: restart at t=0 with the player's Loop flag.
func (p *AnimationPlayer) Play(name string, opts ...PlayOpts) bool {
	for i := range p.clips {
		if p.clips[i].Name == name {
			p.PlayIndex(i, opts...)
			return true
		}
	}
	return false
}

// PlayIndex starts clip i from t=0 with the same options as Play.
func (p *AnimationPlayer) PlayIndex(i int, opts ...PlayOpts) {
	if i < 0 || i >= len(p.clips) {
		return
	}
	o := PlayOpts{Loop: p.Loop}
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.Speed == 0 {
		o.Speed = 1
	}
	// Crossfade from whatever is on screen now (including a fade already in
	// flight: its blended result is what the new clip fades away from —
	// approximated by the outgoing clip, which is where that blend is
	// heading).
	switch {
	case o.Fade > 0 && p.current >= 0 && p.fading && p.fadeLen > 0:
		// Interrupted mid-fade: fade from the pose on screen, frozen.
		p.fromWeights = p.Weights()
		if p.model != nil {
			if p.poseFrom.Len() != len(p.model.nodes) {
				p.poseFrom = gltf.NewPose(p.model.nodes)
			}
			from := p.currentOutput()
			p.poseFrom.Reset(from)
			copy(p.poseFrom.Touched, from.Touched) // what it drives, it keeps driving
		}
		p.frozen, p.prev = true, -1
		p.fading, p.fadeT, p.fadeLen = true, 0, o.Fade
	case o.Fade > 0 && p.current >= 0:
		p.prev, p.prevT = p.current, p.t
		p.prevSpeed, p.prevLoop = p.speed, p.Loop
		p.frozen, p.fromWeights = false, nil
		p.fading, p.fadeT, p.fadeLen = true, 0, o.Fade
	default:
		p.fading, p.frozen, p.fromWeights = false, false, nil
	}
	p.current, p.t = i, 0
	p.Loop, p.speed = o.Loop, o.Speed
	p.playing, p.finished, p.held = true, false, false
	p.apply()
}

// Stop halts playback, freezing the last pose (it is not reset to rest and
// not blended away — a held stance). The player's layers are held with it,
// also when its own clip has ended or it never played one.
func (p *AnimationPlayer) Stop() { p.playing, p.held = false, true }

// unload leaves the player with no clip, as before its first Play.
func (p *AnimationPlayer) unload() {
	p.current, p.prev = -1, -1
	p.playing, p.finished, p.held = false, false, false
	p.fading, p.frozen, p.fromWeights = false, false, nil
}

// Resume restarts a stopped player from where Stop froze it, and lets its
// layers go on.
func (p *AnimationPlayer) Resume() {
	p.held = false
	if p.current >= 0 && !p.finished {
		p.playing = true
	}
}

// Playing returns the name of the clip currently advancing, or "" when the
// player is stopped, finished or has never been started.
func (p *AnimationPlayer) Playing() string {
	if !p.playing || p.current < 0 {
		return ""
	}
	return p.clips[p.current].Name
}

// Current returns the loaded clip's name whether or not it is advancing
// (a frozen Stop() pose still reports its clip).
func (p *AnimationPlayer) Current() string {
	if p.current < 0 {
		return ""
	}
	return p.clips[p.current].Name
}

// IsPlaying reports whether a clip is advancing.
func (p *AnimationPlayer) IsPlaying() bool { return p.playing }

// Finished reports whether the current non-looping clip ran to its end.
// Looping clips never finish.
func (p *AnimationPlayer) Finished() bool { return p.finished }

// Fading reports whether a crossfade is in flight, and how far along it is
// (0 at the start, 1 at the end).
func (p *AnimationPlayer) Fading() (bool, float32) {
	if !p.fading || p.fadeLen <= 0 {
		return false, 1
	}
	return true, p.fadeT / p.fadeLen
}

// Speed returns the current playback rate.
func (p *AnimationPlayer) Speed() float32 { return p.speed }

// SetSpeed changes the playback rate of the running clip.
func (p *AnimationPlayer) SetSpeed(s float32) {
	if s != 0 {
		p.speed = s
	}
}

// Position returns the current clip time in seconds.
func (p *AnimationPlayer) Position() float32 { return p.t }

// Duration returns the current clip's length (0 when none).
func (p *AnimationPlayer) Duration() float32 {
	if p.current < 0 {
		return 0
	}
	return p.clips[p.current].Duration
}

// Advance moves playback by dt seconds and re-poses the model. A looping
// player wraps; a non-looping one clamps to the end, stops and reports
// Finished (firing OnFinished once). A running crossfade advances its
// outgoing clip too, so the blend mixes two live poses.
func (p *AnimationPlayer) Advance(dt float32) {
	if !p.playing || p.current < 0 {
		// A clip that has ended holds its end pose and a player that never
		// played holds the rest pose; the layers above either go on (an
		// action over a held stance). Stop holds everything, in any of
		// these states: the layers stand still with the player until
		// Resume or the next Play.
		if p.layers != nil && !p.held && p.layers.advance(dt) {
			p.apply()
		}
		return
	}
	var done bool
	p.events = p.events[:0]
	if p.fading && p.prev >= 0 && p.prev < len(p.clips) {
		p.collect(p.prev, p.prevT, dt, p.prevSpeed, p.prevLoop, 0)
	}
	p.collect(p.current, p.t, dt, p.speed, p.Loop, 1)
	p.t, done = advanceClip(p.t, dt*p.speed, p.clips[p.current].Duration, p.Loop)
	if done && p.Loop && p.onLoop != nil {
		p.onLoop(p.clips[p.current].Name)
	}
	if p.fading {
		if p.prev >= 0 && p.prev < len(p.clips) {
			p.prevT, _ = advanceClip(p.prevT, dt*p.prevSpeed, p.clips[p.prev].Duration, p.prevLoop)
		}
		p.fadeT += dt
		if p.fadeLen <= 0 || p.fadeT >= p.fadeLen {
			p.fading, p.prev, p.frozen, p.fromWeights = false, -1, false, nil
		}
	}
	p.fire()
	if done && !p.Loop {
		p.playing, p.finished = false, true
	}
	if p.layers != nil {
		p.layers.advance(dt)
	}
	p.apply()
	if done && !p.Loop && p.OnFinished != nil {
		p.OnFinished(p.clips[p.current].Name)
	}
}

// advanceClip moves t by dt within a clip of length d, returning the new
// time and whether it hit the end (wrapped when looping, clamped if not).
func advanceClip(t, dt, d float32, loop bool) (float32, bool) {
	t += dt
	if d <= 0 {
		return 0, false
	}
	switch {
	case t >= d:
		if !loop {
			return d, true
		}
		for t >= d {
			t -= d
		}
		return t, true
	case t < 0:
		if !loop {
			return 0, true
		}
		for t < 0 {
			t += d
		}
		return t, true
	}
	return t, false
}

// Seek jumps to an absolute clip time (clamped) and re-poses the model.
func (p *AnimationPlayer) Seek(t float32) {
	if p.current < 0 {
		return
	}
	if d := p.clips[p.current].Duration; t > d {
		t = d
	}
	if t < 0 {
		t = 0
	}
	p.t = t
	p.apply()
}

// apply re-poses the model: the player's own pose, the layers mixed over
// it, written into the nodes, and the world matrices. A layer's player
// writes nothing; it marks its pose stale and has the base player re-pose.
func (p *AnimationPlayer) apply() {
	if p.model == nil {
		return
	}
	if p.layer != nil {
		p.stale = true
		p.layer.changed()
		return
	}
	if p.current < 0 && p.layers == nil {
		return
	}
	out := p.evaluate()
	if p.layers != nil {
		out = p.layers.compose(out, p.rest)
	}
	out.Write(p.model.nodes)
	p.model.updateWorlds()
}

// fit sizes the buffers to the model (built after the player, or swapped).
func (p *AnimationPlayer) fit() {
	if p.poseCur.Len() == len(p.model.nodes) {
		return
	}
	p.rest = gltf.NewPose(p.model.nodes)
	if p.layer != nil && p.layer.ls.p.rest.Len() == len(p.model.nodes) {
		p.rest = p.layer.ls.p.rest // a layer blends against the base's rest pose
	}
	p.poseCur = gltf.NewPose(p.model.nodes)
	p.posePrev = gltf.NewPose(p.model.nodes)
	p.poseOut = gltf.NewPose(p.model.nodes)
}

// evaluate samples the clip(s) into the player's buffers and returns the
// pose (the rest pose, nothing touched, when no clip is loaded). It is the
// player's own pose, below any layers: what an interrupted crossfade
// freezes.
func (p *AnimationPlayer) evaluate() gltf.Pose {
	p.stale = false
	p.fit()
	p.poseCur.Reset(p.rest)
	out := p.poseCur
	if p.current >= 0 {
		if len(p.cursors) != len(p.clips) {
			p.cursors = make([]gltf.KeyCursor, len(p.clips))
		}
		p.clips[p.current].SampleCursor(p.t, p.poseCur, &p.cursors[p.current])
		switch {
		case p.fading && p.frozen && p.fadeLen > 0 && p.poseFrom.Len() == p.poseOut.Len():
			gltf.BlendPose(p.poseOut, p.poseFrom, p.poseCur, p.fadeT/p.fadeLen)
			out = p.poseOut
		case p.fading && p.prev >= 0 && p.prev < len(p.clips) && p.fadeLen > 0:
			p.posePrev.Reset(p.rest)
			p.clips[p.prev].SampleCursor(p.prevT, p.posePrev, &p.cursors[p.prev])
			gltf.BlendPose(p.poseOut, p.posePrev, p.poseCur, p.fadeT/p.fadeLen)
			out = p.poseOut
		}
	}
	p.lastOut = out
	return out
}

// currentOutput is the player's pose as its state stands: what the last
// apply wrote, or for a layer's player what it would sample now.
func (p *AnimationPlayer) currentOutput() gltf.Pose {
	if p.stale && p.model != nil {
		p.evaluate()
	}
	if p.lastOut.Len() == 0 {
		return p.rest
	}
	return p.lastOut
}

// Weights is each clip's share of the pose now: the current clip's, and
// while a crossfade runs, the outgoing clip's (or, after an interrupted
// crossfade, the clips the frozen pose was made of, scaled down together).
// Shares of one clip are summed; the order is outgoing first.
func (p *AnimationPlayer) Weights() []ClipWeight {
	if p.current < 0 {
		return nil
	}
	f := float32(1)
	if p.fading && p.fadeLen > 0 {
		f = min(max(p.fadeT/p.fadeLen, 0), 1)
	}
	var out []ClipWeight
	add := func(name string, w float32) {
		for i := range out {
			if out[i].Clip == name {
				out[i].Weight += w
				return
			}
		}
		out = append(out, ClipWeight{name, w})
	}
	if f < 1 {
		switch {
		case p.frozen:
			for _, w := range p.fromWeights {
				add(w.Clip, w.Weight*(1-f))
			}
		case p.prev >= 0 && p.prev < len(p.clips):
			add(p.clips[p.prev].Name, 1-f)
		}
	}
	add(p.clips[p.current].Name, f)
	return out
}

// SetClipEvents sets a clip's marks (replacing any it had); Advance fires
// OnEvent for each mark a playing clip passes — the current clip, and the
// outgoing one during a crossfade (a frozen pose passes none). Within one
// Advance they fire in the order they were passed; at the same instant the
// outgoing clip's come first. A mark at 0 fires as the clip starts, one at
// the clip's end as a non-looping clip finishes. Reports whether the clip
// exists.
func (p *AnimationPlayer) SetClipEvents(clip string, marks ...ClipMark) bool {
	for i := range p.clips {
		if p.clips[i].Name == clip {
			if p.marks == nil {
				p.marks = map[int][]ClipMark{}
			}
			ms := append([]ClipMark(nil), marks...)
			sortMarks(ms)
			p.marks[i] = ms
			return true
		}
	}
	return false
}

func sortMarks(ms []ClipMark) {
	for i := 1; i < len(ms); i++ {
		for j := i; j > 0 && ms[j].Time < ms[j-1].Time; j-- {
			ms[j], ms[j-1] = ms[j-1], ms[j]
		}
	}
}

// collect queues the marks clip c passes advancing from t by dt at speed
// (forward speeds; a reversed clip passes none), [t, t+dt·speed) wrapped
// for a loop, with the end included when a non-looping clip reaches it.
func (p *AnimationPlayer) collect(c int, t, dt, speed float32, loop bool, order int) {
	ms := p.marks[c]
	if len(ms) == 0 || speed <= 0 || dt <= 0 {
		return
	}
	d := p.clips[c].Duration
	if d <= 0 {
		return
	}
	end := t + dt*speed
	for base := float32(0); ; base += d {
		for _, m := range ms {
			at := base + m.Time
			hit := at >= t && at < end
			if !loop && base == 0 && m.Time >= d && end >= d && at >= t {
				hit = true // the end mark of a clip that finishes this step
			}
			if hit {
				p.events = append(p.events, pendingEvent{at: (at - t) / speed, order: order,
					e: AnimEvent{Clip: p.clips[c].Name, Name: m.Name, Time: m.Time}})
			}
		}
		if !loop || base+d >= end {
			break
		}
	}
}

// fire dispatches the step's events in the order they were passed.
func (p *AnimationPlayer) fire() {
	ev := p.events
	for i := 1; i < len(ev); i++ {
		for j := i; j > 0 && (ev[j].at < ev[j-1].at || ev[j].at == ev[j-1].at && ev[j].order < ev[j-1].order); j-- {
			ev[j], ev[j-1] = ev[j-1], ev[j]
		}
	}
	if p.OnEvent == nil {
		return
	}
	for _, e := range ev {
		p.OnEvent(e.e)
	}
}
