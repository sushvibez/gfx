package gml

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// Dropping rows. Everything a delegate row leaves behind — its cached
// subtrees, its id objects, its tokens, the keys all of that is filed under
// — is kept so that the next build of the row finds it. A long list
// scrolled from end to end, or a model whose rows come and go, would keep
// it for every row there ever was, and the walks made every frame (geometry
// signature, tokens, id objects) would go over it.
//
// Two kinds of row are dropped, at the start of a frame and many at a time,
// since one pass over the document's state drops any number of them:
//
//   - A row REMOVED from its model never comes back (its identity is not
//     used again), so everything of it goes.
//   - A row SCROLLED OUT of its view may come back, and looks as it did:
//     what a build remakes goes, what was changed stays — an assigned
//     property, a control's value, a field's text. The rows last seen are
//     kept whole (idleRows), so scrolling back a little costs nothing. A
//     view that is not being laid out (a hidden page) has no rows scrolled
//     out of it: they count from the last frame it built any.

// idleRows is how many scrolled-out rows a document keeps whole, and how
// many more it lets gather before it drops them.
var idleRows = 256

// lazyRow is a row a view built while being laid out: one that is only
// built while it is in view.
type lazyRow struct {
	view string
	idx  int
	last int // the frame it was last built in
}

// goneRow is a row removed from a view's model.
type goneRow struct {
	view string
	uid  uint64
}

func (r goneRow) prefix() string { return r.view + "#u" + strconv.FormatUint(r.uid, 10) + "/" }

// rowPos is the prefix a view's row token for position i is filed under.
func rowPos(view string, i int) string { return view + "#" + strconv.Itoa(i) + "/" }

func (doc *docState) noteLazyRow(view, prefix string, i int) {
	if doc.lazyRows == nil {
		doc.lazyRows, doc.lazyViews = map[string]*lazyRow{}, map[string]int{}
	}
	doc.lazyViews[view] = doc.frameNo
	if r := doc.lazyRows[prefix]; r != nil {
		r.idx, r.last = i, doc.frameNo
		return
	}
	doc.lazyRows[prefix] = &lazyRow{view, i, doc.frameNo}
}

// dropRows drops the removed and the scrolled-out rows, once there are
// enough of them to be worth a pass.
func (doc *docState) dropRows() {
	if len(doc.lazyRows) <= max(doc.nextDrop, 2*idleRows) && len(doc.goneRows) <= idleRows {
		return
	}
	removed, idle := map[string]bool{}, map[string]bool{}
	for _, r := range doc.goneRows {
		if v := doc.viewRows[r.view]; v == nil || !v.has[r.uid] { // a model swapped out and back in
			removed[r.prefix()] = true
		}
	}
	doc.goneRows = doc.goneRows[:0]

	type seenRow struct {
		prefix string
		*lazyRow
	}
	var out []seenRow
	for p, r := range doc.lazyRows {
		if !removed[p] && r.last < doc.lazyViews[r.view]-1 && !doc.isCurrentRow(r) {
			out = append(out, seenRow{p, r})
		}
	}
	slices.SortFunc(out, func(a, b seenRow) int { return cmp.Compare(b.last, a.last) })
	for _, r := range out[min(idleRows, len(out)):] {
		idle[r.prefix] = true
	}
	for id := range doc.heldKeys() {
		for p := rowIn(idle, doc.keyStr(id)); p != ""; p = rowIn(idle, doc.keyStr(id)) {
			delete(idle, p)
		}
	}
	if len(removed)+len(idle) > 0 {
		doc.dropRowState(removed, idle)
	}
	doc.nextDrop = len(doc.lazyRows) + idleRows
}

// isCurrentRow: a view keeps its current item, in view or not.
func (doc *docState) isCurrentRow(r *lazyRow) bool {
	ref := doc.synthRefs[r.view+"|currentIndex"]
	if ref == nil {
		return false
	}
	i, err := toInt(ref.get())
	return err == nil && i == r.idx
}

// heldKeys are the keys with something filed under them that a build would
// not make again: an attribute assigned through an id, the focus.
func (doc *docState) heldKeys() map[keyID]bool {
	held := map[keyID]bool{}
	for k, m := range doc.attrOv.all() {
		if m != nil {
			held[k] = true
		}
	}
	for k := range doc.focusReq {
		held[k] = true
	}
	if k := doc.focusedKey(); k != 0 {
		held[k] = true
	}
	return held
}

// rowIn is the prefix of the row in rows that key is inside, at any depth;
// "" if none.
func rowIn(rows map[string]bool, key string) string {
	if len(rows) == 0 {
		return ""
	}
	for i := 0; i < len(key); i++ {
		if key[i] == '/' && rows[key[:i+1]] {
			return key[:i+1]
		}
	}
	return ""
}

