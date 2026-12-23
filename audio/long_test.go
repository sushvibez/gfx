package audio

import "testing"

// long marks a test of the full bucket: one that takes five seconds or
// more on a developer's machine (docs/headless-and-ci.md, "Test buckets").
// It is the test's first statement. Under -short, which is how the
// regression bucket runs (scripts/check.sh regression), the test is
// skipped; CI runs it on every push and once a day.
func long(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("long: runs in the full bucket")
	}
}

// alone marks a test that passes when its package is tested alone and
// fails when other packages are tested beside it (board issue #338): it
// is skipped under -short, because the regression bucket tests four
// packages at a time. It is not a long test, and it goes, with its calls,
// when #338 is closed.
func alone(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("fails beside other packages (board issue #338): runs in the full bucket")
	}
}
