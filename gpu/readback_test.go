package gpu

import "testing"

func TestReadSize(t *testing.T) {
	for _, c := range []struct{ size, buf, want int }{
		{4, 64, 4},
		{29, 32, 32}, // rounded up to a whole word
		{29, 30, 30}, // but never past the buffer
		{1, 64, 4},
		{64, 64, 64},
	} {
		if got := readSize(c.size, c.buf); got != c.want {
			t.Errorf("readSize(%d, %d) = %d, want %d", c.size, c.buf, got, c.want)
		}
	}
}
