package git

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// A repository has settings of its own, in its .git folder, and some of them
// name programs that git starts. A clone never brings such settings along,
// but a folder that was copied or unpacked can. Nearly all of them have no
// say here: Run turns off fsmonitor, hooks, every kind of transport and with
// it ssh and credential helpers; it asks for no pager, no external
// difference, no text conversion and no signatures; and it does not look into
// the work trees of submodules, where git would go by their settings.
//
// What is left are filters (as Git LFS has them): git runs them over the
// files that it compares, and without them it would call files changed that
// are not. So a repository that names one itself is not asked anything until
// somebody has said that its programs may run: Allow. The user's own settings
// are the user's.

// Program is a setting of a repository's own that has git start a program.
type Program struct {
	Setting string `json:"setting"` // "filter.lfs.clean"
	Command string `json:"command"`
}

// ProgramsError is why a repository was not asked: its own settings name
// programs that git would start, and Allow was not called for all of them.
type ProgramsError struct {
	Dir      string
	Programs []Program
}

func (e *ProgramsError) Error() string {
	return "the Git settings of this folder start programs of their own, which are not allowed to run"
}

// checks is what is known of the folders that were asked about.
var checks struct {
	sync.Mutex
	allowed map[string][]Program
	seen    map[string]checked
}

type checked struct {
	stamp    stamp
	programs []Program
}

// Allow lets git start these programs in a folder from now on. The answer is
// kept for as long as this program runs. When the repository names another
// one it is refused again.
func Allow(dir string, programs []Program) {
	checks.Lock()
	defer checks.Unlock()
	if checks.allowed == nil {
		checks.allowed = map[string][]Program{}
	}
	checks.allowed[checkKey(dir)] = slices.Clone(programs)
}

func checkKey(dir string) string {
	if d, err := filepath.Abs(dir); err == nil {
		dir = d
	}
	if runtime.GOOS == "windows" {
		dir = strings.ToLower(dir)
	}
	return dir
}

// check is nil if git starts nothing in the folder that was not allowed.
func (r Repo) check() error {
	key := checkKey(r.Dir)
	now := stampOf(r.Dir)
	checks.Lock()
	have, ok := checks.seen[key]
	checks.Unlock()
	if !ok || now == (stamp{}) || have.stamp != now {
		programs, sure, err := r.programs()
		if err != nil {
			return err
		}
		if have = (checked{now, programs}); !sure {
			have.stamp = stamp{}
		}
		checks.Lock()
		if checks.seen == nil {
			checks.seen = map[string]checked{}
		}
		checks.seen[key] = have
		checks.Unlock()
	}
	checks.Lock()
	defer checks.Unlock()
	for _, p := range have.programs {
		if !slices.Contains(checks.allowed[key], p) {
			return &ProgramsError{Dir: r.Dir, Programs: slices.Clone(have.programs)}
		}
	}
	return nil
}

// programs reads the repository's own settings. To list settings git starts
// nothing. sure is false if they are in more files than its config.
func (r Repo) programs() (out []Program, sure bool, err error) {
	b, err := r.run("", "config", "--list", "--show-scope", "-z", "--includes")
	if err != nil {
		return nil, false, err
	}
	sure = true
	f := fields(b)
	for i := 0; i+1 < len(f); i += 2 {
		if f[i] != "local" && f[i] != "worktree" {
			continue
		}
		name, value, _ := strings.Cut(f[i+1], "\n")
		switch {
		case strings.HasPrefix(name, "include.") || strings.HasPrefix(name, "includeif.") || name == "extensions.worktreeconfig":
			sure = false
		case strings.HasPrefix(name, "filter.") && (strings.HasSuffix(name, ".clean") || strings.HasSuffix(name, ".process")) && value != "":
			out = append(out, Program{name, value})
		}
	}
	return out, sure, nil
}

// stamp tells whether a folder's repository and its settings are the ones
// that were read. The zero value is for a place that has to be read anew.
type stamp struct {
	at, config       string
	atTime, confTime time.Time
	atSize, confSize int64
}

func stampOf(dir string) (s stamp) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return stamp{}
	}
	for ; ; dir = filepath.Dir(dir) {
		at := filepath.Join(dir, ".git")
		st, err := os.Stat(at)
		if err != nil {
			if filepath.Dir(dir) == dir {
				return stamp{}
			}
			continue
		}
		if s.at = at; !st.IsDir() { // a worktree or a submodule: the file names the folder
			s.atTime, s.atSize = st.ModTime(), st.Size()
			b, err := os.ReadFile(at)
			to, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
			if err != nil || !ok {
				return stamp{}
			}
			at = from(dir, to)
			if b, err := os.ReadFile(filepath.Join(at, "commondir")); err == nil {
				at = from(at, string(b))
			}
		}
		s.config = filepath.Join(at, "config")
		if _, err := os.Stat(filepath.Join(at, "HEAD")); err != nil {
			return stamp{}
		}
		if st, err = os.Stat(s.config); err != nil {
			return stamp{}
		}
		s.confTime, s.confSize = st.ModTime(), st.Size()
		return s
	}
}

func from(dir, path string) string {
	if path = filepath.FromSlash(strings.TrimSpace(path)); !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return path
}
