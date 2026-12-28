package workbench

import (
	"io/fs"
	"syscall"
	"time"
)

// created is when a file was made, where the system says.
func created(st fs.FileInfo) (time.Time, bool) {
	d, ok := st.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(0, d.CreationTime.Nanoseconds()), true
}
