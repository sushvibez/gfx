package ui

import (
	"testing"

	"github.com/sushvibez/gfx/app"
)

func TestReviewUI07DisabledFocusRequestDoesNotCaptureTab(t *testing.T) {
	u := New(nil, nil, func() Element {
		return Div().Col().Children(
			Div().Size(40, 20).Focusable().FocusID("disabled").
				Access(Access{Role: RoleButton, Name: "Disabled", Disabled: true}).RequestFocus(),
			Div().Size(40, 20).Focusable().FocusID("enabled"),
		)
	})
	u.Layout(100, 80)
	if got := u.FocusedID(); got == "disabled" {
		t.Error("disabled control received focus during layout")
	}
	u.Key(app.KeyEvent{Down: true, Key: app.KeyTab})
	if got := u.FocusedID(); got != "enabled" {
		t.Fatalf("Tab focused %q, want enabled control", got)
	}
	u.Layout(100, 80)
	if got := u.FocusedID(); got != "enabled" {
		t.Fatalf("rebuilding with a disabled focus request stole focus: %q", got)
	}
}
