//go:build !windows

package gpu

// DriverBlocks lists the sizes of the memory blocks that the graphics driver
// holds in this process. It is known on Windows only (blocks_windows.go).
func DriverBlocks() []int64 { return nil }
