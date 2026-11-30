package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestValidFixtureClean (roadmap UI-28): the valid fixture directory (a
// window, an inline component and a component from a qmldir module)
// reports no finding and exits 0, in text and in JSON.
func TestValidFixtureClean(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"testdata/valid"}, &out, &errb); code != 0 || out.Len() != 0 {
		t.Fatalf("exit %d, output %q (%s)", code, out.String(), errb.String())
	}
	out.Reset()
	if code := run([]string{"-json", "testdata/valid"}, &out, &errb); code != 0 {
		t.Fatalf("-json exit %d", code)
	}
	var rep Report
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Errors != 0 || len(rep.Findings) != 0 || len(rep.Files) != 2 {
		t.Errorf("report %+v", rep)
	}
}

// TestInvalidFixtureLocations: the invalid fixture exits 1 and its JSON
// keeps every finding's code, file, line and column; the text output is
// the same findings, one a line.
func TestInvalidFixtureLocations(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"-json", "testdata/invalid"}, &out, &errb); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	var rep Report
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	type loc struct {
		Code, Path string
		Line, Col  int
	}
	var got []loc
	for _, f := range rep.Findings {
		got = append(got, loc{f.Code, f.Path, f.Line, f.Col})
	}
	want := []loc{
		{"parse", "testdata/invalid/Broken.qml", 6, 16},
		{"unknown-member", "testdata/invalid/Form.qml", 6, 30},
		{"bad-handler", "testdata/invalid/Form.qml", 7, 61},
		{"unknown-type", "testdata/invalid/Form.qml", 8, 9},
	}
	if !reflect.DeepEqual(got, want) || rep.Errors != 4 {
		t.Errorf("findings\n%v\nwant\n%v", got, want)
	}
	out.Reset()
	run([]string{"testdata/invalid"}, &out, &errb)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[2], "testdata/invalid/Form.qml:7:61: bad-handler: ") {
		t.Errorf("text output:\n%s", out.String())
	}
}

// TestUsageErrors: no arguments, a missing path and a bad flag exit 2.
func TestUsageErrors(t *testing.T) {
	var out, errb bytes.Buffer
	for _, args := range [][]string{nil, {"testdata/none"}, {"-nope", "testdata/valid"}} {
		if code := run(args, &out, &errb); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
}

// TestDuplicatesReportedOnce: a component file reached from its user and
// named on its own is reported once.
func TestDuplicatesReportedOnce(t *testing.T) {
	var out, errb bytes.Buffer
	run([]string{"-json", "../../gml/testdata/strict", "../../gml/testdata/strict/widgets/Fancy.qml"}, &out, &errb)
	var rep Report
	json.Unmarshal(out.Bytes(), &rep)
	seen := map[Finding]bool{}
	for _, f := range rep.Findings {
		if seen[f] {
			t.Errorf("reported twice: %+v", f)
		}
		seen[f] = true
	}
	if rep.Errors != 10 {
		t.Errorf("%d findings, want the strict fixture's 10", rep.Errors)
	}
}
