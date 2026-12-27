package textbuf

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// check compares a Text with the string it should be, by every question.
func check(t *testing.T, x Text, want string) {
	t.Helper()
	if x.Len() != len(want) || x.String() != want {
		t.Fatalf("%d bytes, want %d", x.Len(), len(want))
	}
	lines := strings.Split(want, "\n")
	if x.Lines() != len(lines) {
		t.Fatalf("%d lines, want %d", x.Lines(), len(lines))
	}
	wide, at := 0, 0
	for i, l := range lines {
		wide = max(wide, lineSize(l))
		end := at + len(l)
		if i < len(lines)-1 {
			end = at + len(strings.TrimSuffix(l, "\r"))
		}
		if len(lines) < 200 || i%37 == 0 || i > len(lines)-3 {
			if x.LineStart(i) != at || x.LineEnd(i) != end || x.LineOf(at) != i || x.LineOf(at+len(l)) != i {
				t.Fatalf("line %d is %d..%d, in lines %d and %d; want %d..%d", i, x.LineStart(i), x.LineEnd(i), x.LineOf(at), x.LineOf(at+len(l)), at, end)
			}
		}
		at += len(l) + 1
	}
	if x.Widest() != wide {
		t.Fatalf("widest %d, want %d", x.Widest(), wide)
	}
	if x.root != nil {
		sound(t, x.root)
	}
}

// sound checks the tree itself.
func sound(t *testing.T, n *node) {
	t.Helper()
	if n.left == nil {
		if n.s == "" || len(n.s) > maxLeaf || n.sum != sumOf(n.s) || n.height != 0 {
			t.Fatalf("a bad leaf of %d bytes", len(n.s))
		}
		return
	}
	d := n.left.height - n.right.height
	if d < -1 || d > 1 || n.height != max(n.left.height, n.right.height)+1 || n.sum != n.left.sum.add(n.right.sum) {
		t.Fatalf("a bad node: heights %d, %d and %d", n.height, n.left.height, n.right.height)
	}
	sound(t, n.left)
	sound(t, n.right)
}

var pieces = []string{"a", "word ", "\n", "\r\n", "\r", "\t", "é", "日本", "👩‍💻", "\xff", "\xe6\x97", "}\n", strings.Repeat("x", 700), strings.Repeat("line\n", 600)}

func some(r *rand.Rand, n int) string {
	var b strings.Builder
	for range r.IntN(n + 1) {
		b.WriteString(pieces[r.IntN(len(pieces))])
	}
	return b.String()
}

func TestTextAgainstString(t *testing.T) {
	for seed := range uint64(12) {
		r := rand.New(rand.NewPCG(seed, 1))
		want := some(r, 40)
		x := Of(want)
		check(t, x, want)
		for range 60 {
			from := r.IntN(len(want) + 1)
			to := from
			switch r.IntN(4) {
			case 0:
				to = min(from+r.IntN(8), len(want))
			case 1:
				to = from + r.IntN(len(want)-from+1)
			}
			s := some(r, 3)
			old, was := x, want
			x, want = x.Replace(from, to, s), want[:from]+s+want[to:]
			check(t, x, want)
			if old.String() != was {
				t.Fatal("the text of before has changed")
			}
			if x.Equal(old) != (want == was) || !x.Equal(Of(want)) || !Of(want).Equal(x) {
				t.Fatal("equality")
			}
			a := r.IntN(len(want) + 1)
			b := a + r.IntN(len(want)-a+1)
			if x.Slice(a, b) != want[a:b] {
				t.Fatalf("slice %d..%d", a, b)
			}
			if a < len(want) && x.At(a) != want[a] {
				t.Fatal("at")
			}
			limit := r.IntN(2000)
			lo := r.IntN(x.Lines())
			hi := lo + r.IntN(x.Lines()-lo+1)
			var long []int
			for i, l := range strings.Split(want, "\n") {
				if i >= lo && i < hi && lineSize(l) > limit {
					long = append(long, i)
				}
			}
			if got := x.LongLines(lo, hi, limit); !slices.Equal(got, long) {
				t.Fatalf("long lines %v, want %v", got, long)
			}
		}
	}
}

