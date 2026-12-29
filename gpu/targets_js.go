//go:build js

package gpu

// FormatRG16Float: see the native backend.
const FormatRG16Float TextureFormat = "rg16float"

// PassColor is one colour attachment of BeginRenderPassTargets: cleared to
// Clear, or with Load keeping what the target holds. It is stored, but for
// a multisampled one with Resolve: the pass ends with its average in
// Resolve, a one-sample target, and nothing is left in View.
type PassColor struct {
	View    *TextureView
	Clear   Color
	Load    bool
	Resolve *TextureView
}

// PassDepth is the depth attachment of BeginRenderPassTargets: cleared to
// 1, or with Load keeping what it holds; Store keeps it after the pass.
type PassDepth struct {
	View        *TextureView
	Load, Store bool
}

// MaxPassColors is how many colour attachments BeginRenderPassTargets takes.
const MaxPassColors = 4

// BeginRenderPassTargets starts a pass with several colour attachments and
// an optional depth attachment. See the native backend.
func (e *CommandEncoder) BeginRenderPassTargets(colors []PassColor, depth *PassDepth) *RenderPass {
	n := min(len(colors), MaxPassColors)
	atts := make([]any, n)
	for i := 0; i < n; i++ {
		c := &colors[i]
		a := map[string]any{"view": c.View.v, "loadOp": "clear", "storeOp": "store"}
		if c.Load {
			a["loadOp"] = "load"
		} else {
			a["clearValue"] = map[string]any{"r": c.Clear.R, "g": c.Clear.G, "b": c.Clear.B, "a": c.Clear.A}
		}
		if c.Resolve != nil {
			a["resolveTarget"], a["storeOp"] = c.Resolve.v, "discard"
		}
		atts[i] = a
	}
	desc := map[string]any{"colorAttachments": atts}
	if depth != nil {
		d := map[string]any{"view": depth.View.v, "depthLoadOp": "clear", "depthStoreOp": "discard", "depthClearValue": 1}
		if depth.Load {
			d["depthLoadOp"] = "load"
			delete(d, "depthClearValue")
		}
		if depth.Store {
			d["depthStoreOp"] = "store"
		}
		desc["depthStencilAttachment"] = d
	}
	return &RenderPass{e.v.Call("beginRenderPass", e.stamp(desc))}
}
