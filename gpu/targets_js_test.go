//go:build js

package gpu

import "testing"

// A pass with two colour targets, the second RG16Float, in the browser.
//
//	scripts/web-test.sh ./gpu -test.run TestWebRenderPassTargets -test.v
func TestWebRenderPassTargets(t *testing.T) {
	dev, q := webDevice(t)
	uncaught := len(webUncaught)
	targetsPass(t, dev, q)
	if len(webUncaught) != uncaught {
		t.Errorf("uncaptured errors: %v", webUncaught[uncaught:])
	}
}
