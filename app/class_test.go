package app

import (
	"os"
	"strings"
	"testing"
)

func TestWindowClass(t *testing.T) {
	args := os.Args
	defer func() { os.Args = args }()
	for _, x := range []struct{ class, program, want string }{
		{"editor", "/opt/x/run", "editor"},
		{"", "/opt/x/run", "run"},
		{"", "run", "run"},
		{"", `C:\x\run.exe`, "run"},
		{"", "", "app"},
		{" two\x00 words\n", "run", "two words"},
		{"Größe", "run", "Gre"},
		{"\u4e2d", "run", "run"},
		{strings.Repeat("a", 5000), "run", strings.Repeat("a", 200)},
	} {
		os.Args = []string{x.program}
		if got := windowClass(x.class); got != x.want {
			t.Errorf("%q of %q is %q, not %q", x.class, x.program, got, x.want)
		}
	}
	os.Args = nil
	if got := windowClass(""); got != "app" {
		t.Errorf("without a name: %q", got)
	}
	if got := string(classProperty("editor")); got != "editor\x00editor\x00" {
		t.Errorf("%q", got)
	}
}
