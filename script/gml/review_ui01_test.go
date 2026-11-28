//go:build linux || windows

package gml_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewUI01QtOverlaySelectsSecondItem(t *testing.T) {
	runner := os.Getenv("GFX_REVIEW_QT_TESTRUNNER")
	if runner == "" {
		t.Skip("set GFX_REVIEW_QT_TESTRUNNER to Qt 6.10.1 qmltestrunner")
	}
	t.Setenv("QT_QPA_PLATFORM", "offscreen")
	t.Setenv("QT_QUICK_BACKEND", "software")
	style, _, _ := strings.Cut(loadParityCorpus(t).Qt.Style, " (")
	t.Setenv("QT_QUICK_CONTROLS_STYLE", style)

	out := t.TempDir()
	overlay := filepath.Join(parityDir, "overlay_menu")
	generator := filepath.Join("..", "..", "scripts", "qml_interact_gen.py")
	host, err := exec.Command("python3", generator, filepath.Join(overlay, "steps.txt"), filepath.Join(overlay, "Main.qml"), out).CombinedOutput()
	if err != nil {
		t.Fatalf("generate Qt host: %v\n%s", err, host)
	}
	checkpoint := fmt.Sprintf("        shoot(%q);", filepath.ToSlash(filepath.Join(out, "02.png")))
	if !strings.Contains(string(host), checkpoint) {
		t.Fatalf("Qt host lacks step 2 capture %s", checkpoint)
	}
	assertion := `        compare(findChild(page.item, "summary").text, "picked=Copy behind=0 menu=false modal=false", "overlay_menu checkpoint 2");`
	source := strings.Replace(string(host), checkpoint, checkpoint+"\n"+assertion, 1)
	path := filepath.Join(out, "tst_overlay.qml")
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := exec.Command(runner, "-input", path).CombinedOutput()
	if err != nil {
		t.Fatalf("Qt overlay checkpoint: %v\n%s", err, result)
	}
}
