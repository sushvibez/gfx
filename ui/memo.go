package ui

import "github.com/sushvibez/gfx/core"

// Keeping what a view built.
//
// A frame calls the view when anything anywhere changed: a counter in the
// background, a property of another window. KeepView and Memo keep what the
// view built while nothing it read has changed. What it reads is known only
// for properties (core.TrackReads), so both are for code that keeps its
// state in them. Plain Go state may change in a handler too: input to any
// window, a resize and core.BumpRevision all make everything again.
//
// A kept tree is laid out and painted every frame like any other, so a
// control still shows the value of the property it was given.

// keepEpoch is the state of the world outside properties that kept
// elements were built in.
type keepEpoch struct {
	inputs, bumps uint64
	w, h          float32
}

// inputs counts input to any window that may have run a handler.
var inputs uint64

// keptTree is something a function built, and what it read.
type keptTree struct {
	el    Element
	reads *core.ReadSet
	epoch keepEpoch
	// For a Memo: the build that last used it, and the Memos inside it.
	used  uint64
	inner []*keptTree
}

func (k *keptTree) fresh(now keepEpoch) bool {
	return k.el != nil && k.epoch == now && !k.reads.Stale()
}

func (k *keptTree) build(now keepEpoch, fn func() Element) {
	k.el = nil // if fn panics
	var el Element
	k.reads = core.TrackReads(func() { el = fn() })
	k.el, k.epoch = el, now
}

// KeepView keeps the tree from frame to frame while no property the view
// read has changed, instead of building it whenever any property did. Only
// for a view whose state is in properties, or changes by input to the app
// alone; see Memo for doing this to part of one.
func (u *UI) KeepView(on bool) {
	u.keepView = on
	u.kept = keptTree{}
}

// epoch is now's keepEpoch.
func (u *UI) epoch() keepEpoch {
	return keepEpoch{inputs: inputs, bumps: core.Bumps(), w: u.lastW, h: u.lastH}
}

// buildRoot makes the frame's tree, or keeps the last one.
func (u *UI) buildRoot() (built bool) {
	if !u.keepView {
		u.work.Builds++
		u.root = u.view()
		return true
	}
	now := u.epoch()
	if u.kept.fresh(now) {
		u.kept.use(u.ctx.frame)
		return false
	}
	u.work.Builds++
	u.makeKept(&u.kept, now, u.view)
	u.root = u.kept.el
	return true
}

// makeKept builds k, collecting the Memos inside it.
func (u *UI) makeKept(k *keptTree, now keepEpoch, fn func() Element) {
	k.used, k.inner = u.ctx.frame, k.inner[:0]
	outer := u.memoIn
	u.memoIn = k
	defer func() { u.memoIn = outer }()
	k.build(now, fn)
}

// Memo returns what fn builds, and the same element again in later frames
// while no property fn read has changed. Call it while a view is being
// built, with a key that is this part's own in the window (a comparable
// value); what fn uses besides properties must be in the key.
//
//	ui.Div().Children(
//		ui.Memo("chart", s.chart),
//		ui.Memo(rowKey{table, id}, func() ui.Element { return s.row(id) }))
func Memo(key any, fn func() Element) Element {
	u := building
	if u == nil {
		return fn()
	}
	if u.memos == nil {
		u.memos = map[any]*keptTree{}
	}
	m := u.memos[key]
	if m == nil {
		m = &keptTree{}
		u.memos[key] = m
	} else if m.used == u.ctx.frame {
		return fn() // the key is used twice: an element has one place
	}
	if u.memoIn != nil {
		u.memoIn.inner = append(u.memoIn.inner, m)
	}
	now := u.epoch()
	if m.fresh(now) {
		m.use(u.ctx.frame)
		core.ReplayReads(m.reads)
		return m.el
	}
	u.makeKept(m, now, fn)
	return m.el
}

// use marks m and what is inside it as part of the frame's tree.
func (m *keptTree) use(frame uint64) {
	m.used = frame
	for _, in := range m.inner {
		in.use(frame)
	}
}

// dropMemos forgets the Memos a new tree did not use.
func (u *UI) dropMemos() {
	for k, m := range u.memos {
		if m.used != u.ctx.frame {
			delete(u.memos, k)
		}
	}
}

// building is the window whose tree is being made or laid out (a list
// builds its rows then).
var building *UI
