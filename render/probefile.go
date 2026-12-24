package render

// Probe files: a ProbeSet as bytes, so a bake can be kept with a level and
// shipped in its package (examples/slice carries one as content). The
// format is little-endian:
//
//	"GFXPROBE"            8 bytes
//	version               uint32 (1)
//	volumes               uint32
//	per volume:
//	  Min, Max            6 float32
//	  FadeMin, FadeMax    6 float32
//	  Counts              3 uint32
//	  Probes              Counts[0]·Counts[1]·Counts[2] probes of 18 float32
//	                      (red, green, blue facing +x, -x, +y, -y, +z, -z)

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/sushvibez/gfx/core"
)

const (
	probeMagic   = "GFXPROBE"
	probeVersion = 1
)

// Encode writes the set as a probe file. The same set gives the same
// bytes.
func (s *ProbeSet) Encode() []byte {
	b := append(make([]byte, 0, 16+len(s.Volumes)*60+s.Count()*72), probeMagic...)
	b = binary.LittleEndian.AppendUint32(b, probeVersion)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(s.Volumes)))
	f := func(v float32) { b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v)) }
	v3 := func(v core.Vec3) { f(v.X); f(v.Y); f(v.Z) }
	for i := range s.Volumes {
		v := &s.Volumes[i]
		v3(v.Min)
		v3(v.Max)
		v3(v.FadeMin)
		v3(v.FadeMax)
		for _, c := range v.Counts {
			b = binary.LittleEndian.AppendUint32(b, uint32(c))
		}
		for p := range v.Probes {
			for k := range v.Probes[p] {
				f(v.Probes[p][k][0])
				f(v.Probes[p][k][1])
				f(v.Probes[p][k][2])
			}
		}
	}
	return b
}

// DecodeProbeSet reads a probe file. A file that is cut short, of another
// version, or that holds a volume no renderer could take is an error.
func DecodeProbeSet(data []byte) (*ProbeSet, error) {
	if len(data) < 16 || string(data[:8]) != probeMagic {
		return nil, errProbeFile
	}
	if v := binary.LittleEndian.Uint32(data[8:]); v != probeVersion {
		return nil, fmt.Errorf("render: a probe file of version %d (this reads %d)", v, probeVersion)
	}
	n := binary.LittleEndian.Uint32(data[12:]) // unsigned: no count is negative where an int is 32 bits
	if n > MaxProbeVolumes {
		return nil, fmt.Errorf("render: a probe file of %d volumes (at most %d)", n, MaxProbeVolumes)
	}
	at := 16
	short := fmt.Errorf("render: the probe file is cut short (%d bytes)", len(data))
	f := func() float32 {
		v := math.Float32frombits(binary.LittleEndian.Uint32(data[at:]))
		at += 4
		return v
	}
	v3 := func() core.Vec3 { return core.V3(f(), f(), f()) }
	set := &ProbeSet{Volumes: make([]ProbeVolume, n)}
	for i := range set.Volumes {
		if len(data)-at < 60 {
			return nil, short
		}
		v := &set.Volumes[i]
		v.Min, v.Max, v.FadeMin, v.FadeMax = v3(), v3(), v3(), v3()
		for a := range v.Counts {
			c := binary.LittleEndian.Uint32(data[at:])
			at += 4
			if c > MaxProbes {
				return nil, fmt.Errorf("render: a probe file's volume has %d probes along an axis", c)
			}
			v.Counts[a] = int(c)
		}
		if err := v.check(false); err != nil {
			return nil, err
		}
		if len(data)-at < v.Count()*72 {
			return nil, short
		}
		v.Probes = make([]Probe, v.Count())
		for p := range v.Probes {
			for k := range v.Probes[p] {
				v.Probes[p][k] = [3]float32{f(), f(), f()}
			}
		}
	}
	if at != len(data) {
		return nil, fmt.Errorf("render: the probe file has %d bytes after its last volume", len(data)-at)
	}
	if err := set.Check(); err != nil {
		return nil, err
	}
	return set, nil
}
