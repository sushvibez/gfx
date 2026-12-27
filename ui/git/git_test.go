//go:build linux || windows

package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/ui/codeview"
)

// asks runs git as a user would, for what the package is held against.
func asks(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(environ(), "GIT_AUTHOR_DATE=2020-01-02T03:04:05Z", "GIT_COMMITTER_DATE=2020-01-02T03:04:05Z", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// history is a repository with a real history: this one, or the one that
// GIT_TEST_REPO names.
func history(t *testing.T) Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	r := Repo{"."}
	if d := os.Getenv("GIT_TEST_REPO"); d != "" {
		r.Dir = d
	}
	refs, err := r.Refs()
	if err != nil || refs.Head == "" {
		t.Skip("no repository: ", err)
	}
	return r
}

func log(t *testing.T, r Repo, q Query) []Commit {
	t.Helper()
	var all []Commit
	for {
		page, err := r.Log(q, len(all), 700)
		if err != nil {
			t.Fatal(err)
		}
		if all = append(all, page...); len(page) < 700 {
			return all
		}
	}
}

// TestLogAgrees: read in pages, the log of everything is git's own, and the
// graph's lines lead from each commit to its parents and nowhere else.
func TestLogAgrees(t *testing.T) {
	r := history(t)
	refs, err := r.Refs()
	if err != nil {
		t.Fatal(err)
	}
	all := log(t, r, Query{Tips: refs.Tips()})
	var got []string
	for _, c := range all {
		got = append(got, c.Hash+" "+strings.Join(c.Parents, " ")+"|"+c.Author+"|"+c.Subject)
	}
	want := asks(t, r.Dir, append([]string{"log", "--date-order", "--format=%H %P|%an|%s"}, refs.Tips()...)...)
	if strings.Join(got, "\n") != strings.TrimSpace(want) {
		t.Fatal("the log is not git's")
	}

	row := map[string]int{}
	for i, c := range all {
		row[c.Hash] = i
	}
	var g Graph
	nodes := make([]Node, len(all))
	wide, lines := 0, 0
	for i, c := range all {
		nodes[i] = g.Add(c)
		wide = max(wide, nodes[i].Width())
	}
	// leads is each line in a row by its column, with the commits that it
	// comes from, followed down from commit to commit.
	from := map[int][]string{}
	for i, c := range all {
		n := nodes[i]
		var children []string
		for _, h := range from[n.Col] {
			children = append(children, h)
		}
		for _, h := range children {
			if !slices.Contains(all[row[h]].Parents, c.Hash) {
				t.Fatalf("a line leads from %s to %s, which is no parent", h, c.Hash)
			}
			lines++
		}
		next := map[int][]string{}
		for _, s := range n.Down {
			if s.From == n.Col {
				next[s.To] = append(next[s.To], c.Hash)
			}
			if s.From != n.Col {
				next[s.To] = append(next[s.To], from[s.From]...)
			}
		}
		from = next
	}
	parents := 0
	for _, c := range all {
		for _, p := range c.Parents {
			if _, ok := row[p]; ok {
				parents++
			}
		}
	}
	if lines != parents {
		t.Errorf("%d lines for %d parents", lines, parents)
	}
	t.Logf("%d commits, %d lines, up to %d beside each other", len(all), lines, wide)

	// Filters are git's too.
	month := all[0].Time.AddDate(0, 0, -7)
	some := all[len(all)/2]
	word := strings.Fields(some.Subject + " x")[0]
	for name, x := range map[string]struct {
		q    Query
		args []string
	}{
		"text":   {Query{Text: strings.ToUpper(word)}, []string{"-i", "-F", "--grep=" + word}},
		"author": {Query{Author: some.Author}, []string{"-i", "-F", "--author=" + some.Author}},
		"since":  {Query{Since: month}, []string{"--since=" + month.Format(time.RFC3339)}},
		"path":   {Query{Path: "go.mod"}, nil},
	} {
		x.q.Tips = refs.Tips()
		args := append(append([]string{"log", "--date-order", "--format=%H"}, x.args...), x.q.Tips...)
		if x.q.Path != "" {
			args = append(args, "--", ":(top)go.mod")
		}
		want := strings.Fields(asks(t, r.Dir, args...))
		var got []string
		for _, c := range log(t, r, x.q) {
			got = append(got, c.Hash)
		}
		if len(want) == 0 || !slices.Equal(got, want) {
			t.Errorf("%s: %d commits, git has %d", name, len(got), len(want))
		}
	}
	if one, err := r.Log(Query{Tips: refs.Tips(), Text: some.Hash[:10]}, 0, 100); err != nil || len(one) != 1 || one[0].Hash != some.Hash {
		t.Errorf("by its hash: %v %v", one, err)
	}
}

// sides puts a difference back together: its lines with their signs.
func sides(x *Text) (lines []string, before, after string) {
	var a, b strings.Builder
	for i := range x.Rows() {
		r := x.Row(i)
		if r.Mark == codeview.Hunk {
			continue
		}
		text := r.Text
		for i+1 < x.Rows() && x.Row(i+1).Cont {
			i++
			text += x.Row(i).Text
		}
		if r.Cont {
			continue
		}
		sign := " "
		switch r.Mark {
		case codeview.Added:
			sign = "+"
		case codeview.Removed:
			sign = "-"
		}
		lines = append(lines, sign+text)
		if sign != "+" {
			a.WriteString(text + "\n")
		}
		if sign != "-" {
			b.WriteString(text + "\n")
		}
	}
	return lines, a.String(), b.String()
}

// TestDiffAgrees holds the differences of commits spread over the history
// against `git diff`, and the whole files against `git show`.
func TestDiffAgrees(t *testing.T) {
	r := history(t)
	refs, err := r.Refs()
	if err != nil {
		t.Fatal(err)
	}
	all := log(t, r, Query{Tips: refs.Tips()})
	files, rows, some := 0, 0, 10
	if r.Dir != "." {
		some = 40
	}
	for i := 0; i < len(all); i += max(len(all)/some, 1) {
		d, err := r.Detail(all[i].Hash)
		if err != nil {
			t.Fatal(err)
		}
		if want := strings.TrimRight(asks(t, r.Dir, "show", "-s", "--format=%B", d.Hash), "\n"); d.Message != want {
			t.Errorf("%s: message %q, want %q", d.Hash, d.Message, want)
		}
		parent := "4b825dc642cb6eb9a060e54bf8d69288fbee4904" // the empty tree
		if len(d.Parents) > 0 {
			parent = d.Parents[0]
		}
		if got, want := len(d.Files), len(strings.Fields(asks(t, r.Dir, "diff", "-M", "--name-only", "--no-renames", parent, d.Hash))); got > want || want > 0 && got == 0 {
			t.Errorf("%s: %d files, git has %d", d.Hash, got, want)
		}
		for k, f := range d.Files {
			if k == 4 {
				break
			}
			spec := Spec{Hash: d.Hash, Path: f.Path, From: f.From}
			text, err := r.Diff(spec)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"-c", "core.quotePath=false", "diff", "-M", parent, d.Hash, "--", ":(top,literal)" + f.Path}
			if f.From != "" {
				args = append(args, ":(top,literal)"+f.From)
			}
			raw := asks(t, r.Dir, args...)
			x := ParseDiff(f.Path, text)
			var want []string
			inside := false
			for _, l := range strings.Split(raw, "\n") {
				if strings.HasPrefix(l, "@@ ") {
					inside = true
				} else if inside && l != "" && l[0] != '\\' {
					want = append(want, strings.TrimSuffix(l, "\r"))
				}
			}
			got, _, _ := sides(x)
			if !slices.Equal(got, want) {
				t.Errorf("%s %s: %d lines, git has %d", d.Hash, f.Path, len(got), len(want))
			}
			files, rows = files+1, rows+len(got)
			if f.Status == 'D' || x.Note != "" || x.Rows() == 0 {
				continue
			}
			spec.Whole = true
			if text, err = r.Diff(spec); err != nil {
				t.Fatal(err)
			}
			_, before, after := sides(ParseDiff(f.Path, text))
			same := func(what, hash, path, got string) {
				want := strings.ReplaceAll(asks(t, r.Dir, "show", hash+":"+path), "\r\n", "\n")
				if strings.TrimSuffix(got, "\n") != strings.TrimSuffix(want, "\n") {
					t.Errorf("%s %s: the whole file %s is not the file", hash, path, what)
				}
			}
			same("after", d.Hash, f.Path, after)
			if f.Status == 'M' {
				same("before", parent, f.Path, before)
			}
		}
	}
	t.Logf("%d files, %d lines", files, rows)
}

