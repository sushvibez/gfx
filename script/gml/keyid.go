package gml

import "iter"

// Integer element keys.
//
// Every piece of per-element state the document keeps is filed under the
// element's KEY: the row/instance prefix plus its id or line
// ("fc:SpecializedButtonsCard:__el110/tpl:PulseButton:__el68/pulseCircle").
// Those strings are long, and a rebuild hashes them again and again —
// registry, objects, refs, tokens, overrides, subtree cache — which was
// about forty percent of an animated frame. A keyID is the same key as a
// small integer: interned once per document, equal exactly when the
// strings are equal, and cached on the node for the prefix it was asked
// under. The string stays reachable (keyStr) for logging, tests and the
// state that is still filed by string.

type keyID uint32

// intern returns the id of a key string, allocating one on first sight.
// Id 0 is never a key. An id is never given to another key, even once its
// own is dropped (dropKeys): whatever still holds it then reads nothing,
// where a reused id would read some other element.
func (doc *docState) intern(s string) keyID {
	if id, ok := doc.keyIDs[s]; ok {
		return id
	}
	if doc.keyIDs == nil {
		doc.keyIDs = map[string]keyID{}
	}
	doc.lastKey++
	id := doc.lastKey
	doc.keyIDs[s] = id
	doc.keyStrs.set(id, s)
	return id
}

// keyStr is the string a keyID was interned from ("" once dropped).
func (doc *docState) keyStr(id keyID) string { return doc.keyStrs.get(id) }

// keyID is doc.key(n) as an id, cached on the node for the document and
// prefix it was asked under (a style file's nodes are shared by every
// instance of the control, each under its own prefix).
func (doc *docState) keyID(n *node) keyID {
	if n.kidDoc == doc && n.kidPrefix == doc.rowPrefix && n.kid != 0 && n.kidGen == doc.keyGen {
		return n.kid
	}
	id := doc.intern(doc.key(n))
	n.kidDoc, n.kidPrefix, n.kid, n.kidGen = doc, doc.rowPrefix, id, doc.keyGen
	return id
}

// here is the id of `rowPrefix + id` — the key an id'd element has in the
// instance being built — found through a two-level cache, so the prefix
// and the id are never concatenated on a rebuild.
func (doc *docState) here(id string) keyID { return doc.idIn(doc.rowPrefix, id) }

// idIn is the id of `prefix + id` through the same cache.
func (doc *docState) idIn(prefix, id string) keyID {
	if doc.hereIDs == nil {
		doc.hereIDs = map[string]map[string]keyID{}
	}
	m := doc.hereIDs[prefix]
	if m == nil {
		m = map[string]keyID{}
		doc.hereIDs[prefix] = m
	}
	if k, ok := m[id]; ok {
		return k
	}
	k := doc.intern(prefix + id)
	m[id] = k
	return k
}

// idKey is `rowPrefix + id` as a string, without building it each time.
func (doc *docState) idKey(id string) string { return doc.keyStr(doc.here(id)) }

// col is per-element state as a COLUMN: an array indexed by keyID instead
// of a map keyed by it. Ids are dense (interned in order of first sight),
// so the array is compact; a read of one never written is the zero value.
// What used to be a map lookup per element per frame — the registry, the
// id objects, the tokens — is an index.
//
// The array is in pages, so that a document whose rows come and go gives
// back the pages whose keys are all dropped (dropKeys).
type col[T any] struct {
	pages []*colPage[T]
	n     int // entries ever set from zero (a size for scopeGeneration)
}

const colPageBits = 8

type colPage[T any] [1 << colPageBits]T

func pageOf(k keyID) (page, at int) {
	return int(k >> colPageBits), int(k & (1<<colPageBits - 1))
}

func (c *col[T]) get(k keyID) T {
	if p, i := pageOf(k); p < len(c.pages) && c.pages[p] != nil {
		return c.pages[p][i]
	}
	var zero T
	return zero
}

// slot is where k's value is kept, made if need be.
func (c *col[T]) slot(k keyID) *T {
	p, i := pageOf(k)
	if p >= len(c.pages) {
		c.pages = append(c.pages, make([]*colPage[T], p+1-len(c.pages))...)
	}
	if c.pages[p] == nil {
		c.pages[p] = new(colPage[T])
		c.n++
	}
	return &c.pages[p][i]
}

func (c *col[T]) set(k keyID, v T) { *c.slot(k) = v }

// del zeroes the slot.
func (c *col[T]) del(k keyID) {
	if p, i := pageOf(k); p < len(c.pages) && c.pages[p] != nil {
		var zero T
		c.pages[p][i] = zero
	}
}

// dropPage gives back a page whose keys are all dropped.
func (c *col[T]) dropPage(p int) {
	if p < len(c.pages) {
		c.pages[p] = nil
	}
}

func (c *col[T]) clear() {
	for _, p := range c.pages {
		if p != nil {
			clear(p[:])
		}
	}
}

// all ranges over the pages held, zero values included.
func (c *col[T]) all() iter.Seq2[keyID, T] {
	return func(yield func(keyID, T) bool) {
		for pi, p := range c.pages {
			if p == nil {
				continue
			}
			for i := range p {
				if !yield(keyID(pi<<colPageBits|i), p[i]) {
					return
				}
			}
		}
	}
}

// clone is an independent copy.
func (c *col[T]) clone() col[T] {
	out := col[T]{pages: make([]*colPage[T], len(c.pages)), n: c.n}
	for i, p := range c.pages {
		if p != nil {
			cp := *p
			out.pages[i] = &cp
		}
	}
	return out
}

// count is the number of distinct ids ever written (grows only).
func (c *col[T]) count() int { return c.n }

// ccol is a col whose zero value is detectable (pointers, interfaces,
// comparable structs), so a lookup can report presence like a map's.
type ccol[T comparable] struct{ col[T] }

func (c *ccol[T]) get2(k keyID) (T, bool) {
	var zero T
	v := c.get(k)
	return v, v != zero
}

func (c *ccol[T]) set(k keyID, v T) {
	var zero T
	n := c.n
	s := c.slot(k)
	c.n = n
	if *s == zero {
		c.n++
	}
	*s = v
}
