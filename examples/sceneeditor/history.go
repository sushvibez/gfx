//go:build linux || windows || js

package main

import (
	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/scene/scenefile"
)

// Undo and redo (roadmap G-13). Every edit is a command that can be
// applied forward or backward. A position edit records the object's state
// before and after (snapshot): for a document node its position, for a
// node an instance brings its override — or that it had none, so undoing
// the first move of an instanced node removes the override instead of
// pinning it at the old value. A transaction (a drag) is one command with
// a record per object it moved, each keeping its state from before the
// first move and after the last.

type command interface {
	apply(e *Editor, undo bool) error
}

// snap is an object's position state.
type snap struct {
	pos core.Vec3
	ov  *scenefile.Override // instanced nodes: the override (nil: none)
}

func (e *Editor) snapshot(id content.ID) snap {
	if n, ok := e.Node(id); ok {
		return snap{pos: n.Pos}
	}
	ov, _ := e.override(e.inst[id])
	return snap{ov: ov}
}

func (e *Editor) restore(id content.ID, s snap) error {
	if _, ok := e.Node(id); ok {
		return e.place(id, s.pos)
	}
	return e.setOverride(e.inst[id], s.ov)
}

type moveRec struct {
	id            content.ID
	before, after snap
}

// moveCmd moves one object, or several in a transaction.
type moveCmd struct {
	recs []moveRec
}

func (c *moveCmd) apply(e *Editor, undo bool) error {
	if undo {
		for i := len(c.recs) - 1; i >= 0; i-- {
			if err := e.restore(c.recs[i].id, c.recs[i].before); err != nil {
				return err
			}
		}
		return nil
	}
	for _, r := range c.recs {
		if err := e.restore(r.id, r.after); err != nil {
			return err
		}
	}
	return nil
}

// reimportCmd swaps an instanced scene's imported version.
type reimportCmd struct {
	scene         content.ID
	before, after *scenefile.Doc
}

func (c *reimportCmd) apply(e *Editor, undo bool) error {
	prev := e.Library[c.scene]
	next := c.after
	if undo {
		next = c.before
	}
	e.Library[c.scene] = next
	if err := e.rebuild(); err != nil {
		e.Library[c.scene] = prev
		if err2 := e.rebuild(); err2 != nil {
			return err2
		}
		return err
	}
	return nil
}

// history is the undo and redo stacks and the open transaction.
type history struct {
	done, undone []command
	open         *moveCmd
}

func (h *history) push(c command) {
	h.done = append(h.done, c)
	h.undone = nil
}

// moved records a position edit: into the open transaction (merged per
// object), else as a command of its own.
func (h *history) moved(id content.ID, before, after snap) {
	if h.open != nil {
		for i := range h.open.recs {
			if h.open.recs[i].id == id {
				h.open.recs[i].after = after
				return
			}
		}
		h.open.recs = append(h.open.recs, moveRec{id, before, after})
		return
	}
	h.push(&moveCmd{recs: []moveRec{{id, before, after}}})
}

// begin opens a transaction; end closes it as one command (none if it
// moved nothing).
func (h *history) begin() { h.open = &moveCmd{} }

func (h *history) end() {
	c := h.open
	h.open = nil
	if c != nil && len(c.recs) > 0 {
		h.push(c)
	}
}

func (h *history) canUndo() bool { return h.open == nil && len(h.done) > 0 }
func (h *history) canRedo() bool { return h.open == nil && len(h.undone) > 0 }

// Undo undoes the last command, reporting whether there was one.
func (e *Editor) Undo() bool {
	h := &e.hist
	if !h.canUndo() || e.refusePlaying() {
		return false
	}
	c := h.done[len(h.done)-1]
	if err := c.apply(e, true); err != nil {
		e.Status = err.Error()
		return false
	}
	h.done = h.done[:len(h.done)-1]
	h.undone = append(h.undone, c)
	e.shown = ""
	return true
}

// Redo applies the last undone command again.
func (e *Editor) Redo() bool {
	h := &e.hist
	if !h.canRedo() || e.refusePlaying() {
		return false
	}
	c := h.undone[len(h.undone)-1]
	if err := c.apply(e, false); err != nil {
		e.Status = err.Error()
		return false
	}
	h.undone = h.undone[:len(h.undone)-1]
	h.done = append(h.done, c)
	e.shown = ""
	return true
}

// dragState is a drag moving one object across a horizontal plane.
type dragState struct {
	id     content.ID
	planeY float32   // the grab point's height
	grab   core.Vec3 // where the ray first met the plane
	start  core.Mat4 // the object's world matrix at the start
	parent core.Mat4 // its parent's world matrix (local = parent⁻¹ · world)
}

// BeginDrag starts dragging the object under the viewport point, which it
// selects; false when there is none. Moves until EndDrag are one
// transaction.
func (e *Editor) BeginDrag(viewProj core.Mat4, x, y, w, h float32) bool {
	o, d, ok := screenRay(viewProj, x, y, w, h)
	if !ok || e.run != nil {
		return false
	}
	id, t, ok := e.Pick(o, d)
	if !ok {
		return false
	}
	e.Select(id)
	world := e.World(id)
	pos, _ := e.Position(id)
	n, _ := e.Object(id)
	local := core.Mat4TRS(pos, n.Rot, n.Scale)
	inv, ok := local.Inverse()
	if !ok {
		return false
	}
	grab := o.Add(d.Scale(t))
	e.drag = &dragState{id: id, planeY: grab.Y, grab: grab, start: world, parent: world.Mul(inv)}
	e.hist.begin()
	return true
}

// DragTo moves the dragged object so the grab point follows the viewport
// point across its horizontal plane.
func (e *Editor) DragTo(viewProj core.Mat4, x, y, w, h float32) {
	g := e.drag
	if g == nil {
		return
	}
	o, d, ok := screenRay(viewProj, x, y, w, h)
	if !ok || d.Y == 0 {
		return
	}
	t := (g.planeY - o.Y) / d.Y
	if t < 0 {
		return
	}
	at := o.Add(d.Scale(t))
	delta := at.Sub(g.grab)
	world := core.V3(g.start[12]+delta.X, g.start[13], g.start[14]+delta.Z)
	inv, ok := g.parent.Inverse()
	if !ok {
		return
	}
	_ = e.SetPosition(g.id, inv.MulPoint(world))
}

// EndDrag ends the drag, closing its transaction.
func (e *Editor) EndDrag() {
	if e.drag == nil {
		return
	}
	e.drag = nil
	e.hist.end()
}
