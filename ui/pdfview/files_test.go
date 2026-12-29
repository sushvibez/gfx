//go:build linux || windows

package pdfview

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestFiles goes through the files of PDF_SURVEY, a list with a path a line,
// as a user would, with the work in the background: every page, finding and
// copying. It says how long that takes and how much memory it needs, and
// nothing of what the files contain.
func TestFiles(t *testing.T) {
	list := os.Getenv("PDF_SURVEY")
	if list == "" {
		t.Skip("only by hand")
	}
	b, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for path := range strings.Lines(string(b)) {
		if path = strings.TrimSpace(path); path == "" {
			continue
		}
		n++
		data, err := os.ReadFile(path)
		if err != nil {
			t.Error(err)
			continue
		}
		w := opened(t, "dark", data, false)
		var slowFrame time.Duration
		wait := func(what string, ok func() bool) time.Duration {
			from := time.Now()
			for !ok() {
				if time.Since(from) > 4*time.Minute {
					t.Fatalf("%d: not in time: %s", n, what)
				}
				f := time.Now()
				w.send(nil)
				slowFrame = max(slowFrame, time.Since(f))
				time.Sleep(time.Millisecond)
			}
			return time.Since(from)
		}
		rest := func() bool {
			_, more := w.v.next()
			return !more && !w.v.busy
		}
		first := wait("the first page", func() bool { return w.v != nil && w.v.book != nil && w.v.last > 0 && len(drawn(w.v)) > 0 && rest() })
		v := w.v
		var m runtime.MemStats
		var peak uint64
		all := time.Duration(0)
		for i := range len(v.pages) {
			v.goTo(i)
			w.send(nil)
			all += wait("a page", rest)
			if i%20 == 0 {
				runtime.GC()
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapAlloc)
			}
		}
		v.selectAll()
		v.copy()
		copied := wait("copying", func() bool { return v.copying == nil && rest() })
		runtime.GC()
		runtime.ReadMemStats(&m)
		v.LetGo()
		w.send(nil)
		runtime.GC()
		var after runtime.MemStats
		runtime.ReadMemStats(&after)
		fmt.Printf("%d: %d pages; first shows after %v, all in %v, copied in %v, slowest frame %v; heap at most %d MB, %d at the end, %d let go\n",
			n, len(v.pages), first.Round(time.Millisecond), all.Round(time.Millisecond), copied.Round(time.Millisecond), slowFrame.Round(time.Millisecond), peak>>20, m.HeapAlloc>>20, after.HeapAlloc>>20)
	}
}
