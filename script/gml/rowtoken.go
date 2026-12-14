package gml

import (
	"fmt"
	"math"
	"time"

	"github.com/sushvibez/gfx/core"
)

// A delegate row's scope, made visible to the read-set machinery.
//
// QML binds a model row into the delegate's scope as plain identifiers —
// `index`, `model`, and every role by name. Plain values are exactly what
// a read-set cannot see: nothing stamps when they change, so a subtree
// that read one can never be proven fresh. The engine's answer used to be
// to give up on the whole interior of a view — `build` skipped the
// subtree cache entirely while `rowDepth > 0` — which meant a ListView,
// GridView, Repeater or PathView rebuilt every element of every row on
// every frame, however little had changed. On the corpus that was the
// single biggest remaining cost: indicators rebuilt 228 subtrees a frame,
// chatui 184, navdisplay 152.
//
// The fix is the one listModel already uses for its rows (see
// listModel.ver): put a token in front of the data. Each row gets a
// core.Property carrying a hash of its contents and its index, and the
// row's names are bound as Refs that read the token before handing back
// the value. A read now records a dependency; the token stamps exactly
// when the row's data or position changes; and the interior of a view
// caches like anything else.
//
// It is all-or-nothing per row, deliberately. If any value in the row is
// something rowHash cannot follow exactly — a live model, an element
// object, a function, a structure deeper than it walks — the row is bound
// the old way and its subtrees stay untracked. A hash that might miss a
// change would serve a stale row, which is far worse than rebuilding one.

// rowVals is one bound row: the token, the hash it carries, and where the
// values come from. Reads go through get, so every one of them records
// the token.
type rowVals struct {
	tok *core.Property[uint64]
	h   uint64
	row map[string]any
	idx float64
	// names are the row's names as bound, each a rowValRef.
	names []rowKV
	// over holds values a delegate ASSIGNED to a row name. Created on the
	// first write, which nearly never happens; until then a read costs a
	// map lookup in the row itself and no copy of it.
	over map[string]any
}

func (s *rowVals) get(name string) any {
	s.tok.Get()
	if s.over != nil {
		if v, ok := s.over[name]; ok {
			return v
		}
	}
	switch name {
	case "index":
		return s.idx
	case "model":
		if s.row == nil {
			return nil
		}
		return s.row
	}
	return s.row[name]
}

// set records a write to a row name. It does NOT write through to the
// model — no more than the plain binding it replaces did, where the
// assignment landed in the scope and was gone by the next build — but it
// does stamp the token, so the row rebuilds instead of being served the
// element it had before the write. The next bind re-seeds the value from
// the model and stamps again; a write therefore costs one extra frame and
// then settles.
func (s *rowVals) set(name string, v any) {
	if s.over == nil {
		s.over = map[string]any{}
	}
	s.over[name] = v
	s.h = s.h*1099511628211 ^ hashStr(name) ^ tokenHash(v, 0)
	s.tok.Set(s.h)
}

// rowValRef is one name of a bound row, as a Ref — which is what keeps
// the read tracked (evalIdent hands back a Ref's value without marking
// the read-set untracked).
type rowValRef struct {
	s    *rowVals
	name string
}

func (r rowValRef) get() any           { return r.s.get(r.name) }
func (r rowValRef) set(v any) error    { r.s.set(r.name, v); return nil }
func (r rowValRef) onChange(fn func()) { r.s.tok.Changed().Connect(func(uint64) { fn() }) }
func (r rowValRef) animate(any, time.Duration) error {
	return fmt.Errorf("a model role is not animatable")
}

// rowToken returns the token for row i of the view keyed viewKey, stamped
// with a hash of the row's contents and its index — a no-op when
// unchanged, so an untouched row stays fresh frame after frame.
//
// ok is false when the row holds something rowHash cannot follow; the
// caller then binds the row the old way.
func (doc *docState) rowToken(viewKey string, row map[string]any, i int) (*rowVals, bool) {
	h, ok := rowHash(row, i)
	if !ok {
		return nil, false
	}
	key := doc.rowTokKey(viewKey, i)
	t := doc.rowToks.get(key)
	if t == nil {
		t = &rowTok{}
		doc.rowToks.set(key, t)
	}
	t.tok.Set(h)
	if v := t.vals; v != nil && v.h == h && v.over == nil {
		v.row = row // the same contents, maybe in another map
		return v, true
	}
	v := &rowVals{tok: &t.tok, h: h, row: row, idx: float64(i)}
	v.names = make([]rowKV, 0, len(row)+2)
	name := func(s string) { v.names = append(v.names, rowKV{s, rowValRef{v, s}}) }
	name("index")
	if row != nil {
		name("model")
		for k := range row {
			name(k)
		}
	}
	t.vals = v
	return v, true
}

