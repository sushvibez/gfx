package git

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What changes a repository comes in two steps. A plan reads what a command
// would do, for the user to see: PlanCommit, PlanPush, PlanMerge, PlanSwitch,
// PlanDelete. Then the change itself (Commit, Push, Merge, ...) does that and
// nothing else. When the repository is no longer as it was in the plan the
// change is refused with ErrMoved.
//
// Nothing here is forced, and nothing throws away work that is in no commit:
// where Git itself would overwrite an ignored file, or leave a merge
// half done, the plan says so beforehand and the change is refused.
//
// Hooks run, as they do on the command line. The repository's own, and all
// other programs that its settings name, only after Allow: MayChange.

var (
	// ErrMoved is for a plan that no longer fits: somebody else has worked in
	// the repository since.
	ErrMoved = errors.New("something has changed in the repository meanwhile")
	// ErrBusy is for a repository in which another Git command is at work, or
	// was broken off.
	ErrBusy = errors.New("another Git command is at work in this repository")
	// ErrWho is for a commit where Git knows no name for its author.
	ErrWho = errors.New("Git does not know your name and e-mail address yet")
	// ErrBehind is for a push to a branch with commits that are not here.
	ErrBehind = errors.New("the other side has commits that are not here")
	// ErrOld is for a git program without what a plan needs.
	ErrOld = errors.New("this needs Git 2.38 or later")
)

// hooks are those that the commands here can start.
var hooks = []string{"pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "pre-merge-commit", "post-merge", "pre-push",
	"post-checkout", "post-index-change", "reference-transaction", "post-rewrite"}

// MayChange is nil if a change starts no program of the repository's own that
// was not allowed, else a *ProgramsError with all that it could start: more
// than what is there for reading.
func (r Repo) MayChange() error {
	b, err := r.run("", "config", "--list", "--show-scope", "-z", "--includes")
	if err != nil {
		return err
	}
	var all []Program
	own, elsewhere := "", false // core.hooksPath
	f := fields(b)
	for i := 0; i+1 < len(f); i += 2 {
		name, value, _ := strings.Cut(f[i+1], "\n")
		mine := f[i] == "local" || f[i] == "worktree"
		if name == "core.hookspath" && f[i] != "command" {
			if own, elsewhere = "", !mine; mine {
				own = value
			}
		}
		if mine && value != "" && starts(name) {
			all = append(all, Program{name, value})
		}
	}
	if !elsewhere { // else they are the user's
		dir := own
		if dir == "" {
			b, err := r.run("", "rev-parse", "--git-common-dir")
			if err != nil {
				return err
			}
			if dir = strings.TrimRight(string(b), "\r\n"); !filepath.IsAbs(dir) {
				dir = filepath.Join(r.Dir, dir)
			}
			dir = filepath.Join(dir, "hooks")
		} else if !filepath.IsAbs(dir) {
			top, err := r.top()
			if err != nil {
				return err
			}
			dir = filepath.Join(top, dir)
		}
		for _, h := range hooks {
			for _, name := range []string{h, h + ".exe"} {
				st, err := os.Stat(filepath.Join(dir, name))
				if err == nil && !st.IsDir() && (runtime.GOOS == "windows" || st.Mode()&0o111 != 0) {
					all = append(all, Program{"hook " + h, filepath.Join(dir, name)})
				}
			}
		}
	}
	checks.Lock()
	defer checks.Unlock()
	for _, p := range all {
		if !slices.Contains(checks.allowed[checkKey(r.Dir)], p) {
			return &ProgramsError{Dir: r.Dir, Programs: all}
		}
	}
	return nil
}

// starts reports whether a setting names a program that a change can start.
// The names are in small letters, but for their middle part.
func starts(name string) bool {
	section, key := name, ""
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		section, key = name[:i], name[i+1:]
	}
	section, _, _ = strings.Cut(section, ".")
	switch section {
	case "core":
		return key == "sshcommand" || key == "askpass" || key == "gitproxy" || key == "alternaterefscommand"
	case "credential":
		return key == "helper"
	case "filter":
		return key == "clean" || key == "smudge" || key == "process"
	case "merge":
		return key == "driver"
	case "gpg":
		return key == "program" || key == "defaultkeycommand"
	case "remote":
		return key == "receivepack" || key == "uploadpack" || key == "vcs"
	case "hook":
		return key == "command"
	}
	return false
}

