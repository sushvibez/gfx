package app

import (
	"errors"
	"testing"
)

// TestRunsCode: nothing that would be run is handed to the system to open.
func TestRunsCode(t *testing.T) {
	for _, name := range []string{"a.exe", "A.EXE", "a.exe.", "a.exe . ", "film.mp4.bat", "x.cmd", "x.ps1", "x.lnk", "x.msi", "x.js", "x.vbs", "x.py", "x.sh", "x.desktop", "x.url", "x.jar", "x.reg", "x.scr", "dir.mp4/x.com"} {
		if !RunsCode(name) {
			t.Errorf("%q would be opened", name)
		}
		if err := OpenFile(name); !errors.Is(err, ErrRunsCode) {
			t.Errorf("opening %q: %v", name, err)
		}
	}
	for _, name := range []string{"film.mp4", "a.b/film.MKV", "x.pdf", "x.zip", "x.docx", "x.stl", "x.bin", "README", ".hidden", "exe"} {
		if RunsCode(name) {
			t.Errorf("%q is taken for a program", name)
		}
	}
}
