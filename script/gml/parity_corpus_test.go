//go:build linux || windows

package gml_test

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/script/gml"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/shell"
)

// The UI parity reference corpus (roadmap UI-01): five original fixtures
// in testdata/parity, each paired with a Go example and a page of the
// QML-Examples-Collection, with its inputs, the outputs Qt produces and
// the result each engine gave when it was last recorded. See
// testdata/parity/README.md.

type parityCorpus struct {
	Version int `json:"version"`
	Qt      struct {
		Version, Kit, Runner, Platform, Style, Settle string
	} `json:"qt"`
	Font struct {
		File      string `json:"file"`
		PixelSize int    `json:"pixelSize"`
	} `json:"font"`
	Window struct {
		Width, Height int
	} `json:"window"`
	Recorded string       `json:"recorded"`
	Cases    []parityCase `json:"cases"`
}

type parityCase struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	File           string   `json:"file"`
	Steps          string   `json:"steps"`
	Scope          []string `json:"scope"`
	Initial        []string `json:"initial"`
	InitialSummary string   `json:"initialSummary"` // the summary Text's exact text in Qt before any step
	Checkpoints    []struct {
		After   int    `json:"after"`
		Expect  string `json:"expect"`
		Summary string `json:"summary"` // the summary Text's exact text in Qt after that step
	} `json:"checkpoints"`
	Pairs   map[string]string `json:"pairs"`
	Current struct {
		Qt            string `json:"qt"`
		GML           string `json:"gml"`
		Go            string `json:"go"`
		GMLBuildError string `json:"gmlBuildError"`
		// GMLDiffers lists the checkpoints (by step) where our summary
		// text differs from Qt's, as last recorded.
		GMLDiffers []int `json:"gmlDiffers"`
	} `json:"current"`
}

const parityDir = "testdata/parity"

func loadParityCorpus(t *testing.T) parityCorpus {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(parityDir, "corpus.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c parityCorpus
	dec := json.NewDecoder(strings.NewReader(string(b)))
	if err := dec.Decode(&c); err != nil {
		t.Fatalf("corpus.json: %v", err)
	}
	return c
}

// Every case states its initial state, inputs, observable outputs, Qt
// version, fixture font and scope, and the result each engine gave.
func TestParityCorpusManifest(t *testing.T) {
	c := loadParityCorpus(t)
	if c.Version != 1 || c.Qt.Version == "" || c.Qt.Runner == "" || c.Qt.Style == "" ||
		c.Font.File == "" || c.Font.PixelSize <= 0 || c.Window.Width <= 0 || c.Window.Height <= 0 || c.Recorded == "" {
		t.Fatalf("corpus header incomplete: %+v", c)
	}
	scopes := map[string]bool{}
	ids := map[string]bool{}
	for _, k := range c.Cases {
		t.Run(k.ID, func(t *testing.T) {
			if k.ID == "" || ids[k.ID] {
				t.Fatalf("missing or duplicate id %q", k.ID)
			}
			ids[k.ID] = true
			if k.Title == "" || len(k.Scope) == 0 || len(k.Initial) == 0 || k.InitialSummary == "" || len(k.Checkpoints) == 0 {
				t.Fatal("title, scope, initial state and checkpoints are all required")
			}
			if k.Current.Qt == "" || k.Current.GML == "" || k.Current.Go == "" {
				t.Fatal("a current result is required for Qt, gml and Go")
			}
			for _, need := range []string{"gml", "go", "corpus"} {
				if k.Pairs[need] == "" {
					t.Fatalf("pairs.%s is required", need)
				}
			}
			// The Go pairing names real example directories.
			for _, f := range strings.Fields(k.Pairs["go"]) {
				if strings.HasPrefix(f, "examples/") {
					p := filepath.Join("..", "..", strings.TrimRight(f, ",;)"))
					if _, err := os.Stat(p); err != nil {
						t.Errorf("paired example %s: %v", f, err)
					}
				}
			}
			src, err := os.ReadFile(filepath.Join(parityDir, k.File))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(src), "import QtQuick") {
				t.Error("fixture must be plain QML that Qt loads too")
			}
			script, err := os.ReadFile(filepath.Join(parityDir, k.Steps))
			if err != nil {
				t.Fatal(err)
			}
			steps, err := shell.ParseScript(string(script))
			if err != nil {
				t.Fatalf("%s: %v", k.Steps, err)
			}
			prev := 0
			for _, cp := range k.Checkpoints {
				if cp.After <= prev || cp.After > len(steps) || cp.Expect == "" || cp.Summary == "" {
					t.Errorf("checkpoint after step %d (of %d) out of order or empty", cp.After, len(steps))
				}
				prev = cp.After
			}
			scopes[k.ID] = true
		})
	}
	// The five families UI-01 names.
	for _, id := range []string{"settings_form", "overlay_menu", "virtual_list", "editable_text", "animated_panel"} {
		if !scopes[id] {
			t.Errorf("corpus lacks %s", id)
		}
	}
}