// TestRepository: a small one, with what a real history may lack.
func TestRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := filepath.Join(t.TempDir(), "räpo one")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := (Repo{dir}).Refs(); err != ErrNone {
		t.Errorf("no repository: %v", err)
	}
	put := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	asks(t, dir, "init", "-q", "-b", "main")
	asks(t, dir, "config", "user.name", "Some One")
	asks(t, dir, "config", "user.email", "one@example.com")
	asks(t, dir, "config", "commit.gpgSign", "false")
	r := Repo{filepath.Join(dir, "sub")} // asked from a folder within
	refs, err := r.Refs()
	if err != nil || refs.Head != "" || len(refs.List) != 0 {
		t.Fatalf("before the first commit: %+v %v", refs, err)
	}
	put("ä b.txt", "one\ntwo\nthree\n")
	put("bin", "\x00\x01")
	asks(t, dir, "add", ".")
	asks(t, dir, "commit", "-qm", "first\n\nwith a body")
	asks(t, dir, "tag", "-a", "v1", "-m", "a tag")
	asks(t, dir, "branch", "side/x")
	asks(t, dir, "mv", "ä b.txt", "c.txt")
	put("bin", "\x00\x02")
	asks(t, dir, "commit", "-qam", "second")
	asks(t, dir, "worktree", "add", "-q", filepath.Join(filepath.Dir(dir), "two"), "side/x")
	asks(t, dir, "config", "diff.external", "false-program")
	put("c.txt", "one\nTWO\nthree\n")
	asks(t, dir, "add", ".")
	put("c.txt", "one\nTWO\nthree and more\n")

	refs, err = r.Refs()
	if err != nil || len(refs.List) != 3 || refs.Detached {
		t.Fatalf("%+v %v", refs, err)
	}
	main, side, tag := refs.List[0], refs.List[1], refs.List[2]
	if !main.Head || side.Name != "side/x" || filepath.Base(side.Worktree) != "two" || tag.Kind != Tag || tag.Hash != side.Hash {
		t.Errorf("%+v", refs.List)
	}
	d, err := r.Detail(refs.Head)
	if err != nil || len(d.Files) != 2 || d.Files[1] != (Change{'R', "c.txt", "ä b.txt"}) || d.Author != "Some One" {
		t.Fatalf("%+v %v", d, err)
	}
	if d, err = r.Detail(tag.Hash); err != nil || len(d.Files) != 2 || d.Message != "first\n\nwith a body" {
		t.Fatalf("the first commit: %+v %v", d, err)
	}
	for _, x := range []struct {
		s    Spec
		want string
		note string
	}{
		{Spec{Hash: tag.Hash, Path: "ä b.txt"}, "+one +two +three", ""},
		{Spec{Hash: refs.Head, Path: "c.txt", From: "ä b.txt"}, "", "Renamed from ä b.txt."},
		{Spec{Hash: refs.Head, Path: "bin"}, "", "This is not a text file."},
		{Spec{Which: Staged, Path: "c.txt"}, " one -two +TWO  three", ""},
		{Spec{Which: Changed, Path: "c.txt"}, " one  TWO -three +three and more", ""},
	} {
		text, err := r.Diff(x.s)
		if err != nil {
			t.Fatal(err)
		}
		p := ParseDiff(x.s.Path, text)
		lines, _, _ := sides(p)
		if got := strings.Join(lines, " "); got != x.want || p.Note != x.note {
			t.Errorf("%+v: %q %q", x.s, got, p.Note)
		}
		if x.s.Which == Changed {
			if e := p.Row(4).Emph; len(e) != 1 || e[0] != [2]int{5, 14} || p.Row(3).Emph != nil || p.Row(4).Num != [2]int{0, 3} {
				t.Errorf("within the line: %v", e)
			}
		}
	}
	w, err := r.Worktrees()
	if err != nil || len(w) != 2 || w[1].Branch != "side/x" || filepath.Base(w[0].Path) != "räpo one" {
		t.Errorf("%+v %v", w, err)
	}
	if _, err := r.Detail("--output=x"); err == nil {
		t.Error("an option is taken for a commit")
	}
}
