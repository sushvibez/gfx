//go:build linux || windows

package shell

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"
)

// page: two focusable buttons and a named count, inside a clipped strip
// whose second row is scrolled out of sight.
func semanticPage() func() ui.Element {
	var count core.Property[int]
	btn := func(name, label string, delta int) ui.Element {
		return ui.Div().Size(120, 30).Focusable().Role(ui.RoleButton, label).ObjectName(name).
			OnClick(func() { count.Set(count.Get() + delta) }).
			Children(ui.Text(label, ui.RGB(0xffffff)))
	}
	return func() ui.Element {
		return ui.Div().Col().Children(
			btn("inc", "Add", 1),
			btn("dec", "Remove", -1),
			ui.Text(fmt.Sprintf("count=%d", count.Get()), ui.RGB(0xffffff)).ObjectName("summary"),
			ui.Div().Col().Size(200, 20).Clip().Children(
				ui.Text("row 0", ui.RGB(0xffffff)).ObjectName("row"),
				ui.Div().Size(200, 40),
				ui.Text("row 1", ui.RGB(0xffffff)).ObjectName("row"),
			),
		)
	}
}

const semanticScript = `
key Tab
checkpoint first-tab
key Enter
key Tab
checkpoint second-tab
click 10,10
wait 300
checkpoint clicked
`

func TestSemanticReplayDeterministic(t *testing.T) {
	o := SemanticOptions{Width: 300, Height: 200}
	a, err := SemanticReplay(semanticPage(), semanticScript, o)
	if err != nil {
		t.Fatal(err)
	}
	b, err := SemanticReplay(semanticPage(), semanticScript, o)
	if err != nil {
		t.Fatal(err)
	}
	if d := a.Diff(b); d != "" {
		t.Fatalf("two runs differ: %s", d)
	}
	var names []string
	for _, c := range a.Checkpoints {
		names = append(names, c.Name)
	}
	if got := strings.Join(names, ","); got != "initial,first-tab,second-tab,clicked" {
		t.Fatalf("checkpoint order %s", got)
	}
	// The click lands on Add, which takes focus.
	focus := []string{"", `button "Add" #inc`, `button "Remove" #dec`, `button "Add" #inc`}
	summary := []string{"count=0", "count=0", "count=1", "count=2"}
	for i, c := range a.Checkpoints {
		if c.Focus != focus[i] {
			t.Errorf("%s: focus %q, want %q", c.Name, c.Focus, focus[i])
		}
		var s string
		var rows []bool
		for _, o := range c.Objects {
			switch o.Name {
			case "summary":
				s = o.Text
			case "row":
				rows = append(rows, o.Visible)
			}
		}
		if s != summary[i] {
			t.Errorf("%s: summary %q, want %q", c.Name, s, summary[i])
		}
		if len(rows) != 2 || !rows[0] || rows[1] {
			t.Errorf("%s: row visibility %v, want [true false] (the second row is clipped)", c.Name, rows)
		}
	}
	// Round trip through the golden-file encoding.
	back, err := ReadSemantic(a.JSON())
	if err != nil || back.Diff(a) != "" {
		t.Fatalf("JSON round trip: %v %s", err, back.Diff(a))
	}
}

// A changed focus expectation fails with the checkpoint and both values.
func TestSemanticDiffNamesTheCheckpoint(t *testing.T) {
	a, err := SemanticReplay(semanticPage(), semanticScript, SemanticOptions{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := ReadSemantic(a.JSON())
	want.Checkpoints[2].Focus = `button "Add" #inc`
	d := a.Diff(want)
	for _, s := range []string{`checkpoint 2 "second-tab"`, `after step 5`, `focus is button "Remove" #dec`, `want button "Add" #inc`} {
		if !strings.Contains(d, s) {
			t.Errorf("diff %q does not mention %q", d, s)
		}
	}
	want, _ = ReadSemantic(a.JSON())
	want.Checkpoints = want.Checkpoints[:3]
	if d := a.Diff(want); !strings.Contains(d, `"clicked" was not expected`) {
		t.Errorf("extra checkpoint: %q", d)
	}
	want, _ = ReadSemantic(a.JSON())
	want.Checkpoints[3].Objects[2].Text = "count=9"
	if d := a.Diff(want); !strings.Contains(d, `object 2 "summary"`) || !strings.Contains(d, `count=9`) {
		t.Errorf("object diff: %q", d)
	}
	if _, err := SemanticReplay(semanticPage(), "checkpoint", SemanticOptions{Width: 1, Height: 1}); err == nil {
		t.Error("a checkpoint without a name was accepted")
	}
	if _, err := SemanticReplay(semanticPage(), "wait x", SemanticOptions{Width: 1, Height: 1}); err == nil {
		t.Error("wait x was accepted")
	}
}

// A named custom control with no accessibility node is the checkpoint's
// focus by its name, and a different expectation is a focus diff
// (review UI-02 r2).
func TestSemanticFocusNamedCustomControlDiffs(t *testing.T) {
	view := func() ui.Element {
		return ui.Div().Children(
			ui.Div().Size(100, 30).Focusable().ObjectName("first"),
			ui.Div().Size(100, 30).Focusable().ObjectName("second"),
		)
	}
	got, err := SemanticReplay(view, "key Tab\ncheckpoint one", SemanticOptions{Width: 160, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	if f := got.Checkpoints[1].Focus; f != "#first" {
		t.Fatalf("focus %q, want #first", f)
	}
	want := *got
	want.Checkpoints = append([]Checkpoint(nil), got.Checkpoints...)
	want.Checkpoints[1].Focus = "#second"
	if d := got.Diff(got); d != "" {
		t.Errorf("a run differs from itself: %s", d)
	}
	if d := got.Diff(&want); !strings.Contains(d, "focus is #first, want #second") {
		t.Errorf("diff %q", d)
	}
}

// TestSemanticFocusUnnamedTabStops (roadmap UI-02 round 4): focused
// controls with no name or accessibility role are identified by their
// place in the tab order, so checkpoints tell no focus, the first and the
// second apart.
func TestSemanticFocusUnnamedTabStops(t *testing.T) {
	view := func() ui.Element {
		return ui.Div().Col().Children(ui.Div().Size(100, 30).Focusable(), ui.Div().Size(100, 30).Focusable())
	}
	r, err := SemanticReplay(view, "key Tab\ncheckpoint one\nkey Tab\ncheckpoint two", SemanticOptions{Width: 160, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{r.Checkpoints[0].Focus, r.Checkpoints[1].Focus, r.Checkpoints[2].Focus}
	if got[0] != "" || got[1] != "tab-stop 0" || got[2] != "tab-stop 1" {
		t.Errorf("focus at the checkpoints %q, want \"\", tab-stop 0, tab-stop 1", got)
	}
}
