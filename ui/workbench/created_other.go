//go:build !windows

package workbench

import (
	"io/fs"
	"time"
)

func created(fs.FileInfo) (time.Time, bool) { return time.Time{}, false }
