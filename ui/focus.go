package ui

import "github.com/sushvibez/gfx/app"

// Keyboard focus beyond Tab order: an element can be named (FocusID) so
// focus can be moved to it across frames — the tree is rebuilt every
// frame, so focus is otherwise only a position in the frame's focusables
// — and can name where the arrow keys and Tab take focus from it (KeyNav,
// QML's KeyNavigation). RequestFocus takes focus on the frame it is built
// (QML's forceActiveFocus()), and OnFocusChange reports whether focus is
// on the element or inside it after every layout (QML's activeFocus).
//
// A focus scope (FocusScope, QML's FocusScope) passes focus on: focus sent
// to it — a RequestFocus, a KeyNav or FocusID naming it — goes to the
// focusable inside it that asked for the initial focus (Focus), or else
// its first focusable, and it reports focus while anything inside it
// holds it. Any other element takes focus itself.

// NavDir is a direction KeyNav moves focus in.
type NavDir int

const (
	NavLeft    NavDir = iota // the Left arrow
	NavRight                 // the Right arrow
	NavUp                    // the Up arrow
	NavDown                  // the Down arrow
	NavTab                   // Tab
	NavBacktab               // Shift+Tab
	navDirs
)

// focusMeta is an element's focus identity and navigation, and the run of
// the frame's focusables that it and its descendants registered
// ([start, end), filled in during layout).
type focusMeta struct {
	id       string
	nav      [navDirs]string
	request  bool
	onChange func(bool)
	scope    bool
	// actionScope: the element offers actions (actions.go), so its range
	// of focusables is recorded too.
	actionScope bool
	start, end  int
}

// active reports whether the element takes part in focus resolution.
func (m *focusMeta) active() bool {
	return m != nil && (m.id != "" || m.request || m.onChange != nil || m.actionScope)
}

func (d *DivEl) meta() *focusMeta   { return d.fm }
func (e *InputEl) meta() *focusMeta { return &e.fm }

// setMeta is the box's focus metadata for writing: few boxes have any.
func (d *DivEl) setMeta() *focusMeta {
	if d.fm == nil {
		d.fm = &focusMeta{}
	}
	return d.fm
}

// FocusID names the element for focus moves (KeyNav, UI.FocusID). The name
// must be stable across frames and unique in the frame.
func (d *DivEl) FocusID(id string) *DivEl { d.setMeta().id = id; return d }

// KeyNav makes the key for dir move focus from this element to the one
// named id (FocusID), before the element's own key handlers see it (QML's
// KeyNavigation with its default BeforeItem priority). Implies Focusable.
func (d *DivEl) KeyNav(dir NavDir, id string) *DivEl {
	d.setMeta().nav[dir] = id
	d.focusable = true
	return d
}

// RequestFocus takes keyboard focus on the frame this element is built,
// once, from whatever holds it (QML forceActiveFocus()). It makes the
// element focusable, except a FocusScope, which passes focus inside.
func (d *DivEl) RequestFocus() *DivEl {
	m := d.setMeta()
	m.request = true
	if !m.scope {
		d.focusable = true
	}
	return d
}

// FocusScope makes the element a focus scope (see above). Call it before
// RequestFocus.
func (d *DivEl) FocusScope() *DivEl { d.setMeta().scope = true; return d }

// OnFocusChange reports, after every layout, whether focus is on the
// element (or, for a FocusScope, inside it). It does not make the element
// focusable.
func (d *DivEl) OnFocusChange(fn func(focused bool)) *DivEl {
	d.setMeta().onChange = fn
	return d
}

// FocusID, KeyNav, RequestFocus and OnFocusChange on a text field, as on
// a DivEl.
func (e *InputEl) FocusID(id string) *InputEl { e.fm.id = id; return e }

func (e *InputEl) KeyNav(dir NavDir, id string) *InputEl { e.fm.nav[dir] = id; return e }

func (e *InputEl) RequestFocus() *InputEl { e.fm.request = true; return e }

func (e *InputEl) OnFocusChange(fn func(focused bool)) *InputEl { e.fm.onChange = fn; return e }

// focusDisabled reports whether a focusable is disabled: it is skipped by
// Tab and loses focus (QML: a disabled item cannot hold activeFocus).
func focusDisabled(el Element) bool {
	if d, ok := el.(interface{ focusDisabled() bool }); ok {
		return d.focusDisabled()
	}
	return false
}

