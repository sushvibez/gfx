//go:build linux || windows

package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// place is a repository to change, with one commit of a.txt and b.txt.
func place(t *testing.T) (r Repo, git func(args ...string) string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	r = Repo{filepath.Join(t.TempDir(), "p")}
	if err := os.Mkdir(r.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	git = func(args ...string) string { t.Helper(); return strings.TrimSpace(asks(t, r.Dir, args...)) }
	git("init", "-q", "-b", "main")
	git("config", "user.name", "Some One")
	git("config", "user.email", "one@example.com")
	r.put(t, "a.txt", "one\n")
	r.put(t, "b.txt", "one\n")
	git("add", ".")
	git("commit", "-qm", "One")
	return r, git
}

// plain runs git now and with every transport.
func plain(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func (r Repo) put(t *testing.T, name, text string) {
	t.Helper()
	p := filepath.Join(r.Dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, p, text)
}

func (r Repo) has(t *testing.T, name, want string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Dir, name))
	if got := strings.ReplaceAll(string(b), "\r\n", "\n"); err != nil || got != want {
		t.Errorf("%s has %q, %v; want %q", name, got, err, want)
	}
}

func (r Repo) work(t *testing.T) Work {
	t.Helper()
	w, err := r.Work()
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func (r Repo) ref(t *testing.T, name string) Ref {
	t.Helper()
	all, err := r.Refs()
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range all.List {
		if x.Name == name {
			return x
		}
	}
	t.Fatalf("no %s", name)
	return Ref{}
}

func names(l []Change) string {
	var out []string
	for _, x := range l {
		out = append(out, string(x.Status)+" "+x.Path)
	}
	return strings.Join(out, ", ")
}

// TestCommit: only what was chosen is in the commit, and one that fails
// leaves the index as it was.
func TestCommit(t *testing.T) {
	r, git := place(t)
	r.put(t, "a.txt", "two\n")
	r.put(t, "b.txt", "two\n")
	r.put(t, "new one/ü [x].txt", "new\n")
	r.put(t, "other.txt", "new\n")
	git("add", "b.txt")
	w := r.work(t)
	if names(w.Staged) != "M b.txt" || names(w.Files) != "M a.txt, M b.txt, ? new one/ü [x].txt, ? other.txt" {
		t.Fatalf("staged %s, in all %s", names(w.Staged), names(w.Files))
	}
	before := git("status", "--porcelain", "-uall")

	// A hook that says no.
	hook := filepath.Join(r.Dir, ".git", "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho not today >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	refused := new(ProgramsError)
	if err := r.Commit(w, "Two", []string{"a.txt"}); !errors.As(err, &refused) || len(refused.Programs) != 1 || refused.Programs[0].Setting != "hook pre-commit" {
		t.Fatalf("a hook that was not allowed: %v", err)
	}
	Allow(r.Dir, refused.Programs)
	if err := r.Commit(w, "Two", []string{"a.txt", "new one/ü [x].txt"}); err == nil || !strings.Contains(err.Error(), "not today") {
		t.Fatalf("the hook: %v", err)
	}
	if now := git("status", "--porcelain", "-uall"); now != before {
		t.Errorf("after a commit that failed:\n%s\nbefore:\n%s", now, before)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}

	if err := r.Commit(w, "# Two\n\nWith more.\n", []string{"a.txt", "new one/ü [x].txt"}); err != nil {
		t.Fatal(err)
	}
	if got := git("-c", "core.quotePath=false", "show", "--format=%B", "--name-status", "HEAD"); got != "# Two\n\nWith more.\n\n\nM\ta.txt\nA\tnew one/ü [x].txt" {
		t.Errorf("the commit: %q", got)
	}
	if err := r.Commit(w, "Again", nil); !errors.Is(err, ErrMoved) {
		t.Errorf("an old plan: %v", err)
	}
	w = r.work(t)
	if names(w.Staged) != "M b.txt" || names(w.Files) != "M b.txt, ? other.txt" {
		t.Errorf("left: staged %s, in all %s", names(w.Staged), names(w.Files))
	}
	git("add", "other.txt")
	if err := r.Commit(w, "Staged", nil); !errors.Is(err, ErrMoved) {
		t.Errorf("another index: %v", err)
	}
	r.put(t, "b.txt", "three\n")
	if err := r.Commit(r.work(t), "Staged", nil); err != nil {
		t.Fatal(err)
	}
	if git("show", "HEAD:b.txt") != "two" || git("show", "HEAD:other.txt") != "new" {
		t.Error("what was staged is not what is in the commit")
	}
	r.has(t, "b.txt", "three\n")

	// A file that is gone, and one taken out of the index only.
	if err := os.Remove(filepath.Join(r.Dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	git("rm", "-q", "--cached", "other.txt")
	if w = r.work(t); names(w.Files) != "D a.txt, M b.txt, M other.txt" {
		t.Errorf("files: %s", names(w.Files))
	}
	if err := r.Commit(w, "Gone", []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if got := git("ls-tree", "-r", "--name-only", "HEAD", "a.txt", "other.txt"); got != "other.txt" {
		t.Errorf("files in the commit: %q", got)
	}

	git("config", "user.useConfigOnly", "true")
	git("config", "--unset", "user.email")
	if err := r.Commit(r.work(t), "Who", []string{"b.txt"}); !errors.Is(err, ErrWho) {
		t.Errorf("no name: %v", err)
	}
	put(t, filepath.Join(r.Dir, ".git", "index.lock"), "")
	git("config", "user.email", "one@example.com")
	if err := r.Commit(r.work(t), "Busy", []string{"b.txt"}); !errors.Is(err, ErrBusy) {
		t.Errorf("locked: %v", err)
	}
}

// TestPush: a new branch, its commits, and a remote that has others, which are
// never thrown away.
func TestPush(t *testing.T) {
	r, git := place(t)
	ctx := context.Background()
	if _, err := r.PlanPush(); err == nil {
		t.Error("there is nowhere to push to")
	}
	there := filepath.Join(filepath.Dir(r.Dir), "there.git")
	git("init", "-q", "-b", "main", "--bare", there)
	git("remote", "add", "origin", there)
	git("tag", "-am", "x", "v1")
	git("config", "push.followTags", "true")
	git("config", "remote.origin.mirror", "true")
	p, err := r.PlanPush()
	if err != nil || !p.New || !p.Follow || p.N != 1 || p.To != "main" || len(p.Address) != 1 {
		t.Fatalf("%+v, %v", p, err)
	}
	if err := r.Push(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got := git("-C", there, "for-each-ref", "--format=%(refname)"); got != "refs/heads/main" {
		t.Errorf("sent: %s", got)
	}
	if x := r.ref(t, "main"); x.Upstream != "origin/main" {
		t.Errorf("follows %q", x.Upstream)
	}
	if p, err = r.PlanPush(); err != nil || p.New || p.Follow || p.N != 0 || p.Behind != 0 {
		t.Errorf("nothing to send: %+v, %v", p, err)
	}

	// Somebody else pushes, and this one does not know.
	other := filepath.Join(filepath.Dir(r.Dir), "other")
	plain(t, r.Dir, "clone", "-q", there, other)
	put(t, filepath.Join(other, "c.txt"), "theirs\n")
	git("-C", other, "add", ".")
	git("-C", other, "-c", "user.name=O", "-c", "user.email=o@example.com", "commit", "-qm", "Theirs")
	plain(t, other, "push", "-q")
	theirs := git("-C", there, "rev-parse", "main")
	r.put(t, "a.txt", "mine\n")
	git("commit", "-qam", "Mine")
	git("config", "--replace-all", "remote.origin.push", "+refs/heads/*:refs/heads/*")
	if p, err = r.PlanPush(); err != nil || p.N != 1 || p.Commits[0].Subject != "Mine" {
		t.Fatalf("%+v, %v", p, err)
	}
	if err := r.Push(ctx, p); !errors.Is(err, ErrBehind) {
		t.Errorf("their commit: %v", err)
	}
	if git("-C", there, "rev-parse", "main") != theirs {
		t.Fatal("their commit is gone")
	}

	if err := r.Fetch(ctx, "origin"); err != nil {
		t.Fatal(err)
	}
	if p, err = r.PlanPush(); err != nil || p.Behind != 1 {
		t.Errorf("behind: %+v, %v", p, err)
	}
	old := p
	git("commit", "-q", "--allow-empty", "-m", "Another")
	if err := r.Push(ctx, old); !errors.Is(err, ErrMoved) {
		t.Errorf("an old plan: %v", err)
	}
	// A remote whose settings would write over branches here.
	mine := git("rev-parse", "main")
	git("config", "--replace-all", "remote.origin.fetch", "+refs/heads/*:refs/heads/*")
	if err := r.Fetch(ctx, "origin"); err == nil || git("rev-parse", "main") != mine {
		t.Errorf("a fetch into one's own branches: %v", err)
	}
}

func TestWithoutUser(t *testing.T) {
	for in, want := range map[string]string{
		"https://me:secret@example.com/x.git":                                        "https://example.com/x.git",
		"unable to access 'https://t0k@example.com/x': no\nssh://git@h/y@z https://": "unable to access 'https://example.com/x': no\nssh://h/y@z https://",
		"git@example.com:x.git":                                                      "git@example.com:x.git",
	} {
		if got := withoutUser(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// TestMerge: what a plan says is what happens; work that is in no commit, and
// files that Git ignores, are never written over; a conflict is told
// beforehand and nothing is begun.
func TestMerge(t *testing.T) {
	r, git := place(t)
	git("switch", "-qc", "side")
	r.put(t, "b.txt", "side\n")
	r.put(t, "secret.txt", "from the side\n")
	git("add", ".")
	git("commit", "-qm", "Side")
	git("switch", "-q", "main")

	// Forward, with other work in the folder.
	r.put(t, "a.txt", "mine\n")
	m, err := r.PlanMerge(r.ref(t, "side"))
	if err != nil || !m.Forward || m.N != 1 || names(m.Files) != "M b.txt, A secret.txt" || m.Trouble.Any() {
		t.Fatalf("%+v, %v", m, err)
	}
	// An ignored file is where one would go.
	put(t, filepath.Join(r.Dir, ".git", "info", "exclude"), "secret.txt\n")
	r.put(t, "secret.txt", "only here\n")
	bad, err := r.PlanMerge(r.ref(t, "side"))
	if err != nil || strings.Join(bad.InWay, ",") != "secret.txt" {
		t.Fatalf("%+v, %v", bad, err)
	}
	if r.Merge(bad) == nil || r.Merge(m) == nil { // m does not know of it: Git refuses
		t.Error("merged over an ignored file")
	}
	r.has(t, "secret.txt", "only here\n")
	if err := os.Remove(filepath.Join(r.Dir, "secret.txt")); err != nil {
		t.Fatal(err)
	}
	r.put(t, "b.txt", "mine\n")
	if bad, err = r.PlanMerge(r.ref(t, "side")); err != nil || strings.Join(bad.Mine, ",") != "b.txt" {
		t.Fatalf("%+v, %v", bad, err)
	}
	if r.Merge(m) == nil {
		t.Error("merged over a change")
	}
	r.has(t, "b.txt", "mine\n")
	r.put(t, "b.txt", "one\n")
	git("config", "branch.main.mergeOptions", "--squash")
	git("config", "merge.autoStash", "true")
	if err := r.Merge(m); err != nil {
		t.Fatal(err)
	}
	r.has(t, "a.txt", "mine\n")
	r.has(t, "b.txt", "side\n")
	if git("rev-parse", "HEAD") != git("rev-parse", "side") {
		t.Error("not forward")
	}
	if m, err = r.PlanMerge(r.ref(t, "side")); err != nil || m.N != 0 {
		t.Errorf("merged already: %+v, %v", m, err)
	}

	// A merge commit.
	git("commit", "-qam", "Mine")
	git("switch", "-q", "side")
	r.put(t, "c.txt", "side\n")
	git("add", ".")
	git("commit", "-qm", "More")
	git("switch", "-q", "main")
	r.put(t, "b.txt", "changed\n")
	if m, err = r.PlanMerge(r.ref(t, "side")); err != nil || m.Forward || names(m.Files) != "A c.txt" || m.Trouble.Any() {
		t.Fatalf("%+v, %v", m, err)
	}
	git("add", "b.txt")
	if bad, err = r.PlanMerge(r.ref(t, "side")); err != nil || !bad.Staged || r.Merge(bad) == nil {
		t.Errorf("with something staged: %+v, %v", bad, err)
	}
	git("reset", "-q")
	if err := r.Merge(m); err != nil {
		t.Fatal(err)
	}
	r.has(t, "b.txt", "changed\n")
	if got := git("log", "-1", "--format=%s|%P"); got != "Merge side into main|"+m.Hash+" "+m.Theirs {
		t.Errorf("the merge: %s", got)
	}

	// A conflict.
	git("commit", "-qam", "Here")
	git("switch", "-q", "side")
	r.put(t, "b.txt", "there\n")
	git("commit", "-qam", "There")
	git("switch", "-q", "main")
	was := git("rev-parse", "HEAD")
	if m, err = r.PlanMerge(r.ref(t, "side")); err != nil || strings.Join(m.Conflicts, ",") != "b.txt" {
		t.Fatalf("%+v, %v", m, err)
	}
	if r.Merge(m) == nil {
		t.Error("merged with a conflict")
	}
	m.Conflicts = nil // as if the plan had been wrong
	if r.Merge(m) == nil {
		t.Error("merged with a conflict that the plan does not have")
	}
	if a, err := r.At(); err != nil || a.Doing != "" || a.Hash != was || git("status", "--porcelain") != "" {
		t.Errorf("a merge was left behind: %+v, %v", a, err)
	}
	if out, _ := exec.Command("git", "-C", r.Dir, "-c", "branch.main.mergeOptions=", "merge", "-q", "side").CombinedOutput(); len(out) == 0 {
		t.Log("git said nothing of the conflict")
	}
	if w := r.work(t); w.Doing != "merge" || strings.Join(w.Conflicts, ",") != "b.txt" {
		t.Errorf("a merge under way: %+v", w)
	}
}

// TestSwitch: changes come along, and nothing is written over.
func TestSwitch(t *testing.T) {
	r, git := place(t)
	git("switch", "-qc", "side")
	r.put(t, "b.txt", "side\n")
	r.put(t, "dir/new.txt", "side\n")
	git("add", ".")
	git("commit", "-qm", "Side")
	git("switch", "-q", "main")
	r.put(t, "a.txt", "mine\n")
	p, err := r.PlanSwitch(r.ref(t, "side"))
	if err != nil || p.Trouble.Any() || names(p.Mine) != "M a.txt" || names(p.Files) != "M b.txt, A dir/new.txt" {
		t.Fatalf("%+v, %v", p, err)
	}
	put(t, filepath.Join(r.Dir, ".git", "info", "exclude"), "new.txt\ndir\n")
	for _, name := range []string{"dir/new.txt", "dir"} { // the file, and a file where its folder goes
		if err := os.RemoveAll(filepath.Join(r.Dir, "dir")); err != nil {
			t.Fatal(err)
		}
		r.put(t, name, "only here\n")
		bad, err := r.PlanSwitch(r.ref(t, "side"))
		if err != nil || strings.Join(bad.InWay, ",") != name || r.Switch(bad) == nil {
			t.Errorf("in the way: %+v, %v", bad, err)
		}
		if r.Switch(p) == nil {
			t.Errorf("Git switched over %s", name)
		}
		r.has(t, name, "only here\n")
	}
	if err := os.RemoveAll(filepath.Join(r.Dir, "dir")); err != nil {
		t.Fatal(err)
	}
	r.put(t, "b.txt", "mine\n")
	if bad, err := r.PlanSwitch(r.ref(t, "side")); err != nil || strings.Join(bad.Mine2(), ",") != "b.txt" {
		t.Errorf("%+v, %v", bad, err)
	}
	r.put(t, "b.txt", "one\n")
	if err := r.Switch(p); err != nil {
		t.Fatal(err)
	}
	r.has(t, "a.txt", "mine\n")
	r.has(t, "b.txt", "side\n")

	// Names.
	for name, ok := range map[string]bool{"fine/x": true, "main": false, "": false, "a b": false, "-x": false, "@{-1}": false, "x..y": false} {
		if why := r.BadName(name); (why == "") != ok {
			t.Errorf("%q: %q", name, why)
		}
	}
	if err := r.NewBranch("here", ""); err != nil || git("branch", "--show-current") != "here" {
		t.Errorf("a new branch: %v", err)
	}
	if err := r.NewBranch("there", git("rev-parse", "main")); err != nil || git("branch", "--show-current") != "here" || git("rev-parse", "there") != git("rev-parse", "main") {
		t.Errorf("a new branch elsewhere: %v", err)
	}
	r.has(t, "a.txt", "mine\n")

	// Deleting: only when another has it all.
	d, err := r.PlanDelete(r.ref(t, "there"))
	if err != nil || d.N != 0 || d.Base != "here" {
		t.Fatalf("%+v, %v", d, err)
	}
	old := d
	if err := r.Delete(d, false); err != nil {
		t.Error(err)
	}
	if err := r.Delete(old, true); !errors.Is(err, ErrMoved) {
		t.Errorf("deleted twice: %v", err)
	}
	git("switch", "-q", "main")
	git("branch", "-D", "here") // it has the commit of "side" too
	// One whose commit another branch has too, though not the one here.
	git("branch", "other", "side")
	other := r.ref(t, "other")
	if d, err = r.PlanDelete(other); err != nil || d.N != 1 || d.NAlone != 0 {
		t.Fatalf("%+v, %v", d, err)
	}
	if err := r.Delete(d, false); err != nil || git("branch", "--list", "other") != "" {
		t.Errorf("another branch has its commit: %v", err)
	}
	// The other one goes between the question and the answer.
	git("branch", "other", "side")
	if d, err = r.PlanDelete(r.ref(t, "side")); err != nil || d.NAlone != 0 {
		t.Fatalf("%+v, %v", d, err)
	}
	git("branch", "-D", "other")
	if err := r.Delete(d, false); !errors.Is(err, ErrMoved) {
		t.Errorf("nobody else has its commit any more: %v", err)
	}
	// Nobody else has it, and a stash does not count.
	git("update-ref", "refs/stash", "side")
	if d, err = r.PlanDelete(r.ref(t, "side")); err != nil || d.N != 1 || d.NAlone != 1 || d.Alone[0].Subject != "Side" || r.Delete(d, false) == nil {
		t.Errorf("%+v, %v", d, err)
	}
	git("update-ref", "-d", "refs/stash")
	lied := d
	lied.N, lied.NAlone = 0, 0
	if r.Delete(lied, true) == nil {
		t.Error("Git deleted a branch with commits of its own")
	}
	lied.N = 1
	if err := r.Delete(lied, true); !errors.Is(err, ErrMoved) {
		t.Errorf("more would be lost than was said: %v", err)
	}
	if err := r.Delete(d, true); err != nil || git("branch", "--list", "side") != "" {
		t.Errorf("after a yes: %v", err)
	}
	git("branch", "side", d.Hash) // the way back

	// One of a remote, and commits on no branch.
	plain(t, r.Dir, "clone", "-q", "--bare", r.Dir, r.Dir+".git")
	git("branch", "-D", "side")
	git("remote", "add", "far/away", r.Dir+".git")
	if err := r.Fetch(context.Background(), "far/away"); err != nil {
		t.Fatal(err)
	}
	if p, err = r.PlanSwitch(r.ref(t, "far/away/side")); err != nil || !p.Make || p.To != "side" {
		t.Fatalf("%+v, %v", p, err)
	}
	if err := r.Switch(p); err != nil || r.ref(t, "side").Upstream != "far/away/side" {
		t.Errorf("a remote's: %v", err)
	}
	if _, err := r.PlanSwitch(r.ref(t, "far/away/side")); err == nil {
		t.Error("made a branch that is there")
	}
	git("switch", "-q", "--detach")
	git("commit", "-q", "--allow-empty", "-m", "Loose")
	if p, err = r.PlanSwitch(r.ref(t, "main")); err != nil || p.Loose != 1 || r.Switch(p) == nil {
		t.Errorf("commits on no branch: %+v, %v", p, err)
	}
}

// Mine2 are the changes that would be written over.
func (p Switch) Mine2() []string { return p.Trouble.Mine }

// TestCompare: against another branch and against an earlier time, with what
// is in no commit.
func TestCompare(t *testing.T) {
	r, git := place(t)
	began := git("rev-parse", "HEAD")
	at := time.Now().Add(-time.Hour) // the first commit is of 2020
	plain(t, r.Dir, "switch", "-qc", "side")
	r.put(t, "b.txt", "side\n")
	plain(t, r.Dir, "commit", "-qam", "Side")
	git("branch", "-f", "main", began)
	r.put(t, "a.txt", "now\n")
	r.put(t, "new/x.txt", "now\n")
	refs, err := r.Refs()
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Main(refs.List); got != "main" {
		t.Errorf("the main branch: %q", got)
	}
	c, err := r.Compare(r.ref(t, "main").Hash)
	if err != nil || c.Fork != began || c.NHere != 1 || c.NThere != 0 || names(c.Files) != "M a.txt, M b.txt, ? new/" {
		t.Errorf("%+v, %v", c, err)
	}
	if got := r.Before(at); got != began {
		t.Errorf("before: %q, want %q", got, began)
	}
	if got := r.Before(time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC)); got != "" {
		t.Errorf("before all: %q", got)
	}
	for hash, want := range map[string]int{"HEAD": 1, began: 1} {
		s, err := r.Diff(Spec{Which: Since, Hash: hash, Path: "a.txt"})
		if err != nil || strings.Count(s, "\n+now") != want {
			t.Errorf("a.txt since %s: %v\n%s", hash, err, s)
		}
	}
	if b, err := r.Committed("a.txt"); err != nil || strings.TrimSpace(string(b)) != "one" {
		t.Errorf("as committed: %q, %v", b, err)
	}
	git("switch", "-q", "--discard-changes", "--orphan", "alone")
	git("commit", "-q", "--allow-empty", "-m", "Alone")
	if c, err = r.Compare(r.ref(t, "main").Hash); err != nil || !c.Unknown {
		t.Errorf("nothing in common: %+v, %v", c, err)
	}
}

// TestMayChange: no change starts a program that the repository names before
// it is allowed, and what reads needs no more leave than before.
func TestMayChange(t *testing.T) {
	r, git := place(t)
	if err := r.MayChange(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"core.sshCommand", "credential.helper", "credential.https://x.Y.helper", "filter.a.smudge", "merge.own.driver",
		"gpg.ssh.program", "remote.origin.receivepack", "hook.x.command"} {
		git("config", name, "touch ran")
		no := new(ProgramsError)
		if err := r.MayChange(); !errors.As(err, &no) || len(no.Programs) != 1 || no.Programs[0].Command != "touch ran" {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := r.At(); err != nil {
			t.Errorf("%s: reading: %v", name, err)
		}
		if err := r.NewBranch("x", ""); !errors.As(err, &no) {
			t.Errorf("%s: a branch was made: %v", name, err)
		}
		git("config", "--unset", name)
	}
	// Hooks in a folder of the repository's choice; and the user's own.
	r.put(t, "tools/post-checkout", "#!/bin/sh\necho ran > ran\n")
	if err := os.Chmod(filepath.Join(r.Dir, "tools", "post-checkout"), 0o755); err != nil {
		t.Fatal(err)
	}
	git("config", "core.hooksPath", "tools")
	no := new(ProgramsError)
	if err := r.NewBranch("x", ""); !errors.As(err, &no) {
		t.Fatalf("a hook: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "ran")); err == nil {
		t.Fatal("the hook ran")
	}
	Allow(r.Dir, no.Programs)
	if err := r.NewBranch("x", ""); err != nil {
		t.Fatal(err)
	}
	r.has(t, "ran", "ran\n")
}
