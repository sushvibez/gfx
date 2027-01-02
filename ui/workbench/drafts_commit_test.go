//go:build linux || windows

package workbench

import (
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// TestCommitMessageAfterCrash: what was typed of a commit's message is in its
// field again after the program has crashed, without a question. It is gone
// after the commit, and when the user has emptied it.
func TestCommitMessageAfterCrash(t *testing.T) {
	config, kept := t.TempDir(), filepath.Join(t.TempDir(), "kept")
	w, run := gitWindow(t, Options{ConfigDir: config, Drafts: kept})
	dir := w.s.project
	pause := func() {
		t.Helper()
		w.s.drafts.commits[pathKey(dir)].keep(nil)
	}
	crash := func() {
		t.Helper()
		w.crash()
		w.s.commitTexts = nil // nor does it write anything else
		w = open(t, Options{Project: dir, ConfigDir: config, Drafts: kept})
		w.register(FileTool(), DiffTool())
		w.gitPane()
		w.offers()
	}
	has := func(want string) {
		t.Helper()
		w.ask("commit")
		if got := w.s.commitText.Text.Get(); got != want {
			t.Fatalf("the message is %q, want %q", got, want)
		}
	}
	has("")
	w.typed("Name")
	if d := w.s.drafts.commits[pathKey(dir)]; d.since.IsZero() || d.timer == nil {
		t.Error("nothing waits for the pause")
	}
	pause()
	wantCopies(t, kept, "after typing", "Name")
	crash()
	wantCopies(t, kept, "after the crash", "Name")
	has("Name")
	w.typed(" it")
	pause()
	crash() // and again
	has("Name it")

	// Closing hands it over, and nothing is left or offered.
	w.s.cancelDialog()
	if err := w.s.Close(); err != nil {
		t.Fatal(err)
	}
	wantCopies(t, kept, "after closing")
	w = open(t, Options{Project: dir, ConfigDir: config, Drafts: kept})
	w.register(FileTool(), DiffTool())
	w.gitPane()
	has("Name it")

	// Emptied, it does not come back, neither from the copy nor from closing before.
	for range "Name it" {
		w.key(0, app.KeyBackspace, "")
	}
	if got := w.s.commitText.Text.Get(); got != "" {
		t.Fatalf("not emptied: %q", got)
	}
	wantCopies(t, kept, "after emptying it")
	crash()
	has("")

	// Nor after the commit.
	w.typed("Name the language")
	pause()
	wantCopies(t, kept, "before the commit", "Name the language")
	w.yes()
	if got := run("log", "-1", "--format=%s"); got != "Name the language" {
		t.Fatalf("committed: %q, %q", got, w.s.message)
	}
	wantCopies(t, kept, "after the commit")
	write(t, dir, map[string]string{"go.mod": "module other\n"})
	crash()
	has("")
}

// TestCommitMessagesOfTwoWindows: two windows had one for the same
// repository, and none is lost.
func TestCommitMessagesOfTwoWindows(t *testing.T) {
	kept := filepath.Join(t.TempDir(), "kept")
	w, _ := gitWindow(t, Options{Drafts: kept})
	dir := w.s.project
	w2 := open(t, Options{Project: dir, Drafts: kept})
	for i, x := range []*window{w, w2} {
		x.s.messageOf(dir).SetText([]string{"One", "Two"}[i])
		x.s.drafts.commits[pathKey(dir)].keep(nil)
	}
	w.crash()
	w2.crash()
	w = open(t, Options{Project: dir, Drafts: kept})
	if got := w.s.messageOf(dir).Text.Get(); got != "Two\n\nOne" && got != "One\n\nTwo" { // in the same moment
		t.Errorf("the message is %q", got)
	}
	if got := copies(t, kept); len(got) != 1 {
		t.Errorf("copies: %q", got)
	}

	// Without a folder for the settings the copy stays when it closes.
	if err := w.s.Close(); err != nil {
		t.Fatal(err)
	}
	if got := copies(t, kept); len(got) != 1 {
		t.Errorf("after closing: %q", got)
	}
}
