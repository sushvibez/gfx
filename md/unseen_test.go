package md

import (
	"slices"
	"testing"
)

// TestUnseen: what a page leaves out is told.
func TestUnseen(t *testing.T) {
	for src, want := range map[string][]string{
		"A plain text with [a link](https://e.org) and `code`.": nil,
		"See.\n\n[//]: # (hidden words)":                        {"[//]: # (hidden words)"},
		"[a]\n\n[a]: https://e.org \"title words\"":             {"title words"},
		"[a]\n\n[a]: /x\n[a]: /y":                               {"[a]: /y"},
		"A[^1].\n\n[^1]: seen\n\n[^2]: never":                   {"[^2]: never"},
		"```go secret words\nx\n```":                            {"secret words"},
		"```go\nx\n```":                                         nil,
		"| a |\n|---|\n| 1 | more |":                            {"more"},
		"[](https://e.org/words) ![alt](p.png \"t\")":           {"https://e.org/words", "t"},
	} {
		if got := Parse(src).Unseen; !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", src, got, want)
		}
	}
}
