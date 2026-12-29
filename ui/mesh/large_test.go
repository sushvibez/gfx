//go:build linux || windows

package mesh

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sushvibez/gfx/ui/workbench"
)

// sheet is a binary STL of 2 n x n triangles, all of them one part.
func sheet(n int) []byte {
	out := make([]byte, 84, 84+100*n*n)
	binary.LittleEndian.PutUint32(out[80:], uint32(2*n*n))
	at := func(i, j int) [3]float64 {
		return [3]float64{100 * float64(i) / float64(n), 100 * float64(j) / float64(n), 5 * math.Sin(float64(i)/90) * math.Cos(float64(j)/70)}
	}
	for i := range n {
		for j := range n {
			a, b, c, d := at(i, j), at(i+1, j), at(i+1, j+1), at(i, j+1)
			for _, t := range [2][3][3]float64{{a, b, c}, {a, c, d}} {
				out = append(out, make([]byte, 12)...)
				for _, p := range t {
					for _, v := range p {
						out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(v)))
					}
				}
				out = append(out, 0, 0)
			}
		}
	}
	return out
}

// TestLargePrint: a scan is one part of many triangles. It must reach the
// graphics card in portions, as many parts do: the window goes on all the while.
func TestLargePrint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scan.stl")
	if err := os.WriteFile(path, sheet(1000), 0o600); err != nil {
		t.Fatal(err)
	}
	s := workbench.New(workbench.Options{Name: "tests", Project: filepath.Dir(path), Theme: "dark", Tools: []workbench.Tool{workbench.FilesTool(), workbench.FileTool(Viewer())}})
	c, err := workbench.NewCapture(s, 1300, 800, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := c.Frame(); err != nil {
		t.Fatal(err)
	}
	c.Longest = 0
	began := time.Now()
	s.OpenFile(path)
	for on := map[string]bool{}; !on["Triangles 2,000,000"]; time.Sleep(time.Millisecond) {
		if time.Since(began) > time.Minute {
			t.Fatal("it does not open within a minute")
		}
		if err := c.Send(nil, nil); err != nil {
			t.Fatal(err)
		}
		clear(on)
		names(c.UI().AccessTree(), on)
	}
	for range 5 {
		if err := c.Send(nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("open after %v, the longest frame took %v", time.Since(began).Round(time.Millisecond), c.Longest.Round(time.Millisecond))
	if c.Longest > 700*time.Millisecond { // generous, for slow computers
		t.Errorf("a frame took %v", c.Longest)
	}
}
