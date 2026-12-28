//go:build linux || windows

package git

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// trap is a repository with two commits and a changed file. marker is made
// by touch, a command for the repository's settings.
func trap(t *testing.T) (dir, marker, touch string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	at := t.TempDir()
	dir, marker = filepath.Join(at, "p"), filepath.Join(at, "ran")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	asks(t, dir, "init", "-q", "-b", "main")
	asks(t, dir, "config", "user.name", "Some One")
	asks(t, dir, "config", "user.email", "one@example.com")
	put(t, filepath.Join(dir, ".gitattributes"), "*.txt filter=own diff=own\n")
	put(t, filepath.Join(dir, "a.txt"), "one\n")
	asks(t, dir, "add", ".")
	asks(t, dir, "commit", "-qm", "One")
	put(t, filepath.Join(dir, "a.txt"), "two\n")
	asks(t, dir, "commit", "-qam", "Two")
	put(t, filepath.Join(dir, "a.txt"), "six\n") // as long as before: git has to read it
	return dir, marker, "touch '" + filepath.ToSlash(marker) + "'"
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func ran(marker string) bool {
	_, err := os.Stat(marker)
	_ = os.Remove(marker)
	return err == nil
}

// everythingAsked uses all that reads a repository.
func everythingAsked(r Repo) error {
	refs, err := r.Refs()
	if err != nil {
		return err
	}
	all, err := r.Log(Query{Tips: refs.Tips()}, 0, 10)
	if err != nil {
		return err
	}
	for _, q := range []Query{{Text: "Two"}, {Path: "a.txt"}, {Author: "One"}} {
		q.Tips = refs.Tips()
		if _, err := r.Log(q, 0, 10); err != nil {
			return err
		}
	}
	for _, c := range all {
		if _, err := r.Detail(c.Hash); err != nil {
			return err
		}
		if _, err := r.Diff(Spec{Which: OfCommit, Hash: c.Hash, Path: "a.txt"}); err != nil {
			return err
		}
	}
	for _, w := range []Which{Staged, Changed} {
		if _, err := r.Diff(Spec{Which: w, Path: "a.txt"}); err != nil {
			return err
		}
	}
	if _, err := r.Worktrees(); err != nil {
		return err
	}
	if _, err := r.Top(); err != nil {
		return err
	}
	_, err = r.Run("", "status", "--porcelain=v2", "--branch", "-z", "--ignore-submodules=dirty")
	return err
}

// TestOwnPrograms: filters that a repository names itself are not run, nor is
// anything asked, until they are allowed, and others not even then.
func TestOwnPrograms(t *testing.T) {
	for _, kind := range []string{"clean", "process"} {
		t.Run(kind, func(t *testing.T) {
			dir, marker, touch := trap(t)
			r := Repo{dir}
			if err := everythingAsked(r); err != nil {
				t.Fatal("an ordinary repository: ", err)
			}
			asks(t, dir, "config", "Filter.own."+kind, touch+" && cat")
			err := everythingAsked(r)
			var own *ProgramsError
			if !errors.As(err, &own) || len(own.Programs) != 1 || own.Programs[0] != (Program{"filter.own." + kind, touch + " && cat"}) {
				t.Fatalf("%v, %+v", err, own)
			}
			if ran(marker) {
				t.Error("it was started unasked")
			}
			if _, err := (Repo{filepath.Join(dir, ".git")}).Refs(); !errors.As(err, &own) {
				t.Error("from inside: ", err)
			}

			Allow(dir, own.Programs)
			err = everythingAsked(r)
			if kind == "clean" && err != nil {
				t.Error("allowed: ", err)
			}
			if !ran(marker) {
				t.Error("the trap is none: git does not start it")
			}
			asks(t, dir, "config", "filter.other.clean", touch)
			if err := everythingAsked(r); !errors.As(err, &own) || len(own.Programs) != 2 || ran(marker) {
				t.Errorf("another one: %v, %+v", err, own)
			}
			asks(t, dir, "config", "--unset", "filter.other.clean")
			asks(t, dir, "config", "--unset", "filter.own."+kind)
			Allow(dir, nil)
			if err := everythingAsked(r); err != nil {
				t.Error("without them again: ", err)
			}
		})
	}
}

// TestOwnProgramsWriting: what writes to a repository goes by them too.
func TestOwnProgramsWriting(t *testing.T) {
	dir, marker, touch := trap(t)
	asks(t, dir, "config", "filter.own.clean", touch+" && cat")
	r, own := Repo{Dir: dir}, new(ProgramsError)
	if err := r.Repair(nil); !errors.As(err, &own) {
		t.Errorf("Repair: %v", err)
	}
	if err := r.Init(); !errors.As(err, &own) {
		t.Errorf("Init in the repository: %v", err)
	}
	// A new one inside has no such settings.
	in := filepath.Join(dir, "in")
	if err := os.Mkdir(in, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := (Repo{Dir: in}).Init(); err != nil {
		t.Errorf("Init inside it: %v", err)
	}
	if ran(marker) {
		t.Error("the program ran")
	}
	Allow(dir, own.Programs)
	if err := errors.Join(r.Repair(nil), r.Init()); err != nil {
		t.Errorf("allowed: %v", err)
	}
}

// TestOwnProgramsElsewhere: settings that lie in other files than .git/config.
func TestOwnProgramsElsewhere(t *testing.T) {
	var own *ProgramsError
	t.Run("included", func(t *testing.T) {
		dir, marker, touch := trap(t)
		r := Repo{dir}
		put(t, filepath.Join(dir, "more"), "")
		asks(t, dir, "config", "include.path", "../more")
		if err := everythingAsked(r); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(dir, "more"), "[filter \"own\"]\n\tclean = \""+touch+" && cat\"\n")
		if err := everythingAsked(r); !errors.As(err, &own) || ran(marker) {
			t.Error("not refused: ", err)
		}
	})
	t.Run("of a worktree", func(t *testing.T) {
		dir, marker, touch := trap(t)
		two := filepath.Join(filepath.Dir(dir), "two")
		asks(t, dir, "worktree", "add", "-q", two, "-b", "two")
		put(t, filepath.Join(two, "a.txt"), "six\n")
		if err := everythingAsked(Repo{two}); err != nil {
			t.Fatal(err)
		}
		asks(t, dir, "config", "extensions.worktreeConfig", "true")
		if err := everythingAsked(Repo{two}); err != nil {
			t.Fatal(err)
		}
		asks(t, two, "config", "--worktree", "filter.own.clean", touch+" && cat")
		if err := everythingAsked(Repo{two}); !errors.As(err, &own) || ran(marker) {
			t.Error("not refused: ", err)
		}
		asks(t, two, "config", "--worktree", "--unset", "filter.own.clean")
		asks(t, dir, "config", "filter.own.clean", touch+" && cat")
		if err := everythingAsked(Repo{two}); !errors.As(err, &own) || ran(marker) {
			t.Error("the repository's, from the worktree: ", err)
		}
	})
	t.Run("of a submodule", func(t *testing.T) {
		part, marker, touch := trap(t)
		dir := filepath.Join(filepath.Dir(part), "whole")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		asks(t, dir, "init", "-q")
		c := exec.Command("git", "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", "../p", "in")
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		in := filepath.Join(dir, "in")
		asks(t, in, "config", "filter.own.clean", touch+" && cat")
		put(t, filepath.Join(in, "a.txt"), "six\n")
		r := Repo{dir}
		if _, err := r.Run("", "status", "--porcelain=v2", "-z", "--ignore-submodules=dirty"); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Diff(Spec{Which: Changed, Path: "in"}); err != nil {
			t.Fatal(err)
		}
		if ran(marker) {
			t.Error("a filter of the submodule was started")
		}
		asks(t, dir, "status", "--porcelain")
		if !ran(marker) {
			t.Error("the trap is none: git does not start it")
		}
	})
	t.Run("the user's own", func(t *testing.T) {
		dir, marker, touch := trap(t)
		mine := filepath.Join(filepath.Dir(dir), "mine")
		put(t, mine, "[filter \"own\"]\n\tclean = \""+touch+" && cat\"\n")
		t.Setenv("GIT_CONFIG_GLOBAL", mine)
		if err := everythingAsked(Repo{dir}); err != nil || !ran(marker) {
			t.Error("asked about, or not run: ", err)
		}
	})
}

// TestOtherSettings: what else a repository can name is never started, so
// nobody is asked about it.
func TestOtherSettings(t *testing.T) {
	dir, marker, touch := trap(t)
	hooks := filepath.Join(filepath.Dir(dir), "hooks")
	if err := os.Mkdir(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"post-index-change", "reference-transaction", "post-checkout"} {
		for _, at := range []string{hooks, filepath.Join(dir, ".git", "hooks")} {
			if err := os.MkdirAll(at, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(at, h), []byte("#!/bin/sh\n"+touch+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	for k, v := range map[string]string{
		"core.fsmonitor": touch, "core.hooksPath": filepath.ToSlash(hooks), "core.pager": touch, "pager.log": touch, "pager.diff": touch, "core.editor": touch,
		"core.askPass": touch, "core.sshCommand": touch, "core.gitProxy": touch, "credential.helper": "!" + touch, "gpg.program": touch, "log.showSignature": "true",
		"diff.external": touch, "diff.own.command": touch, "diff.own.textconv": touch, "interactive.diffFilter": touch,
		"merge.own.driver": touch, "filter.own.smudge": touch, "alias.status": "!" + touch, "alias.log": "!" + touch,
		"remote.origin.url": "ext::sh -c " + "\"" + touch + "\"", "remote.origin.promisor": "true", "remote.origin.uploadpack": touch,
		"protocol.allow": "always", "protocol.ext.allow": "always", "extensions.partialClone": "origin", "core.repositoryFormatVersion": "1",
	} {
		asks(t, dir, "config", k, v)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "a.txt"), future, future); err != nil {
		t.Fatal(err)
	}
	ran(marker)
	r := Repo{dir}
	if err := everythingAsked(r); err != nil {
		t.Error(err)
	}
	if ran(marker) {
		t.Error("something was started")
	}
	// An object that is missing is not fetched.
	if _, err := r.Detail("0123456789012345678901234567890123456789"); err == nil {
		t.Error("it knows a commit that is not there")
	}
	if ran(marker) {
		t.Error("something was started to fetch an object")
	}
	c := exec.Command("git", "status")
	c.Dir = dir
	_ = c.Run()
	if !ran(marker) {
		t.Error("the trap is none: git does not start fsmonitor")
	}
}