func (r Repo) top() (string, error) {
	b, err := r.run("", "rev-parse", "--show-toplevel")
	return filepath.FromSlash(strings.TrimRight(string(b), "\r\n")), err
}

// change runs a command that changes the repository. When ctx ends the
// command is killed, which only a transport takes well.
func (r Repo) change(ctx context.Context, stdin string, args ...string) (string, error) {
	if err := r.MayChange(); err != nil {
		return "", err
	}
	c := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "-c", "core.fsmonitor=false", "-c", "core.quotePath=false",
		"-c", "submodule.recurse=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false"}, args...)...)
	env := slices.DeleteFunc(environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return k == "GIT_OPTIONAL_LOCKS" || k == "GIT_NO_LAZY_FETCH" || k == "GIT_ALLOW_PROTOCOL" || k == "GIT_EDITOR"
	})
	env = append(env, "GIT_ALLOW_PROTOCOL=file:git:http:https:ssh", "GIT_EDITOR=true", "GIT_MERGE_AUTOEDIT=no")
	if os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" {
		if b, _ := r.run("", "config", "core.sshCommand"); len(b) == 0 {
			env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes") // nobody could answer it
		}
	}
	c.Dir, c.Env, c.WaitDelay = r.Dir, env, 2*time.Second
	hide(c)
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	var out, said bytes.Buffer
	c.Stdout, c.Stderr = &out, &said
	err := c.Run()
	text := strings.TrimSpace(said.String())
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err == nil:
		return out.String(), nil
	case strings.Contains(text, ".lock': File exists"):
		return "", ErrBusy
	case strings.Contains(text, "Please tell me who you are"), strings.Contains(text, "empty ident name"), strings.Contains(text, "no email was given"):
		return "", ErrWho
	case text == "" && out.Len() > 0: // what a hook says can be there
		text = strings.TrimSpace(out.String())
	case text == "":
		return "", err
	}
	return "", errors.New(ending(withoutUser(text)))
}

// ending keeps the end of a long message, where the reason is.
func ending(s string) string {
	const most = 1500
	if len(s) > most {
		s = "..." + strings.ToValidUTF8(s[len(s)-most:], "")
	}
	return s
}

// withoutUser takes names and passwords out of the addresses in a text.
func withoutUser(s string) string {
	for at := 0; ; {
		i := strings.Index(s[at:], "://")
		if i < 0 {
			return s
		}
		at += i + 3
		end := strings.IndexAny(s[at:], "/ \t\r\n'\"")
		if end < 0 {
			end = len(s) - at
		}
		if u := strings.LastIndexByte(s[at:at+end], '@'); u >= 0 {
			s = s[:at] + s[at+u+1:]
		}
	}
}

// ---- what is there ----------------------------------------------------------

// At is where a folder stands: its branch and last commit.
type At struct {
	Branch string // "" for none
	Hash   string // "" before the first commit
	// Doing is what is under way and not finished: "merge", "rebase",
	// "cherry-pick", "revert", "bisect", or "".
	Doing string
}

// At reads it.
func (r Repo) At() (a At, err error) {
	if b, err := r.Run("", "symbolic-ref", "--quiet", "HEAD"); err == nil {
		a.Branch = short(strings.TrimSpace(string(b)))
	} else if x := new(exitError); !errors.As(err, &x) {
		return a, err
	}
	if b, err := r.Run("", "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err == nil {
		a.Hash = strings.TrimSpace(string(b))
	}
	b, err := r.Run("", "rev-parse", "--absolute-git-dir")
	if err != nil {
		return a, err
	}
	dir := filepath.FromSlash(strings.TrimRight(string(b), "\r\n"))
	for _, x := range [][2]string{{"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_HEAD", "merge"}, {"CHERRY_PICK_HEAD", "cherry-pick"},
		{"REVERT_HEAD", "revert"}, {"BISECT_LOG", "bisect"}} {
		if _, err := os.Lstat(filepath.Join(dir, x[0])); err == nil {
			a.Doing = x[1]
			break
		}
	}
	return a, nil
}

// still is ErrMoved if the folder no longer stands where a plan had it.
func (r Repo) still(a At) error {
	now, err := r.At()
	if err == nil && now != a {
		err = ErrMoved
	}
	return err
}

