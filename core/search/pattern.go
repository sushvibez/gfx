// Package search finds a text in one text or in the files of a folder, and
// puts another in its place.
package search

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Options say how to look for a text. Without any it is found in any case
// and also within words.
type Options struct {
	Case   bool // as written, capitals and all
	Words  bool // whole words only
	Regexp bool // a regular expression, as Go's regexp has them
}

// Pattern is what to look for. Any goroutine may use it.
type Pattern struct {
	o     Options
	re    *regexp.Regexp // or
	query []rune
	first [2]string // its first letter, small and large
}

// ErrEmpty is for a query without a letter.
var ErrEmpty = errors.New("nothing to look for")

// Compile makes a Pattern. The error is about a regular expression, for the
// person who typed it.
func Compile(query string, o Options) (*Pattern, error) {
	if query == "" {
		return nil, ErrEmpty
	}
	p := &Pattern{o: o, query: []rune(query)}
	if !o.Regexp {
		q := p.query[0]
		p.first = [2]string{string(q), string(q)}
		if !o.Case {
			p.first = [2]string{string(unicode.ToLower(q)), string(unicode.ToUpper(q))}
		}
		return p, nil
	}
	if !o.Case {
		query = "(?i)" + query
	}
	var err error
	if p.re, err = regexp.Compile(query); err != nil {
		return nil, errors.New(strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
	return p, nil
}

// Each calls f for each place in a line, in order, until it returns false,
// and reports whether it never did. at has where the place begins and ends,
// and then the same for each group of an expression.
func (p *Pattern) Each(s string, f func(at []int) bool) bool {
	if p.re != nil {
		if !p.re.MatchString(s) {
			return true
		}
		for _, at := range p.re.FindAllStringSubmatchIndex(s, -1) {
			if (!p.o.Words || whole(s, at[0], at[1])) && !f(at) {
				return false
			}
		}
		return true
	}
	next := [2]int{-2, -2} // where each first letter is next, -1 for nowhere
	for at := 0; at < len(s); {
		to := -1
		for i, what := range p.first {
			if next[i] != -1 && next[i] < at {
				if next[i] = strings.Index(s[at:], what); next[i] >= 0 {
					next[i] += at
				}
			}
			if n := next[i]; n >= 0 && (to < 0 || n < to) {
				to = n
			}
			if p.first[0] == p.first[1] {
				break
			}
		}
		if to < 0 {
			break
		}
		at = to
		if k := p.length(s[at:]); k > 0 && (!p.o.Words || whole(s, at, at+k)) {
			if !f([]int{at, at + k}) {
				return false
			}
			at += k
		} else {
			_, k := utf8.DecodeRuneInString(s[at:])
			at += k
		}
	}
	return true
}

// length is how long a match at the start of s is, 0 for none.
func (p *Pattern) length(s string) int {
	at := 0
	for _, q := range p.query {
		r, n := utf8.DecodeRuneInString(s[at:])
		if n == 0 || r != q && (p.o.Case || unicode.ToLower(r) != unicode.ToLower(q)) {
			return 0
		}
		at += n
	}
	return at
}

// whole reports whether no word goes on at either end of a part of s.
func whole(s string, from, to int) bool {
	word := func(q rune) bool {
		return q == '_' || unicode.IsLetter(q) || unicode.IsDigit(q) || unicode.Is(unicode.M, q)
	}
	joined := func(at int) bool {
		a, n := utf8.DecodeLastRuneInString(s[:at])
		b, k := utf8.DecodeRuneInString(s[at:])
		return n > 0 && k > 0 && word(a) && word(b)
	}
	return !joined(from) && !joined(to)
}

// With is what to put in place of a match in a line, by the at of Each. In an
// expression $1 or ${name} is a group, \n a new line (br) and \t a tab.
func (p *Pattern) With(repl, br, s string, at []int) string {
	if p.re == nil {
		return repl
	}
	if strings.Contains(repl, `\`) {
		repl = strings.NewReplacer(`\\`, `\`, `\n`, br, `\t`, "\t").Replace(repl)
	}
	return string(p.re.ExpandString(nil, repl, s, at))
}

// lines calls f for each place in a text of many lines: s is a part of the
// text, whole lines, at the place in it, and start where s begins. An
// expression sees one line at a time.
func (p *Pattern) lines(text string, stop func() bool, f func(s string, at []int, start int) bool) {
	if p.re == nil && !strings.Contains(string(p.query), "\n") {
		n := 0
		p.Each(text, func(at []int) bool {
			n++
			return (n%256 != 0 || !stop()) && f(text, at, 0)
		})
		return
	}
	for start, n := 0, 0; ; n++ {
		if n%256 == 0 && stop() {
			return
		}
		s := text[start:]
		i := strings.IndexByte(s, '\n')
		if i >= 0 {
			s = strings.TrimSuffix(s[:i], "\r")
		}
		if !p.Each(s, func(at []int) bool { return f(s, at, start) }) || i < 0 {
			return
		}
		start += i + 1
	}
}
