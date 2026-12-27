package files

import "runtime"

// Quietly makes the goroutine that calls it work only when the rest of the PC
// has nothing better to do for the processor. It is for a goroutine of its
// own that goes through many files, and lasts until it ends: its thread, which
// ends with it, is given less priority (on Windows and Linux).
func Quietly() {
	runtime.LockOSThread() // and never unlocked
	quieten()
}