// Work is what is in the folder and in no commit.
type Work struct {
	At
	Staged    []Change // the index against the last commit
	Files     []Change // the folder against it; '?' for a file Git does not have
	Conflicts []string
	// index stands for the index' content.
	index string
}

// Work reads it. A renamed file counts as one gone and one new.
func (r Repo) Work() (w Work, err error) {
	if w.At, err = r.At(); err != nil {
		return w, err
	}
	b, err := r.Run("", "status", "--porcelain=v2", "-z", "--untracked-files=all", "--no-renames", "--ignore-submodules=dirty")
	if err != nil {
		return w, err
	}
	for _, f := range fields(b) {
		switch {
		case strings.HasPrefix(f, "? "):
			if i := slices.IndexFunc(w.Files, func(c Change) bool { return c.Path == f[2:] }); i >= 0 {
				w.Files[i].Status = 'M' // taken out of the index only
				continue
			}
			w.Files = append(w.Files, Change{Status: '?', Path: f[2:]})
		case strings.HasPrefix(f, "u "):
			if p := strings.SplitN(f, " ", 11); len(p) == 11 {
				w.Conflicts = append(w.Conflicts, p[10])
			}
		case strings.HasPrefix(f, "1 "):
			p := strings.SplitN(f, " ", 9)
			if len(p) != 9 {
				continue
			}
			in, on := f[2], f[3]
			if in != '.' {
				w.Staged = append(w.Staged, Change{Status: in, Path: p[8]})
			}
			x := Change{Status: on, Path: p[8]}
			switch {
			case in == 'A' && on == 'D':
				continue // it was added and is gone: nothing against the last commit
			case in == 'A' || on == 'A':
				x.Status = 'A'
			case on == '.':
				x.Status = in
			}
			w.Files = append(w.Files, x)
		}
	}
	w.index, err = r.index()
	return w, err
}

func (r Repo) index() (string, error) {
	b, err := r.Run("", "ls-files", "--stage", "-z")
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), err
}

// list reads commits that git's rev-list arguments name: the first n, and how
// many there are.
func (r Repo) list(n int, revs ...string) ([]Commit, int, error) {
	b, err := r.Run("", append(append([]string{"rev-list", "--count"}, revs...), "--")...)
	if err != nil {
		return nil, 0, err
	}
	all, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if all == 0 {
		return nil, 0, nil
	}
	b, err = r.Run("", append(append([]string{"log", "-z", "--date-order", logFormat, "--max-count=" + strconv.Itoa(n)}, revs...), "--")...)
	if err != nil {
		return nil, 0, err
	}
	out, err := commits(b)
	return out, all, err
}

// inPlan is how many commits a plan lists.
const inPlan = 100

// ---- commit -------------------------------------------------------------------

// Commit makes a commit of what is staged, or of these files as they are now
// in the folder and nothing else. When it fails, nothing is staged that was
// not before. w is from Work.
func (r Repo) Commit(w Work, message string, files []string) error {
	if err := r.MayChange(); err != nil {
		return err
	}
	if err := r.still(w.At); err != nil {
		return err
	}
	if now, err := r.index(); err != nil || now != w.index {
		return errors.Join(err, ErrMoved)
	}
	if strings.TrimSpace(message) == "" {
		return errors.New("a commit needs a message")
	}
	f, err := os.CreateTemp("", "message-*.txt")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(strings.TrimSpace(message) + "\n")
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	args := []string{"commit", "--quiet", "--cleanup=whitespace", "--file=" + f.Name()}
	if files == nil {
		_, err = r.change(context.Background(), "", args...)
		return err
	}
	if len(files) == 0 {
		return errors.New("no file is chosen")
	}
	specs := func(l []string) string { return ":(top,literal)" + strings.Join(l, "\x00:(top,literal)") + "\x00" }
	var unknown []string
	for _, x := range w.Files {
		if x.Status == '?' && slices.Contains(files, x.Path) {
			unknown = append(unknown, x.Path)
		}
	}
	from := []string{"--pathspec-from-file=-", "--pathspec-file-nul"}
	if len(unknown) > 0 {
		if _, err := r.change(context.Background(), specs(unknown), append([]string{"add", "--intent-to-add"}, from...)...); err != nil {
			return err
		}
	}
	_, err = r.change(context.Background(), specs(files), append(append(args, "--only"), from...)...)
	if err != nil && len(unknown) > 0 && r.still(w.At) == nil {
		// Only the entries go; the files stay.
		_, undo := r.change(context.Background(), specs(unknown), append([]string{"rm", "--cached", "--quiet", "--force"}, from...)...)
		err = errors.Join(err, undo)
	}
	return err
}

