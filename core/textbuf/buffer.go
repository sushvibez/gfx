package textbuf

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Edit puts Text in place of the bytes From..To. The edits of one step all
// speak of the text before it, are in order and do not overlap.
type Edit struct {
	From, To int
	Text     string
}

// Range is a selection, or a cursor where both ends are the same place.
// Caret is the end that moves. A step has as many as there are cursors.
type Range struct{ Anchor, Caret int }

// Ends are its two ends in order.
func (r Range) Ends() (from, to int) { return min(r.Anchor, r.Caret), max(r.Anchor, r.Caret) }

// Map is where a place in the text is after edits. At a place where text is
// put in, after says on which side of it to be. A place in what is replaced
// goes to one of its ends likewise.
func Map(at int, edits []Edit, after bool) int {
	shift := 0
	for _, e := range edits {
		switch {
		case at < e.From || at == e.From && !after:
			return at + shift
		case at < e.To || at == e.To && !after:
			if after {
				return e.From + shift + len(e.Text)
			}
			return e.From + shift
		}
		shift += len(e.Text) - (e.To - e.From)
	}
	return at + shift
}

// Kind is what a step is, which decides whether the next one joins it.
type Kind uint8

const (
	Other    Kind = iota // a step of its own: a paste, a replacement of all
	Typing               // joins the typing before it, up to a word
	Deleting             // joins the deleting before it, likewise
)

// step is what one Undo takes back.
type step struct {
	kind          Kind
	edits         []Edit   // what Undo's opposite does
	old           []string // what each edit replaced
	before, after []Range
	from, to      uint64 // the states it lies between
	size          int
}

const (
	defaultLimit = 64 << 20
	maxJoined    = 256 // bytes that typing without a space puts in one step
)

// Buffer is a text with its history. It belongs to one goroutine; the Text
// it gives out does not.
type Buffer struct {
	text       Text
	undo, redo []step
	size       int // of both
	limit      int
	sealed     bool // the last step takes no more

	state, last uint64 // the state it is in, and the last one there was
	saved       Text
	clean       uint64 // a state known to be as saved, or
	changed     uint64 // to differ

	watch []*func([]Edit)
}

// New is a buffer of a text that is as saved.
func New(s string) *Buffer {
	t := Of(s)
	return &Buffer{text: t, saved: t, limit: defaultLimit, state: 1, last: 1, clean: 1}
}

// SetLimit is how many bytes the history may take, 64 MB at first. The
// oldest steps go; the last one always stays.
func (b *Buffer) SetLimit(bytes int) { b.limit = bytes; b.trim() }

// Text is the text as it is now.
func (b *Buffer) Text() Text { return b.text }

// State is a number for the state the text is in. Undo comes back to the
// number as well.
func (b *Buffer) State() uint64 { return b.state }

// Watch calls f after each change with what was done to the text before it,
// until the function it returns is called.
func (b *Buffer) Watch(f func([]Edit)) (stop func()) {
	p := &f
	b.watch = append(b.watch, p)
	return func() {
		b.watch = slices.DeleteFunc(slices.Clone(b.watch), func(q *func([]Edit)) bool { return p == q })
	}
}

func (b *Buffer) tell(edits []Edit) {
	for _, f := range b.watch {
		(*f)(edits)
	}
}

// Edit does the edits as one step. before and after are the cursors, which
// Undo and Redo give back. It reports whether anything has changed.
//
// It panics where edits overlap, are not in order or reach beyond the text.
func (b *Buffer) Edit(kind Kind, before, after []Range, edits ...Edit) bool {
	at := 0
	for _, e := range edits {
		if e.From < at || e.To < e.From || e.To > b.text.Len() {
			panic("textbuf: edits out of order or beyond the text")
		}
		at = e.To
	}
	edits = slices.DeleteFunc(slices.Clone(edits), func(e Edit) bool {
		return e.To-e.From == len(e.Text) && b.text.Slice(e.From, e.To) == e.Text
	})
	if len(edits) == 0 {
		return false
	}
	s := step{kind: kind, edits: edits, old: make([]string, len(edits)), before: slices.Clone(before), after: slices.Clone(after), from: b.state}
	for i, e := range edits {
		// Copies, so that a word does not keep the text around it.
		s.old[i] = strings.Clone(b.text.Slice(e.From, e.To))
	}
	b.last++
	s.to, b.state = b.last, b.last
	b.text = b.text.apply(edits)
	b.dropRedo()
	if !b.joins(&s) {
		s.measure()
		b.undo = append(b.undo, s)
		b.size += s.size
	}
	b.sealed = kind == Other
	b.trim()
	b.tell(edits)
	return true
}

