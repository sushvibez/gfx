// Package syntax colours source text a line at a time, for a viewer: what is
// a comment, a string, a keyword. It is a scanner with a table for each
// language, not a parser, so it is quick, takes any text, and is now and
// then wrong where only a parser could be right.
//
//	l := syntax.For("main.go", nil)
//	var st syntax.State
//	for _, line := range lines {
//		spans, st = l.Line(line, st, spans[:0])
//	}
package syntax

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind is what a piece of text is.
type Kind uint8

const (
	Plain Kind = iota
	Comment
	Keyword
	String
	Number
	Type     // a built-in type, value or function
	Function // the name before a parenthesis
	Key      // a key, a field, an attribute
	Tag      // a markup tag, a section
	Heading
	Added // of a diff
	Removed
	Kinds // how many there are
)

// Span is a coloured piece of a line, in bytes. What no span covers is
// Plain. Spans are in order and do not overlap.
type Span struct {
	From, To int
	Kind     Kind
}

// State is what a line begins in, such as a comment that an earlier line
// opened. The first line begins in 0.
type State uint8

// Lang is a language. A nil Lang colours nothing.
type Lang struct {
	Name string

	line   []string // begin a comment that ends with the line
	block  []quote  // comments with an end
	quotes []quote
	words  map[string]Kind
	fold   bool   // words in any case
	ident  string // what an identifier may have besides letters, digits and _
	calls  bool   // name( is a function
	keys   bool   // "name": is a key
	hashed bool   // a line comment only at the start of a word
	scan   func(l *Lang, s string, st State, out []Span) ([]Span, State)
}

// quote is a string's or comment's two ends.
type quote struct {
	open, end string
	raw       bool // a backslash is only a backslash
	multi     bool // goes on on the next line
}