// ---- remotes --------------------------------------------------------------------

// Remotes are the names of the other repositories that this one knows.
func (r Repo) Remotes() ([]string, error) {
	b, err := r.Run("", "remote")
	return strings.Fields(string(b)), err
}

// setting is a value of the settings, "" for none.
func (r Repo) setting(name string) string {
	b, _ := r.run("", "config", "--get", "-z", name)
	return strings.TrimSuffix(string(b), "\x00")
}

// Push is what a push will send.
type Push struct {
	At
	Remote  string
	Address []string // where that is, without name and password
	To      string   // the branch's name there
	New     bool     // it is not there yet, as far as is known
	Follow  bool     // the branch will follow it: it follows none yet
	Commits []Commit // the first of them
	N       int
	Behind  int // commits there that are not here, as far as is known
}

// PlanPush says what sending the branch that is checked out would do. The
// remote is the one the branch follows or that the settings name; else the
// only one, or origin.
func (r Repo) PlanPush() (p Push, err error) {
	if err = r.MayChange(); err != nil {
		return p, err
	}
	if p.At, err = r.At(); err != nil {
		return p, err
	}
	if p.Branch == "" || p.Hash == "" {
		return p, errors.New("no branch with a commit is checked out")
	}
	of := "branch." + p.Branch
	follows, merge := r.setting(of+".remote"), r.setting(of+".merge")
	if follows == "." {
		follows, merge = "", "" // a branch in this repository
	}
	all, err := r.Remotes()
	if err != nil {
		return p, err
	}
	for _, x := range []string{r.setting(of + ".pushRemote"), r.setting("remote.pushDefault"), follows, "origin"} {
		if p.Remote == "" && slices.Contains(all, x) {
			p.Remote = x
		}
	}
	if p.Remote == "" && len(all) == 1 {
		p.Remote = all[0]
	}
	if p.Remote == "" {
		if len(all) == 0 {
			return p, errors.New("this repository knows no other one to send to")
		}
		return p, errors.New("there are several places to send to, and none is chosen for this branch")
	}
	p.To, p.Follow = p.Branch, follows == ""
	if p.Remote == follows && merge != "" {
		if !strings.HasPrefix(merge, "refs/heads/") {
			return p, fmt.Errorf("the branch follows %s, which is no branch", merge)
		}
		p.To = short(merge)
	}
	b, err := r.Run("", "remote", "get-url", "--push", "--all", "--", p.Remote)
	if err != nil {
		return p, err
	}
	for _, u := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		p.Address = append(p.Address, withoutUser(strings.TrimSpace(u)))
	}
	there := "refs/remotes/" + p.Remote + "/" + p.To
	if _, err := r.Run("", "rev-parse", "--verify", "--quiet", there+"^{commit}"); err != nil {
		p.New = true
		p.Commits, p.N, err = r.list(inPlan, p.Hash, "--not", "--remotes="+globbed(p.Remote))
		return p, err
	}
	if _, p.Behind, err = r.list(1, there, "^"+p.Hash); err != nil {
		return p, err
	}
	p.Commits, p.N, err = r.list(inPlan, p.Hash, "^"+there)
	return p, err
}

// globbed is a name as it is in a pattern.
func globbed(s string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(s)
}

// Push sends what the plan says: this commit to this branch, no tags, never
// forced. The remote refuses it (ErrBehind) if it would lose commits there.
func (r Repo) Push(ctx context.Context, p Push) error {
	if err := r.still(p.At); err != nil {
		return err
	}
	_, err := r.change(ctx, "", "-c", "remote."+p.Remote+".mirror=false", "push", "--porcelain", "--no-force", "--no-force-with-lease", "--no-follow-tags",
		"--recurse-submodules=no", "--", p.Remote, p.Hash+":refs/heads/"+p.To)
	if err != nil {
		if s := err.Error(); strings.Contains(s, "(fetch first)") || strings.Contains(s, "(non-fast-forward)") || strings.Contains(s, "Updates were rejected because") {
			return ErrBehind
		}
		return err
	}
	if p.Follow {
		if _, err := r.change(ctx, "", "branch", "--quiet", "--set-upstream-to="+p.Remote+"/"+p.To, "--", p.Branch); err != nil {
			return fmt.Errorf("it was sent, but the branch does not follow %s/%s: %w", p.Remote, p.To, err)
		}
	}
	return nil
}

