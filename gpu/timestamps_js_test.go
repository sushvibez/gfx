//go:build js

package gpu

import (
	"syscall/js"
	"testing"
)

// TestWebTimestamps times passes in the browser where it offers
// timestamp-query, and checks the path without it where it does not
// (headless Chrome may need a flag to expose the feature: the log says
// which this run was).
//
//	scripts/web-test.sh ./gpu -test.run TestWebTimestamps -test.v
func TestWebTimestamps(t *testing.T) {
	dev, q := webDevice(t)
	adapterHas := false
	if inst, err := NewInstance(); err == nil {
		if a, err := inst.RequestAdapter(nil); err == nil {
			f := a.v.Get("features")
			adapterHas = f.Truthy() && f.Call("has", featureTimestampQuery).Bool()
		}
	}
	t.Logf("adapter offers timestamp-query: %v; device has it: %v; quantum %v ns; crossOriginIsolated %v",
		adapterHas, dev.HasTimestamps(), dev.TimestampQuantum(), js.Global().Get("crossOriginIsolated").Truthy())
	if dev.HasTimestamps() != adapterHas {
		t.Errorf("device timestamps %v, adapter offers them: %v", dev.HasTimestamps(), adapterHas)
	}
	uncaught := len(webUncaught)
	ring := dev.NewTimestampRing(0, 0)
	defer ring.Release()
	const n = 8
	r := timestampFrames(t, dev, q, ring, n)
	if dev.HasTimestamps() {
		if ring == nil {
			t.Fatal("no ring on a device with timestamps")
		}
		checkTimedFrames(t, r, n)
	} else {
		if ring != nil || len(r.frames) != 0 || r.polled != 0 {
			t.Errorf("results without the feature: %+v", r)
		}
	}
	if len(webUncaught) != uncaught {
		t.Errorf("uncaptured errors: %v", webUncaught[uncaught:])
	}
}
