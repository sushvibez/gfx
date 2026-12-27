package folder

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Names are paths made ready to be found by a few letters. They don't
// change, so any goroutine may look in them.
type Names struct {
	paths []string
	lower []string // the same, small, letter by letter as long
	has   []uint64 // which letters are in it
}

// NewNames makes paths ready. They have "/" and are kept, not copied.
func NewNames(paths []string) *Names {
	n := &Names{paths, make([]string, len(paths)), make([]uint64, len(paths))}
	for i, p := range paths {
		n.lower[i] = lowered(p)
		n.has[i] = letters(n.lower[i])
	}
	return n
}

// Paths are all of them, in their order. Don't change them.
func (n *Names) Paths() []string { return n.paths }

// lowered is s with small letters, each with as many bytes as before.
func lowered(s string) string {
	if simple(s) {
		return strings.ToLower(s)
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		q, n := utf8.DecodeRuneInString(s[i:])
		if l := unicode.ToLower(q); n > 1 && utf8.RuneLen(l) == n || n == 1 && q != utf8.RuneError {
			out = utf8.AppendRune(out, l)
		} else {
			out = append(out, s[i:i+n]...)
		}
		i += n
	}
	return string(out)
}

func simple(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func letters(s string) (m uint64) {
	for i := range len(s) {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z':
			m |= 1 << (c - 'a')
		case c >= '0' && c <= '9':
			m |= 1 << (26 + c - '0')
		default:
			m |= 1 << (36 + c%28)
		}
	}
	return m
}

// Found is a path that was meant, perhaps.
type Found struct {
	Path  string
	Marks [][2]int // the bytes of Path that were typed, in order
	score int
}

// ParseQuery takes the place off the end of what was typed: "name:12" and
// "name:12:5" are a line and a column, 0 for none.
func ParseQuery(s string) (text string, line, column int) {
	s = strings.TrimSpace(s)
	number := func() (int, bool) {
		i := strings.LastIndexByte(s, ':')
		if i < 0 {
			return 0, false
		}
		v, err := strconv.Atoi(s[i+1:])
		if s[i+1:] != "" && (err != nil || v < 0) {
			return 0, false
		}
		s = s[:i]
		return v, true
	}
	a, ok := number()
	if !ok {
		return s, 0, 0
	}
	if b, ok := number(); ok && b > 0 {
		return s, b, a
	}
	return s, a, 0
}

const (
	perLetter = 16
	inRow     = 12 // it follows the letter before
	atStart   = 10 // it begins a word: after a sign, or a capital
	atName    = 6  // it begins the name
	gap       = 4
	asTyped   = 1 // a capital for a capital
	exact     = 60
	lately    = 32 // the last file used
	inPath    = 40 // taken off if it is not all in the name

	longest = 256 // of a path, its end
	most    = 48  // letters of one word that are looked at
)

