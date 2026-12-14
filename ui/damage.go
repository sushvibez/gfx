package ui

import (
	"math"
	"unsafe"
)

// Damage-driven painting.
//
// A frame used to repaint every pixel of the window whatever had changed,
// so one pulsing ring cost the whole page: every element painted, every
// batch uploaded, every pixel filled. Qt repaints the rectangle the ring
// occupies and nothing else. This is that.
//
// After layout, diff walks the tree once. Every element is keyed by its
// PATH from the root (child index by child index), which is stable across
// the per-frame rebuilds a retained-view UI does, and compared against last
// frame's entry at that path: an element at the same rect is unchanged when
// its PAINT SIGNATURE — a hash of everything its paint reads from itself —
// matches, or, for a type without one, when it is the same pointer. The
// signature is what makes the pass work at all: a gml page rebuilds the ancestor chain
// of anything that animates and a Go view rebuilds everything, so pointer
// identity alone would find the whole window changed every frame.
//
// The damage is the union of the old and new paint bounds of every element
// that changed (or says it is dirty, or was removed). Painting then skips a
// subtree that is clean AND lies wholly outside the damage; everything
// touching it repaints, so the cleared region is fully recovered. The
// shell loads the previous frame under the pass and clamps every scissor
// to the damage rect, so the GPU fills only what moved.
//
// Anything the walk cannot reason about forces a FULL frame: input events
// other than the pointer passing over (pointerzone.go), overlays, a drag, an
// expose, a resize, the first frame.

// dmgRec is what the diff keeps of one element of a frame's tree.
type dmgRec struct {
	rect Rect    // the element's own paint bounds
	sub  Rect    // those of its whole subtree
	sig  uint64  // its paint signature (0 when the type has none)
	el   Element // the element itself, for pointer identity
	// at is which of its parent's children it is, and end the index of the
	// first record after its subtree's: the two lead from a record to its
	// children, so last frame's element at a path is found without a map.
	at, end int32
	hot     bool // it showed its hover colour
	clean   bool // nothing in the subtree changed
}

// dmgSlot is embedded by the elements there are many of. It is the index of
// the element's record in the last diff, checked against the record: an
// element can be in two windows' trees.
type dmgSlot struct{ rec int32 }

func (s *dmgSlot) damageSlot() *dmgSlot { return s }

// damageState is the UI's frame-to-frame damage tracking.
type damageState struct {
	on         bool
	prev, cur  []dmgRec          // last frame's tree and this one's, parents before children
	info       map[Element]int32 // records of the elements without a dmgSlot
	rect       Rect              // this frame's damage (valid when !full && any)
	any        bool
	full       bool
	forceFull  bool // set by input, resize, expose, first frame
	prepared   bool // diff already ran for the tree about to paint
	frames     int
	culled     int // subtrees skipped this frame (stats)
	painted    int // paint calls that ran this frame (stats)
	lastCulled int
	lastPaint  int
	focus      focusMark // what held focus last frame, and where
	overlays   bool      // last frame painted overlays
}

// focusMark is what the pixels focus is drawn with depend on: which
// element has it, where that element is, and who paints it.
type focusMark struct {
	idx     int  // into the frame's focusables (DivEl paints its own by it)
	visible bool // FocusVisibleBorder shows
	ring    bool // the UI's ring, not the element's own style
	at      Rect // what the ring goes round
	radius  float32
	area    Rect // everything focus paints there
}

// The ring UI.paintFocusRing draws round an element: how far outside its
// bounds it reaches.
const focusRingOut = 4

// paintsFocusRing reports whether the UI draws its generic ring round a
// focused el: not when el styles its own focus (inputs draw their accent;
// FocusBorder divs paint their border).
func paintsFocusRing(el Element) bool {
	if _, isInput := el.(*InputEl); isInput {
		return false
	}
	custom, ok := el.(interface{ hasFocusStyle() bool })
	return !ok || !custom.hasFocusStyle()
}

// paintFocusRing draws the generic ring round the focused element, unless
// it styles its own focus. Two tones (a light halo, then blue), so focus
// reads on any background: a single blue ring vanishes on blue-ish
// elements. Nothing here reaches further than focusRingOut from it.
func (u *UI) paintFocusRing() {
	el := u.focusedEl()
	if el == nil || !paintsFocusRing(el) {
		return
	}
	b, r := focusRingBox(el), focusRingRadius(el)
	u.ctx.R.Quad(b.X-focusRingOut, b.Y-focusRingOut, b.W+2*focusRingOut, b.H+2*focusRingOut, RGBA{}, r+focusRingOut, 2, RGBA{R: 1, G: 1, B: 1, A: 0.9})
	u.ctx.R.Quad(b.X-2, b.Y-2, b.W+4, b.H+4, RGBA{}, r+2, 2, RGB(0x4c8dff))
}

