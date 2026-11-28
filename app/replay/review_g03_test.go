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
