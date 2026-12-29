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
