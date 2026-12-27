package folder

import (
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sushvibez/gfx/core/files"
)

// rules are the patterns of one ignore file, with those they come before.
type rules struct {
	up   *rules
	base string // the folder they are for, from the one looked through: "", "a/b"
	pre  string // or for one above it: what lies between, "a/b/"
	list []rule
}

type rule struct {
	g              *glob
	not, dir, name bool // name: of the last part of a path alone
}

// foldCase: Git goes by a setting of the repository, which is made so where
// names of files don't differ by case.
const foldCase = runtime.GOOS == "windows"

func parseRules(text string) (out []rule) {
	text = strings.TrimPrefix(text, "\ufeff")
	for line := range strings.SplitSeq(text, "\n") {
		line = trimSpaces(strings.TrimSuffix(line, "\r"))
		if line == "" || line[0] == '#' {
			continue
		}
		var r rule
		line, r.not = strings.CutPrefix(line, "!")
		line, r.dir = strings.CutSuffix(line, "/")
		r.name = !strings.Contains(line, "/")
		line = strings.TrimPrefix(line, "/")
		if line == "" {
			continue
		}
		g, err := compile(line, foldCase, true, !r.name)
		if err != nil {
			continue // it matches nothing, for Git too
		}
		r.g = g
		out = append(out, r)
	}
	return out
}

// trimSpaces takes the spaces off the end that have no \ before them.
func trimSpaces(s string) string {
	end := len(s)
	for end > 0 && s[end-1] == ' ' {
		end--
	}
	if end == len(s) {
		return s
	}
	signs := 0
	for end-signs > 0 && s[end-signs-1] == '\\' {
		signs++
	}
	return s[:end+signs%2]
}

// ignored reports whether a file or folder is left out. What decides is the
// last pattern that fits, in the ignore file nearest to it.
func (r *rules) ignored(p string, dir bool) bool {
	name := path.Base(p)
	for ; r != nil; r = r.up {
		in := p
		if r.pre != "" {
			in = r.pre + p
		} else if r.base != "" {
			in = p[len(r.base)+1:]
		}
		for i := len(r.list) - 1; i >= 0; i-- {
			x := &r.list[i]
			if x.dir && !dir {
				continue
			}
			if x.name && x.g.match(name) || !x.name && x.g.match(in) {
				return !x.not
			}
		}
	}
	return false
}

func (r *rules) with(text, base, pre string) *rules {
	if list := parseRules(text); len(list) > 0 {
		return &rules{up: r, base: base, pre: pre, list: list}
	}
	return r
}

// small reads a file of settings: nothing for one that is not there, not on
// this PC, a link, or no such small file.
func small(name string) string {
	const most = 1 << 20
	fi, err := os.Lstat(name)
	if err != nil || !files.Plain(fi) || files.Online(fi) || fi.Size() > most {
		return ""
	}
	f, err := files.Open(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, most))
	if err != nil {
		return ""
	}
	return string(b)
}

// exclude is the text of the ignore file that a repository keeps for itself.
// dir is the folder with the .git, which in a second work tree or a submodule
// is a file that says where the real one is.
func exclude(dir string) string {
	git := filepath.Join(dir, ".git")
	if to, ok := strings.CutPrefix(small(git), "gitdir:"); ok {
		if git = filepath.FromSlash(strings.TrimSpace(to)); !filepath.IsAbs(git) {
			git = filepath.Join(dir, git)
		}
		if to := strings.TrimSpace(small(filepath.Join(git, "commondir"))); to != "" {
			if to = filepath.FromSlash(to); !filepath.IsAbs(to) {
				to = filepath.Join(git, to)
			}
			git = to
		}
	}
	return small(filepath.Join(git, "info", "exclude"))
}

// outside is the rules that a folder is under because of the ones above it,
// if it is in a repository.
func outside(root string) *rules {
	pre := ""
	var above []string // nearest first
	var pres []string
	for dir := root; ; {
		up := filepath.Dir(dir)
		if up == dir {
			return nil
		}
		pre = filepath.Base(dir) + "/" + pre
		dir = up
		above, pres = append(above, dir), append(pres, pre)
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			break
		}
	}
	n := len(above) - 1
	r := (*rules)(nil).with(exclude(above[n]), "", pres[n])
	for i := n; i >= 0; i-- {
		r = r.with(small(filepath.Join(above[i], ".gitignore")), "", pres[i])
	}
	return r
}

// into is the rules in a folder, by what it holds itself.
func (r *rules) into(dir, rel string, git, ignore bool) *rules {
	if git { // a repository of its own: what is above has no say in it
		r = (*rules)(nil).with(exclude(dir), rel, "")
	}
	if ignore {
		r = r.with(small(filepath.Join(dir, ".gitignore")), rel, "")
	}
	return r
}

func isLink(m fs.FileMode) bool {
	return m&fs.ModeSymlink != 0 || m&(fs.ModeIrregular|fs.ModeDir) == fs.ModeIrregular
}
