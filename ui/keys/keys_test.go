package keys

import (
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
)

func down(r rune, k app.Key, mods string) app.KeyEvent {
	return app.KeyEvent{Down: true, Rune: r, Key: k, Ctrl: strings.Contains(mods, "c"), Shift: strings.Contains(mods, "s"), Alt: strings.Contains(mods, "a")}
}

func testMap(t *testing.T) *Map {
	t.Helper()
	m := &Map{}
	for _, b := range []struct {
		action, keys string
		reserved     bool
	}{
		{"palette", "Ctrl+Shift+P", true}, {"next", "Ctrl+Tab", true}, {"close", "Ctrl+W", false},
		{"save", "Ctrl+S", false}, {"copyAll", "Ctrl+C", false}, {"help", "F1", false},
	} {
		if err := m.Bind(b.action, b.keys, b.reserved); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func TestBindRefusesClashes(t *testing.T) {
	m := testMap(t)
	if err := m.Bind("other", "ctrl+w", false); err == nil || !strings.Contains(err.Error(), "close") {
		t.Errorf("a clash should name the other action: %v", err)
	}
	if err := m.Bind("close", "Ctrl+W", false); err != nil {
		t.Errorf("binding the same thing again: %v", err)
	}
	if err := m.Bind("other", "Ctrl+Nonsense", false); err == nil {
		t.Error("nonsense was bound")
	}
	if m.Text("other") != "" {
		t.Error("a refused binding was kept")
	}
}

func TestOverride(t *testing.T) {
	m := testMap(t)
	// Two actions swap, one is unbound, one clashes.
	got := m.Override(map[string][]string{"close": {"Ctrl+S"}, "save": {"Ctrl+W"}, "help": {}, "palette": {"Ctrl+C"}})
	if len(got) != 1 || !strings.Contains(got[0], "palette") {
		t.Errorf("problems: %q", got)
	}
	if m.Text("close") != "Ctrl+S" || m.Text("save") != "Ctrl+W" || m.Text("help") != "" {
		t.Errorf("close %q, save %q, help %q", m.Text("close"), m.Text("save"), m.Text("help"))
	}
	m = testMap(t)
	m.Override(map[string][]string{"palette": {"Ctrl+Shift+A"}})
	if r := m.Reserved(); len(r) != 2 {
		t.Errorf("an action keeps being reserved when it is rebound: %v", r)
	}
}

// Who gets each key, by what has focus.
func TestRoute(t *testing.T) {
	type want = string
	keysOf := map[string]app.KeyEvent{
		"Ctrl+Shift+P": down('p', 0, "cs"), "Ctrl+Tab": down(0, app.KeyTab, "c"), "Tab": down(0, app.KeyTab, ""),
		"Shift+Tab": down(0, app.KeyTab, "s"), "Escape": down(0, app.KeyEscape, ""), "Ctrl+C": down('c', 0, "c"),
		"Ctrl+W": down('w', 0, "c"), "Ctrl+S": down('s', 0, "c"), "a": down('a', 0, ""), "F1": down(0, app.KeyF1, ""),
		"Up": down(0, app.KeyUp, ""), "Ctrl+Left": down(0, app.KeyLeft, "c"), "AltGr+q": down('@', 0, "ca"),
	}
	for _, c := range []struct {
		name  string
		pane  bool // a pane that uses every key
		text  bool
		popup bool
		want  map[string]want
	}{
		{"terminal", true, false, false, map[string]want{
			"Ctrl+Shift+P": "palette", "Ctrl+Tab": "next", // the reserved set, and nothing else:
			"Tab": "pane", "Shift+Tab": "pane", "Escape": "pane", "Ctrl+C": "pane", "Ctrl+W": "pane",
			"Ctrl+S": "pane", "a": "pane", "F1": "pane", "Up": "pane", "Ctrl+Left": "pane", "AltGr+q": "pane"}},
		{"nothing focused", false, false, false, map[string]want{
			"Ctrl+Shift+P": "palette", "Ctrl+W": "close", "Ctrl+C": "copyAll", "F1": "help", "a": "toolkit", "Tab": "toolkit"}},
		{"text field in a pane", true, true, false, map[string]want{
			"Ctrl+Shift+P": "palette", "a": "toolkit", "Ctrl+C": "toolkit", "Ctrl+Left": "toolkit", "Up": "toolkit",
			"Escape": "toolkit", "AltGr+q": "toolkit", "Ctrl+S": "pane", "F1": "pane"}},
		{"text field in the shell", false, true, false, map[string]want{
			"a": "toolkit", "Ctrl+C": "toolkit", "Ctrl+S": "save", "AltGr+q": "toolkit"}},
		{"popup over a terminal", true, false, true, map[string]want{
			"Escape": "popup", "a": "toolkit", "Ctrl+C": "toolkit", "Ctrl+Shift+P": "toolkit"}},
	} {
		for name, w := range c.want {
			got := "toolkit"
			f := Focus{TextField: c.text, Do: func(a string) bool { got = a; return true }}
			if c.pane {
				f.Pane = func(app.KeyEvent) bool { got = "pane"; return true }
			}
			if c.popup {
				f.Popup = func(ev app.KeyEvent) bool {
					if ev.Key == app.KeyEscape {
						got = "popup"
						return true
					}
					return false
				}
			}
			r := Router{Map: testMap(t)}
			used := r.Route(keysOf[name], f)
			if got != w || used != (w != "toolkit") {
				t.Errorf("%s: %s went to %s (used %v), want %s", c.name, name, got, used, w)
			}
		}
	}
}

func TestPaneDeclines(t *testing.T) {
	r := Router{Map: testMap(t)}
	ran := ""
	f := Focus{Pane: func(app.KeyEvent) bool { return false }, Do: func(a string) bool { ran = a; return a != "save" }}
	if !r.Route(down('w', 0, "c"), f) || ran != "close" {
		t.Errorf("a key the pane leaves runs the shell's action: %q", ran)
	}
	if r.Route(down('s', 0, "c"), f) {
		t.Error("an action that cannot run now leaves the key to the toolkit")
	}
}

// A key's release goes where its press went, even when focus has moved.
func TestReleaseFollowsPress(t *testing.T) {
	r := Router{Map: testMap(t)}
	var pane []app.KeyEvent
	f := Focus{Pane: func(ev app.KeyEvent) bool { pane = append(pane, ev); return true }, Do: func(string) bool { return true }}
	up := func(ev app.KeyEvent) app.KeyEvent { ev.Down = false; return ev }

	r.Route(down('p', 0, "cs"), f)
	if used := r.Route(up(down('p', 0, "cs")), f); !used || len(pane) != 0 {
		t.Errorf("the release of a shell key reached the pane: %v", pane)
	}
	r.Route(down('a', 0, ""), f)
	r.Route(up(down('A', 0, "s")), f) // Shift went down in between
	if len(pane) != 2 || pane[1].Down {
		t.Errorf("the pane should see its release: %v", pane)
	}
	if r.Route(up(down('z', 0, "")), f) || len(pane) != 2 {
		t.Error("a release with no press is nobody's")
	}
}
