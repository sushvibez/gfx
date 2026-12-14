package gml

import (
	"os"

	"github.com/sushvibez/gfx/core"
)

// A delegate row declares its instance scope (declareRowScope: an
// elemObject per id, a ref per property, its live defaults re-evaluated)
// every time it builds — and a row is built every frame its view is, even
// when the row's own subtree then comes from the cache. On a settled list
// that walk was a quarter of the frame.
//
// So the declaration is cached like a subtree: its reads are tracked into
// a per-row read-set, and the names it bound are recorded. A later build of
// the same row (same delegate node, same env) whose declaration read
// nothing that changed binds the recorded names again and skips the walk:
// every elemObject and property ref it would touch persists in docState,
// and a live default that would re-evaluate to something new is exactly a
// read that changed. The read-set is adopted by the enclosing build, as a
// cache hit's is.

// rowKV is one name a row's declaration bound.
type rowKV struct {
	name string
	v    any
}

// rowDecl is a row's cached declaration.
type rowDecl struct {
	delegate *node
	env      *Env
	rs       *core.ReadSet
	// The names bound, in order and by name. Both are shared by every
	// build served from the declaration, and not written to after it.
	binds []rowKV
	vars  map[string]any
}

// noRowDeclCache (GFX_NO_ROW_DECL_CACHE=1) declares every row in full, every
// build: the ground truth a suspected stale row scope is compared against.
var noRowDeclCache = os.Getenv("GFX_NO_ROW_DECL_CACHE") != ""

// declareRowScopeCached is declareRowScope, served from the row's cached
// declaration when nothing it read has changed. Untracked rows (whose
// values cannot be hashed into a token) always declare.
func (doc *docState) declareRowScopeCached(delegate *node, env *Env, row map[string]any, viewKey string, i int, tracked bool) func() {
	key := doc.rowPrefix
	if tracked && !noRowDeclCache {
		if d := doc.rowDecls[key]; d != nil && d.delegate == delegate && d.env == env && !d.rs.Untracked() && !d.rs.Stale() {
			doc.rowDeclHits++
			core.ReplayReads(d.rs)
			return doc.replayRowDecl(d, env)
		}
	}
	prev := doc.declRecord
	doc.declRecord = nil
	var d *rowDecl
	if tracked {
		d = &rowDecl{delegate: delegate, env: env}
		doc.declRecord = d
	}
	var restore func()
	rs := core.TrackReads(func() { restore = declareRowScope(delegate, env, doc, row, viewKey, i) })
	doc.declRecord = prev
	if tracked && !noRowDeclCache {
		if doc.rowDecls == nil {
			doc.rowDecls = map[string]*rowDecl{}
		}
		d.rs = rs
		doc.rowDecls[key] = d
	}
	return restore
}

// replayRowDecl binds a cached declaration's names as declareRowScope
// bound them: into env (undone by the returned func), the row's handler
// scope, and the patch binds.
func (doc *docState) replayRowDecl(d *rowDecl, env *Env) func() {
	if n := len(doc.rowScope); n > 0 {
		doc.rowScope[n-1].ids.decl = d.vars
	}
	popBinds := doc.pushBinds(d.vars, true)
	undo := bindNames(env, d.binds, false)
	return func() {
		popBinds()
		undo()
	}
}
