package theme

import (
	"testing"

	"github.com/sushvibez/gfx/ui"
)

func TestGridLines(t *testing.T) {
	for _, p := range All() {
		c := p.Theme().Colors
		for name, ground := range map[string]ui.RGBA{"panel": c.Panel, "back": c.Back} {
			fine, strong := GridLines(ground, c.Text)
			f, s := contrast(Mix(ground, fine, fine.A), ground), contrast(Mix(ground, strong, strong.A), ground)
			t.Logf("%-18s %-6s fine %.2f (%.2f), strong %.2f (%.2f)", p.ID, name, f, fine.A, s, strong.A)
			if f < gridFine || f > gridFine+0.1 || s < gridStrong || s > gridStrong+0.15 {
				t.Errorf("%s, %s: %.2f and %.2f", p.ID, name, f, s)
			}
		}
	}
}
