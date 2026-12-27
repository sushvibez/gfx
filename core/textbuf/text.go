// Package textbuf holds a text while it is edited: any size, exact to the
// byte, with undo, and read from and written to files. It has no user
// interface; positions are bytes from the start.
//
//	f, s, err := textbuf.Read("notes.txt", 0)
//	b := textbuf.New(s)
//	b.Edit(textbuf.Typing, nil, nil, textbuf.Edit{From: 3, To: 3, Text: "x"})
//	err = f.Write(b.Text())
//	b.SetSaved(b.Text())
//
// A Text is a rope: a balanced tree with pieces of up to 2 KB at its leaves,
// each node knowing the size and the lines below it. It never changes. An
// edit makes a new Text that shares all but a few nodes with the old one, so
// a search or a save on another goroutine works on the Text it was given
// while typing goes on. That is why it is no piece table: a piece table is as
// quick, but its readers have to wait for its writers, and its list of pieces
// grows with every edit until it is a tree as well.
package textbuf

import (
	"io"
	"iter"
	"strings"
)

// Text is a text that does not change. The zero value is empty. Any
// goroutine may use it.
//
// A line ends with "\n"; a "\r" before that belongs to the line's end. There
// is always one line more than there are ends, the last one maybe empty.
type Text struct{ root *node }

const maxLeaf = 2048

// node is a leaf (left is nil) or has two sides. Neither is ever empty.
type node struct {
	left, right *node
	s           string
	height      int
	sum
}

// sum is what is known of a piece of text. A line's size is its bytes
// without the "\n", with three more for each tab, which is about how wide it
// is.
type sum struct {
	size   int // bytes
	breaks int
	first  int // the size of what is before the first break, or of all
	last   int // of what is after the last break, or of all
	widest int // of its largest line, as far as it is in this piece
}

func (a sum) add(b sum) sum {
	c := sum{a.size + b.size, a.breaks + b.breaks, a.first, b.last, max(a.widest, b.widest, a.last+b.first)}
	if a.breaks == 0 {
		c.first += b.first
	}
	if b.breaks == 0 {
		c.last += a.last
	}
	return c
}

func lineSize(s string) int { return len(s) + 3*strings.Count(s, "\t") }

func sumOf(s string) sum {
	out := sum{size: len(s)}
	for {
		n := strings.IndexByte(s, '\n')
		if n < 0 {
			break
		}
		w := lineSize(s[:n])
		if out.breaks == 0 {
			out.first = w
		}
		out.breaks++
		out.widest = max(out.widest, w)
		s = s[n+1:]
	}
	out.last = lineSize(s)
	if out.breaks == 0 {
		out.first = out.last
	}
	out.widest = max(out.widest, out.last)
	return out
}

func leaf(s string) *node {
	if s == "" {
		return nil
	}
	return &node{s: s, sum: sumOf(s)}
}

func inner(a, b *node) *node {
	return &node{left: a, right: b, height: max(a.height, b.height) + 1, sum: a.sum.add(b.sum)}
}

// build is the tree of a string of any length. Its leaves are parts of s,
// not copies.
func build(s string) *node {
	if len(s) <= maxLeaf {
		return leaf(s)
	}
	leaves := (len(s) + maxLeaf - 1) / maxLeaf
	at := leaves / 2 * maxLeaf
	return inner(build(s[:at]), build(s[at:]))
}

// balance is inner for sides whose heights differ by two at most.
func balance(a, b *node) *node {
	switch {
	case a.height > b.height+1:
		if a.left.height >= a.right.height {
			return inner(a.left, inner(a.right, b))
		}
		return inner(inner(a.left, a.right.left), inner(a.right.right, b))
	case b.height > a.height+1:
		if b.right.height >= b.left.height {
			return inner(inner(a, b.left), b.right)
		}
		return inner(inner(a, b.left.left), inner(b.left.right, b.right))
	}
	return inner(a, b)
}

