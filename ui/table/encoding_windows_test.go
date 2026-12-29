package table

import (
	"syscall"
	"testing"
	"unsafe"
)

// TestPages compares the letters with those that Windows has for the pages.
func TestPages(t *testing.T) {
	convert := syscall.NewLazyDLL("kernel32.dll").NewProc("MultiByteToWideChar")
	for name, number := range map[string]uintptr{"Windows-1252": 1252, "Windows-1250": 1250, "Windows-1251": 1251, "DOS 850": 850} {
		for c := 0x80; c < 0x100; c++ {
			in, out := [1]byte{byte(c)}, [2]uint16{}
			if n, _, err := convert.Call(number, 0, uintptr(unsafe.Pointer(&in[0])), 1, uintptr(unsafe.Pointer(&out[0])), 2); n != 1 {
				t.Fatalf("%s, %#x: %v", name, c, err)
			}
			if s, _, _ := decode(in[:], name); s != string(rune(out[0])) {
				t.Errorf("%s, %#x: %q, want %q", name, c, s, rune(out[0]))
			}
		}
	}
}
