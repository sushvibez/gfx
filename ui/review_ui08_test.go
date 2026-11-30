package ui

import "testing"

func TestReviewUI08BlockingModalRejectsOutsideFocusRequest(t *testing.T) {
	u := New(nil, nil, func() Element {
		outside := Div().Size(60, 20).Focusable().FocusID("outside").RequestFocus()
		inside := Div().Size(60, 20).Focusable().FocusID("inside")
		return Div().Children(outside, Modal(inside, RGBA{A: 0.4}, func() {}))
	})
	u.Layout(400, 300)
	if got := u.FocusedID(); got != "inside" {
		t.Fatalf("focus = %q with a blocking modal, want inside", got)
	}
}
