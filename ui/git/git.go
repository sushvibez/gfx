// Package git reads a Git repository for a viewer: branches, the log with
// its graph, commits, differences, worktrees. It asks the user's git
// program. What reads changes nothing in the repository, takes no lock, asks
// for no password, fetches nothing, and runs nothing that the repository's own
// settings name (a pager, a difference tool, a text converter), unless Allow
// was called for it. What changes a repository is in change.go.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Repo is the repository that a folder is in.
type Repo struct{ Dir string }

// ErrNone is for a folder that is in no repository.
var ErrNone = errors.New("this folder is not in a Git repository")

// maxOut is how much is read of what git says.
const maxOut = 64 << 20

// ErrLong is for an answer longer than is read.
var ErrLong = errors.New("it is too long to be shown")

// environ is the program's own, without what would lead git elsewhere.
func environ() []string {
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(k) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_PREFIX",
			"GIT_EXTERNAL_DIFF", "GIT_TRACE", "GIT_TRACE2":
			return true
		}
		return false
	})
	return append(env, "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
}

// Run asks git and returns its answer. args must only read. It is a
// *ProgramsError if git would start a program that the repository itself names
// and that is not allowed.
func (r Repo) Run(stdin string, args ...string) ([]byte, error) {
	if err := r.check(); err != nil {
		return nil, err
	}
	return r.run(stdin, args...)
}

func (r Repo) run(stdin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "--no-optional-locks", "-c", "core.fsmonitor=false",
		"-c", "log.showSignature=false", "-c", "core.quotePath=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
	c.Dir, c.Env = r.Dir, environ()
	hide(c)
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	var stderr bytes.Buffer
	c.Stderr = &stderr
	pipe, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	out, readErr := io.ReadAll(io.LimitReader(pipe, maxOut+1))
	if len(out) > maxOut {
		cancel()
		_ = c.Wait()
		return nil, ErrLong
	}
	err = c.Wait()
	switch said := strings.TrimSpace(stderr.String()); {
	case ctx.Err() != nil:
		return nil, errors.New("git took longer than a minute")
	case strings.Contains(said, "not a git repository"):
		return nil, ErrNone
	case err != nil:
		if said == "" {
			said = err.Error()
		}
		return nil, &exitError{c.ProcessState.ExitCode(), out, said}
	}
	return out, readErr
}

// exitError is for a git that ended with a code: often an answer too.
type exitError struct {
	code int
	out  []byte
	said string
}

func (e *exitError) Error() string { return e.said }

