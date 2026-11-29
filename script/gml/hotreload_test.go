package gml

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/ui"
)

// label is the text of the page's "label" object in the last layout.
func label(u *ui.UI) string {
	for _, o := range u.Objects() {
		if o.Name == "label" {
			return o.Text
		}
	}
	return ""
}

// Roadmap UI-16: valid, invalid and corrected revisions. An invalid one
// (a parse error, then one that parses but does not build) leaves the
// last usable view active and reports where; fixing it mounts the new
// view once; a host-owned setting survives the whole cycle.
func TestHotReloadRevisions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "page.gml")
	write := func(src string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`Column {
    property bool compact: false
    property int completions: 0
    Component.onCompleted: completions += 1
    Text { objectName: "label"; text: "v1 " + (compact ? "compact" : "roomy") }
}`)
	env := NewEnv()
	live, err := Watch(path, env)
	if err != nil {
		t.Fatal(err)
	}
	live.SetProperty("compact", true) // the host's setting
	view := live.View()
	u := ui.New(nil, nil, view)
	frame := func() string { u.Layout(400, 300); u.Layout(400, 300); return label(u) }
	if got := frame(); got != "v1 compact" {
		t.Fatalf("first view: %q", got)
	}
	completions := func() string { return str(env.vars["completions"].(Ref).get()) }
	if completions() != "1" {
		t.Fatalf("first load completed %s times", completions())
	}

	// A parse error: the v1 view stays, the error names the place.
	write(`Column {
    property bool compact: false
    Text { objectName: "label"; text: "v2" + }
}`)
	if live.Reload() {
		t.Fatal("a revision that does not parse was mounted")
	}
	var se *SourceError
	if err := live.Err(); !errors.As(err, &se) || se.Path != path || se.Line != 3 || se.Col == 0 {
		t.Fatalf("parse error: %v (%+v)", err, se)
	}
	if got := frame(); got != "v1 compact" {
		t.Fatalf("after the parse error the view shows %q, want v1's", got)
	}

	// It parses but does not build: rejected the same way.
	write(`Column {
    property bool compact: false
    property int completions: 0
    Component.onCompleted: completions += 1
    Text { objectName: "label"; text: "v2" }
    Bogus { }
}`)
	if live.Reload() {
		t.Fatal("a revision that does not build was mounted")
	}
	if err := live.Err(); !errors.As(err, &se) || se.Line != 6 {
		t.Fatalf("build error: %v", err)
	}
	if got := frame(); got != "v1 compact" {
		t.Fatalf("after the build error the view shows %q, want v1's", got)
	}
	if live.Mounts() != 1 || completions() != "1" {
		t.Fatalf("rejected revisions mounted: mounts %d, completions %s", live.Mounts(), completions())
	}

	// Fixed: the new view mounts once, the host's setting still applies.
	write(`Column {
    property bool compact: false
    property int completions: 0
    Component.onCompleted: completions += 1
    Text { objectName: "label"; text: "v3 " + (compact ? "compact" : "roomy") }
}`)
	if !live.Reload() || live.Err() != nil {
		t.Fatalf("the fixed revision was not mounted: %v", live.Err())
	}
	var got string
	for i := 0; i < 3; i++ {
		got = frame()
	}
	if got != "v3 compact" {
		t.Fatalf("fixed view: %q, want v3 with the host's compact setting", got)
	}
	if live.Mounts() != 2 || completions() != "2" {
		t.Fatalf("the fix mounted %d times (completions %s), want once", live.Mounts()-1, completions())
	}
	// Touching the file without changing it mounts nothing.
	write(`Column {
    property bool compact: false
    property int completions: 0
    Component.onCompleted: completions += 1
    Text { objectName: "label"; text: "v3 " + (compact ? "compact" : "roomy") }
}`)
	if live.Reload() || live.Mounts() != 2 {
		t.Fatal("an unchanged file was mounted again")
	}
}

func TestSourceErrorLocations(t *testing.T) {
	cases := []struct {
		in        string
		line, col int
		msg       string
	}{
		{"gml:3:14: unexpected \"}\" in expression", 3, 14, "unexpected \"}\" in expression"},
		{"gml:6: unknown element \"Bogus\"", 6, 0, "unknown element \"Bogus\""},
		{"open page.gml: no such file", 0, 0, "open page.gml: no such file"},
	}
	for _, c := range cases {
		e := locate("p.gml", errors.New(c.in))
		if e.Line != c.line || e.Col != c.col || e.Msg != c.msg {
			t.Errorf("%q: %+v", c.in, e)
		}
	}
	if _, err := Parse("Column {\n  Text { text: ) }\n}"); err == nil || locate("x", err).Col != 16 {
		t.Fatalf("parse error column: %v", err)
	}
}
