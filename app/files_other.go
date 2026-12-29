//go:build !windows

package app

const hasFileClipboard = false

// FilesOnClipboard returns the paths of the files that were copied in a file
// manager, and whether they were cut there: the user then expects them to be
// moved. nil when there are none, and on other platforms than Windows.
func FilesOnClipboard() (paths []string, cut bool) { return nil, false }

// SetClipboardFiles puts files and folders on the clipboard, for a file
// manager and other programs to copy.
func SetClipboardFiles(paths []string) error { return ErrNoFileClipboard }

// ClipboardCount is another number whenever something else has been put on the
// clipboard, by any program. Always 0 on other platforms than Windows.
func ClipboardCount() uint32 { return 0 }

// ClearClipboard takes everything off the clipboard. Windows only so far.
func ClearClipboard() {}

// CtrlHeld reports whether a Ctrl key is down now, also while no event says
// so. known is false on other platforms than Windows.
func CtrlHeld() (down, known bool) { return false, false }