// For is the language of a file, by its name and, for a script, its first
// line. Nil when it is not known.
func For(name string, first []byte) *Lang {
	base := strings.ToLower(path.Base(strings.ReplaceAll(name, `\`, "/")))
	if l := byName[base]; l != nil {
		return l
	}
	if l := byName[path.Ext(base)]; l != nil {
		return l
	}
	for _, n := range []string{"dockerfile", "makefile"} { // Dockerfile.dev
		if strings.HasPrefix(base, n) {
			return byName[n]
		}
	}
	if s := string(first); strings.HasPrefix(s, "#!") {
		s, _, _ = strings.Cut(s, "\n")
		for _, x := range []struct{ word, ext string }{{"python", ".py"}, {"node", ".js"}, {"sh", ".sh"}} {
			if strings.Contains(s, x.word) {
				return byName[x.ext]
			}
		}
	} else if strings.HasPrefix(s, "<?xml") {
		return byName[".xml"]
	}
	return nil
}

// Line appends the line's spans to out and returns the state after it.
func (l *Lang) Line(s string, st State, out []Span) ([]Span, State) {
	switch {
	case l == nil:
		return out, 0
	case l.scan != nil:
		return l.scan(l, s, st, out)
	}
	return l.code(s, st, out)
}

// Comment is what makes a line a comment: what goes before it and, in a
// language without comments that end with the line, what goes after it. Both
// are "" where there are no comments.
func (l *Lang) Comment() (before, after string) {
	switch {
	case l == nil:
	case len(l.line) > 0:
		return l.line[0], ""
	case len(l.block) > 0:
		return l.block[0].open, l.block[0].end
	case l.Name == "HTML" || l.Name == "XML" || l.Name == "Markdown":
		return "<!--", "-->"
	}
	return "", ""
}

func add(out []Span, from, to int, k Kind) []Span {
	if k == Plain || from >= to {
		return out
	}
	if n := len(out); n > 0 && out[n-1].To == from && out[n-1].Kind == k {
		out[n-1].To = to
		return out
	}
	return append(out, Span{from, to, k})
}

// end is where the quote closes in s from i on, and whether it does.
func (q quote) endIn(s string, i int) (int, bool) {
	for i < len(s) {
		if !q.raw && s[i] == '\\' {
			i += 2
			continue
		}
		if strings.HasPrefix(s[i:], q.end) {
			return i + len(q.end), true
		}
		i++
	}
	return len(s), false
}

func (l *Lang) code(s string, st State, out []Span) ([]Span, State) {
	i := 0
	if st > 0 { // block comments first, then quotes
		q, k, n := quote{}, Comment, int(st)-1
		if n < len(l.block) {
			q = l.block[n]
		} else if n -= len(l.block); n < len(l.quotes) {
			q, k = l.quotes[n], String
		} else {
			return out, 0
		}
		to, ok := q.endIn(s, 0)
		out = add(out, 0, to, k)
		if !ok {
			return out, st
		}
		i = to
	}
next:
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == '\t' {
			i++
			continue
		}
		rest := s[i:]
		for n, q := range l.block {
			if strings.HasPrefix(rest, q.open) {
				to, ok := q.endIn(s, i+len(q.open))
				out = add(out, i, to, Comment)
				if !ok {
					return out, State(n + 1)
				}
				i = to
				continue next
			}
		}
		for _, p := range l.line {
			if hasPrefix(rest, p, l.fold) && (!l.hashed || i == 0 || strings.IndexByte(" \t;(", s[i-1]) >= 0) {
				if last := p[len(p)-1]; last >= 'a' && last <= 'z' && len(rest) > len(p) && l.isIdent(rest[len(p):]) > 0 {
					continue // "remove" is not "rem"
				}
				return add(out, i, len(s), Comment), 0
			}
		}
		for n, q := range l.quotes {
			if strings.HasPrefix(rest, q.open) {
				to, ok := q.endIn(s, i+len(q.open))
				k := String
				if l.keys && ok && strings.HasPrefix(strings.TrimLeft(s[to:], " \t"), ":") {
					k = Key
				}
				out = add(out, i, to, k)
				if !ok && q.multi {
					return out, State(1 + len(l.block) + n)
				}
				i = to
				continue next
			}
		}
		if c >= '0' && c <= '9' || c == '.' && len(rest) > 1 && rest[1] >= '0' && rest[1] <= '9' {
			to := i + 1
			for to < len(s) {
				d := s[to]
				sign := (d == '+' || d == '-') && strings.IndexByte("eEpP", s[to-1]) >= 0 && !strings.HasPrefix(rest, "0x")
				if !sign && d != '.' && d != '_' && !(d >= '0' && d <= '9') && !(d|32 >= 'a' && d|32 <= 'z') {
					break
				}
				to++
			}
			out, i = add(out, i, to, Number), to
			continue
		}
		n := l.isIdent(rest)
		if n == 0 {
			_, n = utf8.DecodeRuneInString(rest)
			i += n
			continue
		}
		for i+n < len(s) {
			m := l.isIdent(s[i+n:])
			if m == 0 && s[i+n] >= '0' && s[i+n] <= '9' {
				m = 1
			}
			if m == 0 {
				break
			}
			n += m
		}
		word := rest[:n]
		if l.fold {
			word = strings.ToLower(word)
		}
		k := l.words[word]
		if k == Plain && l.calls && i+n < len(s) && s[i+n] == '(' {
			k = Function
		}
		out, i = add(out, i, i+n, k), i+n
	}
	return out, 0
}

func hasPrefix(s, p string, fold bool) bool {
	return strings.HasPrefix(s, p) || fold && len(s) >= len(p) && strings.EqualFold(s[:len(p)], p)
}

// isIdent is the length of the rune at the start of s if an identifier may
// begin with it, else 0.
func (l *Lang) isIdent(s string) int {
	c := s[0]
	switch {
	case c|32 >= 'a' && c|32 <= 'z', c == '_', strings.IndexByte(l.ident, c) >= 0:
		return 1
	case c < utf8.RuneSelf:
		return 0
	}
	if r, n := utf8.DecodeRuneInString(s); unicode.IsLetter(r) {
		return n
	}
	return 0
}

// ---- those that are not like a programming language ------------------------

// markup is HTML and XML: 1 is inside a comment, 2 inside a tag, 3 and 4 in
// an attribute's double and single quotes, 5 in CDATA.
func markup(_ *Lang, s string, st State, out []Span) ([]Span, State) {
	i := 0
	until := func(end string, k Kind, inside, after State) bool {
		n := strings.Index(s[i:], end)
		if n < 0 {
			out, st = add(out, i, len(s), k), inside
			i = len(s)
			return false
		}
		out, st = add(out, i, i+n+len(end), k), after
		i += n + len(end)
		return true
	}
	for i < len(s) {
		switch st {
		case 1:
			until("-->", Comment, 1, 0)
		case 3:
			until(`"`, String, 3, 2)
		case 4:
			until(`'`, String, 4, 2)
		case 5:
			until("]]>", Plain, 5, 0)
		case 2:
			switch c := s[i]; {
			case c == '>':
				out, st = add(out, i, i+1, Tag), 0
				i++
			case c == '/' || c == '?':
				out = add(out, i, i+1, Tag)
				i++
			case c == '"' || c == '\'':
				out, st = add(out, i, i+1, String), 3
				if c == '\'' {
					st = 4
				}
				i++
			case c == ' ' || c == '\t' || c == '=':
				i++
			default:
				n := strings.IndexAny(s[i:], " \t=>/?\"'")
				if n <= 0 {
					n = len(s) - i
				}
				out = add(out, i, i+n, Key)
				i += n
			}
		default:
			n := strings.IndexAny(s[i:], "<&")
			if n < 0 {
				return out, 0
			}
			i += n
			switch rest := s[i:]; {
			case strings.HasPrefix(rest, "<!--"):
				st = 1
			case strings.HasPrefix(rest, "<![CDATA["):
				st = 5
			case rest[0] == '&':
				if n := strings.IndexByte(rest, ';'); n > 0 && n < 12 {
					out = add(out, i, i+n+1, Number)
					i += n
				}
				i++
			default:
				n := 1
				for n < len(rest) && strings.IndexByte(" \t>", rest[n]) < 0 && (n == 1 || rest[n] != '/') {
					n++
				}
				if n == 1 || !(rest[1]|32 >= 'a' && rest[1]|32 <= 'z' || strings.IndexByte("/?!", rest[1]) >= 0) {
					i++ // a lone "<"
					continue
				}
				out, st = add(out, i, i+n, Tag), 2
				i += n
			}
		}
	}
	return out, st
}

// markdown is Markdown's source; 1 and 2 are inside a fence of ``` and ~~~.
func markdown(_ *Lang, s string, st State, out []Span) ([]Span, State) {
	t := strings.TrimLeft(s, " ")
	in := len(s) - len(t)
	fence := State(0)
	if strings.HasPrefix(t, "```") {
		fence = 1
	} else if strings.HasPrefix(t, "~~~") {
		fence = 2
	}
	switch {
	case st != 0:
		if fence == st {
			st = 0
		}
		return add(out, 0, len(s), String), st
	case fence != 0:
		return add(out, 0, len(s), String), fence
	case strings.HasPrefix(t, "#"):
		return add(out, 0, len(s), Heading), 0
	case strings.HasPrefix(t, ">"):
		return add(out, 0, len(s), Comment), 0
	}
	i := in
	if n := strings.IndexByte(t, ' '); n > 0 && (n == 1 && strings.IndexByte("-*+", t[0]) >= 0 || strings.Trim(t[:n], "0123456789") == "." || strings.Trim(t[:n], "0123456789") == ")") {
		out = add(out, in, in+n, Keyword)
		i += n
	}
	for i < len(s) {
		switch c := s[i]; {
		case c == '\\':
			i += 2
			continue
		case c == '`':
			if n := strings.IndexByte(s[i+1:], '`'); n >= 0 {
				out = add(out, i, i+n+2, String)
				i += n + 1
			}
		case c == '*' && strings.HasPrefix(s[i:], "**"):
			if n := strings.Index(s[i+2:], "**"); n > 0 {
				out = add(out, i, i+n+4, Keyword)
				i += n + 3
			}
		case c == ']' && strings.HasPrefix(s[i:], "]("):
			if n := strings.IndexByte(s[i:], ')'); n > 0 {
				out = add(out, i+2, i+n, Key)
				i += n
			}
		}
		i++
	}
	return out, 0
}

// yaml marks keys, and scans what follows them as code. A block of text
// (|, >) is taken for code too: telling where it ends takes the indentation
// of other lines.
func yaml(l *Lang, s string, st State, out []Span) ([]Span, State) {
	i := 0
	if st == 0 {
		for i < len(s) && (s[i] == ' ' || s[i] == '-' && i+1 < len(s) && s[i+1] == ' ') {
			i++
		}
		if i < len(s) && s[i] != '#' && s[i] != '"' && s[i] != '\'' && s[i] != '{' && s[i] != '[' {
			for n := i; n < len(s); n++ {
				if s[n] == '#' && s[n-min(n, 1)] == ' ' {
					break
				}
				if s[n] == ':' && (n+1 == len(s) || s[n+1] == ' ') {
					out, i = add(out, i, n, Key), n
					break
				}
			}
		}
	}
	return shifted(l, s, i, st, out)
}

// shifted scans s from i on.
func shifted(l *Lang, s string, i int, st State, out []Span) ([]Span, State) {
	n := len(out)
	out, st = l.code(s[i:], st, out)
	for j := n; j < len(out); j++ {
		out[j].From += i
		out[j].To += i
	}
	return out, st
}

// ini is key = value with [sections], as TOML and many settings have it.
func ini(l *Lang, s string, st State, out []Span) ([]Span, State) {
	t := strings.TrimLeft(s, " \t")
	in := len(s) - len(t)
	if st == 0 && strings.HasPrefix(t, "[") && !strings.Contains(t, "=") {
		if n := strings.LastIndexByte(s, ']'); n > 0 {
			return shifted(l, s, n+1, 0, add(out, in, n+1, Tag))
		}
	}
	if st == 0 && t != "" && strings.IndexByte("#;\"'", t[0]) < 0 {
		if n := strings.IndexByte(s, '='); n > in {
			return shifted(l, s, n, 0, add(out, in, len(strings.TrimRight(s[:n], " \t")), Key))
		}
	}
	return l.code(s, st, out)
}

func diff(_ *Lang, s string, _ State, out []Span) ([]Span, State) {
	k := Plain
	switch {
	case strings.HasPrefix(s, "+++"), strings.HasPrefix(s, "---"), strings.HasPrefix(s, "diff "), strings.HasPrefix(s, "index "):
		k = Heading
	case strings.HasPrefix(s, "@@"):
		k = Tag
	case strings.HasPrefix(s, "+"):
		k = Added
	case strings.HasPrefix(s, "-"):
		k = Removed
	}
	return add(out, 0, len(s), k), 0
}