// focusRingBox is what the ring goes round: the element, or the part of it
// the keys move (a slider's knob).
func focusRingBox(el Element) Rect {
	if s, ok := el.(interface{ ringBox() Rect }); ok {
		return s.ringBox()
	}
	return el.bounds()
}

// focusRingRadius is the corner radius the ring follows: the element's own,
// so ring and element are concentric and no background shows between them
// in the corners. An element with nothing visible in its corners (a check
// box's row) gets a rounded ring.
func focusRingRadius(el Element) float32 {
	b := focusRingBox(el)
	most := max(min(b.W, b.H)/2, 0)
	if s, ok := el.(interface{ ringRadius() float32 }); ok {
		return min(s.ringRadius(), most)
	}
	if r := CornerRadius(el); r > 0 {
		return min(r, most)
	}
	if _, filled := FillColor(el); filled {
		return 0
	}
	return min(6, most)
}

// focusMark is this frame's focus, zero when nothing holds it.
func (u *UI) focusMark() focusMark {
	el := u.focusedEl()
	if el == nil {
		return focusMark{}
	}
	m := focusMark{idx: u.focusIdx, visible: u.focusVisible, ring: paintsFocusRing(el), at: focusRingBox(el), radius: focusRingRadius(el)}
	m.area = paintBoundsOf(el)
	if m.ring {
		// The same pixel of antialiasing paintBoundsOf allows.
		m.area = unionRect(m.area, inflate(m.at, focusRingOut+1))
	}
	return m
}

// EnableDamage turns damage-driven painting on or off. Off, every frame
// paints everything, as before.
func (u *UI) EnableDamage(on bool) {
	if u.dmg == nil {
		u.dmg = &damageState{info: map[Element]int32{}}
	}
	u.dmg.on = on
	if !on {
		u.dmg.forceFull = true
	}
}

// ForceFullRedraw makes the next frame paint everything (a resize, an
// expose, anything the diff cannot see).
func (u *UI) ForceFullRedraw() {
	if u.dmg != nil {
		u.dmg.forceFull = true
	}
}

// PrepareDamage runs the frame's diff against the laid-out tree, ahead of
// painting, so the caller can read Damage before recording anything. Frame
// runs it itself when the caller did not.
func (u *UI) PrepareDamage() {
	if u.dmg == nil || !u.dmg.on || u.root == nil {
		return
	}
	u.diffTree()
	u.dmg.prepared = true
}

// Damage reports this frame's damage rect and whether the whole window is
// damaged (in which case the rect is meaningless). The rect covers whole
// device pixels at the renderer's scale. Before the first
// PrepareDamage/Frame, or with damage off, it is full.
func (u *UI) Damage() (r Rect, full bool) {
	if u.dmg == nil || !u.dmg.on || !u.dmg.prepared {
		return Rect{}, true
	}
	if u.dmg.full || !u.dmg.any {
		// Nothing changed at all: report an EMPTY rect, not a full one —
		// the shell then loads the previous frame and paints nothing.
		return Rect{}, u.dmg.full
	}
	return u.dmg.rect, false
}

// DamageStats reports how many paint subtrees the last frame skipped and
// how many painted (for GFX_FPS).
func (u *UI) DamageStats() (culled, painted int) {
	if u.dmg == nil {
		return 0, 0
	}
	return u.dmg.lastCulled, u.dmg.lastPaint
}

// diffTree walks the laid-out tree, decides what changed since last frame
// and accumulates the damage.
func (u *UI) diffTree() {
	st := u.dmg
	st.any, st.full = false, false
	st.rect = Rect{}
	st.prev, st.cur = st.cur, st.prev[:0]
	clear(st.info)
	overlays := len(u.ctx.overlays) > 0
	// The frame after the overlays go is full too: they are painted outside
	// the tree, so nothing below knows where they were.
	full := st.forceFull || st.frames == 0 || overlays || st.overlays || u.dragging
	st.overlays = overlays
	// Focus shows as a ring painted after the tree, or as a style the
	// focused element reads from the Context: neither is in any paint
	// signature. Its pixels change only when focus or the focused element
	// moves, so that is when they are damage: where it was and where it is.
	// In between the ring is part of the page like any element: a frame
	// whose damage touches it clears that rectangle, repaints the tree in
	// it, and draws the ring over that, clipped to the rectangle.
	if m := u.focusMark(); m != st.focus {
		st.addDamage(st.focus.area)
		st.addDamage(m.area)
		st.focus = m
	}
	st.forceFull = false
	st.frames++
	was := int32(-1)
	if len(st.prev) > 0 {
		was = 0
	}
	u.walkDamage(u.root, 0, was)
	clear(st.prev) // hold on to no element of the last tree
	if st.any && u.ctx.R != nil {
		st.rect = snapOut(st.rect, u.ctx.R.Scale())
	}
	st.full = full
	st.lastCulled, st.lastPaint = st.culled, st.painted
	st.culled, st.painted = 0, 0
}

