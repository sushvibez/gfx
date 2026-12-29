//go:build linux || windows

package table

import (
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui/workbench"
)

// TestLarge measures a file near the limits, by hand: TABLE_LARGE is set.
func TestLarge(t *testing.T) {
	if os.Getenv("TABLE_LARGE") == "" {
		t.Skip("TABLE_LARGE is not set")
	}
	var b strings.Builder
	b.WriteString("Refs,Value,Footprint,Maker,Number,Qty,Price,Note\n")
	for i := 0; i < maxRows-1 && b.Len() < maxFile-400; i++ {
		fmt.Fprintf(&b, "\"R%d,R%d\",%dk,Resistor_SMD:R_0402_1005Metric,A maker of parts,RC%07d-%d,%d,%d.%02d,\"a note, and more of it, number %d, to fill\"\n", i, i+1, i*7919%1000, i, i%10, i%97, i%50, i%100, i)
	}
	if os.Getenv("TABLE_LARGE") == "1252" {
		b.WriteString("\"\xb5\",1,2,3,4,5,6,7\n")
	}
	data := b.String()
	b.Reset()
	heap := func() float64 {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return float64(m.HeapAlloc) / (1 << 20)
	}
	w := open(t, "dark", "small.csv", "a,b\n1,2\n", false)
	small := w.v
	if err := os.WriteFile(w.file+"x.csv", []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%.1f MB, %d lines", float64(len(data))/(1<<20), strings.Count(data, "\n"))
	data = ""
	runtime.GC()
	before := heap()
	var most float64
	step := func(what string, until func() bool) {
		t.Helper()
		start, longest, frames := time.Now(), time.Duration(0), 0
		for !until() || frames < 3 {
			if time.Since(start) > 2*time.Minute {
				t.Fatal("not in time: " + what)
			}
			at := time.Now()
			w.send(nil)
			if d := time.Since(at); d > longest {
				longest = d
			}
			if frames++; frames%20 == 0 {
				most = max(most, heap())
			}
			time.Sleep(4 * time.Millisecond)
		}
		t.Logf("%-28s %6.2f s, longest frame %v", what, time.Since(start).Seconds(), longest.Round(time.Millisecond))
	}
	rest := func() bool {
		return w.v != small && w.v.data != nil && !w.v.loading && !w.v.busy && w.v.widths != nil
	}
	w.s.OpenFile(w.file + "x.csv")
	step("open", rest)
	v := w.v
	t.Logf("%d rows", v.data.Rows())
	runtime.GC()
	t.Logf("%.0f MB with it, most %.0f MB, %.0f MB before", heap(), most, before)
	v.sortBy(1, false)
	step("sort as text", rest)
	v.sortBy(6, true)
	step("sort as numbers", rest)
	v.find = "number 4999"
	v.sort()
	step("filter", rest)
	t.Logf("%d rows are left", len(v.order))
	v.find = ""
	v.sort()
	step("all again", rest)
	n := 0
	step("scroll 200 frames", func() bool { v.scroll(0, 700); n++; return n > 200 })
	w.key(app.KeyEvent{Key: app.KeyEnd, Ctrl: true})
	step("to the end", rest)
	w.press("Show the text")
	step("as text", func() bool { return true })
	w.press("Show the table")
	step("as a table again", rest)
	v.choose(Options{Encoding: "Windows-1250"})
	step("another encoding", rest)
	runtime.GC()
	t.Logf("%.0f MB with it, most %.0f MB", heap(), most)
	for i := range 3 { // what a closed file leaves must not pile up
		v = w.v
		w.s.ClosePane(workbench.FileID + ":small.csvx.csv")
		step("closed", func() bool { return v.data == nil })
		v, w.v = nil, small
		for range 3 {
			runtime.GC()
		}
		t.Logf("%.0f MB after", heap())
		if i < 2 {
			w.s.OpenFile(w.file + "x.csv")
			step("open again", rest)
			w.press("Show the text")
		}
	}
	if out := os.Getenv("TABLE_HEAP"); out != "" {
		h, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		if err := pprof.WriteHeapProfile(h); err != nil {
			t.Fatal(err)
		}
	}
}
