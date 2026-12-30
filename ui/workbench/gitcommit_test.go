//go:build !js

package workbench

import "testing"

// TestCommitMessageIsKept: a message without its commit is there again after
// the window was closed, with the question open or not, and after another
// project; a commit that was made leaves nothing.
func TestCommitMessageIsKept(t *testing.T) {
	config := t.TempDir()
	w, run := gitWindow(t, Options{ConfigDir: config})
	dir := w.s.project
	again := func() {
		t.Helper()
		if err := w.s.Close(); err != nil {
			t.Fatal(err)
		}
		w = open(t, Options{Project: dir, ConfigDir: config})
		w.register(FileTool(), DiffTool())
		w.gitPane()
	}
	has := func(want string) {
		t.Helper()
		w.ask("commit")
		if got := w.s.commitText.Text.Get(); got != want {
			t.Fatalf("the message is %q, want %q", got, want)
		}
	}
	has("")
	w.typed("Name the language")
	w.s.cancelDialog()
	again()
	has("Name the language")
	w.s.commitText.SetText("Name it\n\nand say why")
	again() // from the open question
	has("Name it\n\nand say why")
	w.s.cancelDialog()
	w.s.OpenProject(t.TempDir())
	w.s.OpenProject(dir)
	w.s.Refresh()
	has("Name it\n\nand say why")
	w.yes()
	if got := run("log", "-1", "--format=%B"); got != "Name it\n\nand say why" {
		t.Fatalf("committed: %q", got)
	}
	write(t, dir, map[string]string{"go.mod": "module other\n"})
	again()
	has("")
}
