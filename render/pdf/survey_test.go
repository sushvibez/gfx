package pdf

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestSurvey goes through all pages of the files in PDF_SURVEY, a file with a
// path a line, and says what they lack, how much of their text can be told
// and how long the slowest page takes. It prints nothing of their contents.
func TestSurvey(t *testing.T) {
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
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Error(err)
			continue
		}
		d, err := Load(raw)
		if err != nil {
			fmt.Printf("%d: %v\n", n, err)
			continue
		}
		lacks := map[Lack][]int{}
		var slow time.Duration
		var slowest, chars, unknown, empty, failed, hidden int
		peak := uint64(0)
		var p *Painter
		for i := range d.PageCount() {
			if i%40 == 0 {
				p = NewPainter(d, Options{Font: SystemFont})
			}
			w, h := d.Page(i).Size()
			from := time.Now()
			_, l, err := p.Paint(context.Background(), i, 1, image.Rect(0, 0, max(int(w), 1), max(int(h), 1)))
			if err != nil {
				failed++
			}
			if took := time.Since(from); took > slow {
				slow, slowest = took, i+1
			}
			for _, x := range l {
				lacks[x] = append(lacks[x], i+1)
			}
			text, err := p.Text(context.Background(), i)
			if err != nil {
				failed++
			}
			if len(text) == 0 {
				empty++
			}
			chars += len(text)
			for _, c := range text {
				if c.Text == Unknown {
					unknown++
				}
				if c.Hidden {
					hidden++
				}
			}
			var m runtime.MemStats
			if i%20 == 0 {
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapAlloc)
			}
		}
		fmt.Printf("%d (%s, %d MB): %d pages, %d failed, %d characters, %d not told, %d unseen, %d pages without text, slowest %d with %v, heap %d MB\n",
			n, strings.TrimPrefix(filepath.Ext(path), "."), len(raw)>>20, d.PageCount(), failed, chars, unknown, hidden, empty, slowest, slow.Round(time.Millisecond), peak>>20)
		var keys []Lack
		for k := range lacks {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			fmt.Printf("   %d pages, from %d: %s\n", len(lacks[k]), lacks[k][0], k)
		}
	}
}
