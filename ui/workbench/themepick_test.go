//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/theme"
)

// system stands in for the system's own setting.
func system(t *testing.T, dark, known bool) *bool {
	was := systemDark
	t.Cleanup(func() { systemDark = was })
	systemDark = func() (bool, bool) { return dark, known }
	return &dark
}

func TestChooseTheme(t *testing.T) {
	sys := system(t, true, true)
	config := t.TempDir()
	own := theme.Palette{ID: "own", Name: "Our own", Dark: true, Panel: 0x101010, Text: 0xf0f0f0}
	extra := false
	o := Options{ConfigDir: config, Project: t.TempDir(), Sync: true, Themes: []theme.Palette{own},
		ThemeSwitches: []ThemeSwitch{{Title: "Extra", Why: "It says why.", On: func() bool { return extra }, Set: func(on bool) { extra = on }}}}
	w := open(t, withTools(o))
	w.s.h = 900
	is := func(id string) {
		t.Helper()
		if w.s.Theme().ID != id || w.s.Colors() != w.s.Theme().Colors {
			t.Errorf("the theme is %s, want %s", w.s.Theme().ID, id)
		}
	}
	is("dark")
	w.s.RunCommand("themes")
	w.frame()
	w.press("Nord")
	is("nord")
	if got := ui.CurrentTheme().Text; got != w.s.Colors().Text {
		t.Errorf("the toolkit's text is %v", got)
	}
	w.press("Our own")
	is("own")
	w.press("Extra")
	if !extra {
		t.Error("the program's own switch does nothing")
	}

	w.press("Follow the system") // the theme in use stays as the dark one
	is("own")
	w.press("Solarized light")
	is("own")
	*sys = false
	w.s.inFront = false
	w.s.askSystem(false) // as when the window comes to the front
	is("solarized-light")
	w.press("Dracula")
	is("solarized-light")
	w.press("Done")
	if w.s.dialog != nil {
		t.Error("the chooser stays")
	}

	// The next start has all of it.
	*sys = true
	w = open(t, withTools(o))
	is("dracula")
	w.s.RunCommand("themes")
	w.s.h = 900
	w.frame()
	w.press("Follow the system")
	*sys = false
	w.s.askSystem(false)
	is("dracula")
}

func TestSavedThemes(t *testing.T) {
	system(t, false, false)
	for saved, want := range map[string]string{
		`{"theme":"dark"}`: "dark", `{"theme":"light"}`: "light", `{"theme":"no more"}`: "dark", `{}`: "dark",
		`{"theme":"system"}`: "dark", `{"theme":"system","dark":"alucard"}`: "dark", `{"theme":"gruvbox-light"}`: "gruvbox-light"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(saved), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := New(Options{ConfigDir: dir, Sync: true}).Theme().ID; got != want {
			t.Errorf("%s gives %s, want %s", saved, got, want)
		}
	}
}

// TestThemeScreens draws the chooser. WORKBENCH_SHOTS keeps the pictures.
func TestThemeScreens(t *testing.T) {
	system(t, true, true)
	for _, id := range []string{"dark", "light", "nord-small"} {
		id, small := strings.CutSuffix(id, "-small")
		s := New(withTools(Options{Project: t.TempDir(), Theme: id, Sync: true}))
		s.openThemes()
		w, h := 1280, 820
		if small {
			w, h = 560, 480
		}
		c, err := NewCapture(s, w, h, 1)
		if err != nil {
			t.Skip("no GPU to draw with: ", err)
		}
		if _, err := c.Image(); err != nil {
			t.Fatal(err)
		}
		if out := os.Getenv("WORKBENCH_SHOTS"); out != "" {
			if err := c.Save(filepath.Join(out, "themes-"+id+".png")); err != nil {
				t.Fatal(err)
			}
		}
		c.Close()
	}
}
