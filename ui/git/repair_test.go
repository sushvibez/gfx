package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestRepair renames a repository with one worktree beside it and one inside.
func TestRepair(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	main, now := filepath.Join(root, "main"), filepath.Join(root, "other")
	beside := filepath.Join(root, "beside")
	run := func(dir string, args ...string) {
		t.Helper()
		if _, err := (Repo{Dir: dir}).Run("", args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if err := os.Mkdir(main, 0o755); err != nil {
		t.Fatal(err)
	}
	if l, self := Linked(main); l != nil || self {
		t.Error("a folder without a repository has worktrees")
	}
	if err := (Repo{Dir: main}).Init(); err != nil {
		t.Fatal(err)
	}
	run(main, "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "--allow-empty", "-m", "one")
	run(main, "worktree", "add", "-q", beside)
	run(main, "worktree", "add", "-q", filepath.Join(main, "in", "it"))
	if l, self := Linked(main); len(l) != 2 || self {
		t.Fatalf("%q, %v", l, self)
	}
	if l, self := Linked(beside); l != nil || !self {
		t.Fatalf("the worktree: %q, %v", l, self)
	}
	if err := os.Rename(main, now); err != nil {
		t.Fatal(err)
	}
	if _, err := (Repo{Dir: beside}).Run("", "status"); err == nil {
		t.Fatal("nothing is broken, so nothing is tested")
	}
	if err := (Repo{Dir: now}).Repair([]string{beside, filepath.Join(now, "in", "it")}); err != nil {
		t.Fatal(err)
	}
	run(beside, "status")
	run(filepath.Join(now, "in", "it"), "status")

	// The worktree is what moves.
	again := filepath.Join(root, "again")
	if err := os.Rename(beside, again); err != nil {
		t.Fatal(err)
	}
	if err := (Repo{Dir: again}).Repair(nil); err != nil {
		t.Fatal(err)
	}
	list, err := Repo{Dir: now}.Worktrees()
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range list {
		if w.Prunable {
			t.Errorf("%s is not found", w.Path)
		}
	}
}
