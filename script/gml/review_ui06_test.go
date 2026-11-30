//go:build linux || windows

package gml_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewUI06KnownFixtureBlockersAreMarked(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(parityDir, "matrix.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, "\t")
		if len(f) == 5 && f[0] == "behavior" {
			status[f[1]] = f[2]
		}
	}
	for _, fixture := range loadParityCorpus(t).Cases {
		switch {
		case fixture.ID == "virtual_list" && strings.Contains(fixture.Current.GMLBuildError, "contentY"):
			if got := status["ListView.contentY"]; got != "unsupported" {
				t.Errorf("ListView.contentY status = %q despite the recorded build error", got)
			}
			const nav = "ListView keyNavigationEnabled and isCurrentItem"
			if got := status[nav]; got != "experimental" {
				t.Errorf("%s status = %q, want experimental while the fixture cannot run", nav, got)
			}
		case fixture.ID == "editable_text" && strings.Contains(fixture.Current.GMLBuildError, "lineCount"):
			if got := status["TextArea.lineCount"]; got != "unsupported" {
				t.Errorf("TextArea.lineCount status = %q despite the recorded build error", got)
			}
		}
	}
}
