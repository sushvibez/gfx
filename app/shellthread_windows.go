package app

import "runtime"

// shellThread readies the goroutine's thread for the Windows shell, which
// wants an apartment of its own, until the function it gives is called.
func shellThread() func() {
	runtime.LockOSThread()
	const apartment, noOLE1 = 0x2, 0x4
	hr, _, _ := coInitializeEx.Call(0, apartment|noOLE1)
	return func() {
		if int32(hr) >= 0 {
			coUninitialize.Call()
		}
		runtime.UnlockOSThread()
	}
}