// Fetch asks a remote for its branches as they are now. Only what this
// repository knows of that remote changes: no branch of its own, no file.
func (r Repo) Fetch(ctx context.Context, remote string) error {
	b, err := r.Run("", "config", "--get-all", "-z", "remote."+remote+".fetch")
	if err != nil {
		return fmt.Errorf("the settings of %s do not say which branches to ask for", remote)
	}
	args := []string{"fetch", "--quiet", "--no-recurse-submodules", "--no-prune", "--refmap=", "--", remote}
	for _, s := range fields(b) {
		if _, to, ok := strings.Cut(s, ":"); ok && !strings.HasPrefix(to, "refs/remotes/") {
			return fmt.Errorf("the settings of %s would have it change branches of this repository", remote)
		}
		args = append(args, s)
	}
	_, err = r.change(ctx, "", args...)
	return err
}

// ---- merge ------------------------------------------------------------------------

// Merge is what a merge into the branch that is checked out will do.
type Merge struct {
	At
	From    string   // the other branch's name
	Theirs  string   // its commit
	Commits []Commit // that come in, the first of them
	N       int
	Forward bool     // there is nothing of one's own: no merge commit is needed
	Files   []Change // that change in the folder
	Trouble
	Conflicts []string // files that both sides have changed at the same place
}

// Trouble is why a change of the folder's files is not done.
type Trouble struct {
	Mine   []string // changed here and in no commit, and to be changed
	InWay  []string // ignored or unknown files where others would go
	Staged bool     // something is staged, which a merge does not allow
}

// Any reports whether there is any.
func (t Trouble) Any() bool { return len(t.Mine)+len(t.InWay) > 0 || t.Staged }

// PlanMerge says what a merge of a branch would do, by doing it beside the
// folder. from is a name as Ref has it.
func (r Repo) PlanMerge(ref Ref) (m Merge, err error) {
	if err = r.MayChange(); err != nil {
		return m, err
	}
	w, err := r.Work()
	if err != nil {
		return m, err
	}
	m.At, m.From, m.Theirs = w.At, ref.Name, ref.Hash
	if m.Hash == "" {
		return m, errors.New("there is no commit yet to merge into")
	}
	if m.Commits, m.N, err = r.list(inPlan, ref.Hash, "^"+m.Hash); err != nil || m.N == 0 {
		return m, err
	}
	_, own, err := r.list(1, m.Hash, "^"+ref.Hash)
	if err != nil {
		return m, err
	}
	to := ref.Hash
	if m.Forward = own == 0; !m.Forward {
		b, err := r.Run("", "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", "--end-of-options", m.Hash, ref.Hash)
		x := new(exitError)
		switch {
		case errors.As(err, &x) && x.code == 1:
			b = x.out
		case err != nil && strings.Contains(err.Error(), "usage:"):
			return m, ErrOld
		case err != nil:
			return m, err
		}
		f := fields(b)
		if len(f) == 0 {
			return m, errors.New("git did not say how the merge would go")
		}
		if to = f[0]; x.code == 1 {
			for _, p := range f[1:] {
				if p != "" && !slices.Contains(m.Conflicts, p) {
					m.Conflicts = append(m.Conflicts, p)
				}
			}
		}
	}
	m.Files, m.Trouble, err = r.moves(w, m.Hash, to)
	m.Staged = !m.Forward && len(w.Staged) > 0
	return m, err
}

// moves is what changes in the folder from one commit or tree to another,
// and what is against it.
func (r Repo) moves(w Work, from, to string) (files []Change, t Trouble, err error) {
	b, err := r.Run("", "diff-tree", "-r", "-z", "--no-renames", "--name-status", "--end-of-options", from, to)
	if err != nil {
		return nil, t, err
	}
	files = parseChanges(b)
	top, err := r.top()
	if err != nil {
		return nil, t, err
	}
	mine := map[string]bool{}
	for _, p := range w.Conflicts {
		mine[p] = true
	}
	for _, f := range slices.Concat(w.Staged, w.Files) {
		mine[f.Path] = mine[f.Path] || f.Status != '?'
	}
	gone := map[string]bool{} // Git has these and takes them away
	for _, f := range files {
		if f.Status == 'D' {
			gone[f.Path] = true
		}
	}
	for _, f := range files {
		switch {
		case mine[f.Path]:
			t.Mine = append(t.Mine, f.Path)
		case f.Status == 'A':
			if p := inWay(top, f.Path, gone); p != "" && !slices.Contains(t.InWay, p) {
				t.InWay = append(t.InWay, p)
			}
		}
	}
	return files, t, nil
}

