package render

import (
	"fmt"

	"github.com/sushvibez/gfx/gpu"
)

// Graph is the render graph (DESIGN.md §9, Unreal-RDG style, declared per
// frame): passes name what they read and write, the graph orders them by
// those dependencies, culls passes that never reach a presented target,
// pools transient resources across frames, and records everything into one
// command submission.
//
//	g := render.NewGraph(device, queue)
//	scene := g.Texture("scene", w, h)
//	g.Pass("scene", scene, clear, func(p *gpu.RenderPass) { ... })
//	g.PassToTarget("final", clear, func(p *gpu.RenderPass) { ... }, scene)
//	g.Execute(surfaceView)
//
// Resources (roadmap G3-11):
//
//   - Transient textures of any format — HDR (RGBA16Float), depth
//     (Depth32Float), RGBA8 — declared with TextureOf, and transient
//     buffers with Buffer. A transient lives from the first pass that uses
//     it to the last, in execution order: it is taken from the pool just
//     before its first pass and returned just after its last, so a later
//     pass may reuse the same GPU texture (aliasing). Lifetimes reports
//     what the last Execute did.
//   - Imported textures (Import) are someone else's — a window's target,
//     a renderer's — always valid, never pooled.
//   - History textures (History) persist across frames as a pair: this
//     frame's Current and last frame's Previous, swapped by Execute. The
//     first frame's Previous is cleared to zero (Fresh reports it). They
//     are never pooled or aliased.
//   - A pass declares its colour target, an optional depth target, and the
//     textures and buffers it reads and writes (AddPass). Execute validates
//     the frame before recording anything and fails naming the pass and the
//     resource: a transient read that no kept pass writes (missing
//     producer); a depth format as a colour target or a colour format as a
//     depth target, a texture both read and written by one pass, or a
//     transient written by two passes (illegal usage); a cycle.

// Graph is the per-frame render graph.
type Graph struct {
	device  *gpu.Device
	queue   *gpu.Queue
	pool    map[texKey][]*gpu.Texture // transient textures reused frame to frame
	bufPool map[int][]*gpu.Buffer
	used    map[texKey]int // the frame each size was last drawn into
	frame   int            // Execute calls so far
	texes   []*GraphTexture
	bufs    []*GraphBuffer
	passes  []*graphPass
	history map[string]*historyPair
	life    []Lifetime

	// A frame's declarations and Execute's working lists, kept from frame
	// to frame so that a frame through the graph allocates nothing for
	// them: the handles Reset took back, and the cull, the order and the
	// textures returned to the pool this frame.
	texFree  []*GraphTexture
	bufFree  []*GraphBuffer
	passFree []*graphPass
	keep     []bool
	done     []bool
	order    []int
	returned map[*gpu.Texture]bool
}

type texKey struct {
	w, h   int
	format gpu.TextureFormat
}

type resKind uint8

const (
	kindTransient resKind = iota
	kindImported
	kindHistory
)

// GraphTexture is a render-graph texture. Its GPU texture is valid during
// Execute (imported and history textures always). The handle is the
// frame's: the declarations after the next Reset use it again.
type GraphTexture struct {
	name   string
	key    texKey
	kind   resKind
	tex    *gpu.Texture
	view   *gpu.TextureView
	writer int // index of the pass that renders it, -1 if none
	// Execute's: the positions of the first and last kept pass using a
	// transient (live: some pass does).
	first, last int
	live        bool
}

// Texture reports the resolved GPU texture during pass execution (nil for
// an imported view).
func (t *GraphTexture) Texture() *gpu.Texture { return t.tex }

// View reports the resolved texture view during pass execution.
func (t *GraphTexture) View() *gpu.TextureView { return t.view }

// Name is the texture's declared name.
func (t *GraphTexture) Name() string { return t.name }

// GraphBuffer is a transient storage buffer.
type GraphBuffer struct {
	name   string
	size   int
	buf    *gpu.Buffer
	writer int
	// Execute's, as a GraphTexture's.
	first, last int
	live        bool
}

// Buffer reports the resolved GPU buffer during pass execution.
func (b *GraphBuffer) Buffer() *gpu.Buffer { return b.buf }

