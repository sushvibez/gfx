package git

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Side is one of the two states of a difference, from which whole files are
// read: for those who compare files by what is in them.
type Side struct {
	// Folder says that it is the files as they lie in the folder.
	Folder bool
	// Commit is the hash of the commit, "" for the folder and the index.
	Commit string
	// Top is the repository's root folder.
	Top string

	repo   Repo
	prefix string // of repo.Dir, from the root
	none   bool   // before the first commit
}

// Sides are the states that a difference compares. Nothing is checked out.
func (r Repo) Sides(s Spec) (old, new Side, err error) {
	r = r.in(s)
	b, err := r.Run("", "rev-parse", "--show-toplevel", "--show-prefix")
	if err != nil {
		return old, new, err
	}
	l := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	if len(l) < 2 {
		return old, new, errors.New("git does not say where the repository is")
	}
	side := Side{Top: filepath.FromSlash(l[0]), repo: r, prefix: l[1]}
	old, new = side, side
	noCommit := false
	commit := func(name string) (Commit, error) {
		var c []Commit
		b, err := r.Run("", "log", "-z", "-1", "--no-walk", logFormat, "--end-of-options", name+"^{commit}", "--")
		if err == nil {
			c, err = commits(b)
		}
		var said *exitError
		if noCommit = errors.As(err, &said) || err == nil && len(c) != 1; noCommit {
			return Commit{}, errors.New("there is no commit " + name)
		} else if err != nil {
			return Commit{}, err
		}
		return c[0], nil
	}
	switch s.Which {
	case Changed: // the index against the folder
		new.Folder = true
	case Staged:
		c, err := commit("HEAD")
		if err != nil && !noCommit {
			return old, new, err
		}
		old.Commit, old.none = c.Hash, noCommit
	case Since:
		c, err := commit(s.Hash)
		if err != nil {
			return old, new, err
		}
		old.Commit, new.Folder = c.Hash, true
	default:
		c, err := commit(s.Hash)
		if err != nil {
			return old, new, err
		}
		new.Commit = c.Hash
		if len(c.Parents) > 0 {
			old.Commit = c.Parents[0]
		} else {
			old.none = true
		}
	}
	return old, new, nil
}

// Read reads a file, whose path is from the repository's root. Nothing is
// started for it but git, whatever the repository names.
func (s Side) Read(path string, limit int64) (o Old, err error) {
	if s.none {
		return Old{None: true}, nil
	}
	if s.Folder {
		p := filepath.Join(s.Top, filepath.FromSlash(path))
		i, err := os.Stat(p)
		if errors.Is(err, os.ErrNotExist) || err == nil && !i.Mode().IsRegular() {
			return Old{None: true}, nil
		} else if err != nil {
			return o, err
		}
		if o.Size = i.Size(); o.Size > limit {
			o.Large = true
			return o, nil
		}
		o.Data, err = os.ReadFile(p)
		return o, err
	}
	rel, err := filepath.Rel(filepath.FromSlash("./"+s.prefix), filepath.FromSlash("./"+path))
	if err != nil {
		return o, err
	}
	if s.Commit != "" {
		return s.repo.Old(s.Commit, rel, limit)
	}
	b, err := s.repo.Run("", "ls-files", "-s", "-z", "--full-name", "--", ":(top,literal)"+path)
	if err != nil {
		return o, err
	}
	hash := ""
	for _, e := range fields(b) { // "100644 5626ab... 0\tdocs/a.md"; a conflict has stages, 2 is this branch's
		head, name, _ := strings.Cut(e, "\t")
		if f := strings.Fields(head); name == path && len(f) == 3 && f[0] != "120000" && f[0] != "160000" && (f[2] == "0" || f[2] == "2") {
			hash = f[1]
		}
	}
	if hash == "" {
		o.None = true
		return o, nil
	}
	if b, err = s.repo.Run("", "cat-file", "-s", hash); err != nil {
		return o, err
	}
	if o.Size, err = strconv.ParseInt(string(bytes.TrimSpace(b)), 10, 64); err != nil {
		return o, fmt.Errorf("git's size of a file: %w", err)
	}
	return s.repo.blob(o, filepath.ToSlash(rel), hash, limit)
}
