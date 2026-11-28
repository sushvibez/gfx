//go:build !js

package gpu

import "testing"

// Uploads count their bytes once (WriteTexture delegates to
// WriteTextureRows and is not counted twice); submits count calls.
func TestCountersCountUploadsAndSubmits(t *testing.T) {
	if err := Load(libPath(t)); err != nil {
		t.Skip(err)
	}
	inst, err := NewInstance()
	if err != nil {
		t.Skip(err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Skip(err)
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		t.Skip(err)
	}
	queue := device.Queue()
	before := ReadCounters()
	buf := device.CreateBuffer(BufferVertex|BufferCopyDst, 256)
	queue.WriteBuffer(buf, 0, make([]byte, 256))
	tex := device.CreateTexture2D(4, 4, FormatRGBA8Unorm, TextureCopyDst|TextureBinding)
	queue.WriteTexture(tex, 4, 4, make([]byte, 4*4*4))
	enc := device.CreateCommandEncoder()
	queue.Submit(enc.Finish())
	d := ReadCounters()
	if got := d.UploadBytes - before.UploadBytes; got != 256+64 {
		t.Errorf("upload bytes %d, want %d", got, 256+64)
	}
	if got := d.Submits - before.Submits; got != 1 {
		t.Errorf("submits %d, want 1", got)
	}
}
