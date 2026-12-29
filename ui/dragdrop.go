package ui

// Drag and drop (GPUI drag_drop): a Draggable carries a payload and, while
// dragged, a translucent ghost of its child follows the cursor; dropping
// over a DropZone whose accept predicate passes calls its OnDrop with the
// payload.

import (
	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
)

// Files is the payload of files that were dragged in from another program:
// their paths. Only a zone whose Accept passes them gets any, since zones
// without one expect the program's own payloads.
type Files []string

// DropFiles gives the topmost zone at the drop's place its files.
func (u *UI) DropFiles(d app.FileDrop) {
	u.filesLeave()
	u.drop(d.X, d.Y, Files(d.Paths))
	core.BumpRevision()
}

// DragFiles tells the topmost zone at a place that files are being dragged
// over it, and reports whether it takes them there.
func (u *UI) DragFiles(d app.FileDrag) bool {
	u.filesLeave()
	core.BumpRevision()
	if !d.Over {
		return false
	}
	z := u.zoneAt(d.X, d.Y, Files(d.Paths))
	if z == nil || z.over == nil {
		return z != nil
	}
	u.filesOver = z
	return z.over(Files(d.Paths), d.X-z.rect.X, d.Y-z.rect.Y)
}

func (u *UI) filesLeave() {
	if z := u.filesOver; z != nil {
		u.filesOver = nil
		z.over(nil, 0, 0)
	}
}

// drop gives the topmost accepting zone at a point the payload.
func (u *UI) drop(x, y float32, payload any) {
	z := u.zoneAt(x, y, payload)
	switch {
	case z == nil:
	case z.onDropAt != nil:
		z.onDropAt(payload, x-z.rect.X, y-z.rect.Y)
	case z.onDrop != nil:
		z.onDrop(payload)
	}
}

// zoneAt is the topmost zone at a point that accepts the payload.
func (u *UI) zoneAt(x, y float32, payload any) *DropZoneEl {
	_, files := payload.(Files)
	for i := len(u.ctx.dropZones) - 1; i >= 0; i-- {
		z := u.ctx.dropZones[i]
		if z.rect.contains(x, y) && (z.accept == nil && !files || z.accept != nil && z.accept(payload)) {
			return z
		}
	}
	return nil
}

// DraggableEl is a drag source.
type DraggableEl struct {
	child   Element
	payload any
	rect    Rect
}

// Draggable makes child a drag source carrying payload.
func Draggable(child Element, payload any) *DraggableEl {
	return &DraggableEl{child: child, payload: payload}
}

func (d *DraggableEl) measure(ctx *Context) (float32, float32) { return d.child.measure(ctx) }
func (d *DraggableEl) layout(ctx *Context, r Rect) {
	d.rect = r
	d.child.layout(ctx, r)
}
func (d *DraggableEl) childElems() []Element { return []Element{d.child} }
func (d *DraggableEl) paintSig() uint64      { return 0xd7 }

func (d *DraggableEl) paint(ctx *Context) {
	if ctx.culled(d) {
		return
	}
	d.child.paint(ctx)
}

// hit returns the drag source itself, so a press anywhere on it can start
// a drag — except over a clickable control nested inside its child (a
// row's expand arrow), which keeps its own click.
func (d *DraggableEl) hit(x, y float32) Element {
	if !d.rect.contains(x, y) {
		return nil
	}
	if el := d.child.hit(x, y); el != nil && el != d.child && el.onClick() != nil {
		return el
	}
	return d
}

// onClick is the child's: a press and release without dragging clicks it.
func (d *DraggableEl) onClick() func() { return d.child.onClick() }
func (d *DraggableEl) bounds() Rect    { return d.rect }

// DropZoneEl is a drop target.
type DropZoneEl struct {
	child    Element
	onDrop   func(payload any)
	onDropAt func(payload any, x, y float32)
	accept   func(payload any) bool
	over     func(files Files, x, y float32) bool
	rect     Rect
}

// DropZone makes child a drop target; onDrop fires with the payload when a
// drag is released over it.
func DropZone(child Element, onDrop func(payload any)) *DropZoneEl {
	return &DropZoneEl{child: child, onDrop: onDrop}
}

// Accept restricts which payloads this zone will take (default: any).
func (z *DropZoneEl) Accept(fn func(payload any) bool) *DropZoneEl { z.accept = fn; return z }

// OnDropAt is called in place of DropZone's onDrop, with where in the zone it
// was.
func (z *DropZoneEl) OnDropAt(fn func(payload any, x, y float32)) *DropZoneEl {
	z.onDropAt = fn
	return z
}

// OnFilesOver is called while files from another program that the zone accepts
// are dragged over it, with where in the zone they are, and says whether it
// takes them there. It is called with no files once they have left or were
// let go.
func (z *DropZoneEl) OnFilesOver(fn func(files Files, x, y float32) bool) *DropZoneEl {
	z.over = fn
	return z
}

func (z *DropZoneEl) measure(ctx *Context) (float32, float32) { return z.child.measure(ctx) }
func (z *DropZoneEl) layout(ctx *Context, r Rect) {
	z.rect = r
	z.child.layout(ctx, r)
	ctx.dropZones = append(ctx.dropZones, z)
}
func (z *DropZoneEl) childElems() []Element { return []Element{z.child} }
func (z *DropZoneEl) paintSig() uint64      { return 0xd8 }

func (z *DropZoneEl) paint(ctx *Context) {
	if ctx.culled(z) {
		return
	}
	z.child.paint(ctx)
}
func (z *DropZoneEl) hit(x, y float32) Element { return z.child.hit(x, y) }
func (z *DropZoneEl) onClick() func()          { return nil }
func (z *DropZoneEl) bounds() Rect             { return z.rect }
func (z *DropZoneEl) fixedWH() (float32, float32) {
	if fs, ok := z.child.(interface{ fixedWH() (float32, float32) }); ok {
		return fs.fixedWH()
	}
	return 0, 0
}
