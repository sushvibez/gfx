package codeview

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
)

// marked is the text with a bracket around each place found.
func (v *View) marked() string {
	s, at := "", 0
	t := v.doc.text
	for _, h := range v.found {
		s += t.Slice(at, h.from) + "<" + t.Slice(h.from, h.to) + ">"
		at = h.to
	}
	return s + t.Slice(at, t.Len())
}

func TestFindOptions(t *testing.T) {
	for _, c := range []struct {
		text, query string
		how         FindOptions
		want        string
	}{
		{"One one\ntone", "one", FindOptions{}, "<One> <one>\nt<one>"},
		{"One one\ntone", "one", FindOptions{Case: true}, "One <one>\nt<one>"},
		{"One one\ntone one_", "one", FindOptions{Words: true}, "<One> <one>\ntone one_"},
		{"a.b(c) xb(cd", "b(c", FindOptions{Words: true}, "a.<b(c>) xb(cd"},
		{"aaaaa", "aa", FindOptions{}, "<aa><aa>a"},
		{"a1 b22\r\nc333", `\d+`, FindOptions{Regexp: true}, "a<1> b<22>\r\nc<333>"},
		{"ab\r\nb\r\n", `b$`, FindOptions{Regexp: true}, "a<b>\r\n<b>\r\n"},
		{"Ab ab", `ab`, FindOptions{Regexp: true, Case: true}, "Ab <ab>"},
		{"[|x x\nx|] x", `x`, FindOptions{Within: true}, "<x> <x>\n<x> x"},
		{"x [|x\nxx|]x", `xx`, FindOptions{Within: true}, "x x\n<xx>x"},
		{"\xff\xffa", "a", FindOptions{}, "\xff\xff<a>"},
		{"x" + strings.Repeat("y", MaxRow-130) + "end\n", "yend", FindOptions{}, "x" + strings.Repeat("y", MaxRow-131) + "<yend>\n"}, // over two rows
	} {
		v := editor("a", c.text)
		if err := v.FindWith(c.query, c.how); err != nil {
			t.Error(err)
		}
		if got := v.marked(); got != c.want {
			t.Errorf("%q in %.40q: %.80q, want %.80q", c.query, c.text, got, c.want)
		}
	}
	v := editor("a", "a(")
	if v.FindWith("a(", FindOptions{Regexp: true}) == nil || v.says() == "Not found" {
		t.Errorf("a wrong expression says %q", v.says())
	}
}

func TestReplace(t *testing.T) {
	for _, c := range []struct {
		text, query, repl string
		how               FindOptions
		want              string
		n                 int
	}{
		{"one two one", "one", "1", FindOptions{}, "1 two 1", 2},
		{"one $1", "one", "$1", FindOptions{}, "$1 $1", 1},
		{"k=v\r\na=b", `(\w)=(\w)`, `$2\n${1}`, FindOptions{Regexp: true}, "v\r\nk\r\nb\r\na", 2},
		{"a\nb\n", `^`, `> `, FindOptions{Regexp: true}, "> a\n> b\n> ", 3},
		{"a\r\r\nb", `\s`, ``, FindOptions{Regexp: true}, "a\r\nb", 1},
		{"x [|x\nx|] x", "x", "yy", FindOptions{Within: true}, "x yy\nyy x", 2},
		{"none", "x", "y", FindOptions{}, "none", 0},
	} {
		v := editor("a", c.text)
		v.FindWith(c.query, c.how)
		n := -5
		v.ReplaceAll(c.repl, func(k int) { n = k })
		if got := v.doc.String(); got != c.want || n != c.n {
			t.Errorf("%q for %q in %q: %q, %d; want %q, %d", c.repl, c.query, c.text, got, n, c.want, c.n)
		}
		plain := strings.NewReplacer("[|", "", "|]", "").Replace(c.text)
		if v.Undo(); v.doc.String() != plain || v.doc.Dirty() {
			t.Errorf("one step back is %q", v.doc.String())
		}

		// One after another gives the same.
		v = editor("a", c.text)
		v.FindWith(c.query, c.how)
		for range c.n {
			if !v.ReplaceOne(c.repl) {
				t.Errorf("%q: stopped at %q", c.text, v.doc.String())
				break
			}
		}
		if got := v.doc.String(); got != c.want {
			t.Errorf("%q for %q in %q one by one: %q, want %q", c.repl, c.query, c.text, got, c.want)
		}
	}
}

