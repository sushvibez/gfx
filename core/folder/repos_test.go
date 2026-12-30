package folder

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestRepos(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "loose.txt", "b/.git/HEAD", "a/part/.git/HEAD", "a/part/in/.git/HEAD", "sub/.git=gitdir: ../elsewhere", "deep/2/3/4/5/.git/HEAD",
		"deep/2/3/4/5/6/.git/HEAD", ".hidden/x/.git/HEAD", "node_modules/x/.git/HEAD", "b/.gitignore=out/\n", "b/out/x/.git/HEAD", "no/.git/x")
	look := func(l RepoLimits) (out []string, limited bool) {
		t.Helper()
		found, limited, err := Repos(context.Background(), dir, l, func(d string) bool { return filepath.Base(d) != "no" })
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range found {
			rel, _ := filepath.Rel(dir, f)
			out = append(out, filepath.ToSlash(rel))
		}
		return out, limited
	}
	if got, limited := look(RepoLimits{}); limited || !slices.Equal(got, []string{"b", "sub", "a/part", "a/part/in", "deep/2/3/4/5"}) {
		t.Errorf("%q %v", got, limited)
	}
	if got, limited := look(RepoLimits{Found: 2}); !limited || !slices.Equal(got, []string{"b", "sub"}) {
		t.Errorf("two: %q %v", got, limited)
	}
	if got, limited := look(RepoLimits{Folders: 3}); !limited || !slices.Equal(got, []string{"b"}) {
		t.Errorf("three folders: %q %v", got, limited)
	}
	if got, _ := look(RepoLimits{Skip: func(d string) bool { return filepath.Base(d) == "a" }}); !slices.Equal(got, []string{"b", "sub", "deep/2/3/4/5"}) {
		t.Errorf("without a: %q", got)
	}
	if got, _ := look(RepoLimits{Depth: 1}); !slices.Equal(got, []string{"b", "sub"}) {
		t.Errorf("depth 1: %q", got)
	}

	// A link is not followed, and the folder itself is not among them.
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(dir, "b"), filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
	}
	tree(t, dir, ".git/HEAD", ".gitignore=/a/\n")
	if got, _ := look(RepoLimits{}); !slices.Equal(got, []string{"b", "sub", "deep/2/3/4/5"}) {
		t.Errorf("in a repository: %q", got)
	}
	if _, _, err := Repos(context.Background(), filepath.Join(dir, "none"), RepoLimits{}, nil); err == nil {
		t.Error("a folder that is not there")
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, _, err := Repos(ctx, dir, RepoLimits{}, nil); err == nil {
		t.Error("stopped")
	}
}
