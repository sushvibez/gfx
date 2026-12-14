package render

import (
	"bytes"
	"hash/maphash"
	"unsafe"

	"github.com/sushvibez/gfx/core"
)

// The path fill cache.
//
// A Path is flattened when it is built, in its own units, so its
// triangulation depends on two things only: the flattened points and the
// fill rule. The renderer's scale, camera and transform stack are applied
// to the triangles afterwards (toNDC), per vertex — nothing of them is in
// the key, and moving or zooming a view leaves every entry good.
//
// The cache is the renderer's, keyed by the points themselves, not a field
// of the Path: almost no caller keeps the Path it fills. A QtQuick Shape
// holds its path but fills a Translated copy each frame, a canvas rebuilds
// its path on every paint, a PDF page on every draw, the widgets build one
// inline. What they do repeat is the POINTS, and a hash of those finds the
// triangles whichever Path value carries them. A changed path simply has
// other points, so nothing has to be invalidated.
//
// A hit is checked against a copy of the points, so a hash collision costs
// a tessellation, never a wrong fill.

const (
	// pathCacheBudget bounds what the cache holds, in bytes of points and
	// triangles; the least recently drawn entries go first.
	pathCacheBudget = 32 << 20
	// pathCacheMinPts is the smallest path worth a lookup: below it the
	// tessellation costs about what the hash and the compare do.
	pathCacheMinPts = 8
	// pathCacheIdle is how many frames an entry may go undrawn before it
	// is dropped, budget or no budget; pathCacheSweep is how often that is
	// looked at.
	pathCacheIdle  = 600
	pathCacheSweep = 64
	// pathSeenSlots sizes the table of hashes met once (see admit).
	pathSeenSlots = 512
	// pathEntryOverhead is an entry's fixed cost: the struct, its three
	// slice headers' backing and its map slot, roughly.
	pathEntryOverhead = 160
)

type pathEntry struct {
	hash       uint64
	rule       FillRule
	lens       []int32     // points per subpath
	pts        []core.Vec2 // every subpath's points, end to end
	tris       []core.Vec2
	size       int
	used       uint32 // frame last drawn
	prev, next *pathEntry
}

// pathState is a renderer's path tessellation: the scratch memory, and the
// cache of triangulations of the paths it keeps being asked to fill.
type pathState struct {
	tess    tessScratch
	seed    maphash.Seed
	entries map[uint64]*pathEntry
	// The entries, most recently drawn first.
	head, tail *pathEntry
	size       int
	budget     int // 0: pathCacheBudget; negative: no cache
	frame      uint32
	// Hashes met once, and the frame that was in: a path is only kept the
	// second FRAME it turns up, so one that changes every frame (an
	// animated shape, a scrolling one) costs a hash and nothing else.
	seenHash  [pathSeenSlots]uint64
	seenFrame [pathSeenSlots]uint32

	hits, misses, stored, evicted int // for tests

	// legacy, when set, replaces the whole of it: tests draw the same
	// picture through the tessellation as it was and compare.
	legacy func(subs [][]core.Vec2, rule FillRule, out []core.Vec2) []core.Vec2
}

// SetPathCacheBudget sets how many bytes of path triangulations the
// renderer may keep between frames (32 MiB when never called). Zero or
// less turns the cache off and drops what it holds.
func (r *Renderer2D) SetPathCacheBudget(bytes int) {
	c := &r.paths
	if bytes <= 0 {
		c.budget = -1
		c.entries, c.head, c.tail, c.size = nil, nil, nil, 0
		return
	}
	c.budget = bytes
	c.trim()
}

// pathTris is p's fill as triangles (three points each). The slice is the
// renderer's — the cache's, or its scratch — good until the next call, and
// not to be written to.
func (r *Renderer2D) pathTris(p *Path, rule FillRule) []core.Vec2 {
	p.flushSub()
	c := &r.paths
	if c.legacy != nil {
		tris := c.legacy(p.subs, rule, r.tmpTris[:0])
		r.tmpTris = tris[:0]
		return tris
	}
	budget := c.limit()
	n := 0
	for _, s := range p.subs {
		n += len(s)
	}
	var h uint64
	cached := n >= pathCacheMinPts && n*8 <= budget/2
	if cached {
		h = c.hash(p.subs, rule)
		if e := c.entries[h]; e != nil && e.matches(p.subs, rule) {
			c.hits++
			e.used = c.frame
			c.toFront(e)
			return e.tris
		}
		c.misses++
	}
	tris := c.tess.triangulate(p.subs, rule, r.tmpTris[:0])
	r.tmpTris = tris[:0]
	if cached && c.admit(h) {
		c.store(h, p.subs, rule, n, tris)
	}
	return tris
}

