//go:build !windows

package app

// ClipboardFiles returns the paths of the files that were copied in a file
// manager; nil when there are none, and on other platforms than Windows.
func ClipboardFiles() []string { return nil }
