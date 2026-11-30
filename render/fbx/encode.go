package fbx

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"math"
)

// Encode writes the document as binary FBX — the inverse of Parse, for
// documents Parse reads (version 7400 and below: 32-bit record offsets;
// from 7500 on, 64-bit). Numeric arrays are zlib-compressed when that is
// smaller, as exporters do. It exists so fixtures can be generated from
// code (roadmap G3-02): files whose every byte the repository wrote.
func (d *Doc) Encode() ([]byte, error) {
	var b bytes.Buffer
	b.Write(magic)                    // "Kaydara FBX Binary  "
	b.Write([]byte{0x00, 0x1a, 0x00}) // its NUL, then the fixed 0x1a 0x00
	_ = binary.Write(&b, binary.LittleEndian, d.Version)
	wide := d.Version >= 7500
	for _, n := range d.Root.Children {
		if err := encodeNode(&b, n, wide); err != nil {
			return nil, err
		}
	}
	b.Write(make([]byte, nullRecordLen(wide))) // the top-level list's terminator
	return b.Bytes(), nil
}

func nullRecordLen(wide bool) int {
	if wide {
		return 25
	}
	return 13
}

func encodeNode(b *bytes.Buffer, n *Node, wide bool) error {
	if len(n.Name) > 255 {
		return fmt.Errorf("fbx: record name %q is longer than 255 bytes", n.Name)
	}
	start := b.Len()
	hdr := 12 // end offset, property count, property list length
	if wide {
		hdr = 24
	}
	b.Write(make([]byte, hdr)) // patched below
	b.WriteByte(byte(len(n.Name)))
	b.WriteString(n.Name)
	propStart := b.Len()
	for _, p := range n.Props {
		if err := encodeProp(b, p); err != nil {
			return fmt.Errorf("fbx: %s: %w", n.Name, err)
		}
	}
	propLen := b.Len() - propStart
	for _, c := range n.Children {
		if err := encodeNode(b, c, wide); err != nil {
			return err
		}
	}
	if len(n.Children) > 0 {
		b.Write(make([]byte, nullRecordLen(wide)))
	}
	end := b.Len()
	raw := b.Bytes()
	if wide {
		binary.LittleEndian.PutUint64(raw[start:], uint64(end))
		binary.LittleEndian.PutUint64(raw[start+8:], uint64(len(n.Props)))
		binary.LittleEndian.PutUint64(raw[start+16:], uint64(propLen))
	} else {
		if end > math.MaxUint32 {
			return fmt.Errorf("fbx: file larger than 4 GiB needs version 7500")
		}
		binary.LittleEndian.PutUint32(raw[start:], uint32(end))
		binary.LittleEndian.PutUint32(raw[start+4:], uint32(len(n.Props)))
		binary.LittleEndian.PutUint32(raw[start+8:], uint32(propLen))
	}
	return nil
}

func encodeProp(b *bytes.Buffer, p Prop) error {
	le := binary.LittleEndian
	b.WriteByte(p.Kind)
	switch p.Kind {
	case 'Y':
		_ = binary.Write(b, le, int16(p.I))
	case 'C':
		b.WriteByte(byte(p.I))
	case 'I':
		_ = binary.Write(b, le, int32(p.I))
	case 'F':
		_ = binary.Write(b, le, float32(p.F))
	case 'D':
		_ = binary.Write(b, le, p.F)
	case 'L':
		_ = binary.Write(b, le, p.I)
	case 'S':
		_ = binary.Write(b, le, uint32(len(p.S)))
		b.WriteString(p.S)
	case 'R':
		_ = binary.Write(b, le, uint32(len(p.Raw)))
		b.Write(p.Raw)
	case 'f', 'd', 'l', 'i', 'b':
		var raw bytes.Buffer
		for _, v := range p.Arr {
			switch p.Kind {
			case 'f':
				_ = binary.Write(&raw, le, float32(v))
			case 'd':
				_ = binary.Write(&raw, le, v)
			case 'l':
				_ = binary.Write(&raw, le, int64(v))
			case 'i':
				_ = binary.Write(&raw, le, int32(v))
			case 'b':
				raw.WriteByte(byte(v))
			}
		}
		enc, payload := uint32(0), raw.Bytes()
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		_, _ = zw.Write(payload)
		_ = zw.Close()
		if z.Len() < len(payload) {
			enc, payload = 1, z.Bytes()
		}
		_ = binary.Write(b, le, uint32(len(p.Arr)))
		_ = binary.Write(b, le, enc)
		_ = binary.Write(b, le, uint32(len(payload)))
		b.Write(payload)
	default:
		return fmt.Errorf("unknown property type %q", p.Kind)
	}
	return nil
}
