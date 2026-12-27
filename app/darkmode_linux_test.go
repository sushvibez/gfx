//go:build linux && !android

package app

import "testing"

func TestColorScheme(t *testing.T) {
	for reply, want := range map[string][2]bool{
		"   variant       variant          uint32 1\n": {true, true}, "   variant       variant          uint32 2\n": {false, true},
		"   variant       variant          uint32 0\n": {}, "": {}} {
		if dark, known := colorScheme(reply); dark != want[0] || known != want[1] {
			t.Errorf("%q: %v %v", reply, dark, known)
		}
	}
}