// walkDamage visits e, its parent's child number at, whose place in the tree
// last frame was that of the record st.prev[was] (none: -1), and returns the
// index of its record.
func (u *UI) walkDamage(e Element, at, was int32) int32 {
	st := u.dmg
	i := int32(len(st.cur))
	rec := dmgRec{rect: paintBoundsOf(e), el: e, at: at}
	rec.sub = rec.rect
	hasSig := false
	if ps, ok := e.(interface{ paintSig() uint64 }); ok {
		rec.sig, hasSig = ps.paintSig(), true
	}
	if d, ok := e.(*DivEl); ok {
		rec.hot = d.hot(&u.ctx)
	}
	same := false
	next, end := int32(0), int32(0) // last frame's children not met yet
	if was >= 0 {
		prev := &st.prev[was]
		next, end = was+1, prev.end
		// A kept element can look different too (a slider's property was
		// set): its signature decides, if it has one.
		same = prev.rect == rec.rect && prev.hot == rec.hot
		if hasSig {
			same = same && prev.sig == rec.sig
		} else {
			same = same && prev.el == e
		}
	}
	if d, ok := e.(interface{ dirty(*Context) bool }); ok && d.dirty(&u.ctx) {
		same = false
	}
	st.cur = append(st.cur, rec)
	if s, ok := e.(interface{ damageSlot() *dmgSlot }); ok {
		s.damageSlot().rec = i
	} else {
		st.info[e] = i
	}
	sub, clean := rec.sub, same
	// A transformed subtree paints somewhere its layout rects do not say;
	// its bounds are inflated (see DivEl.paintBounds) and nothing inside
	// it is ever culled (see Context.culled), so it is one unit here.
	for k, c := range Children(e) {
		if c == nil {
			continue
		}
		// Whatever was in the tree last frame and is not now: its pixels
		// are stale wherever it painted.
		for ; next < end && st.prev[next].at < int32(k); next = st.prev[next].end {
			st.addDamage(st.prev[next].sub)
		}
		cwas := int32(-1)
		if next < end && st.prev[next].at == int32(k) {
			cwas, next = next, st.prev[next].end
		}
		in := &st.cur[u.walkDamage(c, int32(k), cwas)]
		sub = unionRect(sub, in.sub)
		clean = clean && in.clean
	}
	for ; next < end; next = st.prev[next].end {
		st.addDamage(st.prev[next].sub)
	}
	if !same {
		if was >= 0 {
			// Where it WAS: a moved element leaves its old pixels behind.
			st.addDamage(st.prev[was].rect)
		}
		st.addDamage(rec.rect)
	}
	done := &st.cur[i]
	done.sub, done.clean, done.end = sub, clean, int32(len(st.cur))
	return i
}

// record is e's record in the last diff, nil if it was not in the tree.
func (st *damageState) record(e Element) *dmgRec {
	i, ok := int32(0), false
	if s, has := e.(interface{ damageSlot() *dmgSlot }); has {
		i = s.damageSlot().rec
		ok = int(i) < len(st.cur) && st.cur[i].el == e
	} else {
		i, ok = st.info[e]
	}
	if !ok {
		return nil
	}
	return &st.cur[i]
}

func (st *damageState) addDamage(r Rect) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	if !st.any {
		st.rect, st.any = r, true
		return
	}
	st.rect = unionRect(st.rect, r)
}

// culled reports whether e's whole subtree can be skipped this frame: it
// is clean and lies outside the damage. Called at the top of every paint.
func (c *Context) culled(e Element) bool {
	st := c.dmg
	if st == nil {
		return false
	}
	if st.full || c.dmgLock > 0 {
		st.painted++
		return false
	}
	in := st.record(e)
	if in == nil || !in.clean || (st.any && intersects(in.sub, st.rect)) {
		st.painted++
		return false
	}
	st.culled++
	return true
}

