//go:build !windows

package files

import "os"

// Open opens a file to read it, as os.Open does, but keeps nobody from
// renaming or deleting it meanwhile. For a program that reads files which
// others are at work on. Renaming another file over it is still refused by
// Windows for as long as it is open, so don't keep it open.
func Open(path string) (*os.File, error) { return os.Open(path) }
