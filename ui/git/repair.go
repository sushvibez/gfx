package git

import (
	"os"
	"path/filepath"
	"strings"
)

// Linked are the folders that hold paths of the repository checked out at dir,
// and whose paths it holds: its linked worktrees, and for a worktree that is
// linked itself, that one. When dir gets another path they no longer find
// each other, until Repair. Git is not asked.
func Linked(dir string) (worktrees []string, self bool) {
	at := filepath.Join(dir, ".git")
	st, err := os.Lstat(at)
	if err != nil {
		return nil, false
	}
	if st.Mode().IsRegular() {
		b, err := os.ReadFile(at)
		to, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
		return nil, err == nil && ok && filepath.Base(filepath.Dir(filepath.Clean(strings.TrimSpace(to)))) == "worktrees"
	}
	list, _ := os.ReadDir(filepath.Join(at, "worktrees"))
	for _, d := range list {
		in := filepath.Join(at, "worktrees", d.Name())
		b, err := os.ReadFile(filepath.Join(in, "gitdir"))
		if err != nil {
			continue
		}
		path := filepath.FromSlash(strings.TrimSpace(string(b))) // that of its .git file
		if !filepath.IsAbs(path) {
			path = filepath.Join(in, path)
		}
		if path = filepath.Dir(path); path != "" {
			worktrees = append(worktrees, path)
		}
	}
	return worktrees, false
}

// Repair has git write the paths of a repository and its linked worktrees
// anew, after one or the other was moved: worktrees are where they are now.
// This and Init are all in this package that writes to a repository.
func (r Repo) Repair(worktrees []string) error {
	_, err := r.Run("", append([]string{"worktree", "repair"}, worktrees...)...)
	return err
}

// Init has git make a repository in the folder. Nothing is committed. The
// settings of a repository around it are not those of the new one, so they
// are no reason to refuse.
func (r Repo) Init() error {
	if _, err := os.Lstat(filepath.Join(r.Dir, ".git")); err == nil {
		if err := r.check(); err != nil {
			return err
		}
	}
	_, err := r.run("", "init", "--quiet")
	return err
}