func (doc *docState) dropRowState(removed, idle map[string]bool) {
	gone := make(map[string]bool, len(removed)+len(idle))
	for p := range removed {
		gone[p] = true
	}
	for p := range idle {
		gone[p] = true
	}
	// The views inside the rows go with them.
	for p, r := range doc.lazyRows {
		if gone[p] || rowIn(gone, r.view) != "" {
			delete(doc.lazyRows, p)
		}
	}
	dropUnder(doc.lazyViews, gone)

	// A row with an identity has its token under its POSITION, which goes
	// when no row kept is there.
	keys := make(map[string]bool, 2*len(gone))
	for p := range gone {
		keys[p] = true
	}
	at := map[string]bool{}
	for _, r := range doc.lazyRows {
		at[rowPos(r.view, r.idx)] = true
	}
	for k, t := range doc.rowToks.all() {
		if t == nil {
			continue
		}
		pos := strings.TrimSuffix(doc.keyStr(k), "row")
		if i := strings.LastIndexByte(pos, '#'); i > 0 && doc.lazyViews[pos[:i]] != 0 && !at[pos] {
			keys[pos] = true
		}
	}
	doc.dropKeys(keys)

	dropUnder(doc.rowDecls, gone)
	dropUnder(doc.sections, gone)
	dropUnder(doc.pointerSeen, gone)
	dropUnder(doc.hereIDs, gone)
	dropUnder(doc.scopeSnaps, gone)
	for k, ref := range doc.synthRefs {
		if rowIn(removed, k) != "" || rowIn(idle, k) != "" && doc.remade(k, ref) {
			delete(doc.synthRefs, k)
		}
	}
	if len(removed) == 0 {
		return
	}
	dropUnder(doc.viewRows, removed)
	dropUnder(doc.inputs, removed)
	dropUnder(doc.inputSeed, removed)
	dropUnder(doc.numbers, removed)
	dropUnder(doc.colors, removed)
	dropUnder(doc.scrolls, removed)
	dropUnder(doc.lists, removed)
	dropUnder(doc.scrollEdges, removed)
	dropUnder(doc.anims, removed)
	dropUnder(doc.animTarget, removed)
	dropUnder(doc.stateSeen, removed)
	dropUnder(doc.stateAnims, removed)
	dropUnder(doc.stateToks, removed)
	dropUnder(doc.stateCtxs, removed)
	dropUnder(doc.stateShown, removed)
	dropUnder(doc.tipStates, removed)
	dropUnder(doc.delays, removed)
	dropUnder(doc.handlerStates, removed)
	dropUnder(doc.themeScopes, removed)
	dropUnder(doc.seeds, removed)
	dropUnder(doc.assigned, removed)
	dropUnder(doc.rebound, removed)
	dropUnder(doc.wired, removed)
	dropUnder(doc.propReads, removed)
	for in := range doc.inputKeys {
		if doc.keyStr(doc.inputKeys[in]) == "" {
			delete(doc.inputKeys, in)
		}
	}
}

// remade reports whether a scrolled-out row's ref would come back as it is:
// a property nothing assigned (its binding or its default gives it), and
// the pointer and the focus, which a row out of view does not have.
func (doc *docState) remade(key string, ref Ref) bool {
	if i := strings.LastIndexByte(key, '/'); strings.HasPrefix(key[i+1:], "p:") {
		_, rebound := doc.rebound[key]
		return !doc.assigned[key] && !rebound
	}
	if strings.HasSuffix(key, ".mouseX") || strings.HasSuffix(key, ".mouseY") {
		return true
	}
	for _, s := range [...]string{".containsMouse", ".pressed", ".activeFocus"} {
		if strings.HasSuffix(key, s) {
			on, _ := toBool(ref.get())
			return !on
		}
	}
	return false
}

// dropUnder deletes what m keeps for the given rows.
func dropUnder[V any](m map[string]V, rows map[string]bool) {
	for k := range m {
		if rowIn(rows, k) != "" {
			delete(m, k)
		}
	}
}

// dropKeys drops every key inside the given rows, and what is filed under
// it by id.
func (doc *docState) dropKeys(rows map[string]bool) {
	drop := map[keyID]bool{}
	for s, k := range doc.keyIDs {
		if rowIn(rows, s) != "" {
			drop[k] = true
			delete(doc.keyIDs, s)
		}
	}
	if len(drop) == 0 {
		return
	}
	doc.keyGen++ // the ids nodes have cached (keyID)
	doc.rowNames = nil
	// What was built outside the rows and read a token of theirs must not
	// be served against it any more.
	for k := range drop {
		if t := doc.geoTok.get(k); t != nil {
			t.Set(^t.Get())
		}
	}
	for tk, t := range doc.propTok {
		if drop[tk.key] {
			t.Set(t.Get() + "\x00")
			delete(doc.propTok, tk)
		}
	}
	cols := []interface {
		del(keyID)
		dropPage(int)
	}{
		&doc.keyStrs, &doc.subtrees, &doc.elems, &doc.elemObjs, &doc.parentObjs, &doc.idKeys,
		&doc.geoTok, &doc.instToks, &doc.rowToks, &doc.hpRefs, &doc.keySeen, &doc.attrOv, &doc.attrOvT,
		&doc.reg.ovEl, &doc.reg.ovFrame, &doc.reg.atBuild, &doc.reg.atFrame,
	}
	pages := map[int]bool{}
	for k := range drop {
		for _, c := range cols {
			c.del(k)
		}
		delete(doc.focusRefs, k)
		delete(doc.focusReports, k)
		delete(doc.focusObjs, k)
		p, _ := pageOf(k)
		pages[p] = true
	}
	last, _ := pageOf(doc.lastKey) // still being filled
	for p := range pages {
		if p == last || *doc.keyStrs.pages[p] != (colPage[string]{}) {
			continue
		}
		for _, c := range cols {
			c.dropPage(p)
		}
	}
}
