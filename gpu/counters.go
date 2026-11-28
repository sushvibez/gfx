package gpu

import "sync/atomic"

// Counters are running totals of the work submitted through this package
// since the process started, for frame telemetry (render/frametrace): a
// frame's work is the difference between two reads. They count calls
// made, on every backend, whatever the driver later does with them.
type Counters struct {
	Draws       uint64 // RenderPass.Draw* calls
	UploadBytes uint64 // bytes passed to Queue.Write* (buffers and textures)
	Submits     uint64 // Queue.Submit calls
}

var counters struct{ draws, uploadBytes, submits atomic.Uint64 }

// ReadCounters returns the running totals.
func ReadCounters() Counters {
	return Counters{Draws: counters.draws.Load(), UploadBytes: counters.uploadBytes.Load(), Submits: counters.submits.Load()}
}

func countDraw()        { counters.draws.Add(1) }
func countUpload(n int) { counters.uploadBytes.Add(uint64(n)) }
func countSubmit()      { counters.submits.Add(1) }
