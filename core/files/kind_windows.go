package files

import (
	"io/fs"
	"syscall"
)

// What a file that is not on this PC, or not all of it, is marked with. A
// sync client gets it when somebody opens or reads it.
const (
	attrOffline      = 0x1000
	attrRecallOnOpen = 0x40000
	attrRecallOnRead = 0x400000
)

func online(attrs uint32) bool { return attrs&(attrOffline|attrRecallOnOpen|attrRecallOnRead) != 0 }

func attributes(fi fs.FileInfo) uint32 {
	switch d := fi.Sys().(type) {
	case *syscall.Win32FileAttributeData:
		return d.FileAttributes
	case *syscall.Win32finddata:
		return d.FileAttributes
	}
	return 0
}

// Online reports whether a file or folder is one that a sync client would
// only fetch when it is opened. It has to come from a folder's listing or
// from os.Lstat, neither of which fetches it.
func Online(fi fs.FileInfo) bool { return online(attributes(fi)) }

// Plain reports whether it is a file with contents of its own: no folder,
// link, pipe or device. The files that a sync client keeps are plain, though
// for Go they are not regular: they have a mark of the client's.
func Plain(fi fs.FileInfo) bool {
	m := fi.Mode()
	return m.IsRegular() || m.Type() == fs.ModeIrregular && fi.Sys() != nil && attributes(fi)&syscall.FILE_ATTRIBUTE_DIRECTORY == 0
}
