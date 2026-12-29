package pdf

import (
	"cmp"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestCompare measures pages against pictures that another program has made
// of them: PDF_LIST is a file with a "path|page" a line, PDF_THEIRS the
// folder of its pictures, named name-page.png, and PDF_SHOTS the folder for
// ours and theirs side by side.
func TestCompare(t *testing.T) {
	list, theirs, out := os.Getenv("PDF_LIST"), os.Getenv("PDF_THEIRS"), os.Getenv("PDF_SHOTS")
	if list == "" || theirs == "" || out == "" {
		t.Skip("only by hand")
	}
	b, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	type score struct {
		name       string
		worst, all float64
		at         image.Point
		lacks      []Lack
	}
	var scores []score
	for l := range strings.Lines(string(b)) {
		l = strings.TrimSpace(l)
		path, no, _ := strings.Cut(l, "|")
		page, _ := strconv.Atoi(no)
		name := strings.TrimSuffix(filepath.Base(path), ".pdf") + "-" + no
		f, err := os.Open(filepath.Join(theirs, name+".png"))
		if err != nil {
			t.Error(err)
			continue
		}
		other, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Error(name, err)
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Error(err)
			continue
		}
		d, err := Load(raw)
		if err != nil {
			t.Error(name, err)
			continue
		}
		r := other.Bounds()
		w, _ := d.Page(page - 1).Size()
		ours, lacks, err := NewPainter(d, Options{Font: SystemFont}).Paint(context.Background(), page-1, float64(r.Dx())/float64(w), r)
		if err != nil {
			t.Error(name, err)
			continue
		}
		white := image.NewRGBA(r)
		draw.Draw(white, r, image.White, image.Point{}, draw.Src)
		draw.Draw(white, r, other, r.Min, draw.Over)
		s := score{name: name, lacks: lacks}
		// Squares of 12 pixels, so that smoother edges count for little.
		const n = 12
		var sum float64
		count := 0
		for y := r.Min.Y; y+n <= r.Max.Y; y += n {
			for x := r.Min.X; x+n <= r.Max.X; x += n {
				var diff [3]int
				for j := range n {
					for i := range n {
						p, q := ours.PixOffset(x+i, y+j), white.PixOffset(x+i, y+j)
						for k := range 3 {
							diff[k] += int(ours.Pix[p+k]) - int(white.Pix[q+k])
						}
					}
				}
				v := 0.0
				for _, d := range diff {
					v = max(v, float64(max(d, -d))/n/n)
				}
				sum += v
				count++
				if v > s.worst {
					s.worst, s.at = v, image.Pt(x, y)
				}
			}
		}
		s.all = sum / float64(count)
		scores = append(scores, s)
		// Side by side, ours on the left: the page, and its worst place.
		near := image.Rect(-360, -200, 360, 200).Add(s.at).Intersect(r)
		for kind, part := range map[string]image.Rectangle{"both-": r, "worst-": near} {
			both := image.NewRGBA(image.Rect(0, 0, 2*part.Dx()+8, part.Dy()))
			draw.Draw(both, part.Sub(part.Min), ours, part.Min, draw.Src)
			draw.Draw(both, part.Sub(part.Min).Add(image.Pt(part.Dx()+8, 0)), white, part.Min, draw.Src)
			to, err := os.Create(filepath.Join(out, kind+name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(to, both); err != nil {
				t.Fatal(err)
			}
			if err := to.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
	slices.SortFunc(scores, func(a, b score) int { return cmp.Compare(b.worst, a.worst) })
	for _, s := range scores {
		fmt.Printf("%-36s worst %5.1f at %-11v mean %5.2f, %d notes\n", s.name, s.worst, s.at, s.all, len(s.lacks))
	}
}