// TestSmallLeaves: typing and deleting do not leave a tree of crumbs.
func TestSmallLeaves(t *testing.T) {
	x := Of(strings.Repeat("some text\n", 10000))
	r := rand.New(rand.NewPCG(3, 3))
	at := 0
	for i := range 20000 {
		if i%50 == 0 {
			at = r.IntN(x.Len())
		}
		x = x.Replace(at, at, "ab")
		at += 2
	}
	leaves := 0
	for range x.Chunks(0, x.Len()) {
		leaves++
	}
	if avg := x.Len() / leaves; avg < maxLeaf/4 {
		t.Errorf("%d leaves of %d bytes", leaves, avg)
	}
	sound(t, x.root)
}

// ---- the buffer -----------------------------------------------------------

func at(i int) []Range { return []Range{{i, i}} }

func TestHistoryAgainstStrings(t *testing.T) {
	for seed := range uint64(10) {
		r := rand.New(rand.NewPCG(seed, 2))
		text := some(r, 20)
		b := New(text)
		seen := text // by a watcher, which has only the edits
		b.Watch(func(edits []Edit) {
			for _, e := range slices.Backward(edits) {
				seen = seen[:e.From] + e.Text + seen[e.To:]
			}
		})
		states := map[uint64]string{b.State(): text}
		saved := text
		for range 80 {
			switch k := r.IntN(12); {
			case k == 0:
				b.Undo()
			case k == 1:
				b.Redo()
			case k == 2:
				b.SetSaved(b.Text())
				saved = text
			case k == 3:
				s := some(r, 20)
				b.Reset(s, nil)
				saved = s
				if b.Text().String() != s || b.Dirty() {
					t.Fatal("reset")
				}
			default:
				var edits []Edit
				at := 0
				n := 1 + r.IntN(3)
				if k == 4 {
					n = 700 // the way for very many
				}
				for range n {
					from := at + r.IntN(min(len(text)-at, 900)+1)
					to := from + r.IntN(min(len(text)-from, 5)+1)
					edits = append(edits, Edit{from, to, some(r, 1)})
					at = to
				}
				b.Edit(Kind(r.IntN(3)), nil, nil, edits...)
			}
			text = b.Text().String()
			if seen != text {
				t.Fatal("the edits told are not those done")
			}
			if was, ok := states[b.State()]; ok && was != text {
				t.Fatal("a state came back with another text")
			}
			states[b.State()] = text
			if b.Dirty() != (text != saved) {
				t.Fatalf("dirty is %v", b.Dirty())
			}
		}
		for b.CanUndo() {
			b.Undo()
		}
		first := b.Text().String()
		for b.CanRedo() {
			b.Redo()
		}
		if b.Text().String() != text && states[b.State()] != b.Text().String() {
			t.Fatal("redo")
		}
		for b.CanUndo() {
			b.Undo()
		}
		if b.Text().String() != first {
			t.Fatal("undo after redo")
		}
	}
}

