package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sushvibez/gfx/core"
)

// Frame tracing (roadmap UI-29): what each frame did and why, phase by
// phase — the bindings that re-evaluated (with where each was made), the
// view build and what caused it, layout, paint (what was painted, what
// culled, the damage), and present.
//
// The rules:
//
//   - SetTrace installs a Trace on a UI (nil removes it). Rows are
//     appended per frame in the order the work happened; Frame numbers
//     follow the UI's builds.
//   - A build's cause is "property" when a property changed since the
//     last build (core.Revision moved), "resize" when the size did, and
//     "frame" otherwise (input, animation, a forced redraw): a property
//     change shows as binding rows and a property build; a hover or an
//     animation shows as a frame build and its paint's damage, with no
//     binding rows.
//   - Binding rows come from core.SetBindingTrace; their Name is the
//     file:line of the Bind call for bindings made while tracing. Only one
//     UI can trace bindings at a time (the hook is global).
//   - Present rows are added by whoever presents (ui/shell's loops call
//     Trace.Present).
//   - With no Trace a frame does no tracing work: one nil check per phase
//     (TestTraceOffOverhead measures the baseline).

// TraceRow is one traced step.
type TraceRow struct {
	Frame  uint64        `json:"frame"`
	Phase  string        `json:"phase"` // binding, build, layout, paint, present
	Name   string        `json:"name,omitempty"`
	Dur    time.Duration `json:"ns"`
	Count  int           `json:"count,omitempty"`
	Detail string        `json:"detail,omitempty"`
}

// Trace collects rows.
type Trace struct {
	Rows []TraceRow

	frame   uint64
	lastRev uint64
	lastW   float32
	lastH   float32
	built   bool
}

// NewTrace returns an empty trace.
func NewTrace() *Trace { return &Trace{} }

func (t *Trace) add(r TraceRow) {
	r.Frame = t.frame
	t.Rows = append(t.Rows, r)
}

// Present records a present of the current frame.
func (t *Trace) Present(d time.Duration) { t.add(TraceRow{Phase: "present", Dur: d}) }

// FrameRows are the rows of one frame.
func (t *Trace) FrameRows(frame uint64) []TraceRow {
	var out []TraceRow
	for _, r := range t.Rows {
		if r.Frame == frame {
			out = append(out, r)
		}
	}
	return out
}

// LastFrame is the newest frame number.
func (t *Trace) LastFrame() uint64 { return t.frame }

// WriteJSONL writes one row a line.
func (t *Trace) WriteJSONL(w io.Writer) error {
	enc := json.NewEncoder(w)
	for _, r := range t.Rows {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return nil
}

// String is the trace as a table.
func (t *Trace) String() string {
	var b strings.Builder
	for _, r := range t.Rows {
		fmt.Fprintf(&b, "%5d %-8s %-28s %9s %5d %s\n", r.Frame, r.Phase, r.Name, r.Dur, r.Count, r.Detail)
	}
	return b.String()
}

// SetTrace installs a trace (nil removes it).
func (u *UI) SetTrace(t *Trace) {
	u.trace = t
	if t == nil {
		core.SetBindingTrace(nil)
		return
	}
	core.SetBindingTrace(func(site string, d time.Duration) {
		t.add(TraceRow{Phase: "binding", Name: site, Dur: d})
	})
}

// Trace is the installed trace (nil when off).
func (u *UI) Trace() *Trace { return u.trace }

// traceBuildStart opens a frame and returns the build's cause.
func (t *Trace) traceBuildStart(w, h float32) string {
	t.frame++
	cause := "frame"
	switch {
	case !t.built:
		cause = "first"
	case w != t.lastW || h != t.lastH:
		cause = "resize"
	case core.Revision() != t.lastRev:
		cause = "property"
	}
	t.lastW, t.lastH = w, h
	return cause
}