// inWay is what already is where a new file is to go: at its place, or a file
// where it needs a folder.
func inWay(top, name string, gone map[string]bool) string {
	for i := 0; i <= len(name); i++ {
		if i < len(name) && name[i] != '/' {
			continue
		}
		at := name[:i]
		st, err := os.Lstat(filepath.Join(top, filepath.FromSlash(at)))
		if err != nil {
			return ""
		}
		if i < len(name) && st.IsDir() {
			continue
		}
		if gone[at] {
			return ""
		}
		if st.IsDir() { // that Git will empty, or not
			for p := range gone {
				if strings.HasPrefix(p, at+"/") {
					return "" // git itself looks at what else is in it
				}
			}
		}
		return at
	}
	return ""
}

// Merge merges, if the plan has neither conflicts nor other trouble. A merge
// that fails halfway is taken back.
func (r Repo) Merge(m Merge) error {
	if len(m.Conflicts) > 0 || m.Trouble.Any() {
		return errors.New("this merge is not possible without a decision about files")
	}
	if m.Doing != "" {
		return fmt.Errorf("a %s is under way", m.Doing)
	}
	if err := r.still(m.At); err != nil {
		return err
	}
	var args []string
	if m.Branch != "" && !strings.ContainsAny(m.Branch, "=\n") {
		args = append(args, "-c", "branch."+m.Branch+".mergeOptions=")
	}
	args = append(args, "merge", "--quiet", "--no-edit", "--no-autostash", "--commit", "--no-squash", "--no-overwrite-ignore")
	if m.Forward {
		args = append(args, "--ff-only")
	} else {
		args = append(args, "--no-ff", "-m", m.Message())
	}
	_, err := r.change(context.Background(), "", append(args, "--end-of-options", m.Theirs)...)
	if err == nil {
		return nil
	}
	if now, e := r.At(); e == nil && now.Doing == "merge" && now.Hash == m.Hash {
		// The plan had no trouble, so there was nothing staged, and what else
		// was changed in the folder the merge has not touched.
		if _, e := r.change(context.Background(), "", "merge", "--abort"); e != nil {
			err = errors.Join(err, fmt.Errorf("the merge could not be taken back: %w", e))
		}
	}
	return err
}

// Message is that of the merge commit.
func (m Merge) Message() string {
	s := "Merge " + m.From
	if m.Branch != "" {
		s += " into " + m.Branch
	}
	return s
}

// ---- branches -----------------------------------------------------------------------

// Switch is what checking out another branch will do.
type Switch struct {
	At
	To     string // the branch
	Make   bool   // it is made, to follow Follow
	Follow string // "origin/main"
	Hash   string // its commit
	Files  []Change
	Mine   []Change // changes in no commit, which come along
	Trouble
	Loose int // commits that are on no branch, and would be hard to find
}

// PlanSwitch says what checking out a branch would do. One of a remote gets a
// branch of its own here.
func (r Repo) PlanSwitch(ref Ref) (p Switch, err error) {
	if err = r.MayChange(); err != nil {
		return p, err
	}
	w, err := r.Work()
	if err != nil {
		return p, err
	}
	p.At, p.To, p.Hash = w.At, ref.Name, ref.Hash
	if ref.Kind == Remote {
		remotes, err := r.Remotes()
		if err != nil {
			return p, err
		}
		p.Follow = ref.Name
		for _, x := range remotes {
			if s, ok := strings.CutPrefix(ref.Name, x+"/"); ok {
				p.To, p.Make = s, true
			}
		}
		if !p.Make {
			return p, fmt.Errorf("the remote of %s is not known", ref.Name)
		}
		if _, err := r.Run("", "rev-parse", "--verify", "--quiet", "refs/heads/"+p.To); err == nil {
			return p, fmt.Errorf("there is a branch %s here already", p.To)
		}
	}
	for _, f := range w.Files {
		if f.Status != '?' {
			p.Mine = append(p.Mine, f)
		}
	}
	if w.At.Hash == "" {
		return p, errors.New("there is no commit yet")
	}
	if p.Branch == "" {
		if _, p.Loose, err = r.list(1, w.At.Hash, "--not", "--branches", "--tags", "--remotes"); err != nil {
			return p, err
		}
	}
	p.Files, p.Trouble, err = r.moves(w, w.At.Hash, ref.Hash)
	return p, err
}

