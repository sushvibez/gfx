package folder

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// glob is a pattern for paths with "/" in them, as Git's ignore files have
// them: * and ? stop at a "/", **/ is any folders, /** is all below, [a-z]
// and [!a-z] are one letter, \ takes the next letter as it is.
//
// It is matched as a set of places it can be at, so the time it takes is the
// pattern's length by the path's at most, whatever a file asks for.
type glob struct {
	parts []part
	fold  bool // the case of ASCII letters does not matter
	bytes bool // a letter is a byte, as for Git

	plain string // the pattern, if it has no signs in it
	end   string // or what follows its only one, a * at the start
}

type part struct {
	kind partKind
	q    rune
	set  *set
}

type partKind uint8

const (
	one     partKind = iota // the letter q
	any1                    // ?
	inSet                   // [...]
	star                    // *
	all                     // ** with nothing after it
	folders                 // **/
)

type set struct {
	not    bool
	ranges [][2]rune
	kinds  []func(rune) bool
}

var errGlob = errors.New("no end of [ or \\")

// compile reads a pattern. git is for one from an ignore file, and whole for
// one that is for whole paths there and not for names.
func compile(s string, fold, git, whole bool) (*glob, error) {
	g := &glob{fold: fold, bytes: git}
	signs := 0
	first := -1
	if git && whole {
		first = strings.IndexAny(s, `*?[\`)
	}
	for i := 0; i < len(s); {
		// Git compares what is before the first sign by itself and begins there.
		start := i == 0 || s[i-1] == '/' || i == first
		q, n := g.next(s[i:])
		p := part{q: q}
		switch q {
		case '\\':
			if i+n >= len(s) {
				return nil, errGlob
			}
			i += n
			p.q, n = g.next(s[i:])
			signs++
		case '?':
			p.kind = any1
		case '*':
			p.kind = star
			for i+n < len(s) && s[i+n] == '*' {
				n++
			}
			if rest := s[i+n:]; n > 1 && start && rest == "" {
				p.kind = all
			} else if n > 1 && start && rest[0] == '/' {
				p.kind = folders
				n++
			}
		case '[':
			p.kind = inSet
			var err error
			if p.set, n, err = g.class(s[i:]); err != nil {
				return nil, err
			}
		}
		if p.kind != one {
			signs++
		}
		g.parts = append(g.parts, p)
		i += n
	}
	switch {
	case signs == 0:
		g.plain = s
	case signs == 1 && g.parts[0].kind == star && !strings.Contains(s, "/"):
		g.end = strings.TrimLeft(s, "*")
	}
	return g, nil
}

func (g *glob) next(s string) (rune, int) {
	if g.bytes || s[0] < utf8.RuneSelf {
		return rune(s[0]), 1
	}
	return utf8.DecodeRuneInString(s)
}

var posix = map[string]func(rune) bool{
	"alnum": func(q rune) bool { return ascii(q) && (unicode.IsLetter(q) || unicode.IsDigit(q)) },
	"alpha": func(q rune) bool { return ascii(q) && unicode.IsLetter(q) },
	"blank": func(q rune) bool { return q == ' ' || q == '\t' },
	"cntrl": func(q rune) bool { return q < ' ' || q == 0x7f },
	"digit": func(q rune) bool { return q >= '0' && q <= '9' },
	"graph": func(q rune) bool { return q > ' ' && q < 0x7f },
	"lower": func(q rune) bool { return q >= 'a' && q <= 'z' },
	"print": func(q rune) bool { return q >= ' ' && q < 0x7f },
	"punct": func(q rune) bool { return q > ' ' && q < 0x7f && !unicode.IsLetter(q) && !unicode.IsDigit(q) },
	"space": func(q rune) bool { return q == ' ' || q >= '\t' && q <= '\r' },
	"upper": func(q rune) bool { return q >= 'A' && q <= 'Z' },
	"xdigit": func(q rune) bool {
		return q >= '0' && q <= '9' || q >= 'a' && q <= 'f' || q >= 'A' && q <= 'F'
	},
}

func ascii(q rune) bool { return q < utf8.RuneSelf }

// class reads [...] at the start of s and says how long it is.
func (g *glob) class(s string) (*set, int, error) {
	c, i := &set{}, 1
	if i < len(s) && (s[i] == '!' || s[i] == '^') {
		c.not = true
		i++
	}
	letter := func() (rune, bool) {
		if i < len(s) && s[i] == '\\' {
			i++
		}
		if i >= len(s) {
			return 0, false
		}
		q, n := g.next(s[i:])
		i += n
		return q, true
	}
	for first := true; ; first = false {
		switch {
		case i >= len(s):
			return nil, 0, errGlob
		case s[i] == ']' && !first:
			return c, i + 1, nil
		case strings.HasPrefix(s[i:], "[:"):
			n := strings.Index(s[i:], ":]")
			if n < 2 {
				break // a [ like any letter
			}
			kind := posix[s[i+2:i+n]]
			if kind == nil {
				return nil, 0, fmt.Errorf("[:%s:] is no kind of letter", s[i+2:i+n])
			}
			c.kinds = append(c.kinds, kind)
			i += n + 2
			continue
		}
		from, ok := letter()
		to := from
		if ok && i+1 < len(s) && s[i] == '-' && s[i+1] != ']' {
			i++
			to, ok = letter()
		}
		if !ok {
			return nil, 0, errGlob
		}
		c.ranges = append(c.ranges, [2]rune{from, to})
	}
}

func (c *set) has(q rune, fold bool) bool {
	if q == '/' {
		return false
	}
	try := func(q rune) bool {
		for _, r := range c.ranges {
			if r[0] <= q && q <= r[1] {
				return true
			}
		}
		for _, k := range c.kinds {
			if k(q) {
				return true
			}
		}
		return false
	}
	return (try(q) || fold && (try(lower(q)) || try(upper(q)))) != c.not
}

func lower(q rune) rune {
	if q >= 'A' && q <= 'Z' {
		return q + 'a' - 'A'
	}
	return q
}

func upper(q rune) rune {
	if q >= 'a' && q <= 'z' {
		return q - 'a' + 'A'
	}
	return q
}

func (g *glob) same(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	if a == b || !g.fold {
		return a == b
	}
	for i := range len(a) {
		if lower(rune(a[i])) != lower(rune(b[i])) {
			return false
		}
	}
	return true
}

func (g *glob) match(s string) bool {
	switch {
	case g.plain != "":
		return g.same(g.plain, s)
	case g.end != "" && !strings.Contains(s, "/"):
		return len(s) >= len(g.end) && g.same(g.end, s[len(s)-len(g.end):])
	}
	// at[i] says that parts[:i] can be what is read so far.
	n := len(g.parts)
	var room [2][64]bool
	now, then := room[0][:], room[1][:]
	if n >= len(now) {
		now, then = make([]bool, n+1), make([]bool, n+1)
	}
	now, then = now[:n+1], then[:n+1]
	enter := func(at []bool, i int) {
		for at[i] = true; i < n; { // these may also be nothing
			if k := g.parts[i].kind; k != star && k != all && k != folders {
				return
			}
			i++
			at[i] = true
		}
	}
	enter(now, 0)
	for i := 0; i < len(s); {
		q, k := g.next(s[i:])
		i += k
		clear(then)
		alive := false
		for j, on := range now[:n] {
			if !on {
				continue
			}
			switch p := g.parts[j]; p.kind {
			case one:
				on = p.q == q || g.fold && lower(p.q) == lower(q)
			case any1:
				on = q != '/'
			case inSet:
				on = p.set.has(q, g.fold)
			case star:
				if on = q != '/'; on {
					enter(then, j)
				}
			case all:
				enter(then, j)
			case folders:
				// It goes on in a folder's name, and is over after any "/".
				then[j] = true
				if on = q == '/'; on {
					enter(then, j+1)
				}
				alive = true
				continue
			}
			if on {
				alive = true
				if k := g.parts[j].kind; k != star && k != all {
					enter(then, j+1)
				}
			}
		}
		if !alive {
			return false
		}
		now, then = then, now
	}
	return now[n]
}

// Filter says which files are wanted, by patterns.
type Filter struct{ want, not []want }

type want struct {
	g    *glob
	name bool // of the last part of the path, and of any folder's
}

// ParseFilter reads patterns with commas or spaces between them: "*.go, *.md"
// are files with these ends anywhere, "docs/" all of a folder with that name,
// "src/**/*.h" goes from the top, "*.{c,h}" is two, and one with a "!" before
// it takes files out again. Case does not matter. Without a pattern it is
// nil, which wants everything.
func ParseFilter(s string) (*Filter, error) {
	f := &Filter{}
	depth := 0
	for _, w := range strings.FieldsFunc(s, func(q rune) bool {
		switch q {
		case '{':
			depth++
		case '}':
			depth = max(depth-1, 0)
		}
		return depth == 0 && (q == ',' || q == ';' || unicode.IsSpace(q))
	}) {
		list := &f.want
		text, not := strings.CutPrefix(w, "!")
		if not {
			list = &f.not
		}
		alts, err := braces(strings.ReplaceAll(text, `\`, "/"))
		if err != nil {
			return nil, err
		}
		for _, p := range alts {
			p = strings.TrimSuffix(strings.TrimPrefix(p, "./"), "/")
			p, top := strings.CutPrefix(p, "/")
			if p == "" {
				continue
			}
			g, err := compile(p, true, false, false)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", w, err)
			}
			*list = append(*list, want{g, !top && !strings.Contains(p, "/")})
		}
	}
	if len(f.want)+len(f.not) == 0 {
		return nil, nil
	}
	return f, nil
}

// braces is what "a{b,c}" stands for: ab and ac.
func braces(s string) ([]string, error) {
	out := []string{""}
	for {
		before, rest, ok := strings.Cut(s, "{")
		for i := range out {
			out[i] += before
		}
		if !ok {
			return out, nil
		}
		in, after, ok := strings.Cut(rest, "}")
		if !ok || strings.Contains(in, "{") {
			return nil, errors.New("{ without its }")
		}
		var next []string
		for _, o := range out {
			for a := range strings.SplitSeq(in, ",") {
				next = append(next, o+a)
			}
		}
		if len(next) > 256 {
			return nil, errors.New("too many { }")
		}
		out, s = next, after
	}
}

func hit(list []want, path string) bool {
	name := path[strings.LastIndexByte(path, '/')+1:]
	for _, w := range list {
		if w.name && w.g.match(name) || !w.name && w.g.match(path) {
			return true
		}
	}
	return false
}

// above is hit for a path or a folder it is in.
func above(list []want, path string) bool {
	for len(list) > 0 {
		if hit(list, path) {
			return true
		}
		i := strings.LastIndexByte(path, '/')
		if i < 0 {
			break
		}
		path = path[:i]
	}
	return false
}

// Match reports whether a file is wanted. The path has "/" and begins at the
// folder that is looked through.
func (f *Filter) Match(path string) bool {
	return f == nil || (len(f.want) == 0 || above(f.want, path)) && !above(f.not, path)
}

// skips reports whether nothing in a folder can be wanted.
func (f *Filter) skips(dir string) bool { return f != nil && hit(f.not, dir) }