func TestSteps(t *testing.T) {
	b, c := New(""), 0
	typed := func(s string) {
		for _, q := range s {
			b.Edit(Typing, at(c), at(c+utf8.RuneLen(q)), Edit{c, c, string(q)})
			c += utf8.RuneLen(q)
		}
	}
	undo := func(want string) {
		t.Helper()
		r, ok := b.Undo()
		if got := b.Text().String(); !ok || got != want {
			t.Errorf("undo gives %q, want %q", got, want)
		}
		if c = len(want); len(r) != 1 || r[0].Caret != c {
			t.Errorf("the cursor is at %v, want %d", r, c)
		}
	}
	typed("two words\nand é")
	undo("two words\nand ")
	undo("two words\n") // the line's end and the word after it are two
	undo("two words")
	undo("two ")
	b.Redo()
	c = len("two words")
	if b.Text().String() != "two words" {
		t.Error("redo")
	}
	typed("x") // after a redo a step of its own
	undo("two words")
	if b.CanRedo() != true {
		t.Error("nothing to redo")
	}
	back := func(n int) {
		for range n {
			b.Edit(Deleting, at(c), at(c-1), Edit{c - 1, c, ""})
			c--
		}
	}
	back(8)
	if b.Text().String() != "t" || b.CanRedo() {
		t.Error("deleting")
	}
	b.Undo()
	if got := b.Text().String(); got != "two" {
		t.Errorf("deleting into the next word is another step: %q", got)
	}
	b.Undo()
	if got := b.Text().String(); got != "two words" {
		t.Errorf("deleting a word is one step: %q", got)
	}
	// Two cursors type and delete as one step.
	b = New("a b")
	r := func(x, y int) []Range { return []Range{{x, x}, {y, y}} }
	b.Edit(Typing, r(1, 3), r(2, 5), Edit{1, 1, "x"}, Edit{3, 3, "x"})
	b.Edit(Typing, r(2, 5), r(3, 7), Edit{2, 2, "y"}, Edit{5, 5, "y"})
	b.Edit(Deleting, r(3, 7), r(2, 5), Edit{2, 3, ""}, Edit{6, 7, ""})
	b.Edit(Deleting, r(2, 5), r(1, 3), Edit{1, 2, ""}, Edit{4, 5, ""})
	if got := b.Text().String(); got != "a b" || b.Dirty() {
		t.Errorf("%q, dirty %v", got, b.Dirty())
	}
	b.Undo()
	if got := b.Text().String(); got != "axy bxy" {
		t.Errorf("deleting with two cursors gives %q", got)
	}
	b.Undo()
	if got := b.Text().String(); got != "a b" || b.CanUndo() {
		t.Errorf("typing with two cursors gives %q", got)
	}
}

func TestHistoryLimit(t *testing.T) {
	b := New("")
	b.SetLimit(100_000)
	for range 100 {
		b.Edit(Other, nil, nil, Edit{0, 0, strings.Repeat("x", 5000)})
	}
	if n := len(b.undo); n < 10 || n > 20 || b.size > 100_000 {
		t.Errorf("%d steps, %d bytes", n, b.size)
	}
	b.Edit(Other, nil, nil, Edit{0, b.Text().Len(), ""})
	if len(b.undo) != 1 {
		t.Errorf("%d steps beside a large one", len(b.undo))
	}
	if b.Undo(); b.Text().Len() != 500_000 {
		t.Error("the large one can't be taken back")
	}
}

func TestMap(t *testing.T) {
	edits := []Edit{{2, 2, "abc"}, {5, 8, "x"}}
	for _, c := range []struct {
		at    int
		after bool
		want  int
	}{{1, true, 1}, {2, false, 2}, {2, true, 5}, {3, false, 6}, {5, false, 8}, {5, true, 9}, {6, false, 8}, {6, true, 9}, {8, false, 8}, {8, true, 9}, {9, false, 10}} {
		if got := Map(c.at, edits, c.after); got != c.want {
			t.Errorf("%d, after %v, is at %d, want %d", c.at, c.after, got, c.want)
		}
	}
}

// ---- how files are written --------------------------------------------------

func TestFormats(t *testing.T) {
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	for in, want := range map[string]struct {
		text string
		enc  Encoding
	}{
		"":                              {"", UTF8},
		"a\r\nb\nc\r":                   {"a\r\nb\nc\r", UTF8},
		"\xef\xbb\xbfa":                 {"a", UTF8},
		"é日本 \xff é":                    {"é日本 \xff é", UTF8},
		"caf\xe9 \x80":                  {"café €", Windows1252},
		"\xff\xfea\x00\xe9\x00":         {"aé", UTF16LE},
		"\xfe\xff\x00a":                 {"a", UTF16BE},
		"\xff\xfe\x3d\xd8\x69\xdca\x00": {"👩a", UTF16LE},
		"\xff\xfe\x3d\xd8a\x00\x00\xdc": {"\xed\xa0\xbda\xed\xb0\x80", UTF16LE}, // halves of pairs
		"\xfe\xff\x00a\x00":             {"a", UTF16BE},                         // half a letter
		string(all[1:]):                 {"", Windows1252},
	} {
		s, f := Decode([]byte(in))
		if want.text != "" && s != want.text || f.Encoding != want.enc {
			t.Errorf("%q is %q in %v", in, s, f.Encoding)
		}
		if out, err := f.Encode(Of(s)); err != nil || string(out) != in {
			t.Errorf("%q is written as %q, %v", in, out, err)
		}
	}
	_, f := Decode([]byte("caf\xe9"))
	var le *LetterError
	if _, err := f.Encode(Of("a日")); err == nil {
		t.Error("Windows-1252 has 日")
	} else if le, _ = err.(*LetterError); le == nil || le.Letter != '日' || le.At != 1 {
		t.Errorf("%v", err)
	}
}

