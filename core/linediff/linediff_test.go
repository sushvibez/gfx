package linediff

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// check fails if the blocks do not make the new text of the old one, or if
// what lies between them differs.
func check(t *testing.T, old, new []string, blocks []Block) {
	t.Helper()
	i, j := 0, 0
	for n, b := range blocks {
		if b.OldFrom-i != b.From-j || b.OldTo < b.OldFrom || b.To < b.From || b.OldTo == b.OldFrom && b.To == b.From || n > 0 && b.OldFrom == i {
			t.Fatalf("block %d is %+v after %d, %d", n, b, i, j)
		}
		if !slices.Equal(old[i:b.OldFrom], new[j:b.From]) {
			t.Fatalf("before block %d the texts differ", n)
		}
		i, j = b.OldTo, b.To
	}
	if !slices.Equal(old[i:], new[j:]) {
		t.Fatal("after the last block the texts differ")
	}
}

func size(blocks []Block) (n int) {
	for _, b := range blocks {
		n += b.OldTo - b.OldFrom + b.To - b.From
	}
	return n
}

func TestLines(t *testing.T) {
	for _, c := range []struct {
		old, new string
		want     []Block
	}{
		{"", "", nil},
		{"a b c", "a b c", nil},
		{"", "a b", []Block{{0, 0, 0, 2}}},
		{"a b", "", []Block{{0, 2, 0, 0}}},
		{"a b c", "a x c", []Block{{1, 2, 1, 2}}},
		{"a b c", "a c", []Block{{1, 2, 1, 1}}},
		{"a c", "a b c", []Block{{1, 1, 1, 2}}},
		{"a b c d e", "x b c e f", []Block{{0, 1, 0, 1}, {3, 4, 3, 3}, {5, 5, 4, 5}}},
		{"a b a b", "b a b a", []Block{{0, 1, 0, 0}, {4, 4, 3, 4}}},
		// Between lines that are the same: the later ones.
		{"f } g }", "f } h } g }", []Block{{2, 2, 2, 4}}},
		{"f } h } g }", "f } g }", []Block{{2, 4, 2, 2}}},
		{"f 1 } g 2 } h }", "f 9 } h }", []Block{{1, 2, 1, 2}, {3, 6, 3, 3}}},
		{"f 9 } h }", "f 1 } g 2 } h }", []Block{{1, 2, 1, 2}, {3, 3, 3, 6}}},
		{"f { 1 { 2 g", "f { 3 g", []Block{{1, 3, 1, 1}, {4, 5, 2, 3}}},
		{"a a a", "a a a a", []Block{{3, 3, 3, 4}}},
	} {
		got := Lines(strings.Fields(c.old), strings.Fields(c.new))
		if !slices.Equal(got, c.want) {
			t.Errorf("%q to %q: %v, want %v", c.old, c.new, got, c.want)
		}
	}
}

// TestRandom makes many changes, and few, to texts with lines that come again
// and again, and to ones with none that do.
func TestRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for round := range 3000 {
		kinds := []int{3, 20, 1 << 30}[round%3]
		n := r.IntN(60)
		if round%100 == 0 {
			n = 3000 // more than the shortest way is looked for
		}
		old := make([]string, n)
		for i := range old {
			old[i] = fmt.Sprint(r.IntN(kinds))
		}
		cut := slices.Clone(old)
		changes := 0
		for range r.IntN(1 + n/2) {
			at := r.IntN(len(cut) + 1)
			if len(cut) > at && r.IntN(2) == 0 {
				cut = slices.Delete(cut, at, at+1)
			} else {
				cut = slices.Insert(cut, at, fmt.Sprint(r.IntN(kinds)))
			}
			changes++
		}
		got := Lines(old, cut)
		check(t, old, cut, got)
		if n < 100 && size(got) > changes {
			t.Fatalf("%d lines in %v, and %d were changed", size(got), got, changes)
		}
	}
}

// TestLarge: far more has changed than is looked at one by one, and what
// stayed is found all the same.
func TestLarge(t *testing.T) {
	var old, new []string
	for i := range 100_000 {
		line := fmt.Sprint("line ", i)
		old = append(old, line, "")
		switch {
		case i%50 == 0:
			new = append(new, "other "+line, "")
		case i%50 == 1:
		default:
			new = append(new, line, "")
		}
	}
	got := Lines(old, new)
	check(t, old, new, got)
	if n := size(got); n > 10_000 {
		t.Errorf("%d lines differ", n)
	}
	// Nothing in common, and nothing but what comes again.
	x, y := make([]string, 50_000), make([]string, 50_000)
	for i := range x {
		x[i], y[i] = fmt.Sprint(i%2), fmt.Sprint(i%3)
	}
	check(t, x, y, Lines(x, y))
}
