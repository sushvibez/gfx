package ui

import "github.com/sushvibez/gfx/render"

// A paragraph is wrapped several times a frame (measured, measured again at
// the width its row settled on, painted) and the same way every frame until
// its text or its width changes.

// wrapKey is one wrapping: a text in a face at a width, and its clamp.
type wrapKey struct {
	font  *render.Font
	s     string
	w     float32
	maxLn int
	noEll bool
}

// wrappedText is what came of it.
type wrappedText struct {
	lines  []string
	widest float32 // the widest line
}

// wrapCache remembers wrappings between frames, in two generations like
// fitCache, bounded by size and not by number: a paragraph can be a word or
// a book, and one whose column is being dragged leaves a wrapping behind per
// width.
type wrapCache struct {
	young, old map[wrapKey]wrappedText
	size       int // of young, in bytes
}

// wrapCacheBytes is the size a generation is replaced at: some thousand
// screens of text.
const wrapCacheBytes = 4 << 20

// bytes is about what keeping a wrapping costs: the text, if nothing else
// holds it, and the lines, which are pieces of it.
func (t wrappedText) bytes(s string) int { return 128 + len(s) + 16*len(t.lines) }

// get returns the remembered wrapping for key, or wrap's, remembered.
func (c *wrapCache) get(key wrapKey, wrap func() wrappedText) wrappedText {
	if t, ok := c.young[key]; ok {
		return t
	}
	t, ok := c.old[key]
	if !ok {
		t = wrap()
	}
	n := t.bytes(key.s)
	if c.young == nil || c.size+n > wrapCacheBytes {
		c.young, c.old, c.size = make(map[wrapKey]wrappedText), c.young, 0
	}
	c.young[key] = t
	c.size += n
	return t
}
