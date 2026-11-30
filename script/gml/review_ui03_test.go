//go:build linux

package gml_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewUI03RunnerPreservesFailedComparisonExit(t *testing.T) {
	bin := t.TempDir()
	for name, src := range map[string]string{
		"qmltestrunner": "#!/bin/sh\nexit 0\n",
		"go":            "#!/bin/sh\nprintf 'FAIL   parity: checkpoint differs\\n'\nexit 1\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(src), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", filepath.Join("..", "..", "scripts", "parity-qt.sh"))
	cmd.Env = append(os.Environ(), "QTBIN="+bin, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	output, err := cmd.CombinedOutput()
	if !strings.Contains(string(output), "checkpoint differs") {
		t.Fatalf("runner discarded comparison output: %q, err=%v", output, err)
	}
	if err == nil {
		t.Fatal("runner exited successfully after the comparison failed")
	}
}
