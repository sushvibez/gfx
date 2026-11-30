package ui

import (
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"
)

// listWorkload is a 10 000-row list of labelled rows (text, a badge) in a
// 600 px view, scrolled 37 px a frame: the list path a settings page or
// an outliner exercises.
func listWorkload(measured bool) (*UI, *ListState) {
	st := &ListState{}
	u := New(nil, nil, func() Element {
		l := List(st, 24, 10000, func(i int) Element {
			return Div().Row().H(24).Gap(6).Key(i).Children(
				Text(fmt.Sprintf("row %d", i), RGB(0xffffff)),
				Div().W(30).H(16).Bg(RGB(0x3355aa)).Rounded(4),
			)
		})
		if measured {
			l = l.Measured()
		}
		return l
	})
	u.Layout(400, 600)
	return u, st
}

// frameStats runs frames of the workload and returns p50, p99 and the
// allocations per frame.
func frameStats(u *UI, st *ListState, frames int) (p50, p99 time.Duration, allocs float64) {
	var times []time.Duration
	for i := 0; i < frames; i++ {
		st.SetOffset(float32((i * 37) % 200000))
		t0 := time.Now()
		u.Layout(400, 600)
		times = append(times, time.Since(t0))
	}
	sort.Slice(times, func(a, b int) bool { return times[a] < times[b] })
	i := 0
	allocs = testing.AllocsPerRun(200, func() {
		i++
		st.SetOffset(float32((i * 37) % 200000))
		u.Layout(400, 600)
	})
	return times[len(times)/2], times[len(times)*99/100], allocs
}

func BenchmarkListScroll(b *testing.B) {
	for _, measured := range []bool{false, true} {
		b.Run(fmt.Sprint("measured=", measured), func(b *testing.B) {
			u, st := listWorkload(measured)
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				st.SetOffset(float32((i * 37) % 200000))
				u.Layout(400, 600)
			}
		})
	}
}

// TestListScrollReport (roadmap UI-31): the list workload's frame-time
// p50 and p99, allocations, bytes and work per frame, logged for
// before/after comparison; it guards the result: a plain box stays small
// (bytes per frame under 52 KB for this workload, was 67.5 KB) and the
// shared zero rare part of a box is never written.
func TestListScrollReport(t *testing.T) {
	u, st := listWorkload(false)
	w0 := u.Work()
	p50, p99, allocs := frameStats(u, st, 3000)
	w1 := u.Work()
	k := 0
	bytes := bytesPerRun(func() {
		k++
		st.SetOffset(float32(k * 37 % 200000))
		u.Layout(400, 600)
	})
	t.Logf("list scroll: p50 %v p99 %v, %.0f allocs and %d bytes per frame, %d layouts and %d builds over 3000 frames",
		p50, p99, allocs, bytes, w1.Layouts-w0.Layouts, w1.Builds-w0.Builds)
	if bytes > 52*1024 {
		t.Errorf("%d bytes per frame, want under 52 KB", bytes)
	}
	if !reflect.DeepEqual(noRare, divRare{}) {
		t.Error("the shared zero divRare was written")
	}
}