func (d *DivEl) focusDisabled() bool { return d.acc != nil && d.acc.Disabled }

// focusIdentity is what names a focusable across rebuilds: its FocusID,
// else a text field's state (the same *InputState frame after frame).
func focusIdentity(el Element) any {
	if m := metaOf(el); m != nil && m.id != "" {
		return m.id
	}
	if in, ok := el.(*InputEl); ok && in.state != nil {
		return in.state
	}
	return nil
}

// focusOwner is the element of the tree a focusable belongs to: itself,
// except for a part of a control that is a Tab stop of its own (a range
// slider's handle).
func focusOwner(el Element) Element {
	if p, ok := el.(interface{ focusOwner() Element }); ok {
		return p.focusOwner()
	}
	return el
}

// metaOf is el's focus metadata, or nil.
func metaOf(el Element) *focusMeta {
	if m, ok := el.(interface{ meta() *focusMeta }); ok {
		return m.meta()
	}
	return nil
}

// beginFocus is called by an element's layout before it registers itself
// as focusable; the returned func, deferred, closes its run of focusables
// once its children are laid out. Nothing happens for an element without
// focus metadata.
func (ctx *Context) beginFocus(el Element, m *focusMeta) func() {
	if !m.active() {
		return noFocusEnd
	}
	m.start = len(ctx.focusables)
	ctx.focusMetas = append(ctx.focusMetas, el)
	return func() { m.end = len(ctx.focusables) }
}

func noFocusEnd() {}

// target is the focusable index focus sent to m goes to, or -1: the
// element itself, else (a scope) what asked for the initial focus inside
// it, else its first focusable. Only an enabled focusable qualifies (QML:
// a disabled item cannot hold activeFocus) — a disabled element asking
// for focus is ignored, and a scope falls back to its first enabled one;
// a hidden element is not laid out, so never a focusable at all.
func (u *UI) target(el Element, m *focusMeta) int {
	if m.start >= m.end || m.end > len(u.ctx.focusables) {
		return -1
	}
	if u.ctx.focusables[m.start] == el {
		if focusDisabled(el) {
			return -1
		}
		return m.start
	}
	for i := m.start; i < m.end; i++ {
		f := u.ctx.focusables[i]
		if wf, ok := f.(interface{ wantsInitialFocus() bool }); ok && wf.wantsInitialFocus() && !focusDisabled(f) {
			return i
		}
	}
	for i := m.start; i < m.end; i++ {
		if !focusDisabled(u.ctx.focusables[i]) {
			return i
		}
	}
	return -1
}

// FocusID focuses the element named id in the last layout (or, for a
// scope, the focusable inside it), reporting whether there was one.
func (u *UI) FocusID(id string) bool {
	for _, el := range u.ctx.focusMetas {
		if m := metaOf(el); m != nil && m.id == id {
			if i := u.target(el, m); i >= 0 {
				u.setFocusIdx(i)
				return true
			}
		}
	}
	return false
}

// FocusedID is the name of the focused element ("" when nothing named
// holds focus).
func (u *UI) FocusedID() string {
	if m := metaOf(u.focusedEl()); m != nil {
		return m.id
	}
	return ""
}

// FocusIndex is the focused element's place in the last layout's Tab
// traversal order — explicit TabIndex ranks first, as Tab visits them (0
// first) — or -1 when nothing holds focus: an identity for a focused
// control that has no name and no accessibility role.
func (u *UI) FocusIndex() int {
	if u.focusedEl() == nil {
		return -1
	}
	for k, i := range u.tabOrder() {
		if i == u.focusIdx {
			return k
		}
	}
	return -1
}

// setFocusIdx moves focus to focusable i, keeping a text field's caret
// state in step.
func (u *UI) setFocusIdx(i int) {
	u.focusIdx = i
	if in, ok := u.focusedEl().(*InputEl); ok {
		u.ctx.setFocus(in.state)
	} else {
		u.ctx.setFocus(nil)
	}
}

