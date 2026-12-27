//go:build linux || windows

package workbench

import (
	"os"
	"testing"
)

// The tests draw with one renderer: making it takes longer than most of them.
func TestMain(m *testing.M) {
	release := ShareCaptures()
	code := m.Run()
	release()
	os.Exit(code)
}
