package gpu

import (
	"slices"
	"syscall"
	"unsafe"

	"github.com/sushvibez/gfx/ffi"
)

var procVirtualQuery = syscall.NewLazyDLL("kernel32.dll").NewProc("VirtualQuery")

// memoryBasicInformation is MEMORY_BASIC_INFORMATION of 64-bit Windows.
type memoryBasicInformation struct {
	base, allocation  uintptr
	allocationProtect uint32
	partition         uint16
	size              uintptr
	state, protect    uint32
	kind              uint32
}

const (
	memCommit        = 0x1000
	memPrivate       = 0x20000
	pageWriteCombine = 0x400
)

// DriverBlocks lists the sizes of the memory that the graphics driver holds
// in this process, the largest first, without those below a megabyte. The
// library takes memory in large blocks and gives buffers and textures their
// places in them, so this is what Windows counts, while AllocatedBytes is
// what of it is in use. Where graphics memory is not the computer's own, or
// the driver does not hold it in the process, it is empty; so it is on other
// systems.
//
// It walks the process's address space, which takes milliseconds: it is for a
// report, not for every frame.
func DriverBlocks() []int64 {
	var l []int64
	var m memoryBasicInformation
	for at := uintptr(0); ; at = m.base + m.size {
		if n, _, _ := procVirtualQuery.Call(at, ffi.Ptr(unsafe.Pointer(&m)), unsafe.Sizeof(m)); n == 0 || m.size == 0 {
			break
		}
		if m.state == memCommit && m.kind == memPrivate && m.protect&pageWriteCombine != 0 && m.size >= 1<<20 {
			l = append(l, int64(m.size))
		}
	}
	slices.Sort(l)
	slices.Reverse(l)
	return l
}
