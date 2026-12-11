//go:build js

package gpu

// ReadTextureAsync on the web reads at once (ReadTexture already waits on
// the browser's promise); Poll then returns the pixels.
func (d *Device) ReadTextureAsync(q *Queue, t *Texture, width, height int) *Readback {
	r := &Readback{d: d, row: width * max(1, t.bpt), height: height, done: true}
	r.data, r.err = d.ReadTexture(q, t, width, height)
	return r
}

func (r *Readback) Poll() ([]byte, bool, error) { return r.data, r.err == nil, r.err }

func (r *Readback) forget() {}