// join is a followed by b. Small leaves that meet become one.
func join(a, b *node) *node {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case a.left == nil && b.left == nil:
		if len(a.s)+len(b.s) <= maxLeaf {
			return leaf(a.s + b.s)
		}
	case b.left == nil || a.height > b.height+1:
		if a.height == 1 && len(a.right.s)+len(b.s) > maxLeaf {
			break // two leaves and a full one
		}
		return balance(a.left, join(a.right, b))
	case a.left == nil || b.height > a.height+1:
		if b.height == 1 && len(a.s)+len(b.left.s) > maxLeaf {
			break
		}
		return balance(join(a, b.left), b.right)
	}
	return inner(a, b)
}

// split is what is before the byte at and what is from there on.
func split(n *node, at int) (*node, *node) {
	switch {
	case n == nil || at <= 0:
		return nil, n
	case at >= n.size:
		return n, nil
	case n.left == nil:
		return leaf(n.s[:at]), leaf(n.s[at:])
	case at < n.left.size:
		a, b := split(n.left, at)
		return a, join(b, n.right)
	case at > n.left.size:
		a, b := split(n.right, at-n.left.size)
		return join(n.left, a), b
	}
	return n.left, n.right
}

// within replaces a range that lies in one leaf, which is most edits. It is
// nil if that can't be done.
func within(n *node, from, to int, s string) *node {
	if n.left == nil {
		if size := n.size - (to - from) + len(s); size == 0 || size > maxLeaf {
			return nil
		}
		return leaf(n.s[:from] + s + n.s[to:])
	}
	if mid := n.left.size; to <= mid {
		if a := within(n.left, from, to, s); a != nil {
			return inner(a, n.right)
		}
	} else if from >= mid {
		if b := within(n.right, from-mid, to-mid, s); b != nil {
			return inner(n.left, b)
		}
	}
	return nil
}

func replace(n *node, from, to int, s string) *node {
	if n != nil {
		if out := within(n, from, to, s); out != nil {
			return out
		}
	}
	a, rest := split(n, from)
	_, b := split(rest, to-from)
	return join(join(a, build(s)), b)
}

// Of is the text of a string.
func Of(s string) Text { return Text{build(s)} }

// Len is its size in bytes.
func (t Text) Len() int {
	if t.root == nil {
		return 0
	}
	return t.root.size
}

// Lines is how many lines it has, at least one.
func (t Text) Lines() int {
	if t.root == nil {
		return 1
	}
	return t.root.breaks + 1
}

// Widest is about how many columns the longest line has: a letter counts by
// its bytes and a tab as four.
func (t Text) Widest() int {
	if t.root == nil {
		return 0
	}
	return t.root.widest
}

// Replace is the text with s in place of the bytes from..to.
func (t Text) Replace(from, to int, s string) Text {
	from, to = t.clamp(from, to)
	if from == to && s == "" {
		return t
	}
	return Text{replace(t.root, from, to, s)}
}

func (t Text) clamp(from, to int) (int, int) {
	from = min(max(from, 0), t.Len())
	return from, min(max(to, from), t.Len())
}

// Chunks are the pieces that make up the bytes from..to, in order.
func (t Text) Chunks(from, to int) iter.Seq[string] {
	from, to = t.clamp(from, to)
	return func(yield func(string) bool) {
		if from < to {
			chunks(t.root, from, to, yield)
		}
	}
}

func chunks(n *node, from, to int, yield func(string) bool) bool {
	if n.left == nil {
		return yield(n.s[from:to])
	}
	mid := n.left.size
	if from < mid && !chunks(n.left, from, min(to, mid), yield) {
		return false
	}
	return to <= mid || chunks(n.right, max(from-mid, 0), to-mid, yield)
}

// Slice is the bytes from..to. It costs their number, and no copy where they
// lie in one piece.
func (t Text) Slice(from, to int) string {
	from, to = t.clamp(from, to)
	if from == to {
		return ""
	}
	n := t.root
	for n.left != nil {
		if mid := n.left.size; to <= mid {
			n = n.left
		} else if from >= mid {
			n, from, to = n.right, from-mid, to-mid
		} else {
			break
		}
	}
	if n.left == nil {
		return n.s[from:to]
	}
	var out strings.Builder
	out.Grow(to - from)
	chunks(n, from, to, func(s string) bool { out.WriteString(s); return true })
	return out.String()
}

// String is the whole text.
func (t Text) String() string { return t.Slice(0, t.Len()) }

