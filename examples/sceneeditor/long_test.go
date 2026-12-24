//go:build linux || windows || js

package main

import "testing"

// long marks a test of the full bucket: one that takes five seconds or
// more on a developer's GPU (docs/headless-and-ci.md, "Test buckets"). It
// is the test's first statement. Under -short, which is how the regression
// bucket runs (scripts/check.sh regression), the test is skipped; CI runs
// it on every push and once a day.
func long(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("long: runs in the full bucket")
	}
}
