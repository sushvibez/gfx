package render

import (
	"testing"
)

// ResetHistory under a camera that does not move (which the automatic cut
// checks cannot see): the frame after it takes nothing from the history,
// so it is the picture a first frame gives, bit for bit, and not the
// converged one the same run shows without the reset.
func TestPostResetHistory(t *testing.T) {
	const w, h = 480, 320
	at := func(i int, f func(*Post)) func(*Post, int) {
		return func(p *Post, k int) {
			if k == i {
				f(p)
			}
		}
	}
	views := taaRepeat(logDepthView, 13)
	fresh := taaFrames(t, w, h, false, true, views, at(12, (*Post).ResetMotion))
	reset := taaFrames(t, w, h, false, true, views, at(12, (*Post).ResetHistory))
	conv := taaFrames(t, w, h, false, true, views)
	worst, _ := maxDiff(fresh, reset, w, h)
	_, kept := maxDiff(reset, conv, w, h)
	t.Logf("after ResetHistory: up to %v from a frame without history; %.2f on average from the converged picture", worst, kept)
	if worst > 0 {
		t.Fatalf("ResetHistory: the picture kept up to %v of the history", worst)
	}
	if kept < 0.3 {
		t.Fatalf("the history made no difference (%.2f): the test shows nothing", kept)
	}
}
