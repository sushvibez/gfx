//go:build !js

package gpu

// Reviewer's test for board ticket #339 (round 1). The first regression run
// failed TestWriteTextureBandsChunks because a device did not open with
// sixteen packages tested at once, and what RequestDevice said was lost:
// bandDevice and three more helpers of this package drop its error. This
// opens a device the way they do and keeps the error, so that many copies
// of the test binary started at once say what the driver says:
//
//	go test -c -o build/gpu.rv.test.exe ./gpu
//	for i in $(seq 16); do (cd gpu && ../build/gpu.rv.test.exe -test.run '^TestReviewB339DeviceOpens$' -test.count=3 >../build/rv-dev-$i.out 2>&1 &); done

import (
	"os"
	"strconv"
	"testing"
	"time"
)

func TestReviewB339DeviceOpens(t *testing.T) {
	if err := Load(libPath(t)); err != nil {
		t.Skip(err)
	}
	// GFX_REVIEW_HOLD_MS keeps the device open that long, so that the copies
	// started together hold their devices together, as test binaries do.
	hold, _ := strconv.Atoi(os.Getenv("GFX_REVIEW_HOLD_MS"))
	t0 := time.Now()
	inst, err := NewInstance()
	if err != nil {
		t.Fatalf("NewInstance: %v", err)
	}
	defer inst.Release()
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Fatalf("RequestAdapter after %v: %v", time.Since(t0).Round(time.Millisecond), err)
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		t.Fatalf("RequestDevice after %v: %v", time.Since(t0).Round(time.Millisecond), err)
	}
	if device == nil {
		t.Fatal("RequestDevice returned no device and no error")
	}
	// Something drawn into, so that the device is in use and not only made.
	tex := device.CreateRenderTexture(256, 256, FormatRGBA8Unorm)
	if _, err := device.ReadTexture(device.Queue(), tex, 256, 256); err != nil {
		t.Errorf("ReadTexture: %v", err)
	}
	time.Sleep(time.Duration(hold) * time.Millisecond)
	tex.Release()
	device.Release()
	t.Logf("a device opened and read back in %v", time.Since(t0).Round(time.Millisecond))
}
