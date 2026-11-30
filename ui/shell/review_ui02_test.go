//go:build linux || windows

package shell

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/ui"
)

func TestReviewUI02FocusIdentityAndAccessibleNames(t *testing.T) {
	view := func() ui.Element {
		return ui.Div().Col().Children(
			ui.Div().Size(100, 30).Focusable().Role(ui.RoleButton, "").ObjectName("save").
				Children(ui.Text("Save", ui.RGB(0xffffff))),
			ui.Div().Size(100, 30).Role(ui.RoleButton, "Open recent project").ObjectName("recent").
				Children(ui.Text("Recent", ui.RGB(0xffffff))),
		)
	}
	result, err := SemanticReplay(view, "key Tab\ncheckpoint focused", SemanticOptions{Width: 160, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Checkpoints[1].Focus; got != `button "Save" #save` {
		t.Errorf("focus = %q, want the accessible label and object identity", got)
	}
	if !strings.Contains(string(result.JSON()), "Open recent project") {
		t.Error("checkpoint omits an unfocused object's accessible name")
	}
}

func TestReviewUI02VisibleRowsExcludeListOverscan(t *testing.T) {
	var state ui.ListState
	view := func() ui.Element {
		return ui.Div().Col().Children(
			ui.List(&state, 20, 10000, func(i int) ui.Element {
				return ui.Div().Size(100, 20).ObjectName(fmt.Sprintf("row-%d", i))
			}).W(100).H(40),
		)
	}
	result, err := SemanticReplay(view, "checkpoint rows", SemanticOptions{Width: 150, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	var visible []string
	for _, object := range result.Checkpoints[1].Objects {
		if object.Visible {
			visible = append(visible, object.Name)
		}
	}
	if got := strings.Join(visible, ","); got != "row-0,row-1" {
		t.Fatalf("visible rows = %s, want row-0,row-1", got)
	}
}

func TestReviewUI02VirtualWaitFiresPressAndHold(t *testing.T) {
	options := SemanticOptions{Width: 160, Height: 100, Settle: time.Millisecond}
	for _, tc := range []struct {
		name              string
		wait              int
		wantHolds, clicks int
	}{
		{name: "short", wait: 10, clicks: 1},
		{name: "long", wait: 1000, wantHolds: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var holds, clicks int
			view := func() ui.Element {
				return ui.Div().Size(100, 40).OnPressAndHold(func() { holds++ }).OnClick(func() { clicks++ })
			}
			script := fmt.Sprintf("press 10,10\nwait %d\nrelease 10,10\ncheckpoint released", tc.wait)
			if _, err := SemanticReplay(view, script, options); err != nil {
				t.Fatal(err)
			}
			if holds != tc.wantHolds || clicks != tc.clicks {
				t.Fatalf("wait %d ms produced holds=%d clicks=%d, want holds=%d clicks=%d", tc.wait, holds, clicks, tc.wantHolds, tc.clicks)
			}
		})
	}
}

func TestReviewUI02FocusIdentifiesNamedCustomControl(t *testing.T) {
	view := func() ui.Element {
		return ui.Div().Size(100, 30).Focusable().ObjectName("custom")
	}
	result, err := SemanticReplay(view, "key Tab\ncheckpoint focused", SemanticOptions{Width: 160, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	got := result.Checkpoints[1]
	if len(got.Objects) != 1 || !got.Objects[0].Focused {
		t.Fatalf("custom control did not receive focus: %+v", got.Objects)
	}
	if !strings.Contains(got.Focus, "#custom") {
		t.Errorf("checkpoint focus = %q, want named focus identity #custom", got.Focus)
	}
}

func TestReviewUI02CheckpointDistinguishesUnnamedFocusFromNoFocus(t *testing.T) {
	activations := 0
	view := func() ui.Element {
		return ui.Div().Size(100, 30).Focusable().OnClick(func() { activations++ })
	}
	result, err := SemanticReplay(view, "key Tab\ncheckpoint focused\nkey Enter", SemanticOptions{Width: 160, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	if activations != 1 {
		t.Fatalf("Enter activated the focused control %d times, want once", activations)
	}
	if initial, focused := result.Checkpoints[0].Focus, result.Checkpoints[1].Focus; initial != "" || focused == "" {
		t.Errorf("focus before Tab = %q, after Tab = %q, want only the latter to identify a control", initial, focused)
	}
}

func TestReviewUI02FocusDiffDistinguishesDuplicateAccessibleLabels(t *testing.T) {
	replay := func(firstID string) *Semantic {
		t.Helper()
		activated := ""
		view := func() ui.Element {
			editButton := func(id string) ui.Element {
				rank := 1
				if id == firstID {
					rank = 0
				}
				return ui.Div().Size(100, 30).Focusable().FocusID(id).TabIndex(rank).
					Role(ui.RoleButton, "Edit").OnClick(func() { activated = id })
			}
			return ui.Div().Col().Children(editButton("edit-first"), editButton("edit-second"))
		}
		result, err := SemanticReplay(view, "key Tab\ncheckpoint focused\nkey Enter", SemanticOptions{Width: 160, Height: 100})
		if err != nil {
			t.Fatal(err)
		}
		if activated != firstID {
			t.Fatalf("Enter activated %q, want %q", activated, firstID)
		}
		return result
	}
	want := replay("edit-first")
	got := replay("edit-second")
	if diff := got.Diff(want); !strings.Contains(diff, `"focused"`) || !strings.Contains(diff, "focus is") {
		t.Errorf("moving focus between two Edit buttons produced diff %q, want a focus mismatch at the focused checkpoint", diff)
	}
}

func TestReviewUI02UnnamedFocusUsesTabTraversalOrder(t *testing.T) {
	view := func() ui.Element {
		return ui.Div().Col().Children(
			ui.Div().Size(100, 30).Focusable().TabIndex(1),
			ui.Div().Size(100, 30).Focusable().TabIndex(0),
		)
	}
	result, err := SemanticReplay(view, "key Tab\ncheckpoint first\nkey Tab\ncheckpoint second", SemanticOptions{Width: 160, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"tab-stop 0", "tab-stop 1"} {
		if got := result.Checkpoints[i+1].Focus; got != want {
			t.Errorf("checkpoint %d focus = %q, want %q", i+1, got, want)
		}
	}
}