// Find is the n paths that fit best and how many fit at all. The letters
// typed have to be there in their order, in the name or else in the path;
// words with a space between them each for themselves, and "ui/ed" across
// folders. Letters that begin words count most, so "cv" finds CodeView. Those
// in recent, the last used first, come before others that fit as well, and
// first of all if nothing is typed.
func (n *Names) Find(text string, recent []string, max int) (best []Found, total int) {
	words := strings.Fields(strings.ReplaceAll(text, `\`, "/"))
	used := map[string]int{}
	for i, p := range recent {
		if _, ok := used[p]; !ok {
			used[p] = i
		}
	}
	if len(words) == 0 {
		for _, p := range recent {
			if i, ok := slices.BinarySearch(n.paths, p); len(best) < max && (ok && n.paths[i] == p) {
				if !slices.ContainsFunc(best, func(f Found) bool { return f.Path == p }) {
					best = append(best, Found{Path: p})
				}
			}
		}
		for _, p := range n.paths {
			if len(best) >= max {
				break
			}
			if _, ok := used[p]; !ok {
				best = append(best, Found{Path: p})
			}
		}
		return best, len(n.paths)
	}
	s := scorer{floor: no}
	need := uint64(0)
	low := make([]string, len(words))
	for i, w := range words {
		if len(w) > most {
			w = w[:most]
			words[i] = w
		}
		low[i] = lowered(w)
		need |= letters(low[i])
	}
	if max <= 0 {
		return nil, 0
	}
	for i, has := range n.has {
		if has&need != need {
			continue
		}
		p := n.paths[i]
		score, ok := s.path(p, n.lower[i], words, low, nil)
		if !ok {
			continue
		}
		total++
		if k, ok := used[p]; ok {
			score += lately/4 + lately*3/4/(k+1)
		}
		f := Found{Path: p, score: score}
		if len(best) == max {
			if !before(f, best[max-1]) {
				continue
			}
			best = best[:max-1]
		}
		at, _ := slices.BinarySearchFunc(best, f, func(a, b Found) int {
			if before(a, b) {
				return -1
			}
			return 1
		})
		best = slices.Insert(best, at, f)
		if len(best) == max {
			s.floor = best[max-1].score - lately
		}
	}
	s.floor = no
	for i := range best {
		var marks []int
		s.path(best[i].Path, lowered(best[i].Path), words, low, &marks)
		best[i].Marks = join(best[i].Path, marks)
	}
	return best, total
}

func before(a, b Found) bool {
	if a.score != b.score {
		return a.score > b.score
	}
	if x, y := len(nameOf(a.Path)), len(nameOf(b.Path)); x != y {
		return x < y
	}
	if len(a.Path) != len(b.Path) {
		return len(a.Path) < len(b.Path)
	}
	return a.Path < b.Path
}

func nameOf(p string) string { return p[strings.LastIndexByte(p, '/')+1:] }

// scorer has the room that finding one path needs.
type scorer struct {
	at    [most][longest]int32 // the best with letter i at place j
	floor int                  // a score that is of no use any more
}

// there reports whether the letters of w are in s, in their order.
func there(s, w string) bool {
	k := 0
	for i := range len(w) {
		n := strings.IndexByte(s[k:], w[i])
		if n < 0 {
			return false
		}
		k += n + 1
	}
	return true
}

const no = -1 << 20

// path scores a path for all words, and adds the places of their letters to
// marks.
func (s *scorer) path(p, lower string, words, low []string, marks *[]int) (sum int, ok bool) {
	name := strings.LastIndexByte(p, '/') + 1
	for i, w := range low {
		v := no
		if !strings.Contains(w, "/") {
			if v = s.word(p, lower, name, name, words[i], w, marks); v != no {
				// The last word is the name, more likely than one before it.
				if n := lower[name:]; i == len(low)-1 && (n == w || strings.HasPrefix(n, w) && n[len(w)] == '.') {
					v += exact
				}
			}
		}
		if v == no {
			// Not worth the time if even all of it in a row is not enough.
			if len(low) == 1 && len(w)*(perLetter+inRow)+atStart-inPath < s.floor && !strings.Contains(w, "/") {
				return no, there(lower, w)
			}
			from := max(len(p)-longest, 0)
			if v = s.word(p, lower, from, name, words[i], w, marks); v == no {
				return 0, false
			}
			v -= inPath
		}
		sum += v
	}
	return sum, true
}

// word scores the letters w, typed as given, in p from a byte on.
func (s *scorer) word(p, lower string, from, name int, typed, w string, marks *[]int) int {
	from = max(from, len(p)-longest)
	text := lower[from:]
	// Whether they are there at all, which mostly they are not.
	if !there(text, w) {
		return no
	}
	for i := range len(w) {
		row := s.at[i][:len(text)]
		far := no // the best of the letter before, with a gap
		for j := range row {
			row[j] = no
			if i > 0 && j > 1 {
				far = max(far, int(s.at[i-1][j-2]))
			}
			if text[j] != w[i] {
				continue
			}
			v := perLetter
			at := from + j
			c := p[at]
			start := at == 0 || !wordly(p[at-1]) || c >= 'A' && c <= 'Z' && !(p[at-1] >= 'A' && p[at-1] <= 'Z')
			if start {
				v += atStart
			}
			if at == name {
				v += atName
			}
			if c == typed[i] && c >= 'A' && c <= 'Z' {
				v += asTyped
			}
			if i > 0 {
				near := no
				if j > 0 && s.at[i-1][j-1] > no {
					near = int(s.at[i-1][j-1]) + inRow
				}
				if far > no {
					near = max(near, far-gap)
				}
				if near <= no {
					continue
				}
				v += near
			}
			row[j] = int32(v)
		}
	}
	last := s.at[len(w)-1][:len(text)]
	end := 0
	for j, v := range last {
		if v > last[end] {
			end = j
		}
	}
	best := int(last[end])
	if marks != nil && best > no {
		s.trace(from, end, len(w), marks)
	}
	return best
}

// trace finds the places that made a score, from the last one back.
func (s *scorer) trace(from, j, n int, marks *[]int) {
	for i := n - 1; ; i-- {
		*marks = append(*marks, from+j)
		if i == 0 {
			return
		}
		up := s.at[i-1][:j]
		k, v := j-1, no
		if up[k] > no {
			v = int(up[k]) + inRow
		}
		for x := range j - 1 {
			if u := int(up[x]); u > no && u-gap > v {
				k, v = x, u-gap
			}
		}
		j = k
	}
}

func wordly(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= utf8.RuneSelf
}

// join makes ranges of single bytes, of whole letters.
func join(p string, at []int) (out [][2]int) {
	slices.Sort(at)
	for _, i := range at {
		from, to := i, i+1
		for from > 0 && !utf8.RuneStart(p[from]) {
			from--
		}
		for to < len(p) && !utf8.RuneStart(p[to]) {
			to++
		}
		if n := len(out); n > 0 && out[n-1][1] >= from {
			out[n-1][1] = max(out[n-1][1], to)
		} else {
			out = append(out, [2]int{from, to})
		}
	}
	return out
}
