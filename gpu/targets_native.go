//go:build !js

package gpu

import (
	"runtime"
	"unsafe"
)

// FormatRG16Float is two half floats a texel: a pair of signed values at
// more than eight bits each, such as a pixel's motion across the screen.
const FormatRG16Float TextureFormat = 0x15 // WGPUTextureFormat_RG16Float

// PassColor is one colour attachment of BeginRenderPassTargets: cleared to
// Clear, or with Load keeping what the target holds. It is always stored.
type PassColor struct {
	View  *TextureView
	Clear Color
	Load  bool
}

// PassDepth is the depth attachment of BeginRenderPassTargets: cleared to
// 1, or with Load keeping what it holds; Store keeps it after the pass for
// what reads it then (a later pass, a shader).
type PassDepth struct {
	View        *TextureView
	Load, Store bool
}

// MaxPassColors is how many colour attachments BeginRenderPassTargets takes.
const MaxPassColors = 4

// BeginRenderPassTargets starts a pass with several colour attachments (up
// to MaxPassColors, in the order of the fragment stage's locations) and an
// optional depth attachment (nil: none). The pipelines drawn in it name the
// same formats: RenderPipelineDesc.Format, then ExtraFormats.
func (e *CommandEncoder) BeginRenderPassTargets(colors []PassColor, depth *PassDepth) *RenderPass {
	callPasses.Add(1)
	var atts [MaxPassColors]renderPassColorAttachment
	n := min(len(colors), MaxPassColors)
	for i := 0; i < n; i++ {
		c := &colors[i]
		load := uint32(loadOpClear)
		if c.Load {
			load = loadOpLoad
		}
		atts[i] = renderPassColorAttachment{
			view:       c.View.h,
			depthSlice: depthSliceUndefined,
			loadOp:     load,
			storeOp:    storeOpStore,
			clearValue: wgpuColor{c.Clear.R, c.Clear.G, c.Clear.B, c.Clear.A},
		}
	}
	desc := renderPassDescriptor{
		colorAttachmentCount: uintptr(n),
		colorAttachments:     uintptr(unsafe.Pointer(&atts[0])),
	}
	var depthAtt renderPassDepthStencilAttachment
	if depth != nil {
		depthAtt = renderPassDepthStencilAttachment{
			view:            depth.View.h,
			depthLoadOp:     loadOpClear,
			depthStoreOp:    storeOpDiscard,
			depthClearValue: 1,
		}
		if depth.Load {
			depthAtt.depthLoadOp = loadOpLoad
		}
		if depth.Store {
			depthAtt.depthStoreOp = storeOpStore
		}
		desc.depthStencilAttachment = uintptr(unsafe.Pointer(&depthAtt))
	}
	desc.timestampWrites = e.stamp() // GPU pass timing (timestamps.go)
	h := wgpuCommandEncoderBeginRenderPass(e.h, &desc)
	runtime.KeepAlive(&atts)
	runtime.KeepAlive(&depthAtt)
	return e.pass(h)
}
