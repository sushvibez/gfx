package pdf

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// drawPage draws a whole page.
func drawPage(t testing.TB, d *Document, page int, scale float64) (*image.RGBA, []Lack) {
	t.Helper()
	p := NewPainter(d, Options{Font: SystemFont})
	w, h := d.Page(page).Size()
	img, lacks, err := p.Paint(context.Background(), page, scale, image.Rect(0, 0, int(float64(w)*scale+0.5), int(float64(h)*scale+0.5)))
	if err != nil {
		t.Fatal(err)
	}
	return img, lacks
}

// TestDrawFiles draws files named by hand, for looking at: PDF_FILES is a
// list of files or folders, PDF_SHOTS where the pictures go, PDF_PAGE and
// PDF_SCALE which page and how large.
func TestDrawFiles(t *testing.T) {
	out := os.Getenv("PDF_SHOTS")
	if out == "" || os.Getenv("PDF_FILES") == "" {
		t.Skip("only by hand")
	}
	scale, page := 1.0, 1
	if v, err := strconv.ParseFloat(os.Getenv("PDF_SCALE"), 64); err == nil {
		scale = v
	}
	if v, err := strconv.Atoi(os.Getenv("PDF_PAGE")); err == nil {
		page = v
	}
	var files []string
	for _, f := range filepath.SplitList(os.Getenv("PDF_FILES")) {
		if more, _ := filepath.Glob(filepath.Join(f, "*.pdf")); more != nil {
			files = append(files, more...)
		} else {
			files = append(files, f)
		}
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".pdf")
		b, err := os.ReadFile(f)
		if err != nil {
			t.Error(err)
			continue
		}
		start := time.Now()
		d, err := Load(b)
		if err != nil {
			fmt.Printf("%-40s %v\n", name, err)
			continue
		}
		img, lacks := drawPage(t, d, min(page, d.PageCount())-1, scale)
		fmt.Printf("%-40s %d pages, %d ms %q\n", name, d.PageCount(), time.Since(start).Milliseconds(), lacks)
		w, err := os.Create(filepath.Join(out, fmt.Sprintf("%s-%d.png", name, page)))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(w, img); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