type graphPass struct {
	name      string
	target    *GraphTexture // nil = the presented target
	depth     *GraphTexture
	clear     gpu.Color
	reads     []*GraphTexture
	bufReads  []*GraphBuffer
	bufWrites []*GraphBuffer
	fn        func(*gpu.RenderPass)
	toTarget  bool
}

// PassDesc is what a pass uses.
type PassDesc struct {
	Color       *GraphTexture // nil with ToTarget: the presented target
	ToTarget    bool
	Depth       *GraphTexture // a depth target, cleared to 1 (nil: none)
	Clear       gpu.Color
	Reads       []*GraphTexture
	ReadBuffers []*GraphBuffer
	Writes      []*GraphBuffer
}

// Lifetime is one transient resource's span in the last Execute: the
// positions (in execution order) of the first and last pass using it, and
// whether its GPU texture was one an earlier resource of the frame had
// returned to the pool.
type Lifetime struct {
	Name        string
	First, Last int
	Aliased     bool
}

func NewGraph(device *gpu.Device, queue *gpu.Queue) *Graph {
	return &Graph{device: device, queue: queue, pool: map[texKey][]*gpu.Texture{}, bufPool: map[int][]*gpu.Buffer{},
		used: map[texKey]int{}, history: map[string]*historyPair{}}
}

// Reset clears the frame's declarations; call once per frame before
// declaring passes (Execute does it on completion as well).
func (g *Graph) Reset() {
	// The handles go back to be declared again (their fields are set
	// then: until then a handle reads as it did).
	g.texFree = append(g.texFree, g.texes...)
	g.bufFree = append(g.bufFree, g.bufs...)
	for _, p := range g.passes {
		*p = graphPass{} // the callback and what it holds are let go now
	}
	g.passFree = append(g.passFree, g.passes...)
	g.texes = g.texes[:0]
	g.bufs = g.bufs[:0]
	g.passes = g.passes[:0]
}

// newTexture declares a texture: a handle from an earlier frame when
// there is one.
func (g *Graph) newTexture(v GraphTexture) *GraphTexture {
	var t *GraphTexture
	if n := len(g.texFree); n > 0 {
		t, g.texFree = g.texFree[n-1], g.texFree[:n-1]
	} else {
		t = new(GraphTexture)
	}
	*t = v
	g.texes = append(g.texes, t)
	return t
}

// Texture declares a transient RGBA8 render target for this frame.
func (g *Graph) Texture(name string, w, h int) *GraphTexture {
	return g.TextureOf(name, w, h, gpu.FormatRGBA8Unorm)
}

// TextureOf declares a transient texture of any format for this frame.
func (g *Graph) TextureOf(name string, w, h int, f gpu.TextureFormat) *GraphTexture {
	return g.newTexture(GraphTexture{name: name, key: texKey{w, h, f}, writer: -1})
}

// Import declares a texture the graph does not own, by its view.
func (g *Graph) Import(name string, view *gpu.TextureView, w, h int, f gpu.TextureFormat) *GraphTexture {
	return g.newTexture(GraphTexture{name: name, key: texKey{w, h, f}, kind: kindImported, view: view, writer: -1})
}

// Buffer declares a transient storage buffer for this frame.
func (g *Graph) Buffer(name string, size int) *GraphBuffer {
	var b *GraphBuffer
	if n := len(g.bufFree); n > 0 {
		b, g.bufFree = g.bufFree[n-1], g.bufFree[:n-1]
	} else {
		b = new(GraphBuffer)
	}
	*b = GraphBuffer{name: name, size: size, writer: -1}
	g.bufs = append(g.bufs, b)
	return b
}

type historyPair struct {
	key   texKey
	tex   [2]*gpu.Texture
	view  [2]*gpu.TextureView
	cur   int  // which one this frame writes
	fresh bool // Previous has never been written
}

// History declares a texture that persists across frames: this frame's
// Current (written by a pass) and Previous (what Current was last frame).
// A change of size or format starts the history afresh.
func (g *Graph) History(name string, w, h int, f gpu.TextureFormat) (prev, cur *GraphTexture) {
	key := texKey{w, h, f}
	hp := g.history[name]
	if hp == nil || hp.key != key {
		if hp != nil {
			hp.release()
		}
		hp = &historyPair{key: key, fresh: true}
		for i := range hp.tex {
			hp.tex[i] = g.device.CreateTexture2D(w, h, f, gpu.TextureRenderAttachment|gpu.TextureBinding|gpu.TextureCopySrc)
			hp.view[i] = hp.tex[i].CreateView()
		}
		g.history[name] = hp
	}
	cur = g.newTexture(GraphTexture{name: name, key: key, kind: kindHistory, tex: hp.tex[hp.cur], view: hp.view[hp.cur], writer: -1})
	prev = g.newTexture(GraphTexture{name: name + ".prev", key: key, kind: kindHistory, tex: hp.tex[1-hp.cur], view: hp.view[1-hp.cur], writer: -1})
	return prev, cur
}

