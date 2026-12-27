package shell

import "testing"

func TestRoomUnits(t *testing.T) {
	for _, c := range []struct{ w, h, want int }{
		{64, 64, 1},      // a tile of 64 KB still takes a whole unit
		{4096, 64, 1},    // the unit's own shape
		{4097, 64, 2},    // one pixel more
		{2880, 1800, 21}, // 45 by 29 tiles
		{3840, 2160, 32}, // more than roomMost: not kept
	} {
		if got := roomUnits(c.w, c.h); got != c.want {
			t.Errorf("roomUnits(%d, %d) = %d, want %d", c.w, c.h, got, c.want)
		}
	}
	if roomUnits(3840, 2160) <= roomMost {
		t.Error("a 4K window's target does not fit beside the rest")
	}
}
