package render

// Temporal anti-aliasing, for Post. The scene renderer offsets its
// projection by a different fraction of a pixel every frame (Jitter, a
// Halton (2, 3) sequence of eight), so over eight frames each pixel is
// sampled at eight places inside it; Post keeps a history of what it showed
// and blends each new frame into it at a tenth. A still picture converges
// to an eight-times supersampled one: a needle thinner than a pixel, which
// a single sample catches in one frame and misses in the next, settles to
// its share of the pixel instead of shimmering.
//
// The history moves with the camera: each pixel's point, rebuilt from the
// nearest depth round it (perspective or logarithmic, as the other depth
// passes do), is projected with the previous frame's camera (the one
// motion blur uses, so UsePreviousView and ResetMotion apply to both), and
// the history is read there through a Catmull-Rom filter, which does not
// soften it the way a bilinear read would. What the history shows that the
// pixel's neighbourhood no longer does is clipped to that neighbourhood's
// colour range (3×3, in YCoCg, tightened to the mean ± 1.25 standard
// deviations), so a camera pan leaves no ghosts. A point that was hidden
// last frame (its distance does not match the one the history kept there)
// starts afresh; this test runs only where the camera's travel moves
// things by more than a fraction of a pixel, because a sub-pixel needle
// comes and goes from a pixel's depth from frame to frame. Such a pixel —
// its nearest surface changing again and again, counted in the history's
// alpha — keeps its history unclipped while the motion is slow and nothing
// nearer arrives: in some of the jitter's frames the needle is missing
// from the whole neighbourhood, and clipping would wipe it each time. (A
// drone leaving a pixel changes it once, and is still clipped away.)
// Things that move by themselves: a walking figure's outline changes pixels
// again and again too, which would be taken for such a needle and held: the
// figure where it has left (a trail of dots behind it), the background
// where it has arrived (dots on its body).
//
// With motion vectors (UseVelocity; View3D asks for them while TAA is on:
// velocity.go) the renderer's material draws say, pixel by pixel, how far
// their surface moved across the screen since the frame before, the
// camera's motion and their own together. The resolve reads the motion of
// the nearest surface round the pixel (the same neighbour the depth is
// taken from, so an outline carries its thing's motion a pixel out) and
// looks the history up there, so a moving thing keeps its history and is
// anti-aliased like a still one, where the camera's motion alone would
// have looked it up on the background behind. Where the two agree within a
// twentieth of a pixel (a thing that does not move by itself: the motion
// target's half floats and the depth buffer say the same of it) the
// camera's is kept, so a still scene is resolved bit for bit as it was
// without motion vectors, whatever the camera does. A pixel whose surface
// moved by itself (its motion is not the camera's by a quarter of a pixel,
// or it was drawn with no known place a frame ago) never holds, and its
// count of flickers starts again, so the background it uncovers a frame
// later does not hold the thing's colour either. Where no motion was
// written (the sky, the plain Draw* path with its CPU-skinned models,
// particles) the camera's motion is used as before.
//
// What a thing uncovers when it moves on, or is taken away (a teleport,
// Renderer3D.Teleported), is dropped, not clipped: the history kept there a
// surface nearer than any round the pixel now, and what it shows is the
// thing that left, which the colours round the pixel may well allow (a
// dark box in front of a striped wall). The pixel takes the new frame
// whole. This holds whatever moved, the camera or the thing, with motion
// vectors or without; it leaves out a pixel that was flickering (a
// needle's, whose depth comes and goes by itself), and the pixels just
// outside a still thing, which the jitter takes it out of in some frames
// (it still stands two pixels off, and its motion says it stands; where
// no motion is written, the history says so: a thing that stands was
// never on the pixel's far side, two pixels the other way, and one that
// moved on by more than that was). A thing that moves by less, with no
// motion written and not named with Renderer3D.Mover, leaves its last
// two pixels to the clip. And
// the rim of a solid thing is no needle: where a nearer surface comes into
// the pixels round one and reaches three pixels beyond, the pixel's count
// of flickers starts again, so it does not hold what the thing leaves
// when it goes (its shadow on the floor, for four frames, before). What
// depth cannot tell stays with the clip: the floor right behind a thing's
// foot is as far as the thing, within the tolerance.
//
// The same the other way round: where a thing has come to stand that the
// history, read where the motion says the pixel was, kept a farther
// surface for, the history shows what the thing now covers, and is
// dropped. That is a thing with no motion of its own written: one that
// was not there a frame ago, a plain draw, or a blended surface (glass,
// water), which leaves the motion of what is behind it in the target
// (velocity.go) so that what is seen through a moving pane keeps its own
// history and is not dragged along with the pane. Only inside a solid
// thing: all nine pixels round the pixel are on it, which a needle never
// is and a still thing's rim never comes to be in one frame of the
// jitter; the thing's outermost pixel is left to the clip.
//
// Reconstruction. With an output size of its own (Post.SetOutputSize) the
// history is larger than the scene: the scene, its depth and its motion
// stay at the scene's size, jittered by fractions of a scene pixel, and
// each pixel of the history takes the scene samples that were taken
// nearest its centre, each by how near (a Gaussian of half an output
// pixel), at taaBlendUp for a sample on the centre. The jitter's cycle
// grows with the output pixels a scene pixel covers (32 samples at half
// the size each way), and does not stop while the camera moves. The
// neighbourhood is the nine scene pixels round the one the output pixel
// lies in, the same from frame to frame whatever the jitter, as at the
// scene's own size; the colours the history is clipped to are weighted by
// how near the output pixel each was taken, since nine scene pixels reach
// three output pixels each way and a thing that far off would keep its
// trail. A pixel without a history, one whose history is dropped, and one
// that moves (by itself, or with a camera past half a scene pixel to two
// a frame) takes a smooth estimate from the nine instead (a Gaussian of
// half a scene pixel) at the full share: what moves has no history to
// sharpen, only one to keep up with. So a still picture gains the detail
// of the output size over the cycle, and a moving one is the scene's size
// enlarged, as it was when the last pass stretched it. Everything else
// here is the same pass and the same rules: at one size the arithmetic is
// what it was.
//
// Without motion vectors, and for what has none, the clip and that rule
// keep a mover from ghosting, and nothing holds inside the screen rectangles of
// what the renderer knows to move by itself, this frame and the last
// (movers.go: every skinned model drawn, and what Renderer3D.Mover names);
// the rectangles of models whose every pixel has motion vectors are left
// out. PostSettings.TAAMovers clips everywhere. The blend runs on exposed,
// tone-compressed colour (c / (1 + luma)), so one hot sample cannot
// dominate a pixel.
//
// The pass runs on the HDR image after the atmosphere and before motion
// blur and the bloom. FXAA is skipped while it is on, and the final pass
// sharpens a little more.

