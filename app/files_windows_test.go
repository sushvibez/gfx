package app

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"unsafe"
)

// TestDroppedFiles sends a window that is never shown what Explorer sends
// when files are let go over it, the older way.
func TestDroppedFiles(t *testing.T) {
	onThread(t)
	w, err := NewWindow(Options{Width: 300, Height: 200, Hidden: true})
	if err != nil {
		t.Skip(err)
	}
	defer w.Destroy()
	w.AcceptFiles(true)
	want := []string{`C:\some folder\a picture.png`, `D:\名前.txt`}
	data, err := hdropData(want, uint16(30*w.Scale()), uint16(20*w.Scale()))
	if err != nil {
		t.Fatal(err)
	}
	h := globalCopy(data)
	if h == 0 {
		t.Fatal("no memory")
	}
	sendMessageW(w.hwnd, wmDropFiles, h, 0) // the window frees it
	got := w.FileDrops()
	if len(got) != 1 || !slices.Equal(got[0].Paths, want) || got[0].X < 29 || got[0].X > 31 || got[0].Y < 19 || got[0].Y > 21 {
		t.Errorf("dropped %+v", got)
	}
	if w.FileDrops() != nil {
		t.Error("the drop came twice")
	}
}

// TestCutFiles reads what a file manager says of files that were cut. The
// clipboard itself is the user's and is left alone.
func TestCutFiles(t *testing.T) {
	if err := loadWin32(); err != nil {
		t.Skip(err)
	}
	for effect, want := range map[uint16]bool{effectCopy | effectLink: false, effectCopy: false, effectMove: true, effectCopy | effectMove: false} {
		h := globalCopy([]uint16{effect, 0})
		if got := wasCut(h); got != want {
			t.Errorf("effect %d: cut %v", effect, got)
		}
		globalFree(h)
	}
	if wasCut(0) {
		t.Error("nothing is cut")
	}
}

// TestDraggedFiles calls the window's drop target as the system does, with
// the Explorer's own data object of two files.
func TestDraggedFiles(t *testing.T) {
	onThread(t)
	w, err := NewWindow(Options{Width: 300, Height: 200, Hidden: true})
	if err != nil {
		t.Skip(err)
	}
	defer w.Destroy()
	w.AcceptFiles(true)
	if w.dropper == nil {
		t.Fatal("the window is no drop target")
	}
	path := filepath.Join(t.TempDir(), "名 a.txt")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	name, _ := syscall.UTF16PtrFromString(path)
	made := new(struct{ item, data *comObject })
	if hr, _, _ := shCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&made.item))); int32(hr) < 0 {
		t.Skipf("the shell has no item: %x", hr)
	}
	defer made.item.release()
	handler := &syscall.GUID{Data1: 0xb8c0bd9f, Data2: 0xed24, Data3: 0x455c, Data4: [8]byte{0x83, 0xe6, 0xd5, 0x39, 0x0c, 0x4f, 0xe8, 0xc4}}
	dataObject := &syscall.GUID{Data1: 0x0000010e, Data4: iidUnknown.Data4}
	if hr := made.item.call(3, 0, uintptr(unsafe.Pointer(handler)), uintptr(unsafe.Pointer(dataObject)), uintptr(unsafe.Pointer(&made.data))); int32(hr) < 0 {
		t.Skipf("the shell has no data object: %x", hr)
	}
	defer made.data.release()

	at := func(x, y float32) uintptr {
		pt := new(point32)
		pt.x, pt.y = int32(x*w.Scale()), int32(y*w.Scale())
		clientToScreen(w.hwnd, pt)
		return uintptr(uint64(uint32(pt.x)) | uint64(uint32(pt.y))<<32)
	}
	const enter, over, leave, drop = 3, 4, 5, 6
	effect := new(uint32)
	all := uint32(effectCopy | effectMove | effectLink)
	data := uintptr(unsafe.Pointer(made.data))
	*effect = all
	w.dropper.call(enter, data, 0, at(30, 20), uintptr(unsafe.Pointer(effect)))
	d, news := w.FileDrag()
	if !news || !d.Over || !slices.Equal(d.Paths, []string{path}) || d.X < 29 || d.X > 31 || d.Y < 19 || d.Y > 21 || *effect != 0 {
		t.Fatalf("over the window: %+v, news %v, effect %d", d, news, *effect)
	}
	// The place takes them: a copy, never a move, whatever the source offers.
	w.TakesFiles(true)
	*effect = all
	w.dropper.call(over, 0, at(30, 20), uintptr(unsafe.Pointer(effect)))
	if _, news := w.FileDrag(); news || *effect != effectCopy {
		t.Errorf("at the same place: news %v, effect %d", news, *effect)
	}
	*effect = effectMove
	w.dropper.call(over, 0, at(40, 20), uintptr(unsafe.Pointer(effect)))
	if *effect != 0 {
		t.Errorf("from a source that only moves: effect %d", *effect)
	}
	w.dropper.call(leave)
	if d, news := w.FileDrag(); !news || d.Over {
		t.Errorf("after it left: %+v, news %v", d, news)
	}

	*effect = all
	w.dropper.call(enter, data, 0, at(50, 60), uintptr(unsafe.Pointer(effect)))
	w.TakesFiles(true)
	*effect = all
	w.dropper.call(drop, data, 0, at(50, 60), uintptr(unsafe.Pointer(effect)))
	got := w.FileDrops()
	if *effect != effectCopy || len(got) != 1 || !slices.Equal(got[0].Paths, []string{path}) || got[0].X < 49 || got[0].X > 51 {
		t.Errorf("dropped %+v, effect %d", got, *effect)
	}
	if d, _ := w.FileDrag(); d.Over {
		t.Error("it is still being dragged")
	}
	// Where nothing takes them nothing comes.
	*effect = all
	w.dropper.call(enter, data, 0, at(50, 60), uintptr(unsafe.Pointer(effect)))
	w.dropper.call(drop, data, 0, at(50, 60), uintptr(unsafe.Pointer(effect)))
	if len(w.FileDrops()) != 0 || *effect != 0 {
		t.Error("a drop on nothing arrived")
	}
}
