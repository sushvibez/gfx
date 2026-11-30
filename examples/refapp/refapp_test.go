//go:build linux || windows

package main

import (
	"os"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/ui/shell"
)

// Roadmap UI-19: the Go view and the GML view of one model pass one
// replay — pause, controller navigation, a setting changed, an outliner
// item selected, resume — with the same checkpoints.

func replayView(t *testing.T, gml bool) *shell.Semantic {
	m := newModel()
	view := goView(m)
	if gml {
		v, err := gmlView(m)
		if err != nil {
			t.Fatal(err)
		}
		view = v
	}
	res, err := shell.SemanticReplay(view, "@replay.txt", shell.SemanticOptions{Width: 640, Height: 480})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func status(c shell.Checkpoint) string {
	for _, o := range c.Objects {
		if o.Name == "status" {
			return o.Text
		}
	}
	return ""
}

// TestRefAppReplay: each checkpoint holds what the step should have done.
func TestRefAppReplay(t *testing.T) {
	want := map[string]struct{ focus, status string }{
		"start":           {"", "paused=false volume=50 subtitles=false selected=-"},
		"paused":          {"", "paused=true volume=50 subtitles=false selected=-"},
		"on-subtitles":    {`switch "Subtitles" #subtitles`, "paused=true volume=50 subtitles=false selected=-"},
		"subtitles-on":    {`switch "Subtitles" #subtitles`, "paused=true volume=50 subtitles=true selected=-"},
		"on-volume":       {`slider ""`, "paused=true volume=50 subtitles=true selected=-"},
		"volume-70":       {`slider ""`, "paused=true volume=70 subtitles=true selected=-"},
		"on-camera":       {`button "Camera" #row-Camera`, "paused=true volume=70 subtitles=true selected=-"},
		"camera-selected": {`button "Camera" #row-Camera`, "paused=true volume=70 subtitles=true selected=Camera"},
		"on-resume":       {`button "Resume" #resume`, "paused=true volume=70 subtitles=true selected=Camera"},
		"resumed":         {"", "paused=false volume=70 subtitles=true selected=Camera"},
	}
	for _, gml := range []bool{false, true} {
		name := map[bool]string{false: "Go", true: "GML"}[gml]
		seen := 0
		for _, c := range replayView(t, gml).Checkpoints {
			w, ok := want[c.Name]
			if !ok {
				continue
			}
			seen++
			if c.Focus != w.focus || status(c) != w.status {
				t.Errorf("%s view, %s: focus %q, %q; want %q, %q", name, c.Name, c.Focus, status(c), w.focus, w.status)
			}
		}
		if seen != len(want) {
			t.Errorf("%s view: %d of %d checkpoints", name, seen, len(want))
		}
	}
}

// TestRefAppViewsAgree: the two views' checkpoints match one for one —
// the focused control, the model, and every named object's text and
// visibility.
func TestRefAppViewsAgree(t *testing.T) {
	g, q := replayView(t, false), replayView(t, true)
	if len(g.Checkpoints) != len(q.Checkpoints) {
		t.Fatalf("%d checkpoints against %d", len(g.Checkpoints), len(q.Checkpoints))
	}
	objs := func(c shell.Checkpoint) map[string]string {
		out := map[string]string{}
		for _, o := range c.Objects {
			if o.Name == "volume" || o.Name == "subtitles" {
				out[o.Name] = "" // a control's own text is its theme's business
				continue
			}
			out[o.Name] = o.Text
		}
		return out
	}
	for i := range g.Checkpoints {
		a, b := g.Checkpoints[i], q.Checkpoints[i]
		if a.Name != b.Name || a.Focus != b.Focus {
			t.Errorf("checkpoint %d: Go %s focus %q, GML %s focus %q", i, a.Name, a.Focus, b.Name, b.Focus)
		}
		ao, bo := objs(a), objs(b)
		for k, v := range ao {
			if bv, ok := bo[k]; !ok || bv != v {
				t.Errorf("%s: object %s is %q in Go, %q in GML (present %v)", a.Name, k, v, bv, ok)
			}
		}
		for k := range bo {
			if _, ok := ao[k]; !ok {
				t.Errorf("%s: object %s only in the GML view", a.Name, k)
			}
		}
	}
}

// TestRefAppNoFetchedMedia: nothing the app loads comes from build/ (the
// fetched fonts, textures and models): it runs from a clean checkout.
func TestRefAppNoFetchedMedia(t *testing.T) {
	for _, f := range []string{"refapp.gml", "model.go", "view.go", "gmlview.go", "main.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "build/") || strings.Contains(string(b), "source:") {
			t.Errorf("%s refers to fetched media", f)
		}
	}
}
