package ui

import (
	"github.com/sushvibez/gfx/render"
)

// Fitting text to a width: where a label is cut for its ellipsis and where
// a text area breaks a line. Both look for the longest prefix that fits.
// The renderer answers only for whole strings (MeasureText), and each
// string asked about is a run it shapes and keeps, so the search is for
// few, well-guessed prefixes rather than one after another.

// longestFit is the largest k in [0, n] for which fits(k) holds, where
// fits holds up to some k and not beyond, and fits(0) is taken as given. It
// looks near guess first and widens from there, so a good guess costs two
// calls and a bad one a logarithm.
func longestFit(n, guess int, fits func(k int) bool) int {
	lo, hi := 0, n+1 // fits(lo), !fits(hi)
	k := min(max(guess, 1), n)
	for step := 1; hi-lo > 1; step *= 2 {
		if fits(k) {
			lo = k
			k += step
		} else {
			hi = k
			k -= step
		}
		if lo > 0 && hi <= n { // bracketed: halve it
			break
		}
		k = min(max(k, lo+1), hi-1)
	}
	for hi-lo > 1 {
		if k = (lo + hi) / 2; fits(k) {
			lo = k
		} else {
			hi = k
		}
	}
	return lo
}

// cutText is the longest prefix of s, in whole characters (grapheme
// clusters), for which fits(its width) holds. ok is false when not even the
// empty prefix does.
func cutText(r *render.Renderer2D, f *render.Font, s string, width float32, fits func(w float32) bool) (cut string, ok bool) {
	if !fits(0) {
		return "", false
	}
	runes := []rune(s)
	off := make([]int, 0, len(runes)+1) // the byte each rune starts at
	for i := range s {
		off = append(off, i)
	}
	off = append(off, len(s))
	guess := len(runes)
	if full, _ := r.MeasureText(f, s); full > 0 {
		guess = int(float32(len(runes)) * width / full)
	}
	n := longestFit(len(runes), guess, func(k int) bool {
		w, _ := r.MeasureText(f, s[:off[k]])
		return fits(w)
	})
	return s[:off[snapDown(runes, n)]], true
}

// fitKey is one cut: a string in a face, the width it is cut to, and what
// the cut ends with.
type fitKey struct {
	font  *render.Font
	s     string
	w     float32
	style fitStyle
}

type fitStyle uint8

const (
	fitLabel     fitStyle = iota // TextEl: "…" after what fits beside it
	fitLabelClip                 // TextEl.TruncateClip: no mark
	fitLastLine                  // Paragraph: a clamped last line
)

// fitCache remembers cuts between frames: a page draws the same labels in
// the same columns every frame. Two generations bound it: when the young
// one is full the old one, whatever was not asked for since, is dropped.
type fitCache struct {
	young, old map[fitKey]string
}

// fitCacheSize is the most entries a generation holds: more labels than a
// window shows, and a column being dragged leaves one behind per width.
const fitCacheSize = 1024

// get returns the remembered cut for key, or cut's answer, remembered.
func (c *fitCache) get(key fitKey, cut func() string) string {
	if s, ok := c.young[key]; ok {
		return s
	}
	s, ok := c.old[key]
	if !ok {
		s = cut()
	}
	if c.young == nil || len(c.young) >= fitCacheSize {
		c.young, c.old = make(map[fitKey]string), c.young
	}
	c.young[key] = s
	return s
}

// truncateLabel cuts s to width, with "…" when it is not to be clipped
// clean.
func (ctx *Context) truncateLabel(f *render.Font, s string, width float32, clip bool) string {
	key := fitKey{f, s, width, fitLabel}
	ell := "…"
	if clip {
		key.style, ell = fitLabelClip, ""
	}
	return ctx.fits.get(key, func() string {
		ew, _ := ctx.R.MeasureText(f, ell)
		budget := width - ew
		cut, _ := cutText(ctx.R, f, s, budget, func(w float32) bool { return w <= budget })
		return cut + ell
	})
}

// truncateLine ends a paragraph's clamped last line with "…", within width
// when the mark itself fits there (else the line stays whole).
func (ctx *Context) truncateLine(f *render.Font, s string, width float32) string {
	return ctx.fits.get(fitKey{f, s, width, fitLastLine}, func() string {
		ew, _ := ctx.R.MeasureText(f, "…")
		cut, ok := cutText(ctx.R, f, s, width-ew, func(w float32) bool { return w+ew <= width })
		if !ok {
			return s
		}
		return cut + "…"
	})
}
