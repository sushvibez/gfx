package audio

import (
	"encoding/binary"
	"math"
	"testing"
)

// wavOf builds a mono WAV at the device rate from raw sample bytes: format
// 1 (PCM) or 3 (float) at bits a sample, in a plain header or, extensible,
// in the 40-byte one sound libraries write.
func wavOf(pcm []byte, format, bits int, extensible bool) []byte {
	fmtSize := 16
	if extensible {
		fmtSize = 40
	}
	b := make([]byte, 0, 28+fmtSize+len(pcm))
	le16 := func(v int) { b = binary.LittleEndian.AppendUint16(b, uint16(v)) }
	le32 := func(v int) { b = binary.LittleEndian.AppendUint32(b, uint32(v)) }
	b = append(b, "RIFF"...)
	le32(20 + fmtSize + len(pcm))
	b = append(b, "WAVEfmt "...)
	le32(fmtSize)
	if extensible {
		le16(0xFFFE)
	} else {
		le16(format)
	}
	le16(1)
	le32(SampleRate)
	le32(SampleRate * bits / 8)
	le16(bits / 8)
	le16(bits)
	if extensible {
		le16(22)   // the extension's size
		le16(bits) // valid bits
		le32(4)    // channel mask: front centre
		le16(format)
		b = append(b, 0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xAA, 0, 0x38, 0x9B, 0x71) // the rest of the sub-format GUID
	}
	b = append(b, "data"...)
	le32(len(pcm))
	return append(b, pcm...)
}

// The sample formats a sound library ships load to the same values: 24-bit
// and 32-bit PCM and 32-bit float, in a plain or an extensible header.
func TestLoadWAVDepths(t *testing.T) {
	want := []float32{0.5, -0.5, 0.25, -1, 0}
	enc := map[string]func(v float32) []byte{
		"pcm24": func(v float32) []byte {
			n := int32(v * 8388608)
			if n > 8388607 {
				n = 8388607
			}
			return []byte{byte(n), byte(n >> 8), byte(n >> 16)}
		},
		"pcm32": func(v float32) []byte {
			return binary.LittleEndian.AppendUint32(nil, uint32(int32(float64(v)*2147483647)))
		},
		"float32": func(v float32) []byte { return binary.LittleEndian.AppendUint32(nil, math.Float32bits(v)) },
	}
	kinds := map[string][2]int{"pcm24": {1, 24}, "pcm32": {1, 32}, "float32": {3, 32}}
	d := &Device{vol: 1}
	for name, e := range enc {
		var pcm []byte
		for _, v := range want {
			pcm = append(pcm, e(v)...)
		}
		for _, ext := range []bool{false, true} {
			s, err := d.LoadWAV(wavOf(pcm, kinds[name][0], kinds[name][1], ext))
			if err != nil {
				t.Errorf("%s extensible=%v: %v", name, ext, err)
				continue
			}
			if s.Frames() != len(want) {
				t.Errorf("%s extensible=%v: %d frames, want %d", name, ext, s.Frames(), len(want))
				continue
			}
			for i, v := range want {
				if got := s.samples[i*2]; math.Abs(float64(got-v)) > 1e-4 || s.samples[i*2+1] != got {
					t.Errorf("%s extensible=%v: sample %d is %v, want %v", name, ext, i, got, v)
				}
			}
		}
	}
	// A depth nobody ships still says so.
	if _, err := d.LoadWAV(wavOf(make([]byte, 20), 1, 40, false)); err == nil {
		t.Error("40-bit PCM accepted")
	}
}
