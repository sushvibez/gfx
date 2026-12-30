package folder

import (
	"context"
	"os"
	"strings"

	"github.com/sushvibez/gfx/core/files"
)

// RepoLimits bound a search for repositories, which are what the search ends
// at if they are 0.
type RepoLimits struct {
	Depth   int // how deep a repository may lie: 1 is right in the folder. 5
	Folders int // how many folders are read: 20000
	Found   int // how many repositories: 64

	// Skip says which folders are not even listed, beside those that never
	// are; nil for no more.
	Skip func(dir string) bool
}

func (l RepoLimits) filled() RepoLimits {
	set := func(n *int, usual int) {
		if *n <= 0 {
			*n = usual
		}
	}
	set(&l.Depth, 5)
	set(&l.Folders, 20_000)
	set(&l.Found, 64)
	return l
}

// heavy are folders full of what others made, by the names that tools give
// them.
var heavy = map[string]bool{"node_modules": true, "bower_components": true, "__pycache__": true, "site-packages": true, "venv": true}

// Repos looks for Git repositories below a folder, the nearest first, by their
// .git; is says whether a folder with one is a repository, nil that all are.
// It does not go into what Git is told to ignore, into folders whose name
// begins with a dot or is that of a store of packages, through links, or into
// folders that are not on this PC. limited says that it ended at a limit but
// for the depth. The search has a thread of its own with less priority.
func Repos(ctx context.Context, root string, l RepoLimits, is func(dir string) bool) (found []string, limited bool, err error) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		files.Quietly()
		found, limited, err = repos(ctx, root, l.filled(), is)
	}()
	<-done
	return found, limited, err
}

func repos(ctx context.Context, root string, l RepoLimits, is func(dir string) bool) (found []string, limited bool, err error) {
	w := newWalker(root, Options{})
	top, err := w.top()
	if err != nil {
		return nil, false, err
	}
	type place struct {
		rel   string
		r     *rules
		depth int
	}
	next := []place{{"", top, 0}}
	for read := 0; len(next) > 0; read++ {
		if err := ctx.Err(); err != nil {
			return found, true, err
		}
		if read == l.Folders {
			return found, true, nil
		}
		at := next[0]
		next = next[1:]
		dir := w.abs(at.rel)
		list, err := os.ReadDir(dir)
		if err != nil {
			if at.rel == "" {
				return nil, false, err
			}
			continue
		}
		git, ignore := false, false
		for _, d := range list {
			git = git || isGit(d.Name())
			ignore = ignore || d.Name() == ".gitignore"
		}
		if git = git && (is == nil || is(dir)); git && at.rel != "" {
			if len(found) == l.Found {
				return found, true, nil
			}
			found = append(found, dir)
		}
		if at.depth == l.Depth {
			continue
		}
		r := at.r.into(dir, at.rel, git, ignore)
		for _, d := range list {
			if !d.IsDir() || strings.HasPrefix(d.Name(), ".") || heavy[strings.ToLower(d.Name())] {
				continue
			}
			p := d.Name()
			if at.rel != "" {
				p = at.rel + "/" + p
			}
			if w.kind(p, d, r) == aFolder && (l.Skip == nil || !l.Skip(w.abs(p))) {
				next = append(next, place{p, r, at.depth + 1})
			}
		}
	}
	return found, false, nil
}