// Switch does it.
func (r Repo) Switch(p Switch) error {
	if p.Trouble.Any() || p.Loose > 0 {
		return errors.New("this is not possible without a decision about files or commits")
	}
	if err := r.still(p.At); err != nil {
		return err
	}
	args := []string{"switch", "--quiet", "--no-guess", "--no-recurse-submodules", "--no-overwrite-ignore"}
	if p.Make {
		args = append(args, "--track", "--create", p.To, "refs/remotes/"+p.Follow)
	} else {
		args = append(args, p.To)
	}
	_, err := r.change(context.Background(), "", args...)
	return err
}

// BadName says why a branch can't have a name, "" if it can.
func (r Repo) BadName(name string) string {
	if name == "" {
		return "It needs a name."
	}
	if _, err := r.Run("", "check-ref-format", "--branch", name); err != nil || strings.HasPrefix(name, "@{") || strings.HasPrefix(name, "-") {
		return "Git allows no such name."
	}
	if _, err := r.Run("", "rev-parse", "--verify", "--quiet", "refs/heads/"+name); err == nil {
		return "There is a branch with this name."
	}
	return ""
}

// NewBranch makes a branch at a commit; "" is where the folder stands, which
// then goes over to the new branch. No file changes.
func (r Repo) NewBranch(name, hash string) error {
	if why := r.BadName(name); why != "" {
		return errors.New(why)
	}
	args := []string{"switch", "--quiet", "--no-track", "--create", name}
	if hash != "" {
		args = []string{"branch", "--quiet", "--no-track", "--end-of-options", name, hash}
	}
	_, err := r.change(context.Background(), "", args...)
	return err
}

// Removal is what deleting a branch would lose.
type Removal struct {
	Branch, Hash string
	Base         string   // the branch that has to have its commits
	Lost         []Commit // that Base does not have, the first of them
	N            int
	Alone        []Commit // that no other branch or tag has at all
	NAlone       int
}

// alone reads the commits that only a branch has. Stashes do not count: they
// come and go.
func (r Repo) alone(branch, hash string) ([]Commit, int, error) {
	return r.list(inPlan, hash, "--not", "--exclude=refs/heads/"+branch, "--exclude=refs/stash", "--all")
}

// PlanDelete says whether another branch has all of a branch's commits: the
// one it follows, else the one that is checked out. That is Git's own rule.
// It also says which of them are nowhere else.
func (r Repo) PlanDelete(ref Ref) (d Removal, err error) {
	if err = r.MayChange(); err != nil {
		return d, err
	}
	d.Branch, d.Hash = ref.Name, ref.Hash
	base := "HEAD"
	if ref.Upstream != "" && !ref.Gone {
		base, d.Base = "refs/remotes/"+ref.Upstream, ref.Upstream
		if _, err := r.Run("", "rev-parse", "--verify", "--quiet", base); err != nil {
			base = "refs/heads/" + ref.Upstream // it follows a branch here
		}
	} else if at, err := r.At(); err != nil {
		return d, err
	} else if d.Base = at.Branch; d.Base == "" {
		d.Base = "the commit that is checked out"
	}
	if d.Lost, d.N, err = r.list(inPlan, ref.Hash, "--not", base); err == nil && d.N > 0 {
		d.Alone, d.NAlone, err = r.alone(d.Branch, d.Hash)
	}
	return d, err
}

