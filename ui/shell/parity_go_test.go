//go:build linux || windows

package shell

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"
)

var updateGoParity = flag.Bool("update-go-parity", false, "re-record testdata/parity_go/settings.semantic.json")

// goSettings is the direct Go counterpart of the GML settings_form
// fixture, with an outliner beside it: a name field, a switch, a stepped
// slider, a theme combo box, a Reset button, a summary line, and a list
// of outliner rows that Enter selects.
type goSettings struct {
	name     *ui.InputState
	notify   core.Property[bool]
	volume   core.Property[float32]
	theme    core.Property[int]
	themeOpn core.Property[bool]
	selected core.Property[int]
	rows     []string
}

func newGoSettings() *goSettings {
	s := &goSettings{name: ui.NewInput(""), rows: []string{"World", "Camera", "Light", "Player"}}
	s.volume.Set(50)
	s.selected.Set(-1)
	return s
}

func (s *goSettings) view() ui.Element {
	themes := []string{"Dark", "Light", "System"}
	user := s.name.Text.Get()
	if user == "" {
		user = "-"
	}
	sel := "-"
	if i := s.selected.Get(); i >= 0 {
		sel = s.rows[i]
	}
	var rows []ui.Element
	for i, r := range s.rows {
		i := i
		rows = append(rows, ui.Div().H(22).Focusable().FocusID("row-"+r).Role(ui.RoleListItem, r).
			OnClick(func() { s.selected.Set(i) }).Children(ui.Text(r, ui.RGB(0xffffff))))
	}
	form := ui.Div().Col().Gap(8).Children(
		ui.Input(s.name, 200),
		ui.Switch(&s.notify, "Notify"),
		ui.Slider(&s.volume, 200).Range(0, 100).Step(10, false),
		ui.ComboBox(&s.theme, &s.themeOpn, ui.ComboOpts{Items: themes}),
		ui.Button("Reset", ui.ButtonOpts{OnClick: func() {
			s.name.SetText("")
			s.notify.Set(false)
			s.volume.Set(50)
			s.theme.Set(0)
		}}),
		ui.Text(fmt.Sprintf("user=%s notify=%v volume=%d theme=%s selected=%s",
			user, s.notify.Get(), int(s.volume.Get()+0.5), themes[s.theme.Get()], sel), ui.RGB(0xffffff)).ObjectName("summary"),
	)
	return ui.Div().Row().Gap(16).Children(form, ui.Div().Col().W(160).Children(rows...).ObjectName("outliner"))
}

// Roadmap UI-05: the Go fixture's semantic replay is CPU-only, runs in
// routine CI as part of go test, and on a failure names the fixture and
// checkpoint and leaves the actual result and the diff as CI artifacts.
func TestParityGoSettingsSemantic(t *testing.T) {
	const golden = "testdata/parity_go/settings.semantic.json"
	replay := func() *Semantic {
		r, err := SemanticReplay(newGoSettings().view, "@testdata/parity_go/settings.steps", SemanticOptions{Width: 480, Height: 360})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a, b := replay(), replay()
	if d := a.Diff(b); d != "" {
		t.Fatalf("go settings fixture: two replays differ: %s", d)
	}
	summary := map[string]string{}
	for _, c := range a.Checkpoints {
		for _, o := range c.Objects {
			if o.Name == "summary" {
				summary[c.Name] = o.Text
			}
		}
	}
	for cp, want := range map[string]string{
		"typed-name":     "user=Ada notify=false volume=50 theme=Dark selected=-",
		"switch-on":      "user=Ada notify=true volume=50 theme=Dark selected=-",
		"slider-stepped": "user=Ada notify=true volume=70 theme=Dark selected=-",
		"reset":          "user=- notify=false volume=50 theme=Dark selected=-",
		"outliner-row":   "user=- notify=false volume=50 theme=Dark selected=Camera",
	} {
		if summary[cp] != want {
			p := WriteArtifact("parity/go_settings", "actual.semantic.json", a.JSON())
			t.Errorf("go settings fixture, checkpoint %q: summary %q, want %q (actual result: %s)", cp, summary[cp], want, p)
		}
	}
	if *updateGoParity {
		if err := os.WriteFile(golden, a.JSON(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (record it with -update-go-parity)", err)
	}
	want, err := ReadSemantic(raw)
	if err != nil {
		t.Fatal(err)
	}
	if d := a.Diff(want); d != "" {
		WriteArtifact("parity/go_settings", "actual.semantic.json", a.JSON())
		p := WriteArtifact("parity/go_settings", "diff.txt", []byte("go settings fixture: "+d+"\n"))
		t.Fatalf("go settings fixture: %s (artifact: %s)", d, p)
	}
}

// TestParityGoSettingsNative (roadmap UI-05): the same Go fixture played
// through the native headless render path, one PNG per step, as the smoke
// in scripts/check.sh runs it (GFX_PARITY_SHOTS names the directory the
// PNGs go to; a temporary one otherwise). The semantic checks stay in the
// CPU-only test above; this one asserts every step rendered.
func TestParityGoSettingsNative(t *testing.T) {
	needGPU(t)
	dir := os.Getenv("GFX_PARITY_SHOTS")
	if dir == "" {
		dir = t.TempDir()
	} else if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const script = "testdata/parity_go/settings.steps"
	raw, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	steps, err := ParseScript(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(dir, "go_settings.png")
	view := newGoSettings().view
	err = RunScript(Options{Width: 760, Height: 360}, Hooks{Init: func(*App) (func() ui.Element, error) { return view, nil }}, "@"+script, base)
	if err != nil {
		t.Fatal(err)
	}
	shots, _ := filepath.Glob(filepath.Join(dir, "go_settings*.png"))
	if len(shots) != len(steps)+1 {
		t.Fatalf("go settings fixture: %d PNGs for %d steps (want the page plus one per step): %v", len(shots), len(steps), shots)
	}
	for _, p := range shots {
		if fi, err := os.Stat(p); err != nil || fi.Size() == 0 {
			t.Errorf("go settings fixture: %s is missing or empty", p)
		}
	}
}
