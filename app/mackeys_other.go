//go:build !js

package app

// MacKeys reports whether the keyboard is a Mac's, which so far can only be
// in a browser: the Command key comes as Ctrl then, and words are moved by
// with Alt (Option).
func MacKeys() bool { return false }