func paintBoundsOf(e Element) Rect {
	var r Rect
	if pb, ok := e.(interface{ paintBounds() Rect }); ok {
		r = pb.paintBounds()
	} else {
		r = e.bounds()
	}
	// A pixel of antialiasing on every side.
	return Rect{r.X - 1, r.Y - 1, r.W + 2, r.H + 2}
}

func unionRect(a, b Rect) Rect {
	if a.W <= 0 || a.H <= 0 {
		return b
	}
	if b.W <= 0 || b.H <= 0 {
		return a
	}
	x0, y0 := min(a.X, b.X), min(a.Y, b.Y)
	x1, y1 := max(a.X+a.W, b.X+b.W), max(a.Y+a.H, b.Y+b.H)
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

// snapOut grows r to whole device pixels at a DPI scale. The shell clears
// the damage and clips to it: a rectangle ending inside a pixel would clear
// that pixel in part and blend whatever is translucent there a second time.
func snapOut(r Rect, scale float32) Rect {
	s := float64(scale)
	x0, y0 := math.Floor(float64(r.X)*s), math.Floor(float64(r.Y)*s)
	x1, y1 := math.Ceil(float64(r.X+r.W)*s), math.Ceil(float64(r.Y+r.H)*s)
	return Rect{float32(x0 / s), float32(y0 / s), float32((x1 - x0) / s), float32((y1 - y0) / s)}
}

func intersects(a, b Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func inflate(r Rect, by float32) Rect {
	return Rect{r.X - by, r.Y - by, r.W + 2*by, r.H + 2*by}
}

// sigHasher folds paint-relevant values into a signature (FNV-1a).
type sigHasher uint64

func newSig(tag uint64) sigHasher { return sigHasher(14695981039346656037 ^ tag) }

func (h *sigHasher) u64(v uint64) {
	// One multiply-xorshift step per word (a splitmix-style mix): the
	// byte-wise FNV loop it replaced was six percent of a frame on its own,
	// and a signature only has to be well spread, not standard.
	x := uint64(*h) ^ v
	x *= 0x9e3779b97f4a7c15
	x ^= x >> 32
	*h = sigHasher(x)
}

func (h *sigHasher) f32(v float32) { h.u64(uint64(math.Float32bits(v))) }
func (h *sigHasher) f64(v float64) { h.u64(math.Float64bits(v)) }
func (h *sigHasher) b(v bool) {
	if v {
		h.u64(2)
	} else {
		h.u64(1)
	}
}
func (h *sigHasher) i(v int) { h.u64(uint64(v)) }
func (h *sigHasher) col(c RGBA) {
	h.u64(uint64(math.Float32bits(c.R)) | uint64(math.Float32bits(c.G))<<32)
	h.u64(uint64(math.Float32bits(c.B)) | uint64(math.Float32bits(c.A))<<32)
}
func (h *sigHasher) ptr(p unsafe.Pointer) { h.u64(uint64(uintptr(p))) }
func (h *sigHasher) str(s string) {
	x := uint64(*h)
	for i := 0; i < len(s); i++ {
		x ^= uint64(s[i])
		x *= 1099511628211
	}
	*h = sigHasher(x)
}

// SubtreeSig folds a subtree's paint signatures and rects into one hash,
// and reports whether anything in it is dirty (time-driven). An offscreen
// layer re-renders only when this changes: the global property revision
// it used to watch moves for any property anywhere, so an unrelated write
// re-rendered every frosted panel on the page every frame.
func SubtreeSig(e Element) (sig uint64, dirty bool) {
	h := newSig(0x5b5)
	var walk func(Element)
	walk = func(e Element) {
		if e == nil {
			return
		}
		r := e.bounds()
		h.f32(r.X)
		h.f32(r.Y)
		h.f32(r.W)
		h.f32(r.H)
		if ps, ok := e.(interface{ paintSig() uint64 }); ok {
			h.u64(ps.paintSig())
		} else {
			h.ptr(elemPtr(e))
		}
		if d, ok := e.(interface{ dirty(*Context) bool }); ok && d.dirty(nil) {
			dirty = true
		}
		for _, c := range Children(e) {
			walk(c)
		}
	}
	walk(e)
	return uint64(h), dirty
}

// elemPtr is an element's identity as a pointer, for types without a
// paint signature.
func elemPtr(e Element) unsafe.Pointer {
	type iface struct{ typ, data unsafe.Pointer }
	return (*iface)(unsafe.Pointer(&e)).data
}