func (c *pathState) limit() int {
	switch {
	case c.budget < 0:
		return 0
	case c.budget == 0:
		return pathCacheBudget
	}
	return c.budget
}

// beginFrame counts the frame and, now and then, drops what has not been
// drawn for a long while.
func (c *pathState) beginFrame() {
	c.frame++
	if c.frame%pathCacheSweep != 0 {
		return
	}
	for c.tail != nil && c.frame-c.tail.used > pathCacheIdle {
		c.evict(c.tail)
	}
}

func vec2Bytes(v []core.Vec2) []byte {
	if len(v) == 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(&v[0])), len(v)*int(unsafe.Sizeof(core.Vec2{})))
}

func (c *pathState) hash(subs [][]core.Vec2, rule FillRule) uint64 {
	if c.entries == nil {
		c.entries = map[uint64]*pathEntry{}
		c.seed = maphash.MakeSeed()
	}
	h := uint64(rule) + 0x9e3779b97f4a7c15
	for _, s := range subs {
		h ^= maphash.Bytes(c.seed, vec2Bytes(s)) + uint64(len(s))
		h *= 0xff51afd7ed558ccd
		h ^= h >> 32
	}
	return h
}

func (e *pathEntry) matches(subs [][]core.Vec2, rule FillRule) bool {
	if e.rule != rule || len(e.lens) != len(subs) {
		return false
	}
	at := 0
	for i, s := range subs {
		if int(e.lens[i]) != len(s) {
			return false
		}
		if !bytes.Equal(vec2Bytes(e.pts[at:at+len(s)]), vec2Bytes(s)) {
			return false
		}
		at += len(s)
	}
	return true
}

// admit reports whether a missed hash was already missed in an earlier
// frame, and notes it if not. A slot noted this frame is left alone: two
// steady paths that share one would otherwise overwrite each other for
// ever, and this way the first is kept next frame and the second the frame
// after.
func (c *pathState) admit(h uint64) bool {
	i := h % pathSeenSlots
	k := h | 1 // zero is an empty slot
	switch {
	case c.seenHash[i] != 0 && c.seenFrame[i] == c.frame:
		return false
	case c.seenHash[i] == k:
		c.seenHash[i] = 0
		return true
	}
	c.seenHash[i], c.seenFrame[i] = k, c.frame
	return false
}

func (c *pathState) store(h uint64, subs [][]core.Vec2, rule FillRule, n int, tris []core.Vec2) {
	size := pathEntryOverhead + len(subs)*4 + (n+len(tris))*int(unsafe.Sizeof(core.Vec2{}))
	if size > c.limit()/2 {
		return // one path may not push out everything else
	}
	if old := c.entries[h]; old != nil {
		c.evict(old) // same hash, other points
	}
	e := &pathEntry{hash: h, rule: rule, size: size, used: c.frame,
		lens: make([]int32, len(subs)),
		pts:  make([]core.Vec2, 0, n),
		tris: make([]core.Vec2, len(tris)),
	}
	for i, s := range subs {
		e.lens[i] = int32(len(s))
		e.pts = append(e.pts, s...)
	}
	copy(e.tris, tris)
	c.entries[h] = e
	c.size += size
	c.stored++
	e.next = c.head
	if c.head != nil {
		c.head.prev = e
	} else {
		c.tail = e
	}
	c.head = e
	c.trim()
}

func (c *pathState) trim() {
	for limit := c.limit(); c.size > limit && c.tail != nil; {
		c.evict(c.tail)
	}
}

func (c *pathState) unlink(e *pathEntry) {
	if e.prev != nil {
		e.prev.next = e.next
	} else {
		c.head = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else {
		c.tail = e.prev
	}
	e.prev, e.next = nil, nil
}

func (c *pathState) toFront(e *pathEntry) {
	if c.head == e {
		return
	}
	c.unlink(e)
	e.next = c.head
	c.head.prev = e
	c.head = e
}

func (c *pathState) evict(e *pathEntry) {
	c.unlink(e)
	delete(c.entries, e.hash)
	c.size -= e.size
	c.evicted++
}
