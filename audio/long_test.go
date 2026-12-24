package audio

import "testing"

// long marks a test of the full bucket: one that takes five seconds or
// more on a developer's machine (docs/headless-and-ci.md, "Test buckets").
// It is the test's first statement. Under -short, which is how the
// regression bucket runs (scripts/check.sh regression), the test is
// skipped; the full bucket runs it, where it can run at all.
func long(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("long: runs in the full bucket")
	}
}