import (
	"math"
	"strings"
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// taaUniforms mirrors the WGSL TaaU struct.
type taaUniforms struct {
	Reproj core.Mat4                // this frame's view space to the previous frame's clip space
	M      core.Vec4                // x 1 = the history holds, y the eye's travel in pixels at distance 1, z the new frame's weight, w how much of the clip a still picture lets go
	Ride   core.Mat4                // Reproj for a point that rides with the eye (Post.RideRadius)
	R      core.Vec4                // x the ride radius, y how many of Mv are set, z 1 = the motion target holds this frame's motion vectors, w how much nearer the history's surface was, at most, where a pixel counts as uncovered (taaGone; 0: none does)
	S      core.Vec4                // y the chance a frame that a flickering pixel's count falls
	Mv     [2 * maxMovers]core.Vec4 // where things move by themselves, this frame and the last: uv rectangles
}

// Temporal anti-aliasing's constants: the jitter's cycle, the new frame's
// share of each pixel, and the sharpening added to PostSettings.Sharpen.
const (
	taaSamples = 8
	taaBlend   = 0.1
	// taaBlendUp is the new frame's share while an output size is
	// reconstructed, for a sample that falls on the output pixel's centre;
	// one that falls beside it counts for less (the resolve's weight), so
	// on average a frame gives about a third of this. taaSamplesMost caps
	// the jitter's cycle, which grows with the output pixels a scene pixel
	// covers.
	taaBlendUp     = 0.2
	taaSamplesMost = 64
	taaDecay       = 0.15 // the chance a frame that a flickering pixel's count falls, over a cycle of taaSamples
	taaSharpen     = 0.1
	taaHold        = 1
	// taaMoverPad widens a mover's rectangle, in pixels: the resolve reads
	// the nearest depth of the pixels round each one, and the scene is
	// drawn up to half a pixel off (the jitter).
	taaMoverPad = 3
	// taaMovingPx is the reprojection, in pixels, past which a frame counts
	// as moving: its history is clipped hard and largely replaced, so the
	// new frame's own aliasing shows through and FXAA runs as well.
	taaMovingPx = 1.0
	// taaStillPx is where a moving frame counts as still again: lower, so a
	// camera drifting near a pixel a frame does not switch FXAA and the
	// jitter on and off every few frames (a pop each time).
	taaStillPx = 0.5
	// taaGone is the most the surface the history kept must have been
	// nearer than the nearest one round the pixel now, in log2 of 1 + the
	// distance, for the pixel to count as uncovered (a quarter further);
	// on a surface whose distance varies little round the pixel, less.
	taaGone = 0.3
)

// taaScreenMotion is how far, in pixels, the camera's motion moves a point
// ten units ahead at the centre and toward each corner of the picture: the
// largest of the five.
func taaScreenMotion(reproj, proj core.Mat4, w, h int) float32 {
	if proj[0] == 0 || proj[5] == 0 {
		return 0
	}
	const d = 10
	var most float32
	for _, n := range [][2]float32{{0, 0}, {-0.8, -0.8}, {0.8, -0.8}, {-0.8, 0.8}, {0.8, 0.8}} {
		c := reproj.MulVec4(core.V4(n[0]/proj[0]*d, n[1]/proj[5]*d, -d, 1))
		if c.W <= 1e-6 {
			return 1e9
		}
		dx := (c.X/c.W - n[0]) * float32(w) / 2
		dy := (c.Y/c.W - n[1]) * float32(h) / 2
		most = max(most, dx*dx+dy*dy)
	}
	return float32(math.Sqrt(float64(most)))
}

type postTAA struct {
	on     bool       // the pass runs this frame
	moving bool       // the camera moves the picture by a pixel or more this frame
	valid  bool       // hist[1-k] holds the last frame's result
	jit    [2]float32 // the scene's jitter this frame (NDC)
	next   [2]float32 // the jitter Jitter handed out
	asked  bool       // Jitter was called since the last Render

	from   *Renderer3D // whose movers the frame's are (UseShadow); nil: none
	movers moverSet    // the last frame's

	// Motion vectors (UseVelocity): the target the renderer's main pass
	// writes them into, made the first time a frame asks; who was asked
	// this frame; and whether the last frame's resolve read them.
	vel     postTex
	velOf   *Renderer3D
	velUsed bool
	bgVel   *gpu.TextureView // the motion target the bind groups name (nil: none, a stand-in)

	hist   [2]postTex // the result, frame by frame in turn; alpha keeps log2(1 + distance)
	uni    *gpu.Buffer
	pl     *gpu.RenderPipeline
	plUp   *gpu.RenderPipeline // the resolve that reconstructs an output size (taaUpWGSL), built when one is first asked for
	plCopy *gpu.RenderPipeline
	bg     [2]*gpu.BindGroup   // frame k: p.pre and hist[1-k] into hist[k]
	bgOf   *gpu.RenderPipeline // the resolve the groups were made for: pl or plUp
	bgCopy [2]*gpu.BindGroup   // hist[k] into p.lit
}

func (p *Post) taaCameraMoving(cam postCamera) bool {
	limit := float32(taaMovingPx)
	if p.taa.moving {
		limit = taaStillPx
	}
	return !cam.ok || taaScreenMotion(cam.reproj, p.Projection, p.w, p.h) > limit
}

// Jitter is the offset, in NDC, to add to this frame's projection for
// temporal anti-aliasing (PostSettings.TAA): x and y within half a pixel
// of the scene target either way (a pixel is 2/w by 2/h in NDC). A
// renderer offsets its clip-space position by (dx·w, dy·w) — for a
// projection matrix, JitterProjection does it — and leaves Post.Projection
// as it was: Post takes the jitter back out wherever it rebuilds points
// from depth. Call it once a frame after Resize and before Render; a frame
// that does not call it is taken to be drawn without jitter. View3D does
// it for a Renderer3D. It is (0, 0) while TAA is off.
func (p *Post) Jitter() (dx, dy float32) {
	if !p.Settings.TAA || p.w == 0 {
		p.taa.asked = false
		return 0, 0
	}
	// Use this frame's camera before the scene is rasterised. Using the
	// last frame's verdict offsets edges on the first frame of a pan. While
	// an output size is reconstructed the jitter never stops: the resolve
	// puts every sample where it was taken, so a moving picture does not
	// shake with it, and without it no output pixel would ever get a
	// sample of its own.
	n := taaSamples
	if p.reconstructs() {
		n = p.taaCycle()
	} else if p.Projection[0] != 0 && p.taaCameraMoving(p.camera()) {
		p.taa.next, p.taa.asked = [2]float32{}, true
		return 0, 0
	}
	i := p.frame%n + 1
	dx = (halton(i, 2) - 0.5) * 2 / float32(p.w)
	dy = (halton(i, 3) - 0.5) * 2 / float32(p.h)
	p.taa.next, p.taa.asked = [2]float32{dx, dy}, true
	return dx, dy
}

// taaCycle is the length of the jitter's cycle: eight samples for each
// scene pixel, and as many more as it has output pixels to fill while an
// output size is reconstructed (32 at half the size each way).
func (p *Post) taaCycle() int {
	if !p.reconstructs() {
		return taaSamples
	}
	n := int(math.Ceil(taaSamples * float64(p.outW) * float64(p.outH) / (float64(p.w) * float64(p.h))))
	return min(max(n, taaSamples), taaSamplesMost)
}

// JitterProjection offsets a projection (or view-projection) matrix by
// (dx, dy) in NDC: every point lands dx, dy further across the screen,
// whatever its depth. For Post.Jitter.
func JitterProjection(m core.Mat4, dx, dy float32) core.Mat4 {
	for c := 0; c < 4; c++ {
		m[c*4] += dx * m[c*4+3]
		m[c*4+1] += dy * m[c*4+3]
	}
	return m
}

// halton is the i-th element (from 1) of the van der Corput sequence in
// base b.
func halton(i, b int) float32 {
	f, r := float32(1), float32(0)
	for ; i > 0; i /= b {
		f /= float32(b)
		r += f * float32(i%b)
	}
	return r
}

// ResetHistory says that nothing Post remembers of the frames before holds
// for the next one: a camera cut, a teleport of the player, a level
// swapped under a camera that did not move. The next Render takes nothing
// from temporal anti-aliasing's history (its picture is the new frame
// alone, as a first frame is: drawn without jitter, unless an output size
// is reconstructed, where the jitter never stops and the frame is one
// jittered sample of the scene enlarged), the temporal filter
// (PostSettings.Temporal) starts its average again, and the previous
// camera is forgotten as by ResetMotion, so the frame is not blurred. The
// eye's adaptation is kept: it is the scene's brightness, not its picture.
// So are the traced bounce and the sky's sheen a Renderer3D reads from the
// frame before (BounceView, SheenView): they are one frame late by design,
// and carry one frame of the scene before a cut. Call it before the
// frame's Jitter.
func (p *Post) ResetHistory() {
	p.ResetMotion()
	p.taa.valid = false
	p.histValid = false
}

// taaPipelines makes sure the two passes are built (on first use), with
// their uniforms. False: they cannot be.
func (p *Post) taaPipelines() bool {
	t := &p.taa
	if t.pl != nil && t.plCopy != nil {
		return true
	}
	p.pipe(&t.pl, "post-taa", postTAAWGSL, "fs", gpu.FormatRGBA16Float)
	p.pipe(&t.plCopy, "post-taa-copy", postCopyWGSL, "fs", gpu.FormatRGBA16Float)
	if t.pl == nil || t.plCopy == nil {
		return false
	}
	if t.uni == nil {
		t.uni = p.device.CreateBuffer(gpu.BufferUniform|gpu.BufferCopyDst, int(unsafe.Sizeof(taaUniforms{})))
	}
	return true
}

// taaUpWGSL is the resolve that reconstructs an output size: the same
// source with its constant set. It is a pipeline of its own, not a branch
// on a uniform, because the resolve at one size must not pay for it: the
// shader compilers evaluate both sides of such branches (measured: 1.4 ms
// of 3.2 at 1080p on the development machine's integrated GPU).
func taaUpWGSL() string {
	const off, on = "const taa_up = false;", "const taa_up = true;"
	if strings.Count(postTAAWGSL, off) != 1 {
		panic("render: postTAAWGSL must hold " + off + " exactly once")
	}
	return strings.Replace(postTAAWGSL, off, on, 1)
}

// taaUpPipeline makes sure the reconstructing resolve is built (the first
// time an output size is asked for); false if it cannot be.
func (p *Post) taaUpPipeline() bool {
	t := &p.taa
	if t.plUp == nil && !p.pipeFailed[&t.plUp] {
		p.pipe(&t.plUp, "post-taa-up", taaUpWGSL(), "fs", gpu.FormatRGBA16Float)
	}
	return t.plUp != nil
}

// preTarget makes sure p.pre, the scene with the air before the passes
// that follow it, exists.
func (p *Post) preTarget() {
	if p.pre.tex == nil {
		t := p.device.CreateTexture2D(p.w, p.h, gpu.FormatRGBA16Float, gpu.TextureRenderAttachment|gpu.TextureBinding)
		p.pre = postTex{tex: t, view: t.CreateView(), w: p.w, h: p.h}
	}
}

// taaSetup decides whether the pass runs this frame and with what history,
// and takes in the jitter the scene was drawn with. It runs before the
// frame's uniforms are written.
func (p *Post) taaSetup(cam postCamera) {
	t := &p.taa
	t.jit = [2]float32{}
	if t.asked {
		t.jit = t.next
	}
	t.asked = false
	// What moves by itself: where it is now and where it was a frame ago,
	// which is where it leaves its trail.
	var now moverSet
	if t.from != nil {
		now = t.from.movers
	}
	was := t.movers
	t.movers = now
	// The frame's motion vectors: the renderer that was asked wrote them,
	// and knew the frame before.
	vel := t.velOf != nil && t.velOf.velocityFor(p) && !taaNoVelocity
	wasVel := t.velUsed
	t.velOf, t.velUsed = nil, false
	t.on = p.Settings.TAA && p.Projection[0] != 0 && p.taaPipelines()
	if !t.on {
		t.valid = false
		return
	}
	t.velUsed = vel
	p.preTarget()
	if t.hist[0].tex == nil {
		// The history is at the output size: the scene's, unless another
		// is reconstructed (SetOutputSize).
		for i := range t.hist {
			tx := p.device.CreateTexture2D(p.ow, p.oh, gpu.FormatRGBA16Float, gpu.TextureRenderAttachment|gpu.TextureBinding)
			t.hist[i] = postTex{tex: tx, view: tx.CreateView(), w: p.ow, h: p.oh}
		}
		lc := t.plCopy.BindGroupLayout(0)
		for k := range t.bgCopy {
			t.bgCopy[k] = p.device.CreateBindGroup(lc, gpu.BindGroupEntry{Binding: 0, TextureView: t.hist[k].view})
		}
		lc.Release()
		t.valid = false
	}
	// The resolve's groups name the motion target: made here, and again
	// when the target first exists (a renderer was asked after TAA's first
	// frame). Without one the eye's adaptation stands in, unread.
	pl := t.pl
	if p.ow != p.w || p.oh != p.h {
		pl = t.plUp
	}
	if t.bg[0] == nil || t.bgVel != t.vel.view || t.bgOf != pl {
		t.bgOf = pl
		l := pl.BindGroupLayout(0)
		for k := range t.bg {
			if t.bg[k] != nil {
				t.bg[k].Release()
			}
			motion := t.vel.view
			if motion == nil {
				motion = p.adapt[1-k].view
			}
			t.bg[k] = p.device.CreateBindGroup(l,
				gpu.BindGroupEntry{Binding: 0, Sampler: p.linear},
				gpu.BindGroupEntry{Binding: 1, TextureView: p.pre.view},
				gpu.BindGroupEntry{Binding: 2, TextureView: t.hist[1-k].view},
				gpu.BindGroupEntry{Binding: 3, TextureView: p.depthView},
				gpu.BindGroupEntry{Binding: 4, Buffer: p.uni},
				gpu.BindGroupEntry{Binding: 5, Buffer: t.uni},
				gpu.BindGroupEntry{Binding: 6, TextureView: p.adapt[1-k].view},
				gpu.BindGroupEntry{Binding: 7, TextureView: motion})
		}
		l.Release()
		t.bgVel = t.vel.view
	}
	t.moving = p.taaCameraMoving(cam)
	hold := float32(taaHold)
	if p.Settings.TAAMovers {
		hold = 0
	}
	u := taaUniforms{Reproj: cam.reproj, M: core.V4(0, cam.travel*p.Projection[5]*float32(p.h)*0.5, taaBlend, hold),
		Ride: cam.ride, R: core.V4(max(p.RideRadius, 0), 0, 0, taaGone), S: core.V4(0, taaDecay, 0, 0)}
	if p.ow != p.w || p.oh != p.h {
		// Reconstruction: a longer cycle, in which a needle is missed for
		// as many more frames.
		u.S = core.V4(0, taaDecay*taaSamples/float32(p.taaCycle()), 0, 0)
		u.M.Z = taaBlendUp
	}
	if taaNoGone {
		u.R.W = 0
	}
	if hold > 0 && !taaNoMovers {
		// Wider by the pixels the resolve reads round each one.
		px, py := taaMoverPad/float32(p.w), taaMoverPad/float32(p.h)
		// A rectangle of things whose every pixel has motion vectors is
		// left out: the resolve knows them pixel by pixel (the last frame's
		// when that frame's resolve read its motion too).
		n := 0
		for i, s := range [2]*moverSet{&now, &was} {
			for j, b := range s.r[:s.n] {
				if s.vel[j] && vel && (i == 0 || wasVel) && !taaKeepMovers {
					continue
				}
				u.Mv[n] = core.V4(b.X-px, b.Y-py, b.Z+px, b.W+py)
				n++
			}
		}
		u.R.Y = float32(n)
	}
	if vel {
		u.R.Z = 1
	}
	if t.valid && cam.ok {
		u.M.X = 1
	}
	p.queue.WriteBuffer(t.uni, 0, unsafe.Slice((*byte)(unsafe.Pointer(&u)), unsafe.Sizeof(u)))
}

// taaRender records the resolve of frame k (p.pre and the history into
// hist[k]) and, unless motion blur follows and reads hist[k] itself, its
// copy into p.lit.
func (p *Post) taaRender(enc *gpu.CommandEncoder, k int, blur bool) {
	t := &p.taa
	pass := func(view *gpu.TextureView, pl *gpu.RenderPipeline, bg *gpu.BindGroup) {
		rp := enc.BeginRenderPass(view, gpu.Color{})
		rp.SetPipeline(pl)
		rp.SetBindGroup(0, bg)
		rp.Draw(3, 1, 0, 0)
		rp.End()
	}
	pass(t.hist[k].view, t.bgOf, t.bg[k])
	if !blur {
		pass(p.lit.view, t.plCopy, t.bgCopy[k])
	}
	t.valid = true
}

// taaReleaseOutput frees the history (at the output size) and the groups
// that name it: the next frame starts afresh.
func (p *Post) taaReleaseOutput() {
	t := &p.taa
	for k := range t.bg {
		for _, bg := range []**gpu.BindGroup{&t.bg[k], &t.bgCopy[k]} {
			if *bg != nil {
				(*bg).Release()
				*bg = nil
			}
		}
		t.hist[k].release()
	}
	t.valid = false
}

// taaReleaseScene frees what is at the scene's size, the motion target,
// and the resolve's groups, which name the scene's targets. The history
// stays, and holds: it is in output pixels.
func (p *Post) taaReleaseScene() {
	t := &p.taa
	for k := range t.bg {
		if t.bg[k] != nil {
			t.bg[k].Release()
			t.bg[k] = nil
		}
	}
	t.vel.release()
	t.velOf, t.velUsed, t.bgVel = nil, false, nil
}

// UseVelocity asks r, after its Begin and before its Render into SceneView,
// to write this frame's motion vectors beside the picture (velocity.go),
// for temporal anti-aliasing to follow what moves by itself. It does
// nothing while TAA is off: no target is made, and the renderer draws the
// frame with the pipelines and the passes it always did. The target (two
// half floats a pixel) is made the first time a frame asks at this size.
// Call it every frame, as View3D does; a frame that does not is resolved
// from the camera's motion alone.
func (p *Post) UseVelocity(r *Renderer3D) {
	t := &p.taa
	t.velOf = nil
	if r == nil || !p.Settings.TAA || p.scene == nil || p.Projection[0] == 0 {
		return
	}
	if t.vel.tex == nil {
		t.vel = p.target(p.w, p.h, velFormat)
	}
	r.setVelocity(t.vel.view, p)
	t.velOf = r
}

func (p *Post) taaRelease() {
	p.taaReleaseOutput()
	p.taaReleaseScene()
	for _, pl := range []**gpu.RenderPipeline{&p.taa.pl, &p.taa.plUp, &p.taa.plCopy} {
		if *pl != nil {
			(*pl).Release()
			*pl = nil
		}
	}
	if p.taa.uni != nil {
		p.taa.uni.Release()
		p.taa.uni = nil
	}
}

// taaMoverSlots is TaaU.mv's length, as WGSL: 2 * maxMovers.
const taaMoverSlots = "16"

var _ = [1]struct{}{}[2*maxMovers-16]

// taaNoMovers leaves the movers' rectangles out of the resolve, as before
// there were any: the tests compare the picture with and without.
// taaNoVelocity has the resolve ignore the motion vectors a frame wrote,
// and taaKeepMovers keeps the rectangles the motion vectors stand in for.
// taaNoGone leaves uncovered pixels to the clip, as before they were told.
var taaNoMovers, taaNoVelocity, taaKeepMovers, taaNoGone bool

// postTAAWGSL: the resolve. The output's alpha keeps log2(1 + distance) of
// the nearest surface round the pixel (taaSky for the sky), for the next
// frame's disocclusion test.
const postTAAWGSL = `
@group(0) @binding(0) var samp : sampler;
@group(0) @binding(1) var src : texture_2d<f32>;
@group(0) @binding(2) var hist : texture_2d<f32>;
@group(0) @binding(3) var depth : texture_depth_2d;
@group(0) @binding(4) var<uniform> U : PostU;
struct TaaU { reproj : mat4x4f, m : vec4f, ride : mat4x4f, r : vec4f, s : vec4f, mv : array<vec4f, ` + taaMoverSlots + `> };
@group(0) @binding(5) var<uniform> T : TaaU;
// Whether the history is at a size of its own, larger than the scene's
// (Post.SetOutputSize): the pipeline that reconstructs has true here
// (taaUpWGSL).
const taa_up = false;
@group(0) @binding(6) var adapt : texture_2d<f32>;
@group(0) @binding(7) var motion : texture_2d<f32>;
` + postDepthWGSL + postExposureWGSL + `
const taaSky = 31.0;
// Exposed colour compressed into 0…1 (and back), so the blend and the
// clip see what the eye will, and a hot sample weighs no more than white.
fn compress(c : vec3f) -> vec3f { return c / (1.0 + luma(c)); }
fn expand(c : vec3f) -> vec3f { return c / max(1.0 - luma(c), 1e-3); }
fn ycocg(c : vec3f) -> vec3f {
    return vec3f(0.25 * c.r + 0.5 * c.g + 0.25 * c.b, 0.5 * c.r - 0.5 * c.b, -0.25 * c.r + 0.5 * c.g - 0.25 * c.b);
}
fn rgb(y : vec3f) -> vec3f { return vec3f(y.x + y.y - y.z, y.x + y.z, y.x - y.y - y.z); }
// The history through a Catmull-Rom filter in five bilinear taps (the
// corners' weights are small enough to leave out).
fn history(uv : vec2f, dims : vec2f) -> vec3f {
    let pos = uv * dims;
    let t1 = floor(pos - 0.5) + 0.5;
    let f = pos - t1;
    let w0 = f * (-0.5 + f * (1.0 - 0.5 * f));
    let w1 = 1.0 + f * f * (-2.5 + 1.5 * f);
    let w2 = f * (0.5 + f * (2.0 - 1.5 * f));
    let w3 = f * f * (-0.5 + 0.5 * f);
    let w12 = w1 + w2;
    let t0 = (t1 - 1.0) / dims;
    let t3 = (t1 + 2.0) / dims;
    let t12 = (t1 + w2 / w12) / dims;
    var c = textureSampleLevel(hist, samp, vec2f(t12.x, t0.y), 0.0).rgb * (w12.x * w0.y);
    c += textureSampleLevel(hist, samp, vec2f(t0.x, t12.y), 0.0).rgb * (w0.x * w12.y);
    c += textureSampleLevel(hist, samp, t12, 0.0).rgb * (w12.x * w12.y);
    c += textureSampleLevel(hist, samp, vec2f(t3.x, t12.y), 0.0).rgb * (w3.x * w12.y);
    c += textureSampleLevel(hist, samp, vec2f(t12.x, t3.y), 0.0).rgb * (w12.x * w3.y);
    let ws = w12.x * w0.y + w0.x * w12.y + w12.x * w12.y + w3.x * w12.y + w12.x * w3.y;
    return max(c / ws, vec3f(0.0));
}
const taa_ring = array<vec2i, 8>(vec2i(-1, -1), vec2i(0, -1), vec2i(1, -1), vec2i(-1, 0), vec2i(1, 0), vec2i(-1, 1), vec2i(0, 1), vec2i(1, 1));
// How much nearer the history's surface must have been than the nearest
// one round a pixel now (kept as near; far is the farthest depth round it)
// for the pixel to count as uncovered.
fn depth_spread(near : f32, far : f32) -> f32 {
    var kf = taaSky;
    if (far < 0.99999) { kf = min(log2(1.0 + view_dist(far)), 30.0); }
    return kf - near;
}
// h pulled toward the box's centre until it lies inside the box.
fn clip_box(lo : vec3f, hi : vec3f, h : vec3f) -> vec3f {
    let c = 0.5 * (lo + hi);
    let ext = 0.5 * (hi - lo) + vec3f(1e-4);
    let v = h - c;
    let a = abs(v / ext);
    let m = max(a.x, max(a.y, a.z));
    if (m > 1.0) { return c + v / m; }
    return h;
}
@fragment fn fs(in : VOut) -> @location(0) vec4f {
    // dims is the scene's size (its picture, depth and motion), hdims the
    // history's, which is this pass's target: the same, unless an output
    // size is reconstructed (taa_up). Then c is the scene pixel this output
    // pixel's centre lies in, whatever the jitter (so the neighbourhood,
    // and what it says of the nearest surface, is the same from frame to
    // frame, as it is for a pixel of the scene's own size), and off where
    // that pixel's sample was taken, from the centre, in scene pixels (the
    // scene pixel at uv saw the point at uv less the jitter).
    let dims = vec2f(textureDimensions(src));
    let hdims = vec2f(textureDimensions(hist));
    let cmax = vec2i(dims) - 1;
    let up = taa_up;
    var c = vec2i(in.pos.xy);
    var off = vec2f(0.0);
    if (up) {
        c = clamp(vec2i(in.uv * dims), vec2i(0), cmax);
        off = ((vec2f(c) + 0.5) / dims - vec2f(U.jit.x, -U.jit.y) * 0.5 - in.uv) * dims;
    }
    let e = max(exposure(), 1e-4);
    var raw = max(textureLoad(src, c, 0).rgb, vec3f(0.0));
    // The 3×3 neighbourhood's colour statistics, and its nearest surface.
    // Reconstructing, also the picture at this output pixel from the nine
    // samples, each by how near it was taken: narrowly (sharp: the nearest
    // sample, unless two lie as near; half an output pixel) for a pixel
    // with a history to add it to, and widely (wide: smooth, half a scene
    // pixel) for one without, or one in motion.
    var m1 = vec3f(0.0); var m2 = vec3f(0.0); var mw = 0.0;
    var lo = vec3f(1e9); var hi = vec3f(-1e9);
    var dn = 2.0; var cn = c; var df = 0.0;
    var sharp = vec4f(0.0); var wide = vec4f(0.0);
    for (var y = -1; y <= 1; y++) {
        for (var x = -1; x <= 1; x++) {
            let q = clamp(c + vec2i(x, y), vec2i(0), cmax);
            let t = compress(max(textureLoad(src, q, 0).rgb, vec3f(0.0)) * e);
            let s = ycocg(t);
            lo = min(lo, s); hi = max(hi, s);
            let d = textureLoad(depth, q, 0);
            if (d < dn) { dn = d; cn = q; }
            df = max(df, d);
            // The statistics the history is clipped to: the nine alike,
            // or, reconstructing, each by how near this output pixel it
            // was taken (at half the size the nine reach three output
            // pixels each way, and a thing that far off would keep its
            // trail).
            var ws = 1.0;
            if (up) {
                let os = off + vec2f(f32(x), f32(y));   // in scene pixels
                let oo = os * hdims / dims;             // in output pixels
                sharp += vec4f(t, 1.0) * exp(-2.0 * dot(oo, oo));
                wide += vec4f(t, 1.0) * exp(-2.0 * dot(os, os));
                ws = exp(-dot(os, os));
            }
            m1 += s * ws; m2 += s * s * ws; mw += ws;
        }
    }
    // How much this frame counts for the pixel: all, where a sample fell on
    // the centre; a seventh, where the nearest is a whole output pixel off.
    var weight = 1.0;
    if (up) {
        weight = min(sharp.a, 1.0);
        raw = expand(clamp(wide.rgb / max(wide.a, 1e-6), vec3f(0.0), vec3f(0.999))) / e;
    }
    let sky = dn >= 0.99999;
    var keep = taaSky;
    if (!sky) { keep = min(log2(1.0 + view_dist(dn)), 30.0); }
    if (T.m.x < 0.5) { return vec4f(raw, keep); }   // no history: a cut, the first frame
    // Where the nearest point was last frame (the sky: only the turn moves it).
    let un = (vec2f(cn) + 0.5) / dims;
    var pc : vec4f;
    if (sky) {
        pc = T.reproj * vec4f(view_pos(un, 1.0), 0.0);
    } else {
        let vd = view_dist(dn);
        var rp = T.reproj;
        if (vd < T.r.x) { rp = T.ride; }            // it rides with the eye: the turn alone
        pc = rp * vec4f(view_pos(un, vd), 1.0);
    }
    if (pc.w <= 1e-6) { return vec4f(raw, keep); }
    let puv = vec2f(pc.x / pc.w * 0.5 + 0.5, 0.5 - pc.y / pc.w * 0.5);
    var vel = unjitter(un) - puv;                   // the camera's motion here, in uv
    let cvel = vel;
    // The motion the renderer wrote for that nearest surface (velocity.go):
    // the camera's and its own together. own is how far it moved by
    // itself, in pixels; a surface drawn with no known place a frame ago
    // (x = 200) moved, no one knows how far, and one with no motion
    // written (x = 100: the sky, a plain draw) is the camera's alone.
    var own = 0.0;
    if (T.r.z > 0.5) {
        let mv = textureLoad(motion, cn, 0).xy;
        if (mv.x > 150.0) {
            own = 1e3;
        } else if (mv.x < 50.0) {
            own = length((mv - vel) * dims);
            if (own > 0.05) { vel = mv; }           // else the two agree: a thing that stands
        }
    }
    let huv = in.uv - vel;
    if (any(huv < vec2f(0.0)) || any(huv > vec2f(1.0))) { return vec4f(raw, keep); }
    // What the history kept there: the nearest distance, and how much the
    // pixel has been flickering (0…3).
    let ha = textureLoad(hist, vec2i(clamp(huv * hdims, vec2f(0.0), hdims - 1.0)), 0).a;
    let hf = clamp(floor(ha / 32.0), 0.0, 3.0);
    let hk = ha - hf * 32.0;
    var expect = taaSky;
    if (!sky) { expect = min(log2(1.0 + pc.w), 30.0); }
    // The nearest surface round the pixel changed. A thing thinner than a
    // pixel comes and goes from it with the jitter; a pixel where that
    // keeps happening is flickering, and keeps its history unclipped.
    let changed = abs(hk - expect) > 0.12;
    var f = hf;
    if (changed) {
        f = min(hf + 1.0, 3.0);
        // Not the rim of something solid, though: its nearest surface comes
        // and goes from the pixels just outside it too, with the jitter, and
        // such a pixel would hold what the thing left there when it goes
        // (its shadow on the floor). Where a nearer surface came in from a
        // pixel beside this one, the three pixels beyond that one tell: all
        // of them on it too, it is no needle (which is thinner than a pixel
        // one way at least), and the count starts again.
        if (T.r.w > 0.0 && expect < hk && any(cn != c)) {
            let o = cn - c;
            var s1 = vec2i(o.y, o.x); var s2 = -s1;       // beside 2o, for o along an axis
            if (o.x != 0 && o.y != 0) { s1 = vec2i(-o.x, 0); s2 = vec2i(0, -o.y); }
            var solid = true;
            for (var i = 0; i < 3; i++) {
                var q = c + 2 * o;
                if (i == 1) { q += s1; }
                if (i == 2) { q += s2; }
                let d2 = textureLoad(depth, clamp(q, vec2i(0), cmax), 0);
                if (d2 >= 0.99999 || abs(log2(1.0 + view_dist(d2)) - keep) > 0.12) { solid = false; }
            }
            if (solid) { f = 0.0; }
        }
    } else if (ign(in.pos.xy + vec2f(U.p3.x * 3593.0, U.p3.x * 1931.0)) < T.s.y) {
        f = max(hf - 1.0, 0.0);
    }
    // What moves by itself is no needle: its count starts again, so the
    // pixels it uncovers next do not hold what it left there.
    if (own > 0.25) { f = 0.0; }
    let flick = select(0.0, 1.0, hf >= 2.0 && own <= 0.25);
    let came = select(0.0, 1.0, expect < hk - 0.3);  // something nearer came in
    // A point the history did not see (it kept a different distance there,
    // and the eye's travel moves things by a pixel's fraction).
    let near = exp2(min(hk, expect)) - 1.0;
    let parallax = T.m.y / max(near, 1e-3);
    let fresh = smoothstep(0.15, 0.4, abs(hk - expect)) * smoothstep(0.25, 1.0, parallax);
    // The history, clipped to the colours round the pixel now, except
    // where it flickers: a needle missing from the whole neighbourhood in
    // some of the jitter's frames would be wiped from the history each time.
    let mu = m1 / mw;
    let sd = sqrt(max(m2 / mw - mu * mu, vec3f(0.0)));
    let hraw = ycocg(compress(history(huv, hdims) * e));
    let px = length(vel * dims);
    // Only a still picture holds: any reprojection at all (a turning or
    // moving camera, a fraction of a pixel up) clips the history again, or
    // a thin edge flagged as flickering smears along the motion.
    var hold = T.m.w * flick * (1.0 - came) * (1.0 - smoothstep(0.1, 0.6, px));
    // Nor where something moves by itself (a walking figure): its outline
    // flickers too, and held it trails behind and leaves the background on it.
    var mover = own > 0.25;
    for (var i = 0; i < i32(T.r.y); i++) {
        let b = T.mv[i];
        if (in.uv.x >= b.x && in.uv.y >= b.y && in.uv.x <= b.z && in.uv.y <= b.w) { hold = 0.0; mover = true; }
    }
    // What stood here has gone (a thing that moved on, or was taken away):
    // the history kept a surface nearer than any round the pixel now, in a
    // pixel whose nearest surface had been steady (not a needle's, which
    // comes and goes; where things are known to move nothing counts as a
    // needle). What the history shows there is the thing that left, and
    // the colours round the pixel may well allow it (a patterned wall
    // behind a dark box), so it is not clipped but dropped. Nearer by how
    // much: more than the pixels round this one differ among themselves
    // (the history is read up to a pixel off, which on a floor seen at a
    // slant is a step in distance), and by taaGone at most.
    var left = 0.0;
    // spread: how much the nine pixels' distances differ among themselves.
    let spread = depth_spread(keep, df);
    if (T.r.w > 0.0 && (hf < 2.0 || mover) && hk < expect - min(T.r.w, 0.06 + spread)) {
        left = 1.0;
        // Unless it still stands just outside the pixels round this one
        // and does not move: the rim of a still thing, which the jitter
        // takes out of them in some frames and not in others.
        if (!mover) {
            for (var i = 0; i < 8; i++) {
                let q = clamp(c + 2 * taa_ring[i], vec2i(0), cmax);
                let d = textureLoad(depth, q, 0);
                if (d < 0.99999 && abs(log2(1.0 + view_dist(d)) - hk) < 0.12) {
                    var moves = false;
                    if (T.r.z > 0.5) {
                        let mv = textureLoad(motion, q, 0).xy;
                        moves = mv.x > 150.0 || (mv.x < 50.0 && length((mv - cvel) * dims) > 0.25);
                    } else {
                        // No motion is written. A thing that stands has
                        // never been on the far side of this pixel, two
                        // pixels the other way; one that has moved on by
                        // more than that covered it a frame ago, and the
                        // history kept it there as it did here: the same
                        // surface, and as much nearer than what is round
                        // the pixel now (not the floor it stands on, which
                        // is as near two pixels along).
                        let ho = clamp((huv - 2.0 * vec2f(taa_ring[i]) / dims) * hdims, vec2f(0.0), hdims - 1.0);
                        let ko = textureLoad(hist, vec2i(ho), 0).a;
                        let kk = ko - clamp(floor(ko / 32.0), 0.0, 3.0) * 32.0;
                        moves = abs(kk - hk) < 0.12 && kk < expect - min(T.r.w, 0.06 + spread);
                    }
                    if (!moves) { left = 0.0; }
                }
            }
        }
    }
    // And the other way round: a thing has come to stand here that the
    // history, read where the motion says this pixel was, knows nothing of
    // (it kept a farther surface there, for all nine pixels round it): a
    // thing with no motion of its own written, such as a pane of glass,
    // which leaves the motion of what is behind it, or one that was not
    // there at all a frame ago. What the history shows is what it covers
    // now, and it is dropped too. Only inside a solid thing: all nine
    // pixels are on it (the farthest of them is as near as the nearest).
    // A needle, which comes into a pixel with the jitter, covers a line of
    // them at most, and gathers in the history; and the jitter cannot
    // bring a still thing's rim that far in one frame (from outside all
    // nine to over all nine is two pixels, and two of the jitter's offsets
    // are less than one apart). The thing's outermost pixel is left to the
    // clip.
    if (left < 0.5 && T.r.w > 0.0 && (hf < 2.0 || mover) && spread < 0.12 && hk > expect + min(T.r.w, 0.06 + spread)) {
        left = 1.0;
    }
    let h = mix(clip_box(max(lo, mu - 1.25 * sd), min(hi, mu + 1.25 * sd), hraw), hraw, hold);
    var cur = ycocg(compress(raw * e));
    // More of the new frame while moving, where the resampling blurs.
    var a = mix(T.m.z, T.m.z * 2.0, clamp(px / 8.0, 0.0, 1.0));
    var mixed = mix(h, cur, max(a, max(fresh, left)));
    if (up) {
        // The history takes the sharp picture, by how near the sample fell.
        // What moves (by itself, or with a camera past half a scene pixel
        // to two a frame) has no history to sharpen, only one to keep up
        // with: it takes the smooth picture at the full share, as a pixel
        // of the scene's own size does; and so does one whose history is
        // dropped, whole.
        var mo = max(clamp((px - 0.5) / 1.5, 0.0, 1.0), clamp(own * 2.0, 0.0, 1.0));
        if (mover) { mo = 1.0; }
        let now = mix(ycocg(sharp.rgb / max(sharp.a, 1e-6)), cur, mo);
        mixed = mix(mix(h, now, a * mix(weight, 1.0, mo)), cur, max(fresh, left));
    }
    let out = expand(clamp(rgb(mixed), vec3f(0.0), vec3f(0.999))) / e;
    let alpha = keep + 32.0 * f;
    if (any(out != out) || any(out > vec3f(6e4))) { return vec4f(raw, alpha); }
    return vec4f(out, alpha);
}
`
