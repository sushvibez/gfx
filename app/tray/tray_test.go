package tray

import (
	"image"
	"testing"
	"unicode/utf16"
)

func pics(px ...int) (out []image.Image) {
	for _, n := range px {
		out = append(out, image.NewNRGBA(image.Rect(0, 0, n, n)))
	}
	return out
}

func TestNearest(t *testing.T) {
	list := pics(32, 16, 64, 24)
	for px, want := range map[int]int{8: 16, 16: 16, 20: 24, 24: 24, 40: 64, 64: 64, 100: 64} {
		if got := nearest(list, px).Bounds().Dx(); got != want {
			t.Errorf("%d: %d, want %d", px, got, want)
		}
	}
}

func TestShort(t *testing.T) {
	for s, want := range map[string]string{"": "", "12345": "12345", "123456": "1234…", "123 567": "123…", "😀😀": "😀😀", "😀😀😀": "😀😀…", "abc😀😀": "abc…"} {
		got := short(s, 5)
		if got != want || len(utf16.Encode([]rune(got))) > 5 {
			t.Errorf("%q: %q, want %q", s, got, want)
		}
	}
}