// rowTok is a row position's token, and the values last bound there.
type rowTok struct {
	tok  core.Property[uint64]
	vals *rowVals
}

// viewRowNames are the key strings and ids of a view's rows, which every
// build of a row needs: its prefix by position or by identity, and its
// token's key by position. Made again after a drop (dropKeys).
type viewRowNames struct {
	pos map[int]string
	uid map[uint64]string
	tok map[int]keyID
}

func (doc *docState) viewNames(viewKey string) *viewRowNames {
	v := doc.rowNames[viewKey]
	if v == nil {
		v = &viewRowNames{map[int]string{}, map[uint64]string{}, map[int]keyID{}}
		if doc.rowNames == nil {
			doc.rowNames = map[string]*viewRowNames{}
		}
		doc.rowNames[viewKey] = v
	}
	return v
}

// rowName is the prefix of the keys of a view's row: by its identity if it
// has one, else by its position.
func (doc *docState) rowName(viewKey string, i int, uid uint64) string {
	v := doc.viewNames(viewKey)
	if uid != 0 {
		s, ok := v.uid[uid]
		if !ok {
			s = goneRow{viewKey, uid}.prefix()
			v.uid[uid] = s
		}
		return s
	}
	s, ok := v.pos[i]
	if !ok {
		s = rowPos(viewKey, i)
		v.pos[i] = s
	}
	return s
}

func (doc *docState) rowTokKey(viewKey string, i int) keyID {
	v := doc.viewNames(viewKey)
	k, ok := v.tok[i]
	if !ok {
		k = doc.intern(rowPos(viewKey, i) + "row")
		v.tok[i] = k
	}
	return k
}

// rowHash folds a row and its index into one number, or reports that it
// cannot. The entries of a map are added up, so that the order they are
// walked in does not matter.
//
// What it refuses is the point of it: anything whose CONTENTS it would
// not follow — a Ref or an element object (live state behind a pointer),
// a function, a model, a type it does not know — and anything nested
// deeper than it walks. Refusing costs a rebuild; guessing costs a wrong
// frame.
func rowHash(row map[string]any, i int) (uint64, bool) {
	h := mix64(uint64(i) + 0x9e3779b9)
	if row == nil {
		return h, true
	}
	v, ok := mapHash(row, 0)
	return mix64(h ^ v), ok
}

// mix64 spreads every bit of v over the whole word (MurmurHash3's last
// step), so that sums and products of its results do not cancel out.
func mix64(v uint64) uint64 {
	v ^= v >> 33
	v *= 0xff51afd7ed558ccd
	v ^= v >> 33
	v *= 0xc4ceb9fe1a85ec53
	v ^= v >> 33
	return v
}

func mapHash(m map[string]any, depth int) (uint64, bool) {
	h := uint64(len(m))
	for k, x := range m {
		v, ok := rowValueHash(x, depth)
		if !ok {
			return 0, false
		}
		h += mix64(mix64(hashStr(k)) ^ v)
	}
	return mix64(h), true
}

// rowHashDepth is how deep a row's values are walked.
const rowHashDepth = 4

// rowValueHash hashes one row value exactly, or reports that it cannot.
// Each type has its own constant in, so that equal bits of two types differ.
func rowValueHash(v any, depth int) (uint64, bool) {
	if depth > rowHashDepth {
		return 0, false
	}
	switch t := v.(type) {
	case nil:
		return 0x9e37, true
	case nullValue:
		return 0x9e38, true
	case bool:
		if t {
			return 0x51ed, true
		}
		return 0x2f1b, true
	case string:
		return mix64(hashStr(t)), true
	case colorVal:
		return mix64(hashStr(string(t)) + 1), true
	case float64:
		return mix64(math.Float64bits(t) + 2), true
	case float32:
		return mix64(math.Float64bits(float64(t)) + 2), true
	case int:
		return mix64(uint64(t) + 3), true
	case int64:
		return mix64(uint64(t) + 3), true
	case map[string]any:
		return mapHash(t, depth+1)
	case []any:
		h := uint64(len(t)) + 0x5bd1e995 // not an object of as many entries
		for _, x := range t {
			y, ok := rowValueHash(x, depth+1)
			if !ok {
				return 0, false
			}
			h = mix64(h ^ y)
		}
		return h, true
	}
	// A Ref, an element object, a function, a live model, or a type this
	// does not know: not followable, so the row is not trackable.
	return 0, false
}
