package pdf

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestShowContent prints the start of a page's content and its graphics
// states, for looking into a file by hand: PDF_FILE names it. With PDF_WORD
// it prints the colour that each text with the word is asked for in.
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
	if word := os.Getenv("PDF_WORD"); word != "" {
		p := NewPainter(d, Options{Font: SystemFont})
		sc := newScanner(c, d)
		var font *textFont
		ink := ""
		for {
			o, ok := sc.next()
			if !ok {
				return
			}
			switch o.name {
			case "rg":
				ink = fmt.Sprint(o.args)
			case "Tf":
				font = p.font(pg.Resources, nameArg(o, 0))
			case "Tj":
				s, _ := lastString(o.args)
				text := ""
				for _, c := range font.split(s) {
					text += string(font.runeOf(c.code))
				}
				if strings.Contains(text, word) {
					fmt.Printf("%q in %s\n", text, ink)
				}
			}
		}
	}
	fmt.Printf("%s\n", c[:min(len(c), 1500)])
	gs, _ := d.Resolve(pg.Resources["ExtGState"]).(Dict)
	for k, v := range gs {
		fmt.Printf("%s: %v\n", k, d.Resolve(v))
	}
}
