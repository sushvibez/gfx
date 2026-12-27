package files

import (
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestRewriteKeeps: creation time, compression and streams stay, by an
// exchange and without one.
func TestRewriteKeeps(t *testing.T) {
	defer func() { swap = exchange }()
	for _, can := range []bool{true, false} {
		dir := t.TempDir()
		path := filepath.Join(dir, "a.txt")
		put(t, path, strings.Repeat("old ", 20000))
		if out, err := exec.Command("compact", "/c", path).CombinedOutput(); err != nil {
			t.Skipf("no compression here: %v %s", err, out)
		}
		name, _ := syscall.UTF16PtrFromString(path)
		h, err := syscall.CreateFile(name, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		made := syscall.NsecToFiletime(time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC).UnixNano())
		if err := syscall.SetFileTime(h, &made, nil, nil); err != nil {
			t.Fatal(err)
		}
		syscall.CloseHandle(h)
		swap = exchange
		if !can {
			swap = func(string, string, string) error { return errNoExchange }
		}
		if err := Rewrite(path, []byte(strings.Repeat("new ", 20000))); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		st := fi.Sys().(*syscall.Win32FileAttributeData)
		if st.CreationTime != made {
			t.Errorf("exchange %v: made at %v", can, time.Unix(0, st.CreationTime.Nanoseconds()))
		}
		if st.FileAttributes&attrCompressed == 0 {
			t.Errorf("exchange %v: not compressed any more", can)
		}
		put(t, path+":more", "kept")
		if err := Rewrite(path, []byte("newer")); err != nil {
			t.Errorf("exchange %v, a file with a stream: %v", can, err)
		}
		if b, _ := os.ReadFile(path + ":more"); string(b) != "kept" {
			t.Errorf("exchange %v: the stream holds %q", can, b)
		}
	}
}

// encrypted is a file that says it is that. No real one: Windows would make
// a key for the user.
type encrypted struct{ os.FileInfo }

func (e encrypted) Sys() any {
	return &syscall.Win32FileAttributeData{FileAttributes: attrEncrypted}
}

func TestEncrypted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	put(t, path, "old")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if Rewritable(fi) != nil || Rewritable(encrypted{fi}) == nil {
		t.Error("only the encrypted one is refused")
	}
}

// TestRewriteStillWriting: a program has the file open in a way that lets it
// be taken away, and writes to it afterwards.
func TestRewriteStillWriting(t *testing.T) {
	defer func() { atSwap = func() {} }()
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	put(t, path, "old")
	was := Sum(sha256.Sum256([]byte("old")))
	atSwap = func() {
		name, _ := syscall.UTF16PtrFromString(path)
		h, err := syscall.CreateFile(name, syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Error(err)
			return
		}
		go func() {
			time.Sleep(40 * time.Millisecond)
			var n uint32
			syscall.WriteFile(h, []byte("theirs"), &n, nil)
			syscall.CloseHandle(h)
		}()
	}
	if _, err := RewriteIf(path, []byte("new"), &was); err != ErrChanged {
		t.Error(err)
	}
	holds(t, dir, map[string]string{"a.txt": "theirs"})
}
