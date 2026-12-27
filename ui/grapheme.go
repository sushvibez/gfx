package ui

import "sort"

//go:generate go run ./internal/graphemegen -uniseg $GOMODCACHE/github.com/rivo/uniseg@v0.4.7 -out .

// Grapheme boundaries (roadmap UI-24): the caret, selections, Backspace
// and Delete, and pointer hit tests move by extended grapheme clusters as
// Unicode Standard Annex #29 defines them, pinned to Unicode 15.0.0: the
// property table (grapheme_table.go) and the conformance cases
// (testdata/GraphemeBreakTest-15.0.0.txt) are generated together from that
// version, and every case must pass. The rules, GB3–GB999:
//
//   - CR × LF; a break after and before every other control, CR and LF.
//   - Hangul syllable sequences stay whole (L × L V LV LVT, LV V × V T,
//     LVT T × T).
//   - Nothing breaks before Extend, ZWJ or SpacingMark, or after Prepend.
//   - An emoji modifier or ZWJ sequence stays whole:
//     ExtPict Extend* ZWJ × ExtPict.
//   - Regional indicators pair up: a flag is two, an odd one starts the
//     next pair.
//   - Everything else breaks.

// gbProp is a code point's Grapheme_Cluster_Break property.
type gbProp uint8

const (
	gbOther gbProp = iota
	gbCR
	gbLF
	gbControl
	gbExtend
	gbZWJ
	gbRI
	gbPrepend
	gbSpacingMark
	gbL
	gbV
	gbT
	gbLV
	gbLVT
	gbExtPict
)

type graphemeRange struct {
	lo, hi rune
	p      gbProp
}

// graphemeProp looks a code point up.
func graphemeProp(r rune) gbProp {
	if r < 0x7F && r >= 0x20 {
		return gbOther
	}
	i := sort.Search(len(graphemeRanges), func(i int) bool { return graphemeRanges[i].hi >= r })
	if i < len(graphemeRanges) && graphemeRanges[i].lo <= r {
		return graphemeRanges[i].p
	}
	return gbOther
}

// graphemeBounds lists the grapheme cluster boundaries of runes: 0, …,
// len (just 0 for none).
func graphemeBounds(runes []rune) []int {
	b := []int{0}
	if len(runes) == 0 {
		return b
	}
	prev := graphemeProp(runes[0])
	// emoji: the run so far is ExtPict Extend* (1) or ExtPict Extend* ZWJ (2).
	emoji := 0
	if prev == gbExtPict {
		emoji = 1
	}
	ri := 0 // regional indicators in the current run
	if prev == gbRI {
		ri = 1
	}
	for i := 1; i < len(runes); i++ {
		p := graphemeProp(runes[i])
		if !graphemeJoin(prev, p, emoji, ri) {
			b = append(b, i)
		}
		// The state after runes[i].
		switch {
		case p == gbExtPict:
			emoji = 1
		case emoji == 1 && p == gbExtend:
		case emoji == 1 && p == gbZWJ:
			emoji = 2
		default:
			emoji = 0
		}
		if p == gbRI {
			ri++
		} else {
			ri = 0
		}
		prev = p
	}
	return append(b, len(runes))
}

// Graphemes lists where the characters of s begin, in bytes, and at last its
// length: the places a caret can stand. A byte that is no UTF-8 is a
// character of its own.
func Graphemes(s string) []int {
	runes, at := make([]rune, 0, len(s)), make([]int, 0, len(s)+1)
	for i, q := range s {
		runes, at = append(runes, q), append(at, i)
	}
	out := graphemeBounds(runes)
	for i, n := range out {
		if n == len(runes) {
			out[i] = len(s)
		} else {
			out[i] = at[n]
		}
	}
	return out
}

// graphemeJoin reports whether no boundary falls between a code point of
// property prev and one of p (emoji and ri the state before p).
func graphemeJoin(prev, p gbProp, emoji, ri int) bool {
	switch {
	case prev == gbCR && p == gbLF: // GB3
		return true
	case prev == gbCR || prev == gbLF || prev == gbControl: // GB4
		return false
	case p == gbCR || p == gbLF || p == gbControl: // GB5
		return false
	case prev == gbL && (p == gbL || p == gbV || p == gbLV || p == gbLVT): // GB6
		return true
	case (prev == gbLV || prev == gbV) && (p == gbV || p == gbT): // GB7
		return true
	case (prev == gbLVT || prev == gbT) && p == gbT: // GB8
		return true
	case p == gbExtend || p == gbZWJ: // GB9
		return true
	case p == gbSpacingMark: // GB9a
		return true
	case prev == gbPrepend: // GB9b
		return true
	case emoji == 2 && p == gbExtPict: // GB11
		return true
	case prev == gbRI && p == gbRI: // GB12, GB13
		return ri%2 == 1
	}
	return false // GB999
}

// hitBoundary maps an x to the nearest character boundary in [lo, hi]
// (lo is one; x(i) is where boundary i is drawn): past the midpoint
// between two boundaries, the later. A grapheme cluster is never split,
// and the x a boundary is drawn at maps back to that boundary.
func hitBoundary(bounds []int, lo, hi int, x func(i int) float32, rel float32) int {
	prevB, prevX := lo, x(lo)
	for _, b := range bounds {
		if b <= lo || b > hi {
			continue
		}
		bx := x(b)
		if rel < (prevX+bx)/2 {
			return prevB
		}
		prevB, prevX = b, bx
	}
	return prevB
}