// WriteTo writes it all.
func (t Text) WriteTo(w io.Writer) (int64, error) {
	var sum int64
	for s := range t.Chunks(0, t.Len()) {
		n, err := io.WriteString(w, s)
		if sum += int64(n); err != nil {
			return sum, err
		}
	}
	return sum, nil
}

// At is the byte at a place, 0 beyond the end.
func (t Text) At(i int) byte {
	if i < 0 || i >= t.Len() {
		return 0
	}
	n := t.root
	for n.left != nil {
		if mid := n.left.size; i < mid {
			n = n.left
		} else {
			n, i = n.right, i-mid
		}
	}
	return n.s[i]
}

// LineStart is where a line begins; lines count from 0.
func (t Text) LineStart(line int) int {
	if line <= 0 || t.root == nil {
		return 0
	}
	if line > t.root.breaks {
		line = t.root.breaks
		if line == 0 {
			return 0
		}
	}
	n, at := t.root, 0
	for n.left != nil {
		if k := n.left.breaks; line <= k {
			n = n.left
		} else {
			at += n.left.size
			n, line = n.right, line-k
		}
	}
	i := 0
	for ; line > 0; line-- {
		i += strings.IndexByte(n.s[i:], '\n') + 1
	}
	return at + i
}

// LineEnd is where a line ends, before its "\n" or "\r\n".
func (t Text) LineEnd(line int) int {
	if line >= t.Lines()-1 {
		return t.Len()
	}
	end := t.LineStart(line+1) - 1
	if end > t.LineStart(line) && t.At(end-1) == '\r' {
		end--
	}
	return end
}

// Line is a line without its end.
func (t Text) Line(line int) string { return t.Slice(t.LineStart(line), t.LineEnd(line)) }

// LineOf is the line that a byte is in. The end of a line is in that line.
func (t Text) LineOf(at int) int {
	at = min(max(at, 0), t.Len())
	if t.root == nil {
		return 0
	}
	n, line := t.root, 0
	for n.left != nil {
		if mid := n.left.size; at <= mid {
			n = n.left
		} else {
			line += n.left.breaks
			n, at = n.right, at-mid
		}
	}
	return line + strings.Count(n.s[:at], "\n")
}

// LongLines are the lines from..to whose size (see Widest) is more than
// limit. Text without them is passed over quickly.
func (t Text) LongLines(from, to, limit int) []int {
	var out []int
	line, carry := 0, 0
	end := func() {
		if carry > limit && line >= from && line < to {
			out = append(out, line)
		}
		line++
	}
	var walk func(n *node)
	walk = func(n *node) {
		switch {
		case line >= to:
		case n.breaks == 0:
			carry += n.first
		case carry+n.first <= limit && n.widest <= limit || line+n.breaks < from:
			line += n.breaks
			carry = n.last
		case n.left != nil:
			walk(n.left)
			walk(n.right)
		default:
			s := n.s
			for {
				k := strings.IndexByte(s, '\n')
				if k < 0 {
					break
				}
				carry += lineSize(s[:k])
				end()
				carry, s = 0, s[k+1:]
			}
			carry = lineSize(s)
		}
	}
	if t.root != nil {
		walk(t.root)
		end()
	}
	return out
}

// Equal reports whether two texts have the same bytes. What they share is
// not compared, so that it is quick for two states of one text.
func (t Text) Equal(u Text) bool {
	return t.root == u.root || t.Len() == u.Len() && same(t.root, u.root)
}

func same(a, b *node) bool {
	switch {
	case a == b:
		return true
	case a.left != nil && b.left != nil && a.left.size == b.left.size:
		return a.breaks == b.breaks && same(a.left, b.left) && same(a.right, b.right)
	case a.left == nil && b.left == nil:
		return a.s == b.s
	}
	next, stop := iter.Pull(Text{b}.Chunks(0, b.size))
	defer stop()
	rest := ""
	return chunks(a, 0, a.size, func(s string) bool {
		for s != "" {
			if rest == "" {
				rest, _ = next()
			}
			n := min(len(s), len(rest))
			if s[:n] != rest[:n] {
				return false
			}
			s, rest = s[n:], rest[n:]
		}
		return true
	})
}