// resolveFocusRequests runs after layout: a RequestFocus takes focus (the
// last one built wins), then every OnFocusChange hears the outcome.
// While a blocking modal is open, a request for something outside it is
// dropped: the modal owns focus (roadmap UI-08).
func (u *UI) resolveFocusRequests() {
	for _, el := range u.ctx.focusMetas {
		if m := metaOf(el); m != nil && m.request {
			m.request = false // one-shot: an element kept across frames asks once
			if i := u.target(el, m); i >= 0 && u.inTopModal(i) {
				u.focusIdx = i
			}
		}
	}
	for i, f := range u.ctx.focusables {
		if in, ok := f.(*InputEl); ok && in.state != nil && in.state.focusReq {
			in.state.focusReq = false
			if u.inTopModal(i) {
				u.focusIdx = i
			}
		}
	}
	for _, el := range u.ctx.focusMetas {
		if m := metaOf(el); m != nil && m.onChange != nil {
			in := u.focusIdx >= m.start && u.focusIdx < m.end
			if !m.scope {
				in = in && u.ctx.focusables[u.focusIdx] == el // on it, not inside it
			}
			m.onChange(in)
		}
	}
}

// inTopModal reports whether focusable i may hold focus: anywhere when no
// blocking modal is open, else inside the top one.
func (u *UI) inTopModal(i int) bool {
	n := len(u.ctx.modals)
	if n == 0 {
		return true
	}
	top := u.ctx.modals[n-1]
	return i >= top.start && i < top.end
}

// keyNav moves focus by the focused element's KeyNav for ev, reporting
// whether it did.
func (u *UI) keyNav(ev app.KeyEvent) bool {
	if !ev.Down || ev.Ctrl || ev.Alt {
		return false
	}
	m := metaOf(u.focusedEl())
	if m == nil {
		return false
	}
	dir := NavDir(-1)
	switch ev.Key {
	case app.KeyLeft:
		dir = NavLeft
	case app.KeyRight:
		dir = NavRight
	case app.KeyUp:
		dir = NavUp
	case app.KeyDown:
		dir = NavDown
	case app.KeyTab:
		dir = NavTab
		if ev.Shift {
			dir = NavBacktab
		}
	}
	if dir < 0 || m.nav[dir] == "" {
		return false
	}
	if !u.FocusID(m.nav[dir]) {
		return false
	}
	u.focusVisible = true // keyboard-moved focus is focus-visible
	return true
}

// RequestFocus focuses the field this state belongs to at the next layout
// (QML forceActiveFocus() on a TextField) — for code that holds the state
// rather than the element.
func (s *InputState) RequestFocus() { s.focusReq = true }

// TextFocused reports whether a text field holds the keyboard: a host's
// own single-key shortcuts (Delete, F, letters) should leave the keys to
// it.
func (u *UI) TextFocused() bool { return u.ctx.focus != nil }

// focusRange is a run of focusable indices [start, end).
type focusRange struct{ start, end int }

// focusReturn is a focus to restore: by identity when the element had
// one, else by its index then.
type focusReturn struct {
	id  any
	idx int
}

// trapFocus keeps focus with the top blocking modal (roadmap UI-08): when
// a modal opens, the focus it took over is remembered and focus moves to
// the modal's first enabled control; while it is open focus stays inside
// it; when it closes, focus returns to what had it before. was is the
// identity of the element that held focus before this frame's build.
func (u *UI) trapFocus(was any) {
	open := len(u.ctx.modals)
	for len(u.modalReturn) > open { // modals closed: give focus back
		r := u.modalReturn[len(u.modalReturn)-1]
		u.modalReturn = u.modalReturn[:len(u.modalReturn)-1]
		u.focusIdx = -1
		for i, f := range u.ctx.focusables {
			if r.id != nil && focusIdentity(f) == r.id {
				u.focusIdx = i
				break
			}
		}
		if u.focusIdx < 0 && r.id == nil && r.idx >= 0 && r.idx < len(u.ctx.focusables) && !focusDisabled(u.ctx.focusables[r.idx]) {
			u.focusIdx = r.idx
		}
	}
	for len(u.modalReturn) < open { // modals opened: remember, move in
		prev := focusReturn{id: was, idx: -1}
		if was == nil {
			prev.idx = u.prevFocusIdx
		}
		u.modalReturn = append(u.modalReturn, prev)
		u.focusIdx = -1
	}
	u.prevFocusIdx = u.focusIdx
	if open == 0 {
		return
	}
	top := u.ctx.modals[open-1]
	if u.focusIdx >= top.start && u.focusIdx < top.end {
		return
	}
	u.focusIdx = -1
	for i := top.start; i < top.end; i++ {
		if !focusDisabled(u.ctx.focusables[i]) {
			u.focusIdx = i
			break
		}
	}
	u.prevFocusIdx = u.focusIdx
}
