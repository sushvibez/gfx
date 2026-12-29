package pdf

import (
	"fmt"
	"os"
	"testing"
)

// TestShowContent prints the start of a page's content and its graphics
// states, for looking into a file by hand: PDF_FILE names it.
func TestShowContent(t *testing.T) {
	name := os.Getenv("PDF_FILE")
	if name == "" {
		t.Skip("only by hand")
	}
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Load(b)
	if err != nil {
		t.Fatal(err)
	}
	pg := d.Page(0)
	c := pg.Content()
	fmt.Printf("%s\n", c[:min(len(c), 1500)])
	gs, _ := d.Resolve(pg.Resources["ExtGState"]).(Dict)
	for k, v := range gs {
		fmt.Printf("%s: %v\n", k, d.Resolve(v))
	}
}
