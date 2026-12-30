package main

import "testing"

// TestNarrowResults: of a result that is narrower than a register only its own
// bits count.
func TestNarrowResults(t *testing.T) {
	for ret, want := range map[string]string{
		"":        " {\n\tf()\n}",
		"uintptr": " uintptr {\n\treturn f()\n}",
		"bool":    " bool {\n\treturn byte(f()) != 0\n}",
		"uint8":   " uint8 {\n\treturn uint8(f())\n}",
		"uint32":  " uint32 {\n\treturn uint32(f())\n}",
	} {
		if got := body(ret, "f()"); got != want {
			t.Errorf("%q: %q, want %q", ret, got, want)
		}
	}
}
