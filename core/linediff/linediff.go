// Package linediff finds which lines differ between two states of a text. It
// stays quick on long texts and on ones with little in common, where the
// answer is right but may not be the shortest.
package linediff

import "slices"

// Block is a run of lines that differ: the lines From..To of the new text
// stand where OldFrom..OldTo of the old one were. Lines count from 0, and
// either run may be empty.
type Block struct{ OldFrom, OldTo, From, To int }

// Lines compares two texts by their lines. The blocks are in order, and
// between two of them there is at least one line that both have.
func Lines(old, new []string) []Block {
	ids := make(map[string]int32, len(old))
	number := func(lines []string) []int32 {
		out := make([]int32, len(lines))
		for i, l := range lines {
			id, ok := ids[l]
			if !ok {
				id = int32(len(ids))
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	d := differ{a: number(old), b: number(new)}
	d.goneA, d.goneB = make([]bool, len(old)), make([]bool, len(new))
	d.lines = len(ids)
	d.part(0, len(old), 0, len(new))

	var out []Block
	for i, j := 0, 0; i < len(old) || j < len(new); {
		x := Block{OldFrom: i, From: j}
		for i < len(old) && d.goneA[i] {
			i++
		}
		for j < len(new) && d.goneB[j] {
			j++
		}
		if x.OldTo, x.To = i, j; x.OldFrom < i || x.From < j {
			out = append(out, x)
			continue
		}
		i, j = i+1, j+1
	}
	return d.tidy(out)
}

// tidy chooses among the equally short answers. Where the same lines stand
// before and behind what was put in or taken out, such as "}" and an empty
// line, it is said of the later ones, so that it begins with a function's
// first line. And lines that were put in or taken out next to a changed one
// are a block of their own if some that stayed can lie between.
func (d *differ) tidy(in []Block) []Block {
	out := make([]Block, 0, len(in))
	for i, x := range in {
		before, behind := x.OldFrom, len(d.a)-x.OldTo // how many both have there
		if len(out) > 0 {
			before = x.OldFrom - out[len(out)-1].OldTo - 1 // one stays between
		}
		if i+1 < len(in) {
			behind = in[i+1].OldFrom - x.OldTo - 1
		}
		// The longer side is seq, in which the lines from..to stand.
		seq, from, to := d.a, x.OldFrom, x.OldTo
		n, m := x.OldTo-x.OldFrom, x.To-x.From
		if m > n {
			seq, from, to = d.b, x.From, x.To
		}
		part := func(by int, shift int) Block { // the lines beyond the first by, moved
			if m > n {
				return Block{x.OldFrom + by + shift, x.OldFrom + by + shift, x.From + by + shift, x.To + shift}
			}
			return Block{x.OldFrom + by + shift, x.OldTo + shift, x.From + by + shift, x.From + by + shift}
		}
		both := min(n, m)
		if n == m {
			out = append(out, x)
			continue
		}
		down := 0
		for down < behind && seq[from+both+down] == seq[to+down] {
			down++
		}
		if both == 0 {
			out = append(out, part(0, down))
			continue
		}
		if down > 0 {
			out = append(out, Block{x.OldFrom, x.OldFrom + both, x.From, x.From + both}, part(both, down))
			continue
		}
		up := 0
		for up < before && seq[from-1-up] == seq[to-both-1-up] {
			up++
		}
		if up > 0 {
			first := Block{x.OldFrom - up, x.OldTo - both - up, x.From - up, x.From - up}
			if m > n {
				first = Block{x.OldFrom - up, x.OldFrom - up, x.From - up, x.To - both - up}
			}
			out = append(out, first, Block{x.OldTo - both, x.OldTo, x.To - both, x.To})
			continue
		}
		out = append(out, x)
	}
	return out
}

type differ struct {
	a, b         []int32
	goneA, goneB []bool  // the lines that the other one does not have
	lines        int     // how many different ones there are
	inA, inB     []int32 // of anchored: where a line is
}

// maxSteps is how many lines may differ in a part before a shorter way is
// taken: the time goes up with it, and the memory with its square.
const maxSteps = 256

// part compares a[a0:a1] with b[b0:b1].
func (d *differ) part(a0, a1, b0, b1 int) {
	for a0 < a1 && b0 < b1 && d.a[a0] == d.b[b0] {
		a0, b0 = a0+1, b0+1
	}
	for a0 < a1 && b0 < b1 && d.a[a1-1] == d.b[b1-1] {
		a1, b1 = a1-1, b1-1
	}
	if a0 == a1 || b0 == b1 || !d.shortest(a0, a1, b0, b1) && !d.anchored(a0, a1, b0, b1) {
		for i := a0; i < a1; i++ {
			d.goneA[i] = true
		}
		for j := b0; j < b1; j++ {
			d.goneB[j] = true
		}
	}
}

// shortest finds the fewest lines to take away and to add (E. Myers, "An O(ND)
// Difference Algorithm and Its Variations", 1986). It gives up, with nothing
// marked, when they are more than maxSteps.
func (d *differ) shortest(a0, a1, b0, b1 int) bool {
	n, m := a1-a0, b1-b0
	if max(n-m, m-n) > maxSteps {
		return false
	}
	// far[k] is how far into a the furthest way on diagonal k, x-y, has come.
	far := make([]int32, 2*maxSteps+3)
	const mid = maxSteps + 1
	var was [][]int32 // far before each step, for the way back
	for s := 0; s <= maxSteps; s++ {
		was = append(was, slices.Clone(far[mid-s-1:mid+s+2]))
		for k := -s; k <= s; k += 2 {
			var x int
			if k == -s || k != s && far[mid+k-1] < far[mid+k+1] {
				x = int(far[mid+k+1])
			} else {
				x = int(far[mid+k-1]) + 1
			}
			y := x - k
			for x < n && y < m && x >= 0 && y >= 0 && d.a[a0+x] == d.b[b0+y] {
				x, y = x+1, y+1
			}
			far[mid+k] = int32(x)
			if x >= n && y >= m {
				d.back(was, a0, b0, n, m)
				return true
			}
		}
	}
	return false
}

// back goes the way that shortest has found from its end, and marks.
func (d *differ) back(was [][]int32, a0, b0, x, y int) {
	for s := len(was) - 1; s > 0; s-- {
		far := func(k int) int { return int(was[s][s+1+k]) }
		k := x - y
		down := k == -s || k != s && far(k-1) < far(k+1)
		if down {
			x = far(k + 1)
			y = x - (k + 1)
			if b0+y < len(d.goneB) {
				d.goneB[b0+y] = true
			}
		} else {
			x = far(k - 1)
			y = x - (k - 1)
			if a0+x < len(d.goneA) {
				d.goneA[a0+x] = true
			}
		}
	}
}

// anchored cuts the part at lines that both texts have exactly once and in
// the same order, and compares what is between them. It reports false when
// there are none.
func (d *differ) anchored(a0, a1, b0, b1 int) bool {
	const none, many = -1, -2
	if d.inA == nil {
		d.inA, d.inB = make([]int32, d.lines), make([]int32, d.lines)
	}
	inA, inB := d.inA, d.inB
	for _, id := range d.a[a0:a1] {
		inA[id], inB[id] = none, none
	}
	for _, id := range d.b[b0:b1] {
		inA[id], inB[id] = none, none
	}
	note := func(at []int32, id int32, i int) {
		if at[id] == none {
			at[id] = int32(i)
		} else {
			at[id] = many
		}
	}
	for i := a0; i < a1; i++ {
		note(inA, d.a[i], i)
	}
	for j := b0; j < b1; j++ {
		note(inB, d.b[j], j)
	}
	// The longest run of them that goes up in both (patience sorting).
	type pair struct {
		a, b int
		last int // the one before it, in pairs
	}
	var pairs []pair
	var tops []int // of the piles, in pairs
	for i := a0; i < a1; i++ {
		id := d.a[i]
		if inA[id] < 0 || inB[id] < 0 {
			continue
		}
		p := pair{i, int(inB[id]), -1}
		at, _ := slices.BinarySearchFunc(tops, p.b, func(t, b int) int { return pairs[t].b - b })
		if at > 0 {
			p.last = tops[at-1]
		}
		pairs = append(pairs, p)
		if at == len(tops) {
			tops = append(tops, 0)
		}
		tops[at] = len(pairs) - 1
	}
	if len(tops) == 0 {
		return false
	}
	run := make([]pair, 0, len(tops))
	for i := tops[len(tops)-1]; i >= 0; i = pairs[i].last {
		run = append(run, pairs[i])
	}
	slices.Reverse(run)
	for _, p := range run {
		d.part(a0, p.a, b0, p.b)
		a0, b0 = p.a+1, p.b+1
	}
	d.part(a0, a1, b0, b1)
	return true
}
