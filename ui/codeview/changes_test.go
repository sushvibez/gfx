package codeview

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/core/linediff"
	"github.com/sushvibez/gfx/ui"
)

func linesOf(s string) []string { return strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") }

// TestReplaceLines puts every difference between two texts back, in any
// order, and has the old text then, each in one step.
func TestReplaceLines(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	some := func() string {
		s := make([]string, r.IntN(7))
		for i := range s {
			s[i] = []string{"a", "b", "c", "", "long one"}[r.IntN(5)]
		}
		return strings.Join(s, "\n")
	}
	for range 2000 {
		old, now := some(), some()
		br := "\n"
		if r.IntN(2) == 0 {
			br = "\r\n"
		}
		v := editor("a", strings.ReplaceAll(now, "\n", br))
		steps := 0
		for {
			blocks := linediff.Lines(linesOf(old), linesOf(v.doc.String()))
			if len(blocks) == 0 {
				break
			}
			if steps++; steps > 20 {
				t.Fatalf("%q to %q does not end: %q", now, old, v.doc.String())
			}
			b := blocks[r.IntN(len(blocks))]
			before := v.doc.String()
			if !v.ReplaceLines(b.From, b.To, linesOf(old)[b.OldFrom:b.OldTo]) {
				t.Fatalf("%+v changes nothing in %q", b, before)
			}
			after := v.doc.String()
			if strings.Contains(before, "\r\n") && strings.Count(after, "\n") != strings.Count(after, "\r\n") {
				t.Fatalf("line ends of its own: %q, from %q", after, before)
			}
			if v.Undo(); v.doc.String() != before {
				t.Fatalf("one undo gives %q, not %q", v.doc.String(), before)
			}
			if v.Redo(); v.doc.String() != after {
				t.Fatal("redo")
			}
		}
		if got := strings.ReplaceAll(v.doc.String(), "\r\n", "\n"); got != old {
			t.Fatalf("%q, want %q", got, old)
		}
	}
	v := editor("a", "a\nb")
	v.ReadOnly = true
	if v.ReplaceLines(0, 1, nil) || v.doc.String() != "a\nb" {
		t.Error("a text to read was changed")
	}
}

func TestChangeMarks(t *testing.T) {
	v := editor("a", "|"+strings.Repeat("line\n", 50))
	v.SetChanges([]Change{{2, 4, ChangeNew}, {6, 6, ChangeGone}, {8, 9, ChangeMade}, {51, 51, ChangeGone}})
	at := func(line int) int { v.GoTo(line + 1); return v.ChangeAt() }
	for line, want := range map[int]int{0: -1, 2: 0, 3: 0, 4: -1, 6: 1, 8: 2, 9: -1, 50: 3} {
		if got := at(line); got != want {
			t.Errorf("line %d is in %d, want %d", line, got, want)
		}
	}
	v.GoTo(1)
	var seen []int
	for range 5 {
		i := v.NextChange(1)
		v.GoToChange(i)
		seen = append(seen, i)
	}
	for range 5 {
		i := v.NextChange(-1)
		v.GoToChange(i)
		seen = append(seen, i)
	}
	if want := []int{0, 1, 2, 3, 0, 3, 2, 1, 0, 3}; !slices.Equal(seen, want) {
		t.Errorf("went to %v, want %v", seen, want)
	}

	// 10 rows of 20 are in sight.
	v.y = 0
	x := v.rect.X + v.numW - changeX + 1
	hit := -1
	v.OnChange = func(i int) { hit = i }
	for y, want := range map[float32]int{10: -1, 45: 0, 79: 0, 90: -1, 118: 1, 122: 1, 130: -1, 165: 2} {
		hit = -1
		caret := v.caret
		if v.pointer(x, v.rect.Y+y, ui.DragStart); hit != want {
			t.Errorf("a press at %v hits %d, want %d", y, hit, want)
		}
		if v.pointer(x, v.rect.Y+y, ui.DragEnd); want >= 0 && v.caret != caret {
			t.Error("a press on a mark moved the cursor")
		}
	}
	v.SetChanges(nil)
	if v.NextChange(1) != -1 || v.ChangeAt() != -1 {
		t.Error("marks where there are none")
	}
}

func TestPart(t *testing.T) {
	text := NewText("a.go", []byte("package a\n/*\n\tone\ntwo */\nvar x = 1\n"))
	p := text.Part(2, 4)
	if p.Rows() != 2 || p.Row(0).Text != "\tone" || p.Row(1).Num[0] != 4 || len(p.Row(1).Spans) == 0 || p.Width() < 7 {
		t.Errorf("%d rows, %+v, %+v, %d wide", p.Rows(), p.Row(0), p.Row(1), p.Width())
	}
	if n := text.Part(3, 3).Rows() + text.Part(9, 12).Rows(); n != 0 {
		t.Errorf("%d rows of nothing", n)
	}
	if text.Part(5, 6).Rows() != 1 {
		t.Error("the last line")
	}
}