// TestReplaceAgainstRegexp: as the standard library does it, over random
// texts.
func TestReplaceAgainstRegexp(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 200 {
		b := make([]byte, r.IntN(60))
		for i := range b {
			b[i] = "abAB \n"[r.IntN(6)]
		}
		text := string(b)
		for _, q := range []string{"ab", "a", "bb", " a"} {
			v := editor("a", text)
			v.Find(q)
			v.ReplaceAll("ba!", nil)
			if got, want := v.doc.String(), regexp.MustCompile("(?i)"+q).ReplaceAllString(text, "ba!"); got != want {
				t.Fatalf("%q in %q: %q, want %q", q, text, got, want)
			}
		}
	}
}

func TestFindKeys(t *testing.T) {
	v := editor("a", "|one two One\ntwo one\n")
	v.keys(t, "Ctrl+h")
	v.write(t, "one")
	if v.Selected() != "one" || v.says() != "1 of 3" {
		t.Errorf("%q, %s", v.Selected(), v.says())
	}
	v.keys(t, "Alt+c")
	if v.says() != "1 of 2" || !v.how.Case {
		t.Error(v.says())
	}
	v.keys(t, "Alt+c", "F3")
	if at, of := v.Found(); at != 2 || of != 3 {
		t.Errorf("%d of %d", at, of)
	}
	v.keys(t, "Tab", "1", "Enter") // the one it is at
	if got := v.doc.String(); got != "one two 1\ntwo one\n" || v.Selected() != "one" || v.caret.Row != 1 {
		t.Errorf("%q", v.shows())
	}
	v.keys(t, "Ctrl+Enter")
	if got := v.doc.String(); got != "1 two 1\ntwo 1\n" || v.says() != "Replaced 2" {
		t.Errorf("%q, %s", got, v.says())
	}
	v.keys(t, "Esc")
	if v.box != 0 {
		t.Error("it stays open")
	}
	v.keys(t, "x", "Ctrl+z", "Ctrl+z", "Ctrl+z") // keys are the text's again
	if v.doc.Dirty() {
		t.Errorf("%q", v.doc.String())
	}

	// The search stays while the text is edited.
	v = editor("a", "|a b a")
	v.keys(t, "Ctrl+f", "a")
	v.pointer(v.rect.X+v.numW+3*v.cw, 60, 0)
	v.pointer(v.rect.X+v.numW+3*v.cw, 60, 2)
	v.keys(t, "a")
	if got := v.marked(); got != "<a> b<a> <a>" {
		t.Errorf("%q", got)
	}
	v.keys(t, "F3")
	if v.shows() != "a ba [|a|]" {
		t.Errorf("next from the cursor: %q", v.shows())
	}

	// With no way to edit there is nothing to replace.
	v.ReadOnly = true
	if v.OpenReplace(); v.replacing || v.ReplaceOne("x") {
		t.Error("it replaces in a text to read")
	}
	v.ReplaceAll("x", nil)
	if v.doc.String() != "a ba a" {
		t.Error("it replaces all in a text to read")
	}
}

// TestFindInBackground: the text can be edited while a search or a
// replacement is under way.
func TestFindInBackground(t *testing.T) {
	v := editor("a", "|"+strings.Repeat("one two\n", 50_000))
	posts := make(chan func(), 10)
	v.o.Post = func(f func()) { posts <- f }
	v.Find("two")
	(<-posts)()
	if len(v.found) != 50_000 {
		t.Fatalf("%d found", len(v.found))
	}
	// Another text, and Next before it was searched.
	d := v.doc
	v.SetSource(NewText("b", []byte("two")))
	v.Next(1)
	v.Next(-1)
	v.SetSource(d)
	for len(v.found) == 0 {
		(<-posts)()
	}
	v.Select(0, 0)
	v.in = inText
	v.keys(t, "x", "Enter")
	if h := v.found[0]; len(v.found) != 50_000 || v.doc.text.Slice(h.from, h.to) != "two" {
		t.Errorf("until the new search is done the marks are at %v", h)
	}
	n := 0
	v.ReplaceAll("2", func(k int) { n = k })
	v.keys(t, "y")
	for n == 0 {
		(<-posts)()
	}
	if n != -1 || strings.Contains(v.doc.String(), "2") {
		t.Errorf("replaced %d in a text that has changed", n)
	}
	n = 0
	v.ReplaceAll("2", func(k int) { n = k })
	for n == 0 {
		(<-posts)()
	}
	if n != 50_000 || strings.Contains(v.doc.String(), "two") {
		t.Errorf("replaced %d", n)
	}
}
