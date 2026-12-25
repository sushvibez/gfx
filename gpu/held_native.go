//go:build !js

package gpu

import (
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"github.com/sushvibez/gfx/ffi"
)

var addrGenerateReport uintptr

// heldNames are the registries of a WGPUGlobalReport, in its order.
var heldNames = [...]string{"surfaces", "adapters", "devices", "queues", "pipeline layouts",
	"shader modules", "bind group layouts", "bind groups", "command buffers", "render bundles",
	"render pipelines", "compute pipelines", "pipeline caches", "query sets", "buffers",
	"textures", "texture views", "samplers"}

// Held lists the objects that exist on the instance's devices, such as
// "buffers 2, textures 1", and is empty when there are none. Asked once all
// has been released, it tells what was forgotten: a single object keeps its
// whole device, and hundreds of megabytes, alive.
func (i *Instance) Held() string {
	// Of each registry: allocated, kept from user, released from user,
	// element size.
	r := new([len(heldNames)][4]uintptr)
	ffi.Call(addrGenerateReport, i.h, uintptr(unsafe.Pointer(r)), 0, 0, 0, 0)
	runtime.KeepAlive(r)
	var l []string
	for k, name := range heldNames {
		if n := r[k][0]; n != 0 {
			l = append(l, fmt.Sprintf("%s %d", name, n))
		}
	}
	return strings.Join(l, ", ")
}
