package render

import (
	"fmt"
	"sync/atomic"
	"unsafe"
	"weak"

	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// fontFace is everything about a font file that does not depend on the
// pixel size: the parsed sfnt, the GPOS kerning tables, the line metrics
// in font units and the rune-to-glyph map.
//
// A Font is one face AT one size, and there used to be a parse behind
// every one of them: AtSize parsed the file again for each new size, the
// fallback chain parsed its faces again for each size that first met a
// rune the main face lacks (on that frame, a third of a millisecond for a
// CJK face), and the LCD path parsed a third time for its 3x face. All of
// them now hold the same fontFace, found by the identity of the bytes it
// was parsed from.
//
// It is plain Go memory with no GPU side, so it has no Release: it lives
// as long as any Font that points at it, and Font.Release on one size
// takes nothing away from the others.
type fontFace struct {
	ttf     []byte
	parsed  *opentype.Font
	gposK   *gposKern // GPOS 'kern' feature (nil: legacy kern table)
	upem    float32   // font units per em
	winAsc  int       // Qt's line metrics, in font units (winMetrics)
	winDesc int
	idx     sfnt.Buffer     // scratch buffer for GlyphIndex
	gidx    map[rune]uint16 // rune -> glyph id (0 = .notdef/absent), cached
}

// faceKey is the identity of a font file's bytes: where they start and
// how many there are. The address is kept as a number so the table does
// not hold the bytes alive; the fontFace does, and an entry is only
// believed while its fontFace is still reachable, so the address cannot
// have been handed to other bytes in the meantime.
type faceKey struct {
	p uintptr
	n int
}

// fontParses counts the font files parsed, for the test that holds the
// sharing to its word.
var fontParses atomic.Int64

// shareFontFaces is off only in tests that compare against the old path,
// where every Font parsed its own copy.
var shareFontFaces = true

// fontFaceFor returns the parsed face of ttf, parsing it the first time
// these bytes are seen by this renderer.
//
// The table is the renderer's and not the process's because a fontFace
// has a cache inside it (gidx) and fonts belong to their renderer's
// goroutine. Its entries are weak: a face nobody draws with any more is
// collected with its bytes, which matters for a PDF's embedded fonts —
// hundreds of them in a long document, each dropped with its page.
func (r *Renderer2D) fontFaceFor(ttf []byte) (*fontFace, error) {
	if len(ttf) == 0 {
		return nil, fmt.Errorf("render: parsing font: no data")
	}
	key := faceKey{uintptr(unsafe.Pointer(unsafe.SliceData(ttf))), len(ttf)}
	// A font made on no renderer (to measure with, in tests) has no
	// table to share through and parses for itself.
	share := shareFontFaces && r != nil
	if share {
		if w, ok := r.faces[key]; ok {
			if fd := w.Value(); fd != nil {
				return fd, nil
			}
		}
	}
	parsed, err := opentype.Parse(ttf)
	fontParses.Add(1)
	if err != nil {
		return nil, fmt.Errorf("render: parsing font: %w", err)
	}
	fd := &fontFace{
		ttf:    ttf,
		parsed: parsed,
		gposK:  parseGPOSKern(ttf),
		upem:   float32(parsed.UnitsPerEm()),
	}
	fd.winAsc, fd.winDesc = winMetrics(ttf)
	if share {
		if r.faces == nil {
			r.faces = map[faceKey]weak.Pointer[fontFace]{}
		}
		// A miss is the one moment that already costs a parse, so it is
		// also when the entries whose faces have been collected are
		// dropped.
		for k, w := range r.faces {
			if w.Value() == nil {
				delete(r.faces, k)
			}
		}
		r.faces[key] = weak.Make(fd)
	}
	return fd, nil
}

// glyphID is the cmap lookup, memoized. sfnt walks the cmap format-4
// segments on every call behind its own per-call closure, and a page that
// measures and draws its text every frame pays for that thousands of times
// a second: the lookups were a fifth of a live frame on the buttons page.
// Absent glyphs cache as 0, so a miss costs the walk once too. The map is
// the face's, so every size fills and reads the same one.
func (fd *fontFace) glyphID(r rune) uint16 {
	if id, ok := fd.gidx[r]; ok {
		return id
	}
	i, err := fd.parsed.GlyphIndex(&fd.idx, r)
	if err != nil {
		i = 0
	}
	if fd.gidx == nil {
		fd.gidx = make(map[rune]uint16, 64)
	}
	fd.gidx[r] = uint16(i)
	return uint16(i)
}