// The recorded gml result must stay true: when the engine changes what a
// fixture does at load, this fails until corpus.json is re-recorded.
func TestParityCorpusRecordedGMLBuild(t *testing.T) {
	c := loadParityCorpus(t)
	for _, k := range c.Cases {
		t.Run(k.ID, func(t *testing.T) {
			path := filepath.Join(parityDir, k.File)
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			doc, err := gml.LoadStringAt(string(src), filepath.Dir(path), gml.NewEnv())
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			v := ui.New(nil, nil, doc.View())
			v.Layout(float32(c.Window.Width), float32(c.Window.Height))
			tree := v.AccessTree().String()
			got := ""
			if strings.Contains(tree, "gml error:") {
				got = tree
			}
			switch want := k.Current.GMLBuildError; {
			case want == "" && got != "":
				t.Fatalf("recorded as building, but:\n%s", got)
			case want != "" && !strings.Contains(got, want):
				t.Fatalf("recorded build error %q, got:\n%s\n(re-record current.gml and current.gmlBuildError in corpus.json)", want, tree)
			}
		})
	}
}

var updateSemantic = flag.Bool("update-semantic", false, "rewrite testdata/parity/*/semantic.json from this build")

// Roadmap UI-02: each fixture that builds replays its steps with no GPU,
// twice, to the same semantic result, which must match its recorded
// semantic.json (go test -run TestParitySemanticReplay -update-semantic
// re-records). The result is OUR engine's, a regression record; the Qt
// side joins through UI-03.
func TestParitySemanticReplay(t *testing.T) {
	c := loadParityCorpus(t)
	for _, k := range c.Cases {
		t.Run(k.ID, func(t *testing.T) {
			if k.Current.GMLBuildError != "" {
				t.Skipf("does not build yet (%s)", k.Current.GMLBuildError)
			}
			path := filepath.Join(parityDir, k.File)
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			replay := func() *shell.Semantic {
				doc, err := gml.LoadStringAt(string(src), filepath.Dir(path), gml.NewEnv())
				if err != nil {
					t.Fatal(err)
				}
				r, err := shell.SemanticReplay(doc.View(), "@"+filepath.Join(parityDir, k.Steps),
					shell.SemanticOptions{Width: c.Window.Width, Height: c.Window.Height})
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			a, b := replay(), replay()
			if d := a.Diff(b); d != "" {
				t.Fatalf("two replays differ: %s", d)
			}
			golden := filepath.Join(parityDir, k.ID, "semantic.json")
			if *updateSemantic {
				if err := os.WriteFile(golden, a.JSON(), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			raw, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (record it with -update-semantic)", err)
			}
			want, err := shell.ReadSemantic(raw)
			if err != nil {
				t.Fatal(err)
			}
			if d := a.Diff(want); d != "" {
				shell.WriteArtifact("parity/"+k.ID, "actual.semantic.json", a.JSON())
				p := shell.WriteArtifact("parity/"+k.ID, "diff.txt", []byte(k.ID+": "+d+"\n"))
				t.Fatalf("%s: %s\n(if the change is intended, re-record with -update-semantic and update corpus.json's current.gml; artifact: %s)", k.ID, d, p)
			}
		})
	}
}

// Our engine's summary text at each checkpoint against Qt's recorded one:
// the checkpoints where they differ must be exactly current.gmlDiffers, so
// a fix (or a regression) shows up as a failure until corpus.json is
// re-recorded.
func TestParityGMLMatchesQt(t *testing.T) {
	c := loadParityCorpus(t)
	for _, k := range c.Cases {
		t.Run(k.ID, func(t *testing.T) {
			if k.Current.GMLBuildError != "" {
				t.Skipf("does not build yet (%s)", k.Current.GMLBuildError)
			}
			raw, err := os.ReadFile(filepath.Join(parityDir, k.ID, "semantic.json"))
			if err != nil {
				t.Fatal(err)
			}
			sem, err := shell.ReadSemantic(raw)
			if err != nil {
				t.Fatal(err)
			}
			summaryAt := func(step int) (string, bool) {
				for _, cp := range sem.Checkpoints {
					if cp.Step == step {
						for _, o := range cp.Objects {
							if o.Name == "summary" {
								return o.Text, true
							}
						}
					}
				}
				return "", false
			}
			var differs []int
			if got, _ := summaryAt(0); got != k.InitialSummary {
				differs = append(differs, 0)
				t.Logf("initial: ours %q, Qt %q", got, k.InitialSummary)
			}
			for _, cp := range k.Checkpoints {
				got, ok := summaryAt(cp.After)
				if !ok || got != cp.Summary {
					differs = append(differs, cp.After)
					t.Logf("after step %d: ours %q, Qt %q", cp.After, got, cp.Summary)
				}
			}
			if fmt.Sprint(differs) != fmt.Sprint(k.Current.GMLDiffers) && !(len(differs) == 0 && len(k.Current.GMLDiffers) == 0) {
				shell.WriteArtifact("parity/"+k.ID, "differs-from-qt.txt", []byte(fmt.Sprintf("%s: checkpoints differing from Qt %v, recorded %v\n", k.ID, differs, k.Current.GMLDiffers)))
				t.Fatalf("checkpoints differing from Qt: %v, recorded %v (re-record current.gmlDiffers and current.gml)", differs, k.Current.GMLDiffers)
			}
		})
	}
}

// qtSummaries runs a corpus case in Qt (the generated QtTest host, Basic
// style, offscreen, software) and returns the summary text before any
// step (index 0) and after each step: the Qt side of the comparison,
// read back rather than asserted inside Qt, so a difference can be shown
// step by step (roadmap UI-03).
func qtSummaries(t *testing.T, runner string, k parityCase) []string {
	t.Helper()
	out := t.TempDir()
	dir := filepath.Join(parityDir, k.ID)
	host, err := exec.Command("python3", filepath.Join("..", "..", "scripts", "qml_interact_gen.py"),
		filepath.Join(dir, "steps.txt"), filepath.Join(dir, "Main.qml"), out).CombinedOutput()
	if err != nil {
		t.Fatalf("generate the Qt host: %v\n%s", err, host)
	}
	// After every capture, log the summary on one line.
	src := regexp.MustCompile(`(        shoot\("[^"]*/(\d+)\.png"\);)`).ReplaceAllString(string(host),
		"$1\n        console.log(\"PARITY $2 \" + JSON.stringify(findChild(page.item, \"summary\").text));")
	path := filepath.Join(out, "tst_"+k.ID+".qml")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(runner, "-input", path)
	cmd.Env = append(os.Environ(), "QT_QPA_PLATFORM=offscreen", "QT_QUICK_BACKEND=software", "QT_QUICK_CONTROLS_STYLE=Basic")
	res, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Qt: %v\n%s", err, res)
	}
	var got []string
	for _, m := range regexp.MustCompile(`PARITY (\d+) (".*")`).FindAllStringSubmatch(string(res), -1) {
		var s string
		if err := json.Unmarshal([]byte(m[2]), &s); err != nil {
			t.Fatalf("Qt summary %s: %v", m[2], err)
		}
		got = append(got, s)
	}
	return got
}

// qtDiff compares Qt's summaries with a case's recorded ones and
// describes each difference: the step, the checkpoint's expectation in
// words, and both texts.
func qtDiff(k parityCase, got []string) []string {
	var out []string
	check := func(step int, expect, want string) {
		have := "(no summary: the run stopped)"
		if step < len(got) {
			have = fmt.Sprintf("%q", got[step])
		}
		if step >= len(got) || got[step] != want {
			out = append(out, fmt.Sprintf("%s, after step %d (%s): Qt shows %s, recorded %q", k.ID, step, expect, have, want))
		}
	}
	check(0, "the initial state", k.InitialSummary)
	for _, cp := range k.Checkpoints {
		check(cp.After, cp.Expect, cp.Summary)
	}
	return out
}

// The Qt side of every checkpoint (opt-in: set GFX_QT_TESTRUNNER to Qt
// 6.10.1's qmltestrunner): each case runs in Qt and its summaries must
// equal the recorded ones; a difference is reported per step. Default go
// test runs skip it: nothing here needs Qt otherwise.
func TestParityQtCheckpoints(t *testing.T) {
	runner := os.Getenv("GFX_QT_TESTRUNNER")
	if runner == "" {
		t.Skip("set GFX_QT_TESTRUNNER to Qt 6.10.1's qmltestrunner")
	}
	c := loadParityCorpus(t)
	for _, k := range c.Cases {
		t.Run(k.ID, func(t *testing.T) {
			if d := qtDiff(k, qtSummaries(t, runner, k)); len(d) > 0 {
				shell.WriteArtifact("parity/"+k.ID, "qt-diff.txt", []byte(strings.Join(d, "\n")+"\n"))
				t.Fatalf("Qt differs from the recorded corpus:\n  %s", strings.Join(d, "\n  "))
			}
		})
	}
}

// The runner's diff is readable: a deliberately wrong expectation for
// one checkpoint fails with that step, its meaning and both texts, and the
// untouched case passes (opt-in like TestParityQtCheckpoints).
func TestParityQtRunnerReportsDiff(t *testing.T) {
	runner := os.Getenv("GFX_QT_TESTRUNNER")
	if runner == "" {
		t.Skip("set GFX_QT_TESTRUNNER to Qt 6.10.1's qmltestrunner")
	}
	c := loadParityCorpus(t)
	var k parityCase
	for _, cc := range c.Cases {
		if cc.ID == "animated_panel" {
			k = cc
		}
	}
	got := qtSummaries(t, runner, k)
	if d := qtDiff(k, got); len(d) != 0 {
		t.Fatalf("the recorded case differs: %v", d)
	}
	k.Checkpoints[0].Summary = "open=true x=99" // a wrong expectation
	d := qtDiff(k, got)
	want := `animated_panel, after step 1 (open=true; once settled the panel is at x=0 and the button reads Close panel): Qt shows "open=true x=0", recorded "open=true x=99"`
	if len(d) != 1 || d[0] != want {
		t.Fatalf("diff:\n%v\nwant\n%s", d, want)
	}
}

// Roadmap UI-06: the support matrix (testdata/parity/matrix.tsv). Every
// supported or partial row names evidence that exists and holds: a Go
// test that is defined somewhere in the repository, or a corpus checkpoint
// of a fixture that builds, where our summary equals Qt's.
func TestParitySupportMatrix(t *testing.T) {
	c := loadParityCorpus(t)
	cases := map[string]parityCase{}
	for _, k := range c.Cases {
		cases[k.ID] = k
	}
	tests := map[string]bool{}
	root := filepath.Join("..", "..")
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "build" || d.Name() == "examples" || strings.HasPrefix(d.Name(), ".")) && p != root {
			return filepath.SkipDir
		}
		if strings.HasSuffix(p, "_test.go") {
			b, _ := os.ReadFile(p)
			for _, line := range strings.Split(string(b), "\n") {
				if strings.HasPrefix(line, "func Test") {
					tests[strings.TrimPrefix(strings.SplitN(line, "(", 2)[0], "func ")] = true
				}
			}
		}
		return nil
	})
	raw, err := os.ReadFile(filepath.Join(parityDir, "matrix.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	rows := 0
	for n, line := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rows++
		f := strings.Split(line, "\t")
		if len(f) != 5 {
			t.Errorf("line %d: %d columns, want 5: %q", n+1, len(f), line)
			continue
		}
		area, name, status, evidence, note := f[0], f[1], f[2], strings.Fields(f[3]), f[4]
		at := fmt.Sprintf("line %d (%s %s)", n+1, area, name)
		if area != "import" && area != "type" && area != "behavior" {
			t.Errorf("%s: area %q", at, area)
		}
		if seen[area+"/"+name] {
			t.Errorf("%s: duplicate row", at)
		}
		seen[area+"/"+name] = true
		switch status {
		case "supported", "partial":
			if len(evidence) == 0 {
				t.Errorf("%s: %s with no evidence", at, status)
			}
		case "unsupported", "experimental":
		default:
			t.Errorf("%s: status %q", at, status)
		}
		if status != "supported" && strings.TrimSpace(note) == "" {
			t.Errorf("%s: %s with no note", at, status)
		}
		for _, ev := range evidence {
			kind, ref, _ := strings.Cut(ev, ":")
			switch kind {
			case "test":
				if !tests[ref] {
					t.Errorf("%s: no test named %s", at, ref)
				}
			case "replay":
				id, stepStr, _ := strings.Cut(ref, "@")
				k, ok := cases[id]
				step, err := strconv.Atoi(stepStr)
				switch {
				case !ok || err != nil:
					t.Errorf("%s: bad replay reference %q", at, ref)
				case k.Current.GMLBuildError != "":
					t.Errorf("%s: %s does not build, so it is no evidence", at, id)
				case slices.Contains(k.Current.GMLDiffers, step):
					t.Errorf("%s: %s differs from Qt at step %d, so it is no evidence", at, id, step)
				case step != 0 && !slices.ContainsFunc(k.Checkpoints, func(cp struct {
					After   int    `json:"after"`
					Expect  string `json:"expect"`
					Summary string `json:"summary"`
				}) bool {
					return cp.After == step
				}):
					t.Errorf("%s: %s has no checkpoint after step %d", at, id, step)
				}
			default:
				t.Errorf("%s: evidence %q is neither test: nor replay:", at, ev)
			}
		}
	}
	if rows < 20 {
		t.Fatalf("only %d rows", rows)
	}
}
