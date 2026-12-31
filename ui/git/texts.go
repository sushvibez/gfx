package git

import (
	"fmt"
	"strings"

	"github.com/sushvibez/gfx/core/linediff"
)

// DiffTexts shows how two texts differ, as ParseDiff does with what git
// says. name decides the colours.
func DiffTexts(name, old, now string) *Text {
	a, b := lines(old), lines(now)
	blocks := linediff.Lines(a, b)
	const beside = 3 // the lines shown around each block
	var out strings.Builder
	for i := 0; i < len(blocks); {
		end := i + 1
		for end < len(blocks) && blocks[end].From-blocks[end-1].To <= 2*beside {
			end++
		}
		first, last := blocks[i], blocks[end-1]
		lead := min(beside, first.From)
		trail := min(beside, len(b)-last.To)
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", first.OldFrom-lead+1, last.OldTo+trail-first.OldFrom+lead, first.From-lead+1, last.To+trail-first.From+lead)
		at := first.From - lead
		same := func(to int) {
			for ; at < to; at++ {
				out.WriteString(" " + b[at] + "\n")
			}
		}
		for _, x := range blocks[i:end] {
			same(x.From)
			for _, l := range a[x.OldFrom:x.OldTo] {
				out.WriteString("-" + l + "\n")
			}
			for _, l := range b[x.From:x.To] {
				out.WriteString("+" + l + "\n")
			}
			at = x.To
		}
		same(last.To + trail)
		i = end
	}
	t := ParseDiff(name, out.String())
	if len(blocks) == 0 && old != now {
		t.Note = "Only the end of the last line differs."
	}
	return t
}

// lines are those of a text, the last one with or without an end.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
