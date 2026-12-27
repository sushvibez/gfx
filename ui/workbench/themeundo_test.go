//go:build linux || windows

package workbench

import (
	"testing"

	"github.com/sushvibez/gfx/app"
)

// TestThemesCancel: a theme shows as soon as it is picked; Esc and Cancel go
// back to the one before, for the next start too, and Done keeps it.
func TestThemesCancel(t *testing.T) {
	system(t, true, true)
	extra := false
	o := Options{ConfigDir: t.TempDir(), Project: t.TempDir(), Sync: true,
		ThemeSwitches: []ThemeSwitch{{Title: "Extra", On: func() bool { return extra }, Set: func(on bool) { extra = on }}}}
	w := open(t, withTools(o))
	w.s.h = 900
	is := func(id string) {
		t.Helper()
		if w.s.Theme().ID != id || w.s.Colors() != w.s.Theme().Colors {
			t.Errorf("the theme is %s, want %s", w.s.Theme().ID, id)
		}
	}
	choose := func(names ...string) {
		t.Helper()
		w.s.RunCommand("themes")
		w.frame()
		for _, n := range names {
			w.press(n)
		}
	}
	choose("Nord")
	w.press("Done")
	is("nord")

	choose("Dracula", "Extra")
	is("dracula")
	w.key(0, app.KeyEscape, "")
	if w.s.dialog != nil {
		t.Fatal("the chooser stays")
	}
	is("nord")
	if extra {
		t.Error("the program's own switch stays on")
	}

	choose("Follow the system", "Solarized dark", "Solarized light")
	is("solarized-dark")
	w.press("Cancel")
	is("nord")
	if w.s.set.Theme != "nord" || w.s.set.Dark == "solarized-dark" || w.s.set.Light == "solarized-light" {
		t.Errorf("the settings are %+v", w.s.set)
	}

	w = open(t, withTools(o))
	is("nord")
}