// Delete deletes the branch. With commits that are nowhere else (d.Alone) it
// does so only if they may be lost; the caller keeps d.Hash, which is the way
// back to them until Git clears them away.
func (r Repo) Delete(d Removal, lose bool) error {
	if d.NAlone > 0 && !lose {
		return errors.New("it has commits that would be lost")
	}
	b, err := r.Run("", "rev-parse", "--verify", "--quiet", "refs/heads/"+d.Branch)
	if err != nil || strings.TrimSpace(string(b)) != d.Hash {
		return ErrMoved
	}
	if d.N == 0 {
		_, err = r.change(context.Background(), "", "branch", "--quiet", "--delete", "--", d.Branch)
		return err
	}
	if _, n, err := r.alone(d.Branch, d.Hash); err != nil {
		return err
	} else if n > d.NAlone {
		return ErrMoved // who had them has gone meanwhile
	}
	said, err := r.change(context.Background(), "", "branch", "--delete", "--force", "--", d.Branch)
	if err != nil {
		return err
	}
	// Git says which commit it was at. Another one was made in the moment
	// between: that branch comes back.
	if _, was, ok := strings.Cut(said, "(was "); ok {
		if was, _, ok = strings.Cut(was, ")"); ok && !strings.HasPrefix(d.Hash, was) {
			_, err = r.change(context.Background(), "", "branch", "--no-track", "--", d.Branch, was)
			return errors.Join(ErrMoved, err)
		}
	}
	return nil
}

// ---- looking back --------------------------------------------------------------------

// Comparison is what sets the folder apart from another branch, or from an
// earlier time.
type Comparison struct {
	Fork    string   // the last commit that both have
	Here    []Commit // since then, the first of them
	There   []Commit
	NHere   int
	NThere  int
	Files   []Change // from Fork to the folder as it is, '?' for what Git does not have
	Unknown bool     // the two have no commit in common
}

// Compare compares the folder, with all that is not committed yet, with a
// commit.
func (r Repo) Compare(with string) (c Comparison, err error) {
	b, err := r.Run("", "merge-base", "--end-of-options", with, "HEAD")
	if x := new(exitError); errors.As(err, &x) && x.code == 1 {
		c.Unknown = true
		return c, nil
	}
	if err != nil {
		return c, err
	}
	c.Fork = strings.TrimSpace(string(b))
	if c.Here, c.NHere, err = r.list(inPlan, "HEAD", "^"+c.Fork); err != nil {
		return c, err
	}
	if c.There, c.NThere, err = r.list(inPlan, with, "^HEAD"); err != nil {
		return c, err
	}
	b, err = r.Run("", "diff", "--name-status", "-z", "-M", "--no-ext-diff", "--ignore-submodules=dirty", c.Fork, "--")
	if err != nil {
		return c, err
	}
	c.Files = parseChanges(b)
	b, err = r.Run("", "ls-files", "--others", "--exclude-standard", "--directory", "--no-empty-directory", "-z", ":/")
	for _, f := range fields(b) {
		c.Files = append(c.Files, Change{Status: '?', Path: f})
	}
	return c, err
}

// Before is the commit that the folder stood at, at a time: "" when Git does
// not know any more, which it does for about three months.
func (r Repo) Before(t time.Time) string {
	// The log of where HEAD was, newest first.
	b, err := r.Run("", "log", "-z", "--walk-reflogs", "--date=unix", "--format=%H%x00%gd", "HEAD", "--")
	if err != nil {
		return ""
	}
	f := fields(b)
	for ; len(f) >= 2; f = f[2:] {
		_, at, _ := strings.Cut(f[1], "@{")
		when, err := strconv.ParseInt(strings.TrimSuffix(at, "}"), 10, 64)
		if err == nil && when <= t.Unix() {
			return f[0]
		}
	}
	return ""
}

// Main is the name of the branch that the others go into: the one that the
// remote calls so, else main or master if there is one; "" for none.
func (r Repo) Main(list []Ref) string {
	has := func(kind RefKind, name string) bool {
		return slices.ContainsFunc(list, func(x Ref) bool { return x.Kind == kind && x.Name == name })
	}
	if b, err := r.Run("", "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
		there := short(strings.TrimSpace(string(b)))
		if here := strings.TrimPrefix(there, "origin/"); has(Local, here) {
			return here
		}
		if has(Remote, there) {
			return there
		}
	}
	for _, name := range []string{"main", "master"} {
		if has(Local, name) {
			return name
		}
	}
	for _, name := range []string{"origin/main", "origin/master"} {
		if has(Remote, name) {
			return name
		}
	}
	return ""
}

// Committed is a file as the last commit has it, with the line ends and
// filters that it would be checked out with.
func (r Repo) Committed(path string) ([]byte, error) {
	if err := r.MayChange(); err != nil { // it can need the filter for checking out
		return nil, err
	}
	return r.Run("", "cat-file", "--filters", "HEAD:"+path)
}
