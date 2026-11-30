package replay

import (
	"strings"
	"testing"
)

func TestReviewG03RejectsTrailingReplayData(t *testing.T) {
	const replay = `{"version":1,"fixture":"test","seed":0,"tickHz":60,"length":1,"records":[]}`
	for _, suffix := range []string{"\n{", "\n" + replay} {
		if _, err := Read(strings.NewReader(replay + suffix)); err == nil {
			t.Errorf("accepted trailing data %q after the replay", suffix)
		}
	}
	if _, err := Read(strings.NewReader(replay + "\n\t ")); err != nil {
		t.Errorf("rejected trailing whitespace: %v", err)
	}
}

func TestReviewG03ReadReportsOrderAndVersion(t *testing.T) {
	for _, tc := range []struct {
		header, records, message string
	}{
		{"1", `[{"tick":0},{"tick":0}]`, "record 1 is tick 0, not after tick 0"},
		{"1", `[{"tick":2}]`, "past the run's 2 ticks"},
		{"2", `[]`, "unsupported version 2"},
	} {
		src := `{"version":` + tc.header + `,"fixture":"test","seed":0,"tickHz":60,"length":2,"records":` + tc.records + `}`
		if _, err := Read(strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("Read(%s): got %v, want %q", tc.records, err, tc.message)
		}
	}
}
