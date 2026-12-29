package theme

import "github.com/sushvibez/gfx/ui"

// The contrast of a grid's lines with the ground: enough to be found, and far
// less than what is drawn on them has.
const (
	gridFine   = 1.4
	gridStrong = 1.9
)

// GridLines are the colours of the fine and strong lines of a grid on ground:
// the text's, as see-through as it takes for the lines to be as quiet in every
// theme.
func GridLines(ground, text ui.RGBA) (fine, strong ui.RGBA) {
	line := func(need float64) ui.RGBA {
		c := text
		for c.A = 0.05; c.A < 0.6 && contrast(Mix(ground, text, c.A), ground) < need; {
			c.A += 0.01
		}
		return c
	}
	return line(gridFine), line(gridStrong)
}