// Fresh reports whether a history's Previous has never been written (its
// first frame, or after a resize): it reads as zero.
func (g *Graph) Fresh(name string) bool {
	hp := g.history[name]
	return hp == nil || hp.fresh
}

func (hp *historyPair) release() {
	for i := range hp.tex {
		hp.view[i].Release()
		hp.tex[i].Release()
	}
}

// Pass declares a pass rendering into a transient texture. reads are the
// graph textures the pass samples; they order it after their writers.
//
// Resource lifetime: GPU objects a pass callback records (bind groups,
// images) must stay alive until Execute returns — Execute submits all
// passes as one command buffer.
func (g *Graph) Pass(name string, target *GraphTexture, clear gpu.Color, fn func(*gpu.RenderPass), reads ...*GraphTexture) {
	g.AddPass(name, PassDesc{Color: target, ToTarget: target == nil, Clear: clear, Reads: reads}, fn)
}

// PassToTarget declares a pass rendering into the presented target (the
// texture view handed to Execute).
func (g *Graph) PassToTarget(name string, clear gpu.Color, fn func(*gpu.RenderPass), reads ...*GraphTexture) {
	g.AddPass(name, PassDesc{ToTarget: true, Clear: clear, Reads: reads}, fn)
}

// AddPass declares a pass by what it uses.
func (g *Graph) AddPass(name string, d PassDesc, fn func(*gpu.RenderPass)) {
	var p *graphPass
	if n := len(g.passFree); n > 0 {
		p, g.passFree = g.passFree[n-1], g.passFree[:n-1]
	} else {
		p = new(graphPass)
	}
	*p = graphPass{name: name, target: d.Color, depth: d.Depth, clear: d.Clear, reads: d.Reads,
		bufReads: d.ReadBuffers, bufWrites: d.Writes, fn: fn, toTarget: d.ToTarget || d.Color == nil}
	idx := len(g.passes)
	g.passes = append(g.passes, p)
	if p.target != nil && p.target.writer < 0 {
		p.target.writer = idx
	}
	if p.depth != nil && p.depth.writer < 0 {
		p.depth.writer = idx
	}
	for _, b := range p.bufWrites {
		if b.writer < 0 {
			b.writer = idx
		}
	}
}

// writes reports whether pass i writes texture t.
func (p *graphPass) writes(t *GraphTexture) bool { return p.target == t || p.depth == t }

func isDepth(f gpu.TextureFormat) bool { return f == gpu.FormatDepth32Float }

// validate checks the kept passes (see the rules).
func (g *Graph) validate(keep []bool) error {
	// Two writers of one transient are an error whether or not either is
	// kept: which one the reader meant is not knowable.
	for i, p := range g.passes {
		for _, t := range []*GraphTexture{p.target, p.depth} {
			if t != nil && t.kind == kindTransient && t.writer != i {
				return fmt.Errorf("render: pass %q writes %q, which pass %q already writes", p.name, t.name, g.passes[t.writer].name)
			}
		}
		for _, b := range p.bufWrites {
			if b.writer != i {
				return fmt.Errorf("render: pass %q writes buffer %q, which pass %q already writes", p.name, b.name, g.passes[b.writer].name)
			}
		}
	}
	for i, p := range g.passes {
		if !keep[i] {
			continue
		}
		if p.target != nil && isDepth(p.target.key.format) {
			return fmt.Errorf("render: pass %q: depth texture %q used as a colour target", p.name, p.target.name)
		}
		if p.depth != nil && !isDepth(p.depth.key.format) {
			return fmt.Errorf("render: pass %q: colour texture %q used as a depth target", p.name, p.depth.name)
		}
		for _, r := range p.reads {
			if p.writes(r) {
				return fmt.Errorf("render: pass %q reads %q, which it also writes", p.name, r.name)
			}
			if r.kind == kindTransient && (r.writer < 0 || !keep[r.writer]) {
				return fmt.Errorf("render: pass %q reads %q, which no pass writes (missing producer)", p.name, r.name)
			}
		}
		for _, b := range p.bufReads {
			if b.writer < 0 || !keep[b.writer] {
				return fmt.Errorf("render: pass %q reads buffer %q, which no pass writes (missing producer)", p.name, b.name)
			}
		}
	}
	return nil
}