// fields cuts an answer into its zero-ended parts.
func fields(out []byte) []string {
	if len(out) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

// ---- branches and tags ----------------------------------------------------

// RefKind is what a Ref is.
type RefKind uint8

const (
	Local RefKind = iota
	Remote
	Tag
)

// Ref is a branch or a tag.
type Ref struct {
	Kind     RefKind
	Name     string // "main", "origin/main", "v1.0"
	Hash     string // of its commit
	Head     bool   // it is checked out in this folder
	Upstream string // "origin/main", "" for none
	Ahead    int    // of its upstream
	Behind   int
	Gone     bool   // the upstream is not there any more
	Worktree string // the folder it is checked out in, "" for none
}

// Refs are the branches and tags, and what is checked out.
type Refs struct {
	Head     string // the hash, "" before the first commit
	Detached bool
	List     []Ref
}

// Tips are the commits that a log of everything begins with.
func (r Refs) Tips() []string {
	var out []string
	if r.Head != "" {
		out = append(out, r.Head)
	}
	for _, x := range r.List {
		out = append(out, x.Hash)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Refs reads the branches and tags.
func (r Repo) Refs() (Refs, error) {
	var out Refs
	b, err := r.Run("", "for-each-ref", "--format=%(refname)%00%(objecttype)%00%(objectname)%00%(*objecttype)%00%(*objectname)%00%(HEAD)%00%(upstream)%00%(upstream:track,nobracket)%00%(worktreepath)%00",
		"refs/heads", "refs/remotes", "refs/tags")
	if err != nil {
		return out, err
	}
	for _, line := range strings.Split(string(b), "\x00\n") {
		f := strings.Split(line, "\x00")
		if len(f) != 9 {
			continue
		}
		x := Ref{Hash: f[2], Head: f[5] == "*", Upstream: short(f[6]), Worktree: f[8]}
		if f[1] == "tag" {
			f[1], x.Hash = f[3], f[4] // what an annotated tag is for
		}
		if f[1] != "commit" || strings.HasSuffix(f[0], "/HEAD") && strings.HasPrefix(f[0], "refs/remotes/") {
			continue
		}
		switch {
		case strings.HasPrefix(f[0], "refs/remotes/"):
			x.Kind = Remote
		case strings.HasPrefix(f[0], "refs/tags/"):
			x.Kind = Tag
		}
		x.Name = short(f[0])
		for _, part := range strings.Split(f[7], ", ") {
			word, n, _ := strings.Cut(part, " ")
			k, _ := strconv.Atoi(n)
			switch word {
			case "ahead":
				x.Ahead = k
			case "behind":
				x.Behind = k
			case "gone":
				x.Gone = true
			}
		}
		out.List = append(out.List, x)
	}
	out.Detached = !slices.ContainsFunc(out.List, func(x Ref) bool { return x.Head })
	if b, err := r.Run("", "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err == nil {
		out.Head = strings.TrimSpace(string(b))
	}
	return out, nil
}

// LastBranches are the local branches that were checked out last in this
// folder, the last one first, without the one that is now; at most n. Where
// Git's record of it has fewer, others follow by name.
func (r Repo) LastBranches(n int) ([]Ref, error) {
	refs, err := r.Refs()
	if err != nil {
		return nil, err
	}
	here := map[string]Ref{}
	var names []string
	for _, x := range refs.List {
		if x.Kind == Local && !x.Head {
			here[x.Name] = x
			names = append(names, x.Name)
		}
	}
	slices.Sort(names)
	var last []string
	// Without a commit, or where the record is switched off, there is none.
	if b, err := r.Run("", "reflog", "show", "--format=%gs", "-n", "500", "HEAD", "--"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			// "checkout: moving from one to other", the last move first
			if move, ok := strings.CutPrefix(line, "checkout: moving from "); ok {
				from, to, _ := strings.Cut(move, " to ")
				last = append(last, to, from)
			}
		}
	}
	var out []Ref
	for _, name := range append(last, names...) {
		if x, ok := here[name]; ok && len(out) < n {
			out = append(out, x)
			delete(here, name)
		}
	}
	return out, nil
}

func short(ref string) string {
	for _, p := range []string{"refs/heads/", "refs/remotes/", "refs/tags/"} {
		if s, ok := strings.CutPrefix(ref, p); ok {
			return s
		}
	}
	return ref
}

// ---- the log ----------------------------------------------------------------

// Commit is a line of the log.
type Commit struct {
	Hash          string
	Parents       []string
	Author, Email string
	Time          time.Time
	Subject       string
}

// Query says what is in a log. The zero value, with Tips, is everything.
type Query struct {
	Tips   []string // the commits to begin with
	Text   string   // in the message, whatever the case; or a hash
	Author string
	Since  time.Time
	Path   string // of a file or folder, from the repository's root
}

// Filtered reports whether commits are left out, so that a graph of the
// rest would have gaps.
func (q Query) Filtered() bool {
	return q.Text != "" || q.Author != "" || !q.Since.IsZero() || q.Path != ""
}

const logFormat = "--format=%H%x00%P%x00%an%x00%ae%x00%at%x00%s"

// Log reads n commits after the first skip, newest first and no commit
// before its children.
func (r Repo) Log(q Query, skip, n int) ([]Commit, error) {
	if len(q.Tips) == 0 {
		return nil, nil
	}
	if h := strings.ToLower(strings.TrimSpace(q.Text)); len(h) >= 4 && len(h) <= 64 && strings.Trim(h, "0123456789abcdef") == "" {
		if b, err := r.Run("", "log", "-z", "-1", "--no-walk", logFormat, "--end-of-options", h+"^{commit}", "--"); err == nil && len(b) > 0 {
			if skip > 0 {
				return nil, nil
			}
			return commits(b)
		}
	}
	args := []string{"log", "-z", "--date-order", logFormat, "--skip=" + strconv.Itoa(skip), "--max-count=" + strconv.Itoa(n)}
	if q.Text != "" || q.Author != "" {
		args = append(args, "--fixed-strings", "--regexp-ignore-case", "--all-match")
	}
	if q.Text != "" {
		args = append(args, "--grep="+q.Text)
	}
	if q.Author != "" {
		args = append(args, "--author="+q.Author)
	}
	if !q.Since.IsZero() {
		args = append(args, "--since="+strconv.FormatInt(q.Since.Unix(), 10))
	}
	args = append(args, "--stdin")
	in := strings.Join(q.Tips, "\n") + "\n--\n"
	if q.Path != "" {
		in += ":(top,literal)" + q.Path + "\n"
	}
	b, err := r.Run(in, args...)
	if err != nil {
		return nil, err
	}
	return commits(b)
}

func commits(b []byte) ([]Commit, error) {
	f := fields(b)
	if len(f)%6 != 0 {
		return nil, fmt.Errorf("git's log has %d parts", len(f))
	}
	out := make([]Commit, 0, len(f)/6)
	for ; len(f) > 0; f = f[6:] {
		t, _ := strconv.ParseInt(f[4], 10, 64)
		out = append(out, Commit{Hash: f[0], Parents: strings.Fields(f[1]), Author: f[2], Email: f[3], Time: time.Unix(t, 0), Subject: f[5]})
	}
	return out, nil
}

// Change is a file in a difference.
type Change struct {
	Status byte   // A, D, M, R (renamed), C (copied), T (another type), U (in conflict)
	Path   string // from the repository's root
	From   string // the former name of one renamed or copied
}

// Detail is all about a commit.
type Detail struct {
	Commit
	Committer string
	Committed time.Time
	Message   string
	Files     []Change // against the first parent
}

// Detail reads a commit.
func (r Repo) Detail(hash string) (Detail, error) {
	var d Detail
	b, err := r.Run("", "show", "-s", "-z", logFormat+"%x00%cn%x00%ct%x00%B", "--end-of-options", hash)
	if err != nil {
		return d, err
	}
	f := strings.SplitN(strings.TrimSuffix(string(b), "\x00"), "\x00", 9)
	if len(f) != 9 {
		return d, fmt.Errorf("git's commit has %d parts", len(f))
	}
	t, _ := strconv.ParseInt(f[4], 10, 64)
	c, _ := strconv.ParseInt(f[7], 10, 64)
	d.Commit = Commit{Hash: f[0], Parents: strings.Fields(f[1]), Author: f[2], Email: f[3], Time: time.Unix(t, 0), Subject: f[5]}
	d.Committer, d.Committed, d.Message = f[6], time.Unix(c, 0), strings.TrimRight(f[8], "\n")
	d.Files, err = r.changes(d.Commit)
	return d, err
}

// between are diff-tree's arguments for a commit against its first parent.
func between(c Commit) []string {
	if len(c.Parents) == 0 {
		return []string{"--root", "--no-commit-id", "--end-of-options", c.Hash}
	}
	return []string{"--end-of-options", c.Parents[0], c.Hash}
}

func (r Repo) changes(c Commit) ([]Change, error) {
	b, err := r.Run("", append([]string{"diff-tree", "-r", "-z", "-M", "--name-status"}, between(c)...)...)
	return parseChanges(b), err
}

// parseChanges reads what --name-status -z says.
func parseChanges(b []byte) (out []Change) {
	for f := fields(b); len(f) >= 2; {
		x := Change{Status: f[0][0], Path: f[1]}
		f = f[2:]
		if (x.Status == 'R' || x.Status == 'C') && len(f) > 0 {
			x.From, x.Path = x.Path, f[0]
			f = f[1:]
		}
		out = append(out, x)
	}
	return out
}

// ---- differences --------------------------------------------------------------

// Which are the two sides of a difference.
type Which uint8

const (
	OfCommit Which = iota // a commit against its first parent
	Staged                // the index against the last commit
	Changed               // the folder against the index
	Since                 // the folder against a commit; "HEAD" is the last one
)

// Spec names a difference of one file.
type Spec struct {
	Which    Which
	Hash     string // OfCommit, Since
	Path     string // from the repository's root
	From     string // the former name, of one renamed
	Whole    bool   // all lines, not only those around the changes
	NoSpaces bool   // changes of white space do not count

	// Dir is the folder of the repository that it is of, "" for that of the
	// Repo which is asked.
	Dir string
}

// in is the repository that a difference is of.
func (r Repo) in(s Spec) Repo {
	if s.Dir != "" {
		r.Dir = s.Dir
	}
	return r
}

// Diff reads a difference as text, in git's unified form.
func (r Repo) Diff(s Spec) (string, error) {
	r = r.in(s)
	opt := []string{"-p", "--no-ext-diff", "--no-textconv", "--no-color", "-M", "--src-prefix=a/", "--dst-prefix=b/", "-U3"}
	if s.Whole {
		opt[len(opt)-1] = "-U100000000"
	}
	if s.NoSpaces {
		opt = append(opt, "--ignore-space-change")
	}
	paths := []string{"--", ":(top,literal)" + s.Path}
	if s.From != "" {
		paths = append(paths, ":(top,literal)"+s.From)
	}
	var args []string
	switch s.Which {
	case Staged:
		args = append(append([]string{"diff", "--cached"}, opt...), paths...)
	case Changed:
		// A file in conflict is compared with this branch's side.
		args = append(append([]string{"diff", "--ours", "--ignore-submodules=dirty"}, opt...), paths...)
	case Since:
		b, err := r.Run("", "rev-parse", "--verify", "--quiet", "--end-of-options", s.Hash+"^{commit}")
		if err != nil {
			return "", errors.New("there is no such commit")
		}
		args = append(append([]string{"diff", "--ignore-submodules=dirty"}, opt...), strings.TrimSpace(string(b)))
		args = append(args, paths...)
	default:
		b, err := r.Run("", "log", "-z", "-1", "--no-walk", logFormat, "--end-of-options", s.Hash, "--")
		if err != nil {
			return "", err
		}
		c, err := commits(b)
		if err != nil || len(c) != 1 {
			return "", fmt.Errorf("there is no commit %s", s.Hash)
		}
		args = append(append(append([]string{"diff-tree", "-r"}, opt...), between(c[0])...), paths...)
	}
	b, err := r.Run("", args...)
	return string(b), err
}

// Top is the folder at the repository's root.
func (r Repo) Top() (string, error) {
	b, err := r.Run("", "rev-parse", "--show-toplevel")
	return strings.TrimRight(string(b), "\r\n"), err
}

// ---- worktrees ------------------------------------------------------------------

// Worktree is a folder the repository is checked out in.
type Worktree struct {
	Path, Hash, Branch     string // Branch "" when detached
	Bare, Locked, Prunable bool
}

// Worktrees lists them, the main one first.
func (r Repo) Worktrees() ([]Worktree, error) {
	b, err := r.Run("", "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	var out []Worktree
	for _, f := range fields(b) {
		k, v, _ := strings.Cut(f, " ")
		if k == "worktree" {
			out = append(out, Worktree{Path: v})
		}
		if len(out) == 0 {
			continue
		}
		w := &out[len(out)-1]
		switch k {
		case "HEAD":
			w.Hash = v
		case "branch":
			w.Branch = short(v)
		case "bare":
			w.Bare = true
		case "locked":
			w.Locked = true
		case "prunable":
			w.Prunable = true
		}
	}
	return out, nil
}
