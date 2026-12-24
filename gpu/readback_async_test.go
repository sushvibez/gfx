//go:build !js

package gpu

import (
	"bytes"
	"testing"
	"time"
)

// ReadTextureAsync returns the same packed texels as ReadTexture, without
// blocking: Poll is not ready at once on a busy queue, and becomes ready
// as the device retires the copy. Two in flight do not mix their results.
func TestReadTextureAsync(t *testing.T) {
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
	// A device that does not open fails the test with what the driver said:
	// the library loaded and an adapter was found, so this is no machine
	// without a GPU. (The error was dropped, and the test went on with a
	// nil device and no word of the cause: #339.)
	device, err := adapter.RequestDevice()
	if err != nil || device == nil {
		t.Fatalf("RequestDevice: %v", err)
	}
	queue := device.Queue()
	const w, h = 70, 3
	var reads []*Readback
	var wants [][]byte
	for k := 0; k < 3; k++ {
		want := make([]byte, w*h*4)
		for i := range want {
			want[i] = byte(i*7 + 3 + k*11)
		}
		tex := device.CreateTexture2D(w, h, FormatRGBA8Unorm, TextureCopySrc|TextureCopyDst|TextureBinding)
		queue.WriteTexture(tex, w, h, want)
		reads = append(reads, device.ReadTextureAsync(queue, tex, w, h))
		wants = append(wants, want)
		tex.Release()
	}
	deadline := time.Now().Add(5 * time.Second)
	for k, r := range reads {
		for {
			got, ready, err := r.Poll()
			if err != nil {
				t.Fatalf("read %d: %v", k, err)
			}
			if ready {
				if !bytes.Equal(got, wants[k]) || r.Size() != len(wants[k]) {
					t.Errorf("read %d: %d bytes that differ from the %d written", k, len(got), len(wants[k]))
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("read %d: never ready", k)
			}
			time.Sleep(time.Millisecond)
		}
		r.Release()
	}
	// Released before it landed: no crash, and a later read still works.
	tex := device.CreateTexture2D(w, h, FormatRGBA8Unorm, TextureCopySrc|TextureCopyDst|TextureBinding)
	queue.WriteTexture(tex, w, h, wants[0])
	device.ReadTextureAsync(queue, tex, w, h).Release()
	if got, err := device.ReadTexture(queue, tex, w, h); err != nil || !bytes.Equal(got, wants[0]) {
		t.Errorf("after an early release: %v", err)
	}
	tex.Release()
}
