//go:build !windows

package files

import "io/fs"

// Online reports whether a file or folder is one that a sync client would
// only fetch when it is opened. Only Windows tells.
func Online(fs.FileInfo) bool { return false }

// Plain reports whether it is a file with contents of its own: no folder,
// link, pipe or device.
func Plain(fi fs.FileInfo) bool { return fi.Mode().IsRegular() }
