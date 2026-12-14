//go:build !js

package ui

import (
	"reflect"
	"runtime"
	"testing"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
)

// textRenderer is a headless renderer and a font, for tests that measure
// real text.
func textRenderer(t *testing.T) (*render.Renderer2D, *render.Font) {
	t.Helper()
	inst, err := gpu.NewInstance(wgpuLib(t))
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Fatal(err)
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		t.Fatal(err)
	}
	r, err := render.New2D(device, device.Queue(), gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	font, err := r.NewFont(goregular.TTF, 14)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { font.Release(); r.Release() })
	return r, font
}

// shapedRuns is how many runs the renderer's shaping cache holds. A string
// not seen before is one more, so the growth over a frame is the number of
// strings it shaped.
func shapedRuns(r *render.Renderer2D) int {
	return reflect.ValueOf(r).Elem().FieldByName("shapes").Len()
}

// frameAllocs is the average number of allocations and bytes fn makes.
func frameAllocs(n int, fn func()) (allocs, bytes uint64) {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	for i := 0; i < n; i++ {
		fn()
	}
	runtime.ReadMemStats(&b)
	return (b.Mallocs - a.Mallocs) / uint64(n), (b.TotalAlloc - a.TotalAlloc) / uint64(n)
}