func TestBreaks(t *testing.T) {
	x := Of("a\r\nb\nc")
	for i, want := range map[int]string{0: "\r\n", 1: "\r\n", 3: "\n", 6: "\n"} {
		if got := x.Break(i); got != want {
			t.Errorf("at %d %q", i, got)
		}
	}
	if Of("a").Break(1) != "\n" || Of("a\r\nb").Break(4) != "\r\n" || Of("\nb").Break(0) != "\n" {
		t.Error("the break of one line, or of the last")
	}
	long := strings.Repeat("x", maxLeaf-1) + "\r\n" + strings.Repeat("y\n", 5)
	if lf, crlf := Of(long).Breaks(); lf != 5 || crlf != 1 {
		t.Errorf("%d and %d", lf, crlf)
	}
	if got := WithBreak("a\r\nb\rc\n", "\r\n"); got != "a\r\nb\r\nc\r\n" {
		t.Errorf("%q", got)
	}
}

// ---- fuzz targets -----------------------------------------------------------

func FuzzReplace(f *testing.F) {
	f.Add("a\nb\r\nc", "x\n", 2, 3)
	f.Add(strings.Repeat("ab\n", 2000), "é", 2047, 2049)
	f.Fuzz(func(t *testing.T, s, ins string, from, to int) {
		from = min(max(from, 0), len(s))
		to = min(max(to, from), len(s))
		x := Of(s).Replace(from, to, ins)
		want := s[:from] + ins + s[to:]
		check(t, x, want)
		check(t, x.Replace(from, from+len(ins), s[from:to]), s)
	})
}

func FuzzFormat(f *testing.F) {
	for _, s := range []string{"a\r\n", "\xff\xfea\x00\x00\xd8", "\xfe\xff\xd8\x00\x00", "\xef\xbb\xbf\xff", "caf\xe9"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		s, how := Decode(b)
		if out, err := how.Encode(Of(s)); err != nil || string(out) != string(b) {
			t.Errorf("%q becomes %q, %v", b, out, err)
		}
	})
}

func FuzzReset(f *testing.F) {
	f.Add("one\r\ntwo\nthree", "one\r\n2\nthree")
	f.Fuzz(func(t *testing.T, a, b string) {
		x := New(a)
		x.Reset(b, []Range{{1, 1}})
		if x.Text().String() != b || x.Dirty() {
			t.Error("reset")
		}
		if a != b {
			if x.Undo(); x.Text().String() != a || !x.Dirty() {
				t.Error("undo")
			}
		}
	})
}

// ---- benchmarks -------------------------------------------------------------

func big(lines int) string { return strings.Repeat("\tsome text that is a line of code()\n", lines) }

func BenchmarkOpen(b *testing.B) {
	s := big(100_000)
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		New(s)
	}
}

func BenchmarkType(b *testing.B) {
	for name, s := range map[string]string{"lines=100": big(100), "lines=100k": big(100_000), "lines=2M": big(2_000_000), "oneline=1MB": strings.Repeat("x", 1<<20)} {
		b.Run(name, func(b *testing.B) {
			x := New(s)
			at := len(s) / 2
			b.ReportAllocs()
			for b.Loop() {
				x.Edit(Typing, nil, nil, Edit{at, at, "a"})
				x.Dirty()
				at++
			}
		})
	}
}

func BenchmarkLineLookup(b *testing.B) {
	x := Of(big(100_000))
	i := 0
	for b.Loop() {
		i = (i + 7919) % 100_000
		x.LineOf(x.LineStart(i))
	}
}

func BenchmarkReplaceAll(b *testing.B) {
	s := big(100_000)
	var edits []Edit
	for i := range 100_000 {
		at := i * len(s) / 100_000
		edits = append(edits, Edit{at + 1, at + 5, "other"})
	}
	for b.Loop() {
		New(s).Edit(Other, nil, nil, edits...)
	}
}