// Execute culls, orders and records the declared passes into one
// submission targeting view, then resets the graph for the next frame.
func (g *Graph) Execute(view *gpu.TextureView) error {
	enc := g.device.CreateCommandEncoder()
	if err := g.ExecuteInto(enc, view); err != nil {
		return err
	}
	g.queue.Submit(enc.Finish())
	return nil
}

// ExecuteInto is Execute recording into a caller's encoder (which the
// caller submits); the frame's transients go back to the pool when it
// returns, so the encoder must be submitted before the next Execute.
func (g *Graph) ExecuteInto(enc *gpu.CommandEncoder, view *gpu.TextureView) error {
	defer g.Reset()
	// Cull: keep passes that (transitively) feed a presented-target pass
	// or write a history or imported texture.
	g.keep = append(g.keep[:0], make([]bool, len(g.passes))...)
	keep := g.keep
	for i, p := range g.passes {
		if p.toTarget || (p.target != nil && p.target.kind != kindTransient) {
			g.mark(i)
		}
	}
	if err := g.validate(keep); err != nil {
		return err
	}

	// Order: writers before readers, by repeated relaxation.
	g.done = append(g.done[:0], make([]bool, len(g.passes))...)
	order, done := g.order[:0], g.done
	for kept := countTrue(keep); len(order) < kept; {
		progressed := false
		for i, p := range g.passes {
			if !keep[i] || done[i] {
				continue
			}
			ready := true
			for _, r := range p.reads {
				if r.writer >= 0 && keep[r.writer] && !done[r.writer] {
					ready = false
					break
				}
			}
			for _, b := range p.bufReads {
				if b.writer >= 0 && keep[b.writer] && !done[b.writer] {
					ready = false
					break
				}
			}
			if ready {
				order = append(order, i)
				done[i] = true
				progressed = true
			}
		}
		if !progressed {
			g.order = order
			return fmt.Errorf("render: pass dependency cycle")
		}
	}
	g.order = order

	// Lifetimes of the transients, in execution positions.
	for _, t := range g.texes {
		t.first, t.last, t.live = 0, 0, false
	}
	for _, b := range g.bufs {
		b.first, b.last, b.live = 0, 0, false
	}
	for at, i := range order {
		p := g.passes[i]
		p.target.note(at)
		p.depth.note(at)
		for _, r := range p.reads {
			r.note(at)
		}
		for _, b := range p.bufWrites {
			b.note(at)
		}
		for _, b := range p.bufReads {
			b.note(at)
		}
	}
	g.frame++
	g.life = g.life[:0]
	if g.returned == nil {
		g.returned = map[*gpu.Texture]bool{}
	}
	defer g.finish() // anything still held (an early return) goes back

	for at, i := range order {
		p := g.passes[i]
		// Allocate what starts here.
		for _, t := range g.texes {
			if t.kind == kindTransient && t.tex == nil && t.live && t.first == at {
				g.take(t)
			}
		}
		for _, b := range g.bufs {
			if b.live && b.first == at && b.buf == nil {
				if list := g.bufPool[b.size]; len(list) > 0 {
					b.buf = list[len(list)-1]
					g.bufPool[b.size] = list[:len(list)-1]
				} else {
					b.buf = g.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst|gpu.BufferCopySrc, b.size)
				}
			}
		}
		target := view
		if p.target != nil {
			target = p.target.view
		}
		var rp *gpu.RenderPass
		if p.depth != nil {
			rp = enc.BeginRenderPassDepth(target, p.depth.view, p.clear)
		} else {
			rp = enc.BeginRenderPass(target, p.clear)
		}
		p.fn(rp)
		rp.End()
		// Release what ends here.
		for _, t := range g.texes {
			if t.kind == kindTransient && t.tex != nil && t.last == at {
				g.give(t)
			}
		}
		for _, b := range g.bufs {
			if b.buf != nil && b.last == at {
				g.bufPool[b.size] = append(g.bufPool[b.size], b.buf)
				b.buf = nil
			}
		}
	}
	// Histories: what was written this frame is next frame's Previous.
	for _, t := range g.texes {
		if t.kind != kindHistory || t.writer < 0 || !keep[t.writer] {
			continue
		}
		if hp := g.history[t.name]; hp != nil && hp.view[hp.cur] == t.view {
			hp.cur, hp.fresh = 1-hp.cur, false
		}
	}
	return nil
}

