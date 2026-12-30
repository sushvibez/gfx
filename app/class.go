package app

import (
	"os"
	"strings"
)

// windowClass is what Options.Class comes to: the class, or else the
// program's file name. It has only what the property can hold: printable
// ASCII, and no more than a name needs.
func windowClass(class string) string {
	clean := func(s string) string {
		s = strings.TrimSpace(strings.Map(func(r rune) rune {
			if r < ' ' || r > '~' {
				return -1
			}
			return r
		}, s))
		return s[:min(len(s), 200)]
	}
	if s := clean(class); s != "" {
		return s
	}
	if len(os.Args) > 0 {
		p := os.Args[0]
		p = p[strings.LastIndexAny(p, `/\`)+1:]
		if s := clean(strings.TrimSuffix(p, ".exe")); s != "" {
			return s
		}
	}
	return "app"
}

// classProperty is WM_CLASS: the instance and the class, each ended by a zero.
func classProperty(class string) []byte { return []byte(class + "\x00" + class + "\x00") }
