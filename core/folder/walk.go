// Package folder finds the files of a folder that somebody works on: not the
// ones that Git is told to ignore, nor what links lead to, nor files that a
// sync client has yet to fetch, which only opening would bring here. Walk goes
// through them once, List keeps their names up to date, and Rank finds the
// ones that a few letters mean.
package folder

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sushvibez/gfx/core/files"
)

// Options say what Walk gives.
type Options struct {
	Filter *Filter // nil for every file
	// Ignored takes the files along that Git is told to ignore. What is in
	// a .git never comes.
	Ignored bool
	Max     int // how many files at most, DefaultMax if 0
}

// DefaultMax is how many files Walk gives without a Max.
const DefaultMax = 500_000

// Report says how a walk went, and what is missing in it.
type Report struct {
	Files   int
	Online  int   // left out: files and folders that are not on this PC
	Links   int   // left out
	Failed  int   // folders that could not be read
	Err     error // why the first of them could not
	Limited bool  // there are more files than Max
}

// ErrOnline says that a folder or file is not on this PC and was not fetched.
var ErrOnline = errors.New("it is not on this PC: a sync client would have to fetch it")

type walker struct {
	root string
	o    Options
	r    Report
	file func(path string) bool
	dir  func(path string) // may be nil; "" is the folder itself
}

// Walk calls f with each file, in the order of the names, until it returns
// false. The path begins at root and has "/". The error is about root, or
// ctx's.
func Walk(ctx context.Context, root string, o Options, f func(path string) bool) (Report, error) {
	w := newWalker(root, o)
	w.file = f
	top, err := w.top()
	if err != nil {
		return w.r, err
	}
	return w.r, w.walk(ctx, "", top)
}

func newWalker(root string, o Options) *walker {
	if o.Max <= 0 {
		o.Max = DefaultMax
	}
	return &walker{root: root, o: o}
}

// top is the rules that root is under.
func (w *walker) top() (*rules, error) {
	abs, err := filepath.Abs(w.root)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if files.Online(fi) {
		w.r.Online++
		return nil, &fs.PathError{Op: "look through", Path: w.root, Err: ErrOnline}
	}
	if w.o.Ignored {
		return nil, nil
	}
	return outside(abs), nil
}

func (w *walker) abs(rel string) string { return filepath.Join(w.root, filepath.FromSlash(rel)) }

var errStop = errors.New("stop")

func (w *walker) walk(ctx context.Context, rel string, r *rules) error {
	err := w.in(ctx, rel, r)
	if err == errStop {
		return nil
	}
	return err
}

func isGit(name string) bool {
	return name == ".git" || runtime.GOOS == "windows" && strings.EqualFold(name, ".git")
}

// in goes through one folder and those in it.
func (w *walker) in(ctx context.Context, rel string, r *rules) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := w.abs(rel)
	list, err := os.ReadDir(dir)
	if err != nil {
		if rel == "" {
			return err
		}
		if w.r.Failed++; w.r.Err == nil {
			w.r.Err = err
		}
	}
	if w.dir != nil {
		w.dir(rel)
	}
	if !w.o.Ignored {
		git, ignore := false, false
		for _, d := range list {
			git = git || isGit(d.Name())
			ignore = ignore || d.Name() == ".gitignore"
		}
		r = r.into(dir, rel, git, ignore)
	}
	for i, d := range list {
		if i%256 == 255 && ctx.Err() != nil {
			return ctx.Err()
		}
		p := d.Name()
		if rel != "" {
			p = rel + "/" + p
		}
		switch w.kind(p, d, r) {
		case aFile:
			if w.r.Files == w.o.Max {
				w.r.Limited = true
				return errStop
			}
			w.r.Files++
			if !w.file(p) {
				return errStop
			}
		case aFolder:
			if err := w.in(ctx, p, r); err != nil {
				return err
			}
		}
	}
	return nil
}

type kind uint8

const (
	nothing kind = iota
	aFile
	aFolder
)

// kind says what to do with an entry of a folder. Nothing is opened for it.
func (w *walker) kind(p string, d fs.DirEntry, r *rules) kind {
	if isGit(d.Name()) {
		return nothing
	}
	m := d.Type()
	dir := d.IsDir()
	if !dir && !w.o.Filter.Match(p) || dir && w.o.Filter.skips(p) || r.ignored(p, dir) {
		return nothing
	}
	if runtime.GOOS == "windows" { // the listing has it, so it costs nothing
		fi, err := d.Info()
		if err != nil {
			return nothing
		}
		switch {
		case files.Online(fi):
			w.r.Online++
			return nothing
		case !dir && files.Plain(fi):
			return aFile
		}
	}
	switch {
	case dir:
		return aFolder
	case m.IsRegular():
		return aFile
	case isLink(m):
		w.r.Links++
	}
	return nothing
}

// rulesIn is the rules for what is in a folder that was not walked to, and
// whether the folder is one that a walk goes through. known keeps what was
// found out, nil for a folder that isn't.
func (w *walker) rulesIn(rel string, top *rules, known map[string]*level) *level {
	if l, ok := known[rel]; ok {
		return l
	}
	r := top
	var l *level
	if rel != "" {
		up, name := "", rel
		if i := strings.LastIndexByte(rel, '/'); i >= 0 {
			up, name = rel[:i], rel[i+1:]
		}
		above := w.rulesIn(up, top, known)
		if above != nil {
			fi, err := os.Lstat(w.abs(rel))
			if err == nil && fi.Name() == name && w.kind(rel, fs.FileInfoToDirEntry(fi), above.r) == aFolder {
				r = above.r
				l = &level{}
			}
		}
		if l == nil {
			known[rel] = nil
			return nil
		}
	} else {
		l = &level{}
	}
	if !w.o.Ignored {
		dir := w.abs(rel)
		_, err := os.Lstat(filepath.Join(dir, ".git"))
		r = r.into(dir, rel, err == nil, true)
	}
	l.r = r
	known[rel] = l
	return l
}

type level struct{ r *rules }
