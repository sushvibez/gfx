package syntax

import (
	"strings"
	"testing"
)

const letters = ".CKSNTFKGHAR" // by Kind; K is a keyword or a key

// paint writes a letter for each byte: what it is coloured as.
func paint(t *testing.T, name string, lines ...string) []string {
	t.Helper()
	l := For(name, []byte(lines[0]))
	if l == nil {
		t.Fatalf("no language for %s", name)
	}
	var out []string
	var st State
	for _, s := range lines {
		var spans []Span
		spans, st = l.Line(s, st, nil)
		b := []byte(strings.Repeat(".", len(s)))
		end := 0
		for _, x := range spans {
			if x.From < end || x.To <= x.From || x.To > len(s) {
				t.Fatalf("%s: %q: spans %v", name, s, spans)
			}
			end = x.To
			for i := x.From; i < x.To; i++ {
				b[i] = letters[x.Kind]
			}
		}
		out = append(out, string(b))
	}
	return out
}

func TestLanguages(t *testing.T) {
	for _, x := range []struct {
		name       string
		text, want []string
	}{
		{"a.go", []string{`for i := 0x1f; f(i) // no`, "s := `a", `b` + "` + \"\\\"x\" /* c", `d */ nil`},
			[]string{`KKK......NNNN..F....CCCCC`, `.....SS`, `SS...SSSSS.CCCC`, `CCCC.TTT`}},
		{"x.py", []string{`def f(a): # x`, `  """doc`, `end""" 1e-5`}, []string{`KKK.F.....CCC`, `..SSSSSS`, `SSSSSS.NNNN`}},
		{"x.json", []string{`{"a": "b", "c": [1, true]}`}, []string{`.KKK..SSS..KKK...N..KKKK..`}},
		{"x.yaml", []string{`- key: "v" # c`, `url: http://x#y`}, []string{`..KKK..SSS.CCC`, `KKK............`}},
		{"x.sh", []string{`if [ "$a" ]; then # c`, `echo $#x`}, []string{`KK...SSSS....KKKK.CCC`, `TTTT....`}},
		{"x.html", []string{`<a href="x">b &amp; c</a><!-- d`, `e --><br/>`}, []string{`GG.KKKK.SSSG..NNNNN..GGGGCCCCCC`, `CCCCCGGGGG`}},
		{"x.md", []string{"# T", "a `b` [c](d)", "```", "# not", "```", "1. x"}, []string{"HHH", "..SSS.....K.", "SSS", "SSSSS", "SSS", "KK.."}},
		{"x.toml", []string{`[a.b] # c`, `k = "v"`}, []string{`GGGGG.CCC`, `K...SSS`}},
		{"x.bat", []string{`REM x`, `remove y`, `IF 1`}, []string{`CCCCC`, `........`, `KK.N`}},
		{"x.diff", []string{"@@ -1", "+a", "-b", " c"}, []string{"GGGGG", "AA", "RR", ".."}},
		{"Dockerfile.dev", []string{`FROM x`}, []string{`KKKK..`}},
		{"Makefile", []string{`ifeq (a,b) # c`}, []string{`KKKK.......CCC`}},
		{"run", []string{`#!/usr/bin/env python3`, `def x`}, []string{strings.Repeat("C", 22), `KKK..`}},
	} {
		got := paint(t, x.name, x.text...)
		for i := range got {
			if got[i] != x.want[i] {
				t.Errorf("%s\n%s\n%s, want\n%s", x.name, x.text[i], got[i], x.want[i])
			}
		}
	}
	if For("notes.txt", []byte("hello")) != nil {
		t.Error("plain text has a language")
	}
}

// FuzzLine: whatever the text, the spans are in order and inside it.
func FuzzLine(f *testing.F) {
	f.Add("a \"b\\", uint8(3))
	f.Add("<a b='&#x;'", uint8(2))
	f.Add("ü := `é", uint8(9))
	f.Fuzz(func(t *testing.T, s string, st uint8) {
		s = strings.ReplaceAll(s, "\n", " ")
		for name, l := range byName {
			spans, _ := l.Line(s, State(st%12), nil)
			end := 0
			for _, x := range spans {
				if x.From < end || x.To <= x.From || x.To > len(s) {
					t.Fatalf("%s: %q: %v", name, s, spans)
				}
				end = x.To
			}
		}
	})
}
