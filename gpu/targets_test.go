//go:build !js

package gpu

import "testing"

// A pass with two colour targets, the second RG16Float, on wgpu-native.
func TestRenderPassTargets(t *testing.T) {
	dev, q := timestampDevice(t)
	before := ErrorCount()
	targetsPass(t, dev, q)
	dev.WaitIdle()
	if n := ErrorCount() - before; n != 0 {
		t.Errorf("%d device errors", n)
	}
}
