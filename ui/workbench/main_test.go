//go:build linux || windows

package workbench

import (
	"fmt"
	"os"
	"testing"
)

// The tests draw with one renderer: making it takes longer than most of them.
func TestMain(m *testing.M) {
	if os.Getenv(actEnv) != "" { // it is the other program of a watch test
		if err := act(os.Args[1:]); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	release := ShareCaptures()
	code := m.Run()
	release()
	os.Exit(code)
}