// mark keeps pass i and every pass it reads from.
func (g *Graph) mark(i int) {
	if i < 0 || g.keep[i] {
		return
	}
	g.keep[i] = true
	for _, r := range g.passes[i].reads {
		g.mark(r.writer)
	}
	for _, b := range g.passes[i].bufReads {
		g.mark(b.writer)
	}
}

// note records that the pass at a position of the order uses a transient.
func (t *GraphTexture) note(at int) {
	if t == nil || t.kind != kindTransient {
		return
	}
	if !t.live {
		t.first, t.live = at, true
	}
	t.last = at
}

func (b *GraphBuffer) note(at int) {
	if !b.live {
		b.first, b.live = at, true
	}
	b.last = at
}

// take gives a transient its GPU texture, from the pool when it has one
// of the size.
func (g *Graph) take(t *GraphTexture) {
	if free := g.pool[t.key]; len(free) > 0 {
		t.tex = free[len(free)-1]
		g.pool[t.key] = free[:len(free)-1]
	} else {
		usage := gpu.TextureRenderAttachment | gpu.TextureBinding | gpu.TextureCopySrc
		t.tex = g.device.CreateTexture2D(t.key.w, t.key.h, t.key.format, usage)
	}
	t.view = t.tex.CreateView()
	g.life = append(g.life, Lifetime{Name: t.name, First: t.first, Last: t.last, Aliased: g.returned[t.tex]})
}

// give returns a transient's GPU texture to the pool.
func (g *Graph) give(t *GraphTexture) {
	t.view.Release()
	t.view = nil
	g.pool[t.key] = append(g.pool[t.key], t.tex)
	g.used[t.key] = g.frame
	g.returned[t.tex] = true
	t.tex = nil
}

// finish ends an Execute: what a transient still holds goes back to the
// pools, and sizes no frame has used lately are let go.
func (g *Graph) finish() {
	for _, t := range g.texes {
		if t.kind == kindTransient && t.tex != nil {
			g.give(t)
		}
	}
	for _, b := range g.bufs {
		if b.buf != nil {
			g.bufPool[b.size] = append(g.bufPool[b.size], b.buf)
			b.buf = nil
		}
	}
	clear(g.returned)
	g.evict()
}

// Lifetimes reports the transient textures of the last Execute, in the
// order they were allocated.
func (g *Graph) Lifetimes() []Lifetime { return append([]Lifetime(nil), g.life...) }

// PoolKeepFrames is how many frames a size of transient texture stays
// pooled after it was last drawn into. A window dragged through a hundred
// sizes would otherwise keep a full set of targets for each until Release.
const PoolKeepFrames = 120

// evict releases the pooled textures of sizes no frame has used lately.
func (g *Graph) evict() {
	for key, list := range g.pool {
		if g.frame-g.used[key] <= PoolKeepFrames {
			continue
		}
		for _, t := range list {
			t.Release()
		}
		delete(g.pool, key)
		delete(g.used, key)
	}
}

// Release frees the pooled transient resources and the histories. It may
// be called more than once, and the graph may be used again afterwards (it
// pools afresh); call it before releasing the device the graph was made
// for.
func (g *Graph) Release() {
	for _, list := range g.pool {
		for _, t := range list {
			t.Release()
		}
	}
	for _, list := range g.bufPool {
		for _, b := range list {
			b.Release()
		}
	}
	for _, hp := range g.history {
		hp.release()
	}
	g.pool = map[texKey][]*gpu.Texture{}
	g.bufPool = map[int][]*gpu.Buffer{}
	g.used = map[texKey]int{}
	g.history = map[string]*historyPair{}
}

func countTrue(b []bool) int {
	n := 0
	for _, v := range b {
		if v {
			n++
		}
	}
	return n
}
