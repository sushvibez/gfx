package files

import (
	"io/fs"
	"syscall"
	"testing"
	"time"
)

type madeUp struct {
	mode  fs.FileMode
	attrs uint32
}

func (madeUp) Name() string        { return "a" }
func (madeUp) Size() int64         { return 1 }
func (m madeUp) Mode() fs.FileMode { return m.mode }
func (madeUp) ModTime() time.Time  { return time.Time{} }
func (m madeUp) IsDir() bool       { return m.mode.IsDir() }
func (m madeUp) Sys() any          { return &syscall.Win32FileAttributeData{FileAttributes: m.attrs} }

func TestKind(t *testing.T) {
	const archive, dir, reparse, pinned, unpinned = 0x20, 0x10, 0x400, 0x80000, 0x100000
	for _, c := range []struct {
		name          string
		f             madeUp
		plain, online bool
	}{
		{"a file", madeUp{0, archive}, true, false},
		{"a folder", madeUp{fs.ModeDir, dir}, false, false},
		{"synced and here", madeUp{fs.ModeIrregular, archive | reparse}, true, false},
		{"synced, always to be here", madeUp{fs.ModeIrregular, archive | reparse | pinned}, true, false},
		{"synced, not here", madeUp{fs.ModeIrregular, archive | reparse | attrOffline | attrRecallOnRead | unpinned}, true, true},
		{"the same, disguised as a usual file", madeUp{0, archive | attrRecallOnRead}, true, true},
		{"fetched by opening", madeUp{0, archive | attrRecallOnOpen}, true, true},
		{"on a tape", madeUp{0, attrOffline}, true, true},
		{"a folder not listed yet", madeUp{fs.ModeDir | fs.ModeIrregular, dir | reparse | attrRecallOnRead}, false, true},
		{"a link", madeUp{fs.ModeSymlink, reparse}, false, false},
		{"a junction", madeUp{fs.ModeIrregular, dir | reparse}, false, false},
	} {
		if p, o := Plain(c.f), Online(c.f); p != c.plain || o != c.online {
			t.Errorf("%s: plain %v, online %v", c.name, p, o)
		}
	}
}
