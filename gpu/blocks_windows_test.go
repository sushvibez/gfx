package gpu

import "testing"

// TestUploadBlocks: a burst of uploads doesn't take a second block of the
// memory that the processor writes, which the library would keep.
func TestUploadBlocks(t *testing.T) {
	if err := Load(libPath(t)); err != nil {
		t.Fatalf("Load: %v", err)
	}
	inst, err := NewInstance()
	if err != nil {
		t.Fatalf("NewInstance: %v", err)
	}
	defer inst.Release()
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Skip("no GPU adapter:", err)
	}
	defer adapter.Release()
	d, err := adapter.RequestDevice()
	if err != nil {
		t.Skip("no GPU device:", err)
	}
	defer d.Release()
	const size = 16 << 20
	b := d.CreateBuffer(BufferVertex|BufferCopyDst, size)
	defer b.Release()
	q, data := d.Queue(), make([]byte, size)
	defer q.Release()
	q.WriteBuffer(b, 0, data[:1<<20])
	q.Flush()
	d.WaitIdle()
	total := func() (n int64) {
		for _, b := range DriverBlocks() {
			n += b
		}
		return n
	}
	had := total()
	if had == 0 {
		t.Skip("the driver holds no memory in the process")
	}
	for range 20 {
		q.WriteBuffer(b, 0, data)
	}
	d.WaitIdle()
	if more := total() - had; more > 16<<20 {
		t.Errorf("320 MB of uploads took %d MB, which stay", more>>20)
	}
}