func (s *step) measure() {
	s.size = 160 + 16*(len(s.before)+len(s.after))
	for i, e := range s.edits {
		s.size += 48 + len(e.Text) + len(s.old[i])
	}
}

func (b *Buffer) dropRedo() {
	for _, s := range b.redo {
		b.size -= s.size
	}
	b.redo = nil
}

func (b *Buffer) trim() {
	n := 0
	for n < len(b.undo)-1 && b.size > b.limit {
		b.size -= b.undo[n].size
		n++
	}
	b.undo = slices.Delete(b.undo, 0, n)
}

// joins puts s into the last step where the two are one to a user: typing
// that goes on, or deleting, up to the start of the next word.
func (b *Buffer) joins(s *step) bool {
	if b.sealed || s.kind == Other || len(b.undo) == 0 {
		return false
	}
	p := &b.undo[len(b.undo)-1]
	if p.kind != s.kind || len(p.edits) != len(s.edits) || !slices.Equal(p.after, s.before) {
		return false
	}
	shift := 0 // the edits of p, after p
	for i, e := range s.edits {
		q := p.edits[i]
		start, end := q.From+shift, q.From+shift+len(q.Text)
		shift += len(q.Text) - (q.To - q.From)
		if s.kind == Typing {
			if e.From != end || e.To != end || len(q.Text) > maxJoined || newWord(q.Text, e.Text) {
				return false
			}
		} else if e.Text != "" || q.Text != "" || len(p.old[i]) > maxJoined ||
			!(e.To == start && !newWordBack(p.old[i], s.old[i]) || e.From == start && !newWord(p.old[i], s.old[i])) {
			return false
		}
	}
	// The new edits speak of the text after p. Those before each have moved
	// it by what they did in s, not yet in p's own places.
	shift = 0
	edits, old := slices.Clone(p.edits), slices.Clone(p.old)
	for i, e := range s.edits {
		q := &edits[i]
		start := q.From + shift
		shift += len(q.Text) - (q.To - q.From)
		if s.kind == Typing {
			q.Text += e.Text
		} else if e.From < start {
			q.From -= e.To - e.From
			old[i] = s.old[i] + old[i]
		} else {
			q.To += e.To - e.From
			old[i] += s.old[i]
		}
	}
	for i := 1; i < len(edits); i++ {
		if edits[i].From < edits[i-1].To {
			return false
		}
	}
	p.edits, p.old, p.after, p.to = edits, old, s.after, s.to
	b.size -= p.size
	p.measure()
	b.size += p.size
	return true
}

// newWord reports whether next begins a word, or a line, after prev.
func newWord(prev, next string) bool {
	a, _ := utf8.DecodeLastRuneInString(prev)
	c, _ := utf8.DecodeRuneInString(next)
	return strings.Contains(next, "\n") || prev != "" && unicode.IsSpace(a) && !unicode.IsSpace(c)
}

// newWordBack is newWord for deleting backwards: next lies before prev.
func newWordBack(prev, next string) bool {
	a, _ := utf8.DecodeRuneInString(prev)
	c, _ := utf8.DecodeLastRuneInString(next)
	return strings.Contains(next, "\n") || prev != "" && unicode.IsSpace(a) && !unicode.IsSpace(c)
}

// Seal ends the step: what is typed next is one of its own. For when the
// cursor was moved.
func (b *Buffer) Seal() { b.sealed = true }

// CanUndo and CanRedo report whether there is something to take back, or to
// do again.
func (b *Buffer) CanUndo() bool { return len(b.undo) > 0 }
func (b *Buffer) CanRedo() bool { return len(b.redo) > 0 }

// Undo takes the last step back and gives the cursors of before it.
func (b *Buffer) Undo() ([]Range, bool) {
	if len(b.undo) == 0 {
		return nil, false
	}
	s := b.undo[len(b.undo)-1]
	b.undo = b.undo[:len(b.undo)-1]
	b.redo = append(b.redo, s)
	edits, shift := make([]Edit, len(s.edits)), 0
	for i, e := range s.edits {
		edits[i] = Edit{e.From + shift, e.From + shift + len(e.Text), s.old[i]}
		shift += len(e.Text) - (e.To - e.From)
	}
	b.text, b.state, b.sealed = b.text.apply(edits), s.from, true
	b.tell(edits)
	return slices.Clone(s.before), true
}

