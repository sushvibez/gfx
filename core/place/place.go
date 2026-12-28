// Package place finds places in files in what programs write: "main.go:12:5",
// "src/app.ts(3,7)", `File "tool.py", line 9`. Compilers, test runners and
// stack traces have them.
package place

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/sushvibez/gfx/core/files"
)

// Place is a line in a file, as a text names it.
type Place struct {
	Path         string
	Line, Column int // from 1; Column 0: not said
	From, To     int // where it stands in the text, in bytes
}

// The kinds of files whose names count. Any end of a name would do, were
// it not for "example.com:443".
const ends = `(?i:go|mod|work|tmpl|js|jsx|mjs|cjs|ts|tsx|mts|cts|vue|svelte|astro|py|pyi|pyx|rs|c|cc|cpp|cxx|c\+\+|h|hh|hpp|hxx|inl|ino|m|mm|s|asm|` +
	`java|kt|kts|scala|groovy|gradle|cs|fs|vb|rb|php|swift|dart|lua|zig|nim|hs|ml|ex|exs|erl|clj|jl|r|pl|pm|sh|bash|zsh|ps1|bat|cmd|sql|` +
	`html|css|scss|sass|less|json|jsonc|yaml|yml|toml|ini|xml|md|mdx|txt|proto|graphql|cmake|mk|ld|glsl|wgsl|hlsl|vert|frag|metal|qml|tf|sc)`

var (
	python = regexp.MustCompile(`File "([^"]+)", line (\d+)`)
	// A path from a drive or file:// may have spaces in it. So may one that a
	// line begins with.
	named = regexp.MustCompile(`((?:file://)?/?\b[A-Za-z]:[\\/][^:"<>|*?]*?\.` + ends + `|^\s*/[^:"<>|*?]*?\.` + ends + `|(?:file://)?[^\s:"'<>|*?(){},;=` + "`" + `]+\.` + ends +
		`|(?:[^\s:"'<>|*?(){},;=` + "`" + `]*[\\/])?(?:GNUm|M|m)akefile|(?:[^\s:"'<>|*?(){},;=` + "`" + `]*[\\/])?Dockerfile)` +
		`(?::(\d+)(?::(\d+))?|\((\d+)(?:,(\d+))?\))`)
)

// Find lists the places in a line of text, from left to right.
func Find(text string) []Place {
	var out []Place
	if strings.Contains(text, `", line `) {
		for _, m := range python.FindAllStringSubmatchIndex(text, -1) {
			out = add(out, text, text[m[2]:m[3]], m[2], m[1], text[m[4]:m[5]], "")
		}
	}
	if !strings.ContainsAny(text, ":(") {
		return out
	}
	for _, m := range named.FindAllStringSubmatchIndex(text, -1) {
		from, group := m[2], func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return text[m[2*i]:m[2*i+1]]
		}
		name := group(1)
		trimmed := strings.TrimLeft(name, " \t")
		from += len(name) - len(trimmed)
		if name = trimmed; from > 0 && !strings.HasPrefix(name, "file:") && strings.IndexByte(`:/\`, text[from-1]) >= 0 {
			continue // the rest of an address
		}
		if strings.HasPrefix(name, "[") && !strings.Contains(name, "]") {
			name, from = name[1:], from+1
		}
		out = add(out, text, name, from, m[1], group(2)+group(4), group(3)+group(5))
	}
	slices.SortStableFunc(out, func(a, b Place) int { return a.From - b.From })
	return out
}

func add(out []Place, text, name string, from, to int, line, column string) []Place {
	if u, ok := strings.CutPrefix(name, "file://"); ok {
		if p, err := url.PathUnescape(u); err == nil {
			u = p
		}
		name = u
		if len(u) > 2 && u[0] == '/' && u[2] == ':' {
			name = u[1:]
		}
	}
	p := Place{Path: name, From: from, To: to}
	var err error
	if p.Line, err = strconv.Atoi(line); err != nil || p.Line == 0 || remote(name) {
		return out
	}
	p.Column, _ = strconv.Atoi(column)
	return append(out, p)
}

// remote: only looking for it would sign in to another computer.
func remote(p string) bool {
	return len(p) > 1 && strings.IndexByte(`/\`, p[0]) >= 0 && strings.IndexByte(`/\`, p[1]) >= 0
}

// ErrNone says that no such file is there.
var ErrNone = errors.New("there is no such file")

// In looks for the file: a full path as it is, another one in the folders, one
// after the other.
func (p Place) In(dirs ...string) (string, error) {
	if remote(p.Path) {
		return "", ErrNone
	}
	name := filepath.FromSlash(p.Path)
	var try []string
	switch {
	case filepath.IsAbs(name):
		try = []string{name}
	case runtime.GOOS == "windows" && (filepath.VolumeName(name) != "" || name[0] == '\\'):
		return "", ErrNone // from the folder that a drive is in
	default:
		for _, d := range dirs {
			if d != "" {
				try = append(try, filepath.Join(d, name))
			}
		}
	}
	for _, t := range try {
		if fi, err := os.Stat(t); err == nil && files.Plain(fi) {
			return t, nil
		}
	}
	return "", ErrNone
}

// Among are the paths that end as the place's does. They have "/".
func (p Place) Among(paths []string) (out []string) {
	name := strings.TrimPrefix(filepath.ToSlash(p.Path), "./")
	if strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") || strings.Contains(name, ":") {
		return nil
	}
	same := func(a, b string) bool { return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b) }
	for _, q := range paths {
		if n := len(q) - len(name); n == 0 && same(q, name) || n > 0 && q[n-1] == '/' && same(q[n:], name) {
			out = append(out, q)
		}
	}
	return out
}
