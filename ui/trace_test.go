package ui

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core"
)

// traceFixture: a label bound to a counter property, painted by one leaf,
// and a second leaf whose look changes with a plain variable (a hover, an
// animation: no property).
type traceFixture struct {
	count core.Property[int]
	label core.Property[string]
	hover uint64
	n1    int
	n2    int
}

func (f *traceFixture) view() Element {
	sig := uint64(len(f.label.Get()))*1000 + uint64(f.count.Get())
	return Div().Row().Children(
		Div().W(100).H(100).Children(&countingLeaf{n: &f.n1, sig: sig}),
		Div().W(100).H(100).Children(&countingLeaf{n: &f.n2, sig: f.hover}),
	)
}

func rowsOf(t *Trace, frame uint64, phase string) []TraceRow {
	var out []TraceRow
	for _, r := range t.FrameRows(frame) {
		if r.Phase == phase {
			out = append(out, r)
		}
	}
	return out
}

// TestTraceRebuildVersusDamageOnly (roadmap UI-29): a property change
// shows as the binding that re-evaluated (named by where it was made), a
// build caused by the property and a paint of that leaf's damage; a
// hover-like change with no property shows no binding, a "frame" build and
// a paint of the other leaf's damage; an idle frame paints nothing.
func TestTraceRebuildVersusDamageOnly(t *testing.T) {
	f := &traceFixture{}
	u := New(nil, nil, f.view)
	u.EnableDamage(true)
	tr := NewTrace()
	u.SetTrace(tr)
	defer u.SetTrace(nil)
	f.label.Bind(func() string { return fmt.Sprintf("n=%d", f.count.Get()) }) // made while tracing
	frame := func() uint64 { u.Layout(300, 200); u.Frame(300, 200); return tr.LastFrame() }
	frame()

	f.count.Set(1)
	fp := frame()
	b := rowsOf(tr, fp, "binding")
	if len(b) != 1 || !strings.HasPrefix(b[0].Name, "ui/trace_test.go:") {
		t.Fatalf("property frame bindings %+v, want one from trace_test.go", b)
	}
	if bl := rowsOf(tr, fp, "build"); len(bl) != 1 || bl[0].Detail != "property" {
		t.Errorf("property frame build %+v, want cause property", bl)
	}
	if p := rowsOf(tr, fp, "paint"); len(p) != 1 || !strings.HasPrefix(p[0].Detail, "damage -1,-1 ") || p[0].Count == 0 {
		t.Errorf("property frame paint %+v, want the first leaf's damage", p)
	}

	f.hover++
	fh := frame()
	if b := rowsOf(tr, fh, "binding"); len(b) != 0 {
		t.Errorf("hover frame re-evaluated bindings: %+v", b)
	}
	if bl := rowsOf(tr, fh, "build"); len(bl) != 1 || bl[0].Detail != "frame" {
		t.Errorf("hover frame build %+v, want cause frame", bl)
	}
	if p := rowsOf(tr, fh, "paint"); len(p) != 1 || !strings.HasPrefix(p[0].Detail, "damage 99,-1 ") {
		t.Errorf("hover frame paint %+v, want the second leaf's damage", p)
	}

	fi := frame()
	if p := rowsOf(tr, fi, "paint"); len(p) != 1 || !strings.HasPrefix(p[0].Detail, "no damage") {
		t.Errorf("idle frame paint %+v, want no damage", p)
	}
	if l := rowsOf(tr, fi, "layout"); len(l) != 1 || l[0].Count == 0 {
		t.Errorf("layout rows %+v", l)
	}
	tr.Present(time.Millisecond)
	if p := rowsOf(tr, fi, "present"); len(p) != 1 {
		t.Errorf("present rows %+v", p)
	}
	// The export: one JSON object a line, every row.
	var buf bytes.Buffer
	if err := tr.WriteJSONL(&buf); err != nil {
		t.Fatal(err)
	}
	n := 0
	sc := bufio.NewScanner(&buf)
	for sc.Scan() {
		var r TraceRow
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n != len(tr.Rows) {
		t.Errorf("JSONL has %d rows of %d", n, len(tr.Rows))
	}
	t.Logf("trace:\n%s", tr)
}

// TestTraceOffOverhead: the baseline with tracing off — a frame with no
// trace installed allocates exactly what a UI that never traced does, and
// the time per frame with and without tracing is logged (the measured
// overhead of turning it on).
func TestTraceOffOverhead(t *testing.T) {
	build := func(traced bool) (*UI, *traceFixture) {
		f := &traceFixture{}
		u := New(nil, nil, f.view)
		u.EnableDamage(true)
		if traced {
			u.SetTrace(NewTrace())
			u.SetTrace(nil) // on and off again
		}
		f.label.Bind(func() string { return "x" })
		u.Layout(300, 200)
		u.Frame(300, 200)
		return u, f
	}
	never, f1 := build(false)
	offAgain, f2 := build(true)
	a1 := testing.AllocsPerRun(200, func() { f1.hover++; never.Layout(300, 200); never.Frame(300, 200) })
	a2 := testing.AllocsPerRun(200, func() { f2.hover++; offAgain.Layout(300, 200); offAgain.Frame(300, 200) })
	if a1 != a2 {
		t.Errorf("allocations per frame: never traced %.1f, tracing off %.1f", a1, a2)
	}
	per := func(u *UI, f *traceFixture) time.Duration {
		const n = 2000
		start := time.Now()
		for i := 0; i < n; i++ {
			f.hover++
			u.Layout(300, 200)
			u.Frame(300, 200)
		}
		return time.Since(start) / n
	}
	off := per(never, f1)
	on, f3 := build(false)
	on.SetTrace(NewTrace())
	defer on.SetTrace(nil)
	traced := per(on, f3)
	t.Logf("per frame: tracing off %v, on %v (allocs off %.1f)", off, traced, a1)
}
