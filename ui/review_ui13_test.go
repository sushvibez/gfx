package ui

import "testing"

func TestReviewUI13MeasuredRowsCoverViewportAfterHeightCorrection(t *testing.T) {
	var st ListState
	var rows []*DivEl
	view := func() Element {
		rows = nil
		return List(&st, 20, 1000, func(int) Element {
			row := Div().Size(100, 5)
			rows = append(rows, row)
			return row
		}).Measured()
	}
	u := New(nil, nil, view)
	u.Layout(100, 100)
	var bottom float32
	for _, row := range rows {
		r := row.Rect()
		bottom = max(bottom, r.Y+r.H)
	}
	if bottom < 100 || len(rows) > 23 {
		t.Fatalf("measured %d rows covering %vpx of a 100px viewport, want full coverage plus bounded overscan", len(rows), bottom)
	}
}