// Redo does again what Undo took back and gives the cursors of after it.
func (b *Buffer) Redo() ([]Range, bool) {
	if len(b.redo) == 0 {
		return nil, false
	}
	s := b.redo[len(b.redo)-1]
	b.redo = b.redo[:len(b.redo)-1]
	b.undo = append(b.undo, s)
	b.text, b.state, b.sealed = b.text.apply(s.edits), s.to, true
	b.tell(s.edits)
	return slices.Clone(s.after), true
}

// SetSaved says what is on disk now: the Text that was written, which may be
// older than the one here.
func (b *Buffer) SetSaved(t Text) {
	b.saved, b.clean, b.changed, b.sealed = t, 0, 0, true
}

// Dirty reports whether the text differs from what was saved. It is by what
// is in it, however it came to be that.
func (b *Buffer) Dirty() bool {
	switch b.state {
	case b.clean:
		return false
	case b.changed:
		return true
	}
	if b.text.Equal(b.saved) {
		b.clean = b.state
		return false
	}
	b.changed = b.state
	return true
}

// Reset takes the text over from disk, as saved: Replace and SetSaved.
func (b *Buffer) Reset(s string, at []Range) {
	b.Replace(s, at)
	b.SetSaved(b.text)
}

// Replace makes it another text, as a step that can be taken back. Only what
// is between the first and the last difference changes, so that places
// outside it stay where they are.
func (b *Buffer) Replace(s string, at []Range) {
	old, n := b.text, 0
	// The part that is the same at the start, then at the end.
	for c := range old.Chunks(0, old.Len()) {
		k := samePrefix(c, s[n:])
		if n += k; k < len(c) {
			break
		}
	}
	for n > 0 && n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	a, z := old.Len(), len(s)
	for a > n && z > n {
		from := max(a-maxLeaf, n)
		c := old.Slice(from, a)
		k := sameSuffix(c, s[n:z])
		a, z = a-k, z-k
		if k < len(c) {
			break
		}
	}
	for z < len(s) && !utf8.RuneStart(s[z]) {
		a, z = a+1, z+1
	}
	// Not between the two bytes of a line's end.
	if n > 0 && s[n-1] == '\r' {
		n--
	}
	if z < len(s) && z > 0 && s[z] == '\n' && s[z-1] == '\r' || a < old.Len() && old.At(a) == '\n' && old.At(a-1) == '\r' {
		a, z = a+1, z+1
	}
	e := Edit{n, a, s[n:z]}
	after := slices.Clone(at)
	for i, r := range after {
		after[i] = Range{Map(r.Anchor, []Edit{e}, false), Map(r.Caret, []Edit{e}, false)}
	}
	b.Edit(Other, at, after, e)
}

func samePrefix(a, b string) int {
	n := min(len(a), len(b))
	if a[:n] == b[:n] {
		return n
	}
	i := 0
	for a[i] == b[i] {
		i++
	}
	return i
}

func sameSuffix(a, b string) int {
	n := min(len(a), len(b))
	if a[len(a)-n:] == b[len(b)-n:] {
		return n
	}
	i := 0
	for a[len(a)-1-i] == b[len(b)-1-i] {
		i++
	}
	return i
}

// apply does edits, each in the time it takes to find its place, or all in
// one pass where there are very many.
func (t Text) apply(edits []Edit) Text {
	if len(edits) < 500 {
		n := t.root
		for _, e := range slices.Backward(edits) {
			n = replace(n, e.From, e.To, e.Text)
		}
		return Text{n}
	}
	var out strings.Builder
	size := t.Len()
	for _, e := range edits {
		size += len(e.Text) - (e.To - e.From)
	}
	out.Grow(size)
	at := 0
	copyTo := func(to int) {
		for s := range t.Chunks(at, to) {
			out.WriteString(s)
		}
	}
	for _, e := range edits {
		copyTo(e.From)
		out.WriteString(e.Text)
		at = e.To
	}
	copyTo(t.Len())
	return Of(out.String())
}
